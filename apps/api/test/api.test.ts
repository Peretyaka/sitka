import 'reflect-metadata';
import assert from 'node:assert/strict';
import { randomBytes } from 'node:crypto';
import { after, before, test } from 'node:test';
import { Code, ConnectError, createClient, type Client } from '@connectrpc/connect';
import { createConnectTransport } from '@connectrpc/connect-node';
import type { INestApplication } from '@nestjs/common';
import { sql } from 'kysely';
import { adminControllers } from '../src/admin.js';
import { createAdmin } from '../src/create-admin.js';
import { connect, requireEnv, type Db } from '../src/db.js';
import { AccessService, type WatchChangesResponse } from '../src/gen/sitka/v1/coordinator_pb.js';
import { createApp } from '../src/http.js';
import { accessMiddleware, ChangeFeed } from '../src/internal.js';
import { freeIp, parseCidr } from '../src/ip.js';
import { migrate } from '../src/migrate.js';
import { publicControllers } from '../src/public.js';

const password = 'correct-horse';
const ownerUrl = requireEnv('TEST_DATABASE_URL'); // tests need a disposable database
const as = (user: string) => Object.assign(new URL(ownerUrl), { username: user, password: user }).href;

let owner: Db, publicDb: Db, adminDb: Db;
let apps: INestApplication[];
let pub: string, adm: string, int: string;
let feed: ChangeFeed;
let access: Client<typeof AccessService>;

const key = () => randomBytes(32).toString('base64');

async function call(url: string, token: string, method: string, path: string, body?: unknown, want?: number): Promise<any> {
  const res = await fetch(url + path, {
    method, body: body === undefined ? undefined : JSON.stringify(body),
    headers: { authorization: `Bearer ${token}`, 'content-type': 'application/json' },
  });
  const data = await res.json();
  if (want ? res.status !== want : !res.ok) assert.fail(`${method} ${path}: ${res.status} ${JSON.stringify(data)}`);
  return data;
}
const login = async (url: string, email: string) => (await call(url, '', 'POST', '/v1/login', { email, password })).token as string;

const accessWith = (secret: string) => createClient(AccessService, createConnectTransport({
  baseUrl: int, httpVersion: '1.1',
  interceptors: [(next) => (req) => { req.header.set('authorization', `Bearer ${secret}`); return next(req); }],
}));
const names = async (networkId: string) => (await access.getNetworkSnapshot({ networkId })).snapshot!.nodes.map((n) => n.name);
const denied = (call: Promise<unknown>, code: Code) => assert.rejects(call, (e) => e instanceof ConnectError && e.code === code);

async function watchChanges() {
  const abort = new AbortController();
  const stream = access.watchChanges({}, { signal: abort.signal })[Symbol.asyncIterator]();
  const until = async (match: (c: WatchChangesResponse) => boolean) => {
    const timer = setTimeout(() => abort.abort(new Error('no such change')), 5000);
    for (;;) {
      const { value, done } = await stream.next();
      assert.ok(!done, 'the stream ended');
      if (match(value)) break;
    }
    clearTimeout(timer);
  };
  await until((c) => c.all);
  return { until, stop: async () => { abort.abort(); await stream.next().catch(() => {}); } };
}

before(async () => {
  const roles = { sitka_public: 'sitka_public', sitka_admin: 'sitka_admin' };
  await migrate(ownerUrl, roles);
  await migrate(ownerUrl, roles); // must be repeatable
  [owner, publicDb, adminDb] = [connect(ownerUrl), connect(as('sitka_public')), connect(as('sitka_admin'))];
  await sql`TRUNCATE users, organizations, audit_log CASCADE`.execute(owner);
  await createAdmin(owner, 'root@example.com', password, 'acme');
  apps = [await createApp(publicDb, publicControllers), await createApp(adminDb, adminControllers), await createApp(publicDb, [])];
  feed = new ChangeFeed(as('sitka_public'));
  apps[2]!.use(accessMiddleware(publicDb, feed, 'secret'));
  for (const app of apps) await app.listen(0, '127.0.0.1');
  [pub, adm, int] = (await Promise.all(apps.map((app) => app.getUrl()))) as [string, string, string];
  access = accessWith('secret');
});
after(async () => {
  await feed?.stop();
  for (const app of apps ?? []) await app.close();
  for (const db of [owner, publicDb, adminDb]) await db?.destroy();
});

