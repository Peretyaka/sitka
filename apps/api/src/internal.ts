import { timingSafeEqual } from 'node:crypto';
import { create } from '@bufbuild/protobuf';
import { timestampFromDate } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type ConnectRouter } from '@connectrpc/connect';
import { expressConnectMiddleware } from '@connectrpc/connect-express';
import { Logger } from '@nestjs/common';
import type { NextFunction, Request, Response } from 'express';
import pg from 'pg';
import { parsePorts } from './access.js';
import { findMachine, hashToken, type Machine } from './auth.js';
import { record } from './connections.js';
import type { Db } from './db.js';
import { networkLabel, organizationLabel } from './authority.js';
import { domainsCidr, networkNames, networkZones } from './dns.js';
import { AccessService, WatchChangesResponseSchema, type WatchChangesResponse } from './gen/sitka/v1/coordinator_pb.js';

const HEARTBEAT_MS = 15_000;
const MACHINE_TTL_MS = 7 * 24 * 3600_000; // then the stream is reopened

interface Change { all?: true; network?: string; session?: string }

/** Relays PostgreSQL notifications, reconnecting when the connection breaks. */
export class ChangeFeed {
  private readonly log = new Logger('ChangeFeed');
  private readonly listeners = new Set<(change: Change) => void>();
  private client?: pg.Client;
  private connected = false;
  private stopped = false;

  constructor(private readonly url: string) {
    void this.run();
  }

  /** The first change is always `all`, sent once notifications are flowing. */
  subscribe(listener: (change: Change) => void) {
    this.listeners.add(listener);
    if (this.connected) listener({ all: true });
    return () => { this.listeners.delete(listener); };
  }

  async stop() {
    this.stopped = true;
    await this.client?.end().catch(() => {});
  }

  private emit(change: Change) {
    for (const listener of this.listeners) listener(change);
  }

  private async run() {
    while (!this.stopped) {
      const client = new pg.Client({ connectionString: this.url, keepAlive: true, query_timeout: 10_000, connectionTimeoutMillis: 10_000 });
      this.client = client;
      const closed = new Promise<void>((resolve) => { client.once('end', resolve); client.on('error', () => resolve()); });
      let probe: NodeJS.Timeout | undefined;
      try {
        client.on('notification', (n) => this.emit(JSON.parse(n.payload ?? '{}') as Change));
        await client.connect();
        await client.query('LISTEN sitka');
        this.connected = true;
        this.emit({ all: true });
        probe = setInterval(() => { client.query('SELECT 1').catch(() => client.end().catch(() => {})); }, 30_000);
        await closed;
      } catch (error) {
        this.log.error(`cannot listen for changes: ${(error as Error).message}`);
      }
      clearInterval(probe);
      this.connected = false;
      client.end().catch(() => {});
      if (!this.stopped) await new Promise((resolve) => setTimeout(resolve, 1000));
    }
  }
}

async function* watch(feed: ChangeFeed, signal: AbortSignal): AsyncGenerator<WatchChangesResponse> {
  let pending: Change[] = [];
  let wake = () => {};
  const unsubscribe = feed.subscribe((change) => { pending.push(change); wake(); });
  const abort = () => wake();
  signal.addEventListener('abort', abort);
  try {
    while (!signal.aborted) {
      if (!pending.length) {
        await new Promise<void>((resolve) => {
          const timer = setTimeout(resolve, HEARTBEAT_MS);
          wake = () => { clearTimeout(timer); resolve(); };
        });
      }
      const batch = pending;
      pending = [];
      yield create(WatchChangesResponseSchema, {
        all: batch.some((c) => c.all),
        networkIds: [...new Set(batch.flatMap((c) => c.network ?? []))],
        closedSessionIds: batch.flatMap((c) => c.session ?? []),
      });
    }
  } finally {
    unsubscribe();
    signal.removeEventListener('abort', abort);
  }
}

const DENIED_MS = 3600_000;
const denied = new Map<string, number>();

/** Clients that are refused try again, so a refusal is recorded once an hour. */
async function recordConnection(
  db: Db, nodeId: string, session: { user_id: string; email: string } | undefined, machine: Machine | undefined, address: string, ok: boolean,
) {
  // A refused client may name any node; only its own ones tell something.
  const node = UUID.test(nodeId) ? await db.selectFrom('nodes').innerJoin('networks', 'networks.id', 'nodes.network_id')
    .select(['nodes.name', 'nodes.organization_id', 'networks.name as network']).where('nodes.id', '=', nodeId)
    .where((eb) => (session ? eb('nodes.user_id', '=', session.user_id) : eb('nodes.enrollment_key_id', '=', machine!.key_id)))
    .executeTakeFirst() : undefined;
  if (!node) return;
  if (ok) {
    denied.delete(nodeId);
  } else {
    const now = Date.now();
    for (const [id, at] of denied) if (at < now - DENIED_MS) denied.delete(id);
    if (denied.has(nodeId)) return;
    denied.set(nodeId, now);
  }
  await record(db, {
    event: 'connect', ok, reason: ok ? null : 'no access to this network', user_id: session?.user_id, who: session?.email ?? machine!.email,
    device: node.name, organization_id: node.organization_id, network: node.network, address,
  });
}

const UUID = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/;

