import { generateKeyPairSync } from 'node:crypto';
import {
  BadRequestException, Body, ConflictException, Controller, Delete, Get, Inject, NotFoundException, Param, Patch, Post, Put, UseGuards,
} from '@nestjs/common';
import { z } from 'zod';
import { allocateIp, lockNetwork } from './allocate.js';
import * as answers from './answers.js';
import { audit } from './audit.js';
import { ManagerGuard, CurrentUser, type User } from './auth.js';
import { DB, type Db } from './db.js';
import { DOMAIN_SLOTS, toDomain } from './dns.js';
import { Validate } from './http.js';
import { isPrivate, overlaps, parseCidr } from './ip.js';
import { Operation } from './operation.js';
import { managerRole } from './roles.js';
import { wireguardKey } from './validation.js';

const networkChange = z.object({ isolated: z.boolean(), open: z.boolean() }).partial()
  .refine((input) => Object.keys(input).length > 0, 'nothing to change');
const routeInput = z.object({
  node_id: z.uuid(),
  cidr: z.string().transform((value, ctx) => {
    const cidr = parseCidr(value, 32);
    // Clients refuse anything else: a network must not take over addresses on the internet.
    if (cidr && isPrivate(cidr)) return cidr;
    ctx.addIssue({ code: 'custom', message: 'must be a private IPv4 subnet, such as 192.168.10.0/24' });
    return z.NEVER;
  }),
});
const domain = z.string().transform((value, ctx) => {
  const parsed = toDomain(value);
  if (parsed) return parsed;
  ctx.addIssue({ code: 'custom', message: 'must be a domain, such as crm.example.com' });
  return z.NEVER;
});
const domainInput = z.object({ node_id: z.uuid(), domain });
const zoneInput = z.object({ network_id: z.uuid(), domain });
const gatewayInput = z.object({
  endpoint: z.string().trim().toLowerCase().regex(/^[a-z0-9]([a-z0-9.-]*[a-z0-9])?:[1-9]\d{0,4}$/, 'must be host:port')
    .refine((value) => Number(value.split(':')[1]) < 65536, 'must be host:port').nullable(),
});
const exitInput = z.object({ exit: z.boolean() });
const peerInput = z.object({
  name: z.string().trim().min(1).max(100), gateway_id: z.uuid(),
  /** Without it a key pair is made here and the private key is returned once. */
  public_key: wireguardKey.optional(),
});

const LABEL = '[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?';
const recordInput = z.object({
  network_id: z.uuid(), ip: z.ipv4(), name: z.string().trim().toLowerCase().max(200),
  /** A name in an own domain of the network. */
  zone_id: z.uuid().nullable().default(null),
}).refine((r) => r.zone_id || new RegExp(`^${LABEL}$`).test(r.name), { path: ['name'], message: 'use letters a-z, digits and hyphens, without dots' })
  .refine((r) => !r.zone_id || r.name === '@' || new RegExp(`^(\\*|(\\*\\.)?${LABEL}(\\.${LABEL})*)$`).test(r.name),
    { path: ['name'], message: 'use a name such as crm, * for all names, or @ for the domain itself' });
/** Clients tell the system about each name, and systems have limits. */
const ZONE_RECORDS = 200;

function newKeyPair() {
  const { publicKey, privateKey } = generateKeyPairSync('x25519');
  const raw = (value: string | undefined) => Buffer.from(value!, 'base64url').toString('base64');
  return { publicKey: raw(publicKey.export({ format: 'jwk' }).x), privateKey: raw(privateKey.export({ format: 'jwk' }).d) };
}

/** What a network reaches beyond Sitka's own clients: subnets and ordinary WireGuard devices. */
@Controller('v1/organizations/:org')
@UseGuards(ManagerGuard)
export class RoutingController {
  constructor(@Inject(DB) private readonly db: Db) {}

  /** Runs a change to one node's network under that network's lock. */
  private async onNode<T>(user: User, org: string, nodeId: string, change: (tx: Db, node: { id: string; name: string; public_key: string; endpoint: string | null; gateway_id: string | null; user_id: string | null }, network: { id: string; cidr: string }) => Promise<T>): Promise<T> {
    await managerRole(this.db, user, org);
    return this.db.transaction().execute(async (tx) => {
      const found = await tx.selectFrom('nodes').innerJoin('networks', 'networks.id', 'network_id').select(['networks.id', 'networks.cidr'])
        .where('nodes.id', '=', nodeId).where('nodes.organization_id', '=', org).executeTakeFirst();
      if (!found) throw new NotFoundException('not found');
      await lockNetwork(tx, found.id);
      const node = await tx.selectFrom('nodes').select(['id', 'name', 'public_key', 'endpoint', 'gateway_id', 'user_id'])
        .where('id', '=', nodeId).executeTakeFirst();
      if (!node) throw new NotFoundException('not found');
      return change(tx, node, found);
    });
  }