test('group access is granted and revoked', async () => {
  const root = await login(adm, 'root@example.com');
  const org = `/v1/organizations/${(await call(adm, root, 'GET', '/v1/me')).organizations[0].id}`;
  const bob = (await call(adm, root, 'POST', `${org}/members`, { email: 'Bob@example.com', password })).id;
  const group = (await call(adm, root, 'POST', `${org}/groups`, { name: 'dev' })).id;
  const net = (await call(adm, root, 'POST', `${org}/networks`, { name: 'office', cidr: '10.7.0.9/24' })).id;
  const token = await login(pub, 'bob@example.com');
  const join = `/v1/networks/${net}/join`;

  await call(pub, token, 'POST', join, { name: 'laptop', public_key: key() }, 404);
  await call(adm, root, 'PUT', `${org}/group-members/${group}/${bob}`);
  await call(adm, root, 'PUT', `${org}/network-groups/${net}/${group}`);

  const k = key();
  const first = await call(pub, token, 'POST', join, { name: 'laptop', public_key: k });
  const again = await call(pub, token, 'POST', join, { name: 'renamed', public_key: k });
  assert.equal(first.ip, '10.7.0.1');
  assert.equal(again.id, first.id);
  assert.deepEqual(await names(net), ['renamed']);
  const { sessionId, networkId } = await access.authenticate({ token, nodeId: first.id });
  assert.equal(networkId, net);
  assert.equal((await call(pub, token, 'GET', '/v1/networks'))[0].organization, 'acme');

  // Organization owners get no implicit network access.
  const rootClient = await login(pub, 'root@example.com');
  await call(pub, rootClient, 'POST', join, { name: 'x', public_key: key() }, 404);
  const rootId = (await call(adm, root, 'GET', '/v1/me')).id;
  await call(adm, root, 'PUT', `${org}/network-users/${net}/${rootId}`);
  await call(pub, rootClient, 'POST', join, { name: 'stolen', public_key: k }, 409);

  await denied(access.authenticate({ token: rootClient, nodeId: first.id }), Code.PermissionDenied); // someone else's node

  const changes = await watchChanges();
  await call(adm, root, 'DELETE', `${org}/group-members/${group}/${bob}`);
  await changes.until((c) => c.networkIds.includes(net));
  await denied(access.authenticate({ token, nodeId: first.id }), Code.PermissionDenied);
  assert.deepEqual(await names(net), []);

  await call(adm, root, 'PUT', `${org}/group-members/${group}/${bob}`);
  await changes.until((c) => c.networkIds.includes(net));
  assert.deepEqual(await names(net), ['renamed']);
  await call(adm, root, 'PUT', `/v1/platform/users/${bob}/disabled`);
  await changes.until((c) => c.networkIds.includes(net));
  assert.deepEqual(await names(net), []);
  await call(pub, token, 'GET', '/v1/me', undefined, 401);
  await denied(access.authenticate({ token, nodeId: first.id }), Code.Unauthenticated);

  await call(adm, root, 'DELETE', `/v1/platform/users/${bob}/disabled`);
  await call(pub, token, 'POST', '/v1/logout');
  await changes.until((c) => c.closedSessionIds.includes(sessionId));
  await changes.stop();
  const actions = (await call(adm, root, 'GET', `${org}/audit`)).map((e: any) => e.action);
  assert.ok(actions.includes('group-members.remove'));
});