/** Rules of a network with people and groups replaced by their devices. */
async function accessRules(db: Db, networkId: string) {
  const rules = await db.selectFrom('access_rules as r').leftJoin('network_routes as route', 'route.id', 'r.to_route')
    .select(['r.id', 'r.from_kind', 'r.to_kind', 'r.to_node', 'r.protocol', 'r.ports', 'route.cidr', 'route.node_id as route_node'])
    .where('r.network_id', '=', networkId).orderBy('r.id').execute();
  const sources = rules.length ? await db.selectFrom('access_rule_nodes').innerJoin('access_rules', 'access_rules.id', 'rule_id').select(['rule_id', 'node_id'])
    .where('network_id', '=', networkId).orderBy('node_id').execute() : [];
  return rules.map((r) => ({
    fromEveryone: r.from_kind === 'everyone', fromNodeIds: sources.filter((s) => s.rule_id === r.id).map((s) => s.node_id),
    toEverything: r.to_kind === 'everything', toNodeId: r.to_node ?? r.route_node ?? '', toRoute: r.cidr ?? '', toInternet: r.to_kind === 'internet',
    protocol: r.protocol ?? '', ports: (r.ports ? parsePorts(r.ports)! : []).map(([first, last]) => ({ first, last })),
  })).filter((r) => r.fromEveryone || r.fromNodeIds.length);
}

const routes = (db: Db, feed: ChangeFeed) => (router: ConnectRouter) => router.service(AccessService, {
  async authenticate({ token, nodeId, address }) {
    const hash = hashToken(token);
    const session = await db.selectFrom('sessions').innerJoin('users', 'users.id', 'sessions.user_id')
      .select(['sessions.user_id', 'sessions.expires_at', 'users.email']).where('sessions.kind', '=', 'device')
      .where('token_hash', '=', hash).where('expires_at', '>', new Date()).where('users.disabled_at', 'is', null)
      .executeTakeFirst();
    const machine = session ? undefined : await findMachine(db, hash);
    if (!session && !machine) throw new ConnectError('not signed in', Code.Unauthenticated);
    const node = UUID.test(nodeId) && await db.selectFrom('nodes').innerJoin('active_nodes', 'active_nodes.id', 'nodes.id')
      .select('nodes.network_id')
      .where('nodes.id', '=', nodeId)
      .where((eb) => (session ? eb('nodes.user_id', '=', session.user_id) : eb('nodes.enrollment_key_id', '=', machine!.key_id)))
      .executeTakeFirst();
    if (address) await recordConnection(db, nodeId, session, machine, address, !!node);
    if (!node) throw new ConnectError('no access to this network', Code.PermissionDenied);
    // Machines have no session to expire; deleting their key removes the node.
    const expires = session?.expires_at ?? new Date(Date.now() + MACHINE_TTL_MS);
    return { sessionId: hash.toString('hex'), networkId: node.network_id, expiresAt: timestampFromDate(expires) };
  },

  async getNetworkSnapshot({ networkId }) {
    const network = UUID.test(networkId) && await db.selectFrom('networks').innerJoin('organizations', 'organizations.id', 'organization_id')
      .select(['networks.id', 'networks.name', 'cidr', 'isolated', 'open', 'organizations.name as organization'])
      .where('networks.id', '=', networkId).executeTakeFirst();
    if (!network) throw new ConnectError('no such network', Code.NotFound);
    const nodes = await db.selectFrom('active_nodes').selectAll()
      .where('network_id', '=', networkId).orderBy('ip').execute();
    const routes = await db.selectFrom('network_routes').select(['node_id', 'cidr']).where('network_id', '=', networkId).orderBy('cidr').execute();
    const domains = await db.selectFrom('network_domains').select(['node_id', 'domain']).where('network_id', '=', networkId).orderBy('domain').execute();
    return {
      snapshot: {
        closed: !network.open, rules: network.open ? [] : await accessRules(db, networkId),
        networkId: network.id, name: network.name, cidr: network.cidr, isolated: network.isolated,
        dnsName: networkLabel(network.id, network.name), organizationDnsName: organizationLabel(network.organization),
        records: await networkNames(db, networkId), zones: await networkZones(db, networkId),
        nodes: nodes.map((n) => ({
          id: n.id, name: n.name, userEmail: n.user_email ?? '', publicKey: Buffer.from(n.public_key, 'base64'), ip: n.ip,
          routes: routes.filter((r) => r.node_id === n.id).map((r) => r.cidr),
          gatewayNodeId: n.gateway_id ?? '', gatewayPort: Number(n.endpoint?.split(':')[1] ?? 0), exit: n.exit,
          domains: domains.filter((d) => d.node_id === n.id).map((d) => d.domain),
          domainsCidr: n.domains_slot === null ? '' : domainsCidr(n.domains_slot),
        })),
      },
    };
  },

  watchChanges: (_, context) => watch(feed, context.signal),
});

/** Serves AccessService to callers that know the shared secret. */
export function accessMiddleware(db: Db, feed: ChangeFeed, secret: string) {
  const expected = hashToken(`Bearer ${secret}`);
  const rpc = expressConnectMiddleware({ routes: routes(db, feed) });
  return (req: Request, res: Response, next: NextFunction) => {
    if (!req.path.startsWith(`/${AccessService.typeName}/`)) return next();
    if (!timingSafeEqual(hashToken(req.headers.authorization ?? ''), expected)) {
      res.status(401).set('Sitka-Secret', 'rejected').json({ code: 'unauthenticated' });
      return;
    }
    rpc(req, res, next);
  };
}