  @Operation('networks', 'Change access inside a network', answers.nothing)
  @Patch('networks/:id')
  async updateNetwork(@CurrentUser() user: User, @Param('org') org: string, @Param('id') id: string, @Body(new Validate(networkChange)) input: z.infer<typeof networkChange>) {
    await managerRole(this.db, user, org);
    await this.db.transaction().execute(async (tx) => {
      const row = await tx.updateTable('networks').set(input).where('organization_id', '=', org).where('id', '=', id).returning(['id', 'name']).executeTakeFirst();
      if (!row) throw new NotFoundException('not found');
      await audit(tx, user, org, 'network.update', { ...row, ...input });
    });
    return {};
  }

  @Operation('read', 'Subnets behind devices', answers.routes)
  @Get('routes') async routes(@CurrentUser() user: User, @Param('org') org: string) {
    await managerRole(this.db, user, org);
    return this.db.selectFrom('network_routes').innerJoin('nodes', 'nodes.id', 'node_id').innerJoin('networks', 'networks.id', 'nodes.network_id')
      .select(['network_routes.id', 'network_routes.cidr', 'node_id', 'nodes.name as node', 'nodes.network_id', 'networks.name as network'])
      .where('nodes.organization_id', '=', org).orderBy('networks.name').orderBy('network_routes.cidr').execute();
  }

  @Operation('networks', 'Open a subnet behind a device', answers.created)
  @Post('routes')
  addRoute(@CurrentUser() user: User, @Param('org') org: string, @Body(new Validate(routeInput)) input: z.infer<typeof routeInput>) {
    return this.onNode(user, org, input.node_id, async (tx, node, network) => {
      const routes = await tx.selectFrom('network_routes').select('cidr').where('network_id', '=', network.id).execute();
      const taken = [network, ...routes].find((other) => overlaps(other.cidr, input.cidr));
      if (taken) throw new ConflictException(`overlaps ${taken.cidr}, which this network already uses`);
      const { id } = await tx.insertInto('network_routes').values({ network_id: network.id, ...input }).returning('id').executeTakeFirstOrThrow();
      await audit(tx, user, org, 'route.create', { id, node: node.name, ...input });
      return { id };
    });
  }

  @Operation('networks', 'Close a subnet', answers.nothing)
  @Delete('routes/:id')
  async removeRoute(@CurrentUser() user: User, @Param('org') org: string, @Param('id') id: string) {
    await managerRole(this.db, user, org);
    await this.db.transaction().execute(async (tx) => {
      const row = await tx.deleteFrom('network_routes').where('id', '=', id)
        .where('node_id', 'in', tx.selectFrom('nodes').select('id').where('organization_id', '=', org))
        .returning(['id', 'cidr', 'node_id']).executeTakeFirst();
      if (!row) throw new NotFoundException('not found');
      await audit(tx, user, org, 'route.delete', row);
    });
    return {};
  }

  @Operation('read', 'Sites that open through devices', answers.sites)
  @Get('domains') async domains(@CurrentUser() user: User, @Param('org') org: string) {
    await managerRole(this.db, user, org);
    return this.db.selectFrom('network_domains').innerJoin('nodes', 'nodes.id', 'node_id').innerJoin('networks', 'networks.id', 'nodes.network_id')
      .select(['network_domains.id', 'network_domains.domain', 'node_id', 'nodes.name as node', 'nodes.network_id', 'networks.name as network'])
      .where('nodes.organization_id', '=', org).orderBy('networks.name').orderBy('network_domains.domain').execute();
  }

  /** Offers people a way to a site through a device. Its owner and each person must agree. */
  @Operation('networks', 'Offer a site through a device', answers.created)
  @Post('domains')
  addDomain(@CurrentUser() user: User, @Param('org') org: string, @Body(new Validate(domainInput)) input: z.infer<typeof domainInput>) {
    return this.onNode(user, org, input.node_id, async (tx, node, network) => {
      if (node.gateway_id) throw new ConflictException('only a device with Sitka can lead to sites');
      const others = await tx.selectFrom('nodes').select(['id', 'domains_slot']).where('network_id', '=', network.id).where('domains_slot', 'is not', null).execute();
      if (!others.some((n) => n.id === node.id)) {
        const slot = Array.from({ length: DOMAIN_SLOTS }, (_, i) => i).find((i) => !others.some((n) => n.domains_slot === i));
        if (slot === undefined) throw new ConflictException(`at most ${DOMAIN_SLOTS} devices of a network can lead to sites`);
        await tx.updateTable('nodes').set({ domains_slot: slot }).where('id', '=', node.id).execute();
      }
      const { id } = await tx.insertInto('network_domains').values({ network_id: network.id, ...input }).returning('id').executeTakeFirstOrThrow();
      await audit(tx, user, org, 'domain.create', { id, node: node.name, ...input });
      return { id };
    });
  }