test('organizations are isolated', async () => {
  const root = await login(adm, 'root@example.com');
  const make = async (name: string) => {
    const org = `/v1/organizations/${(await call(adm, root, 'POST', '/v1/platform/organizations', { name })).id}`;
    const email = `admin@${name}.example`;
    const id = (await call(adm, root, 'POST', `${org}/members`, { email, password, role: 'admin' })).id;
    const net = (await call(adm, root, 'POST', `${org}/networks`, { name: 'n', cidr: '10.9.0.0/24' })).id;
    return { org, id, net, token: await login(adm, email) };
  };
  const [a, b] = [await make('aaa'), await make('bbb')];
  await call(adm, a.token, 'GET', `${b.org}/networks`, undefined, 404);
  await call(adm, a.token, 'PUT', `${a.org}/network-users/${b.net}/${a.id}`, undefined, 404); // foreign network
  await call(adm, a.token, 'PUT', `${a.org}/network-users/${a.net}/${b.id}`, undefined, 404); // foreign user
  await call(adm, a.token, 'GET', '/v1/platform/organizations', undefined, 403);
  await call(adm, a.token, 'POST', `${a.org}/members`, { email: 'x@example.com', role: 'admin' }, 403);
  await call(adm, a.token, 'POST', `${a.org}/members`, { email: 'admin@bbb.example', password }, 409);
});

test('public and admin surfaces are separate', async () => {
  const [client, admin] = [await login(pub, 'root@example.com'), await login(adm, 'root@example.com')];
  await call(pub, admin, 'GET', '/v1/me', undefined, 401);
  await call(adm, client, 'GET', '/v1/me', undefined, 401);
  await call(pub, client, 'GET', '/v1/platform/organizations', undefined, 404);
  for (const statement of [
    sql`SELECT 1 FROM admin_sessions`, sql`DELETE FROM networks`, sql`INSERT INTO organizations (name) VALUES ('x')`,
    sql`UPDATE users SET is_platform_admin = true`, sql`INSERT INTO network_users SELECT * FROM network_users`,
  ]) await assert.rejects(statement.execute(publicDb), /permission denied/);
});

test('the internal API requires its secret and valid ids', async () => {
  await denied(accessWith('wrong').getNetworkSnapshot({ networkId: 'x' }), Code.Unauthenticated);
  await denied(access.getNetworkSnapshot({ networkId: 'x' }), Code.NotFound);
  await denied(access.authenticate({ token: 'x', nodeId: 'x' }), Code.Unauthenticated);
});

test('sign-in and sign-out', async () => {
  await call(pub, '', 'POST', '/v1/login', { email: 'root@example.com', password: 'wrong' }, 401);
  await call(pub, '', 'POST', '/v1/login', { email: 'nobody@example.com', password }, 401);
  await call(pub, '', 'POST', '/v1/login', { email: 1 }, 400);
  await call(pub, '', 'GET', '/v1/me', undefined, 401);
  const token = await login(pub, 'root@example.com');
  await call(pub, token, 'POST', '/v1/logout');
  await call(pub, token, 'GET', '/v1/me', undefined, 401);
});

test('concurrent joins get distinct addresses', async () => {
  const root = await login(adm, 'root@example.com');
  const me = await call(adm, root, 'GET', '/v1/me');
  const org = `/v1/organizations/${me.organizations[0].id}`;
  const net = (await call(adm, root, 'POST', `${org}/networks`, { name: 'small', cidr: '10.8.0.0/28' })).id;
  await call(adm, root, 'PUT', `${org}/network-users/${net}/${me.id}`);
  const token = await login(pub, 'root@example.com');
  const join = (want?: number) => call(pub, token, 'POST', `/v1/networks/${net}/join`, { name: 'd', public_key: key() }, want);
  const ips = (await Promise.all(Array.from({ length: 14 }, () => join()))).map((n) => n.ip);
  assert.equal(new Set(ips).size, 14);
  await join(409); // full
});

test('addresses', () => {
  assert.equal(parseCidr('10.7.3.9/16'), '10.7.0.0/16');
  assert.equal(parseCidr('192.168.1.130/25'), '192.168.1.128/25');
  for (const bad of ['10.0.0.0/31', '10.0.0.0/7', '300.0.0.0/8', '10.0.0/8', '::/64']) assert.equal(parseCidr(bad), undefined);
  assert.equal(freeIp('10.0.0.0/30', ['10.0.0.1']), '10.0.0.2');
  assert.equal(freeIp('10.0.0.0/30', ['10.0.0.1', '10.0.0.2']), undefined);
});