  @Operation('networks', 'Withdraw a site', answers.nothing)
  @Delete('domains/:id')
  async removeDomain(@CurrentUser() user: User, @Param('org') org: string, @Param('id') id: string) {
    await managerRole(this.db, user, org);
    const found = await this.db.selectFrom('network_domains').select('node_id').where('id', '=', id).executeTakeFirst();
    if (!found) throw new NotFoundException('not found');
    return this.onNode(user, org, found.node_id, async (tx, node) => {
      const row = await tx.deleteFrom('network_domains').where('id', '=', id).returning(['id', 'domain']).executeTakeFirst();
      if (!row) throw new NotFoundException('not found');
      if (!await tx.selectFrom('network_domains').select('id').where('node_id', '=', node.id).executeTakeFirst()) {
        await tx.updateTable('nodes').set({ domains_slot: null }).where('id', '=', node.id).execute();
      }
      await audit(tx, user, org, 'domain.delete', { ...row, node: node.name });
      return {};
    });
  }

  @Operation('read', 'Names added to networks', answers.records)
  @Get('dns-records') async records(@CurrentUser() user: User, @Param('org') org: string) {
    await managerRole(this.db, user, org);
    return this.db.selectFrom('network_records').innerJoin('networks', 'networks.id', 'network_id').leftJoin('network_zones', 'network_zones.id', 'zone_id')
      .select(['network_records.id', 'network_records.name', 'ip', 'network_records.network_id', 'networks.name as network', 'zone_id', 'network_zones.domain'])
      .where('organization_id', '=', org).orderBy('networks.name').orderBy('network_zones.domain', (o) => o.asc().nullsFirst()).orderBy('network_records.name').execute();
  }

  @Operation('read', 'Real domains in which networks have names', answers.zones)
  @Get('dns-zones') async zones(@CurrentUser() user: User, @Param('org') org: string) {
    await managerRole(this.db, user, org);
    return this.db.selectFrom('network_zones').innerJoin('networks', 'networks.id', 'network_id')
      .select(['network_zones.id', 'network_zones.domain', 'network_id', 'networks.name as network'])
      .where('organization_id', '=', org).orderBy('networks.name').orderBy('domain').execute();
  }

  /** Lets a network have names in a real domain. Each person decides whether to use them. */
  @Operation('networks', 'Add a real domain to a network', answers.created)
  @Post('dns-zones')
  async addZone(@CurrentUser() user: User, @Param('org') org: string, @Body(new Validate(zoneInput)) input: z.infer<typeof zoneInput>) {
    await managerRole(this.db, user, org);
    return this.db.transaction().execute(async (tx) => {
      if (!await tx.selectFrom('networks').select('id').where('id', '=', input.network_id).where('organization_id', '=', org).executeTakeFirst()) throw new NotFoundException('not found');
      const { id } = await tx.insertInto('network_zones').values(input).returning('id').executeTakeFirstOrThrow();
      await audit(tx, user, org, 'dns.zone.create', { id, ...input });
      return { id };
    });
  }

  @Operation('networks', 'Remove a real domain with its names', answers.nothing)
  @Delete('dns-zones/:id')
  async removeZone(@CurrentUser() user: User, @Param('org') org: string, @Param('id') id: string) {
    await managerRole(this.db, user, org);
    await this.db.transaction().execute(async (tx) => {
      const row = await tx.deleteFrom('network_zones').where('id', '=', id)
        .where('network_id', 'in', tx.selectFrom('networks').select('id').where('organization_id', '=', org))
        .returning(['id', 'domain']).executeTakeFirst();
      if (!row) throw new NotFoundException('not found');
      await audit(tx, user, org, 'dns.zone.delete', row);
    });
    return {};
  }

  @Operation('networks', 'Add a name', answers.created)
  @Post('dns-records')
  async addRecord(@CurrentUser() user: User, @Param('org') org: string, @Body(new Validate(recordInput)) input: z.infer<typeof recordInput>) {
    await managerRole(this.db, user, org);
    return this.db.transaction().execute(async (tx) => {
      const network = await tx.selectFrom('networks').select('cidr').where('id', '=', input.network_id).where('organization_id', '=', org).executeTakeFirst();
      if (!network) throw new NotFoundException('not found');
      const routes = await tx.selectFrom('network_routes').select('cidr').where('network_id', '=', input.network_id).execute();
      if (![network, ...routes].some((r) => overlaps(r.cidr, `${input.ip}/32`))) {
        throw new ConflictException('this address is not in the network or its routes; add a route first');
      }
      if (input.zone_id) {
        const { count } = await tx.selectFrom('network_records').select((eb) => eb.fn.countAll<string>().as('count')).where('zone_id', '=', input.zone_id).executeTakeFirstOrThrow();
        if (Number(count) >= ZONE_RECORDS) throw new ConflictException(`a domain can have at most ${ZONE_RECORDS} names; use * for the rest`);
      }
      const { id } = await tx.insertInto('network_records').values(input).returning('id').executeTakeFirstOrThrow();
      await audit(tx, user, org, 'dns.create', { id, ...input });
      return { id };
    });
  }

  @Operation('networks', 'Remove a name', answers.nothing)
  @Delete('dns-records/:id')
  async removeRecord(@CurrentUser() user: User, @Param('org') org: string, @Param('id') id: string) {
    await managerRole(this.db, user, org);
    await this.db.transaction().execute(async (tx) => {
      const row = await tx.deleteFrom('network_records').where('id', '=', id)
        .where('network_id', 'in', tx.selectFrom('networks').select('id').where('organization_id', '=', org))
        .returning(['id', 'name', 'ip']).executeTakeFirst();
      if (!row) throw new NotFoundException('not found');
      await audit(tx, user, org, 'dns.delete', row);
    });
    return {};
  }

  /** Makes a server accept ordinary WireGuard devices at a public address, or stops that. */
  @Operation('networks', 'Make a server a gateway for plain WireGuard, or stop that', answers.nothing)
  @Put('nodes/:id/gateway')
  setGateway(@CurrentUser() user: User, @Param('org') org: string, @Param('id') id: string, @Body(new Validate(gatewayInput)) input: z.infer<typeof gatewayInput>) {
    return this.onNode(user, org, id, async (tx, node) => {
      if (node.user_id || node.gateway_id) throw new ConflictException('only a server added with a key can be a gateway');
      if (!input.endpoint && await tx.selectFrom('nodes').select('id').where('gateway_id', '=', id).executeTakeFirst()) {
        throw new ConflictException('remove the WireGuard devices of this gateway first');
      }
      await tx.updateTable('nodes').set(input).where('id', '=', id).execute();
      await audit(tx, user, org, 'node.gateway', { id, name: node.name, ...input });
      return {};
    });
  }

  /** Lets people reach the internet through a device, or stops that. Its owner must allow it too. */
  @Operation('networks', 'Allow internet access through a device, or stop that', answers.nothing)
  @Put('nodes/:id/exit')
  setExit(@CurrentUser() user: User, @Param('org') org: string, @Param('id') id: string, @Body(new Validate(exitInput)) input: z.infer<typeof exitInput>) {
    return this.onNode(user, org, id, async (tx, node) => {
      if (node.gateway_id) throw new ConflictException('only a device with Sitka can give internet access');
      await tx.updateTable('nodes').set(input).where('id', '=', id).execute();
      await audit(tx, user, org, 'node.exit', { id, name: node.name, ...input });
      return {};
    });
  }

  /** Adds a router or another device that runs plain WireGuard, and returns its configuration. */
  @Operation('networks', 'Add a device with plain WireGuard', answers.wireguardDevice)
  @Post('wireguard-devices')
  addDevice(@CurrentUser() user: User, @Param('org') org: string, @Body(new Validate(peerInput)) input: z.infer<typeof peerInput>) {
    return this.onNode(user, org, input.gateway_id, async (tx, gateway, network) => {
      if (!gateway.endpoint) throw new BadRequestException('this node is not a gateway');
      const pair = input.public_key ? undefined : newKeyPair();
      const ip = await allocateIp(tx, network);
      const { id } = await tx.insertInto('nodes').values({
        organization_id: org, network_id: network.id, user_id: null, enrollment_key_id: null, gateway_id: gateway.id,
        name: input.name, public_key: input.public_key ?? pair!.publicKey, ip,
      }).returning('id').executeTakeFirstOrThrow();
      const routes = await tx.selectFrom('network_routes').select('cidr').where('network_id', '=', network.id).orderBy('cidr').execute();
      await audit(tx, user, org, 'node.wireguard', { id, name: input.name, gateway: gateway.name });
      return {
        id, ip,
        config: [
          '[Interface]', `PrivateKey = ${pair?.privateKey ?? '(the private key of this device)'}`, `Address = ${ip}/32`, 'MTU = 1380', '',
          '[Peer]', `PublicKey = ${gateway.public_key}`, `Endpoint = ${gateway.endpoint}`,
          `AllowedIPs = ${[network, ...routes].map((r) => r.cidr).join(', ')}`, 'PersistentKeepalive = 25', '',
        ].join('\n'),
      };
    });
  }
}
