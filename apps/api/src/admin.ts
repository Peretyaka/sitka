import {
  Body, ConflictException, Controller, Delete, ForbiddenException, Get, Inject, NotFoundException,
  Param, Post, Put, Query, UseGuards, type Type,
} from '@nestjs/common';
import { sql, type AnyColumn } from 'kysely';
import { z } from 'zod';
import { AdminLoginController, SecondFactorController } from './admin-auth.js';
import { AccessController } from './access.js';
import { ApiKeyController, CurrentKeyController } from './api-keys.js';
import * as answers from './answers.js';
import { audit } from './audit.js';
import { AuthorityController } from './authority.js';
import { ManagerGuard, CurrentUser, email, hashPassword, newPassword, type User } from './auth.js';
import { listConnections, page } from './connections.js';
import { DB, type Database, type Db, type Role } from './db.js';
import { networkNames } from './dns.js';
import { Validate } from './http.js';
import { parseCidr } from './ip.js';
import { KeyController } from './keys.js';
import { RoutingController } from './routing.js';
import { PlatformController } from './platform.js';
import { openApi } from './openapi.js';
import { Operation } from './operation.js';
import { managerRole } from './roles.js';

const name = z.string().trim().min(1).max(100);
const named = z.object({ name });
const memberInput = z.object({
  email, name: z.string().trim().max(100).default(''), password: newPassword.optional(),
  role: z.enum(['admin', 'member']).default('member'),
});
const roleInput = z.object({ role: z.enum(['owner', 'admin', 'member']) });
const networkInput = z.object({
  name,
  cidr: z.string().transform((value, ctx) => {
    const cidr = parseCidr(value);
    if (cidr) return cidr;
    ctx.addIssue({ code: 'custom', message: 'must be an IPv4 prefix between /8 and /30' });
    return z.NEVER;
  }),
  /** Everybody reaches everything. Otherwise only what rules allow, see access.ts. */
  open: z.boolean().default(false),
});

/** Links that grant access. Composite foreign keys keep both sides in one organization. */
const LINKS = {
  'group-members': { table: 'group_members', owner: 'group_id', member: 'user_id' },
  'network-users': { table: 'network_users', owner: 'network_id', member: 'user_id' },
  'network-groups': { table: 'network_groups', owner: 'network_id', member: 'group_id' },
} as const;

type LinkTable = (typeof LINKS)[keyof typeof LINKS]['table'];

/** Ids linked to a row of the outer query. */
const ids = <T extends LinkTable>(table: T, column: AnyColumn<Database, T>, owner: AnyColumn<Database, T>, outer: string) =>
  sql<string[]>`ARRAY(SELECT ${sql.ref(column)} FROM ${sql.table(table)} WHERE ${sql.ref(owner)} = ${sql.ref(outer)})`;

@Controller('v1')
@UseGuards(ManagerGuard)
export class OrganizationController {
  constructor(@Inject(DB) private readonly db: Db) {}

  @Get('me') async me(@CurrentUser() user: User) {
    const organizations = await this.db.selectFrom('organization_members')
      .innerJoin('organizations', 'organizations.id', 'organization_members.organization_id')
      .select(['organizations.id', 'organizations.name', 'organization_members.role'])
      .where('user_id', '=', user.id).orderBy('organizations.name').execute();
    return { ...user, organizations };
  }

  @Operation('read', 'People in the organization', answers.members)
  @Get('organizations/:org/members') async members(@CurrentUser() user: User, @Param('org') org: string) {
    await managerRole(this.db, user, org);
    return this.db.selectFrom('organization_members').innerJoin('users', 'users.id', 'user_id')
      .select(['users.id', 'users.email', 'users.name', 'role', 'users.disabled_at'])
      .where('organization_id', '=', org).orderBy('users.email').execute();
  }

  @Operation('members', 'Add a person. A key can only add the role member', answers.member)
  @Post('organizations/:org/members')
  async addMember(@CurrentUser() user: User, @Param('org') org: string, @Body(new Validate(memberInput)) input: z.infer<typeof memberInput>) {
    if ((await managerRole(this.db, user, org)) !== 'owner' && input.role !== 'member') throw new ForbiddenException('owner only');
    const password_hash = input.password ? await hashPassword(input.password) : null;
    return this.db.transaction().execute(async (tx) => {
      let member = await tx.selectFrom('users').select('id').where('email', '=', input.email).executeTakeFirst();
      // An organization admin must not set the password of an account that already exists.
      if (member && password_hash) throw new ConflictException('user already exists; add them without a password');
      member ??= await tx.insertInto('users').values({ email: input.email, name: input.name, password_hash })
        .returning('id').executeTakeFirstOrThrow();
      await tx.insertInto('organization_members')
        .values({ organization_id: org, user_id: member.id, role: input.role }).execute();
      await audit(tx, user, org, 'member.add', { user_id: member.id, role: input.role });
      return { id: member.id, email: input.email, role: input.role };
    });
  }

  @Put('organizations/:org/members/:id/role')
  async setRole(@CurrentUser() user: User, @Param('org') org: string, @Param('id') id: string, @Body(new Validate(roleInput)) input: z.infer<typeof roleInput>) {
    if ((await managerRole(this.db, user, org)) !== 'owner') throw new ForbiddenException('owner only');
    if (id === user.id) throw new ConflictException('cannot change your own role'); // so an owner always remains
    await this.db.transaction().execute(async (tx) => {
      const row = await tx.updateTable('organization_members').set(input)
        .where('organization_id', '=', org).where('user_id', '=', id).returning('user_id').executeTakeFirst();
      if (!row) throw new NotFoundException('not found');
      await audit(tx, user, org, 'member.role', { user_id: id, ...input });
    });
    return {};
  }

  @Operation('members', 'Remove a person. A key cannot remove admins and owners', answers.nothing)
  @Delete('organizations/:org/members/:id')
  async removeMember(@CurrentUser() user: User, @Param('org') org: string, @Param('id') id: string) {
    const removable: Role[] = (await managerRole(this.db, user, org)) === 'owner' ? ['admin', 'member'] : ['member'];
    await this.db.transaction().execute(async (tx) => {
      const row = await tx.deleteFrom('organization_members')
        .where('organization_id', '=', org).where('user_id', '=', id).where('role', 'in', removable)
        .returning('user_id').executeTakeFirst();
      if (!row) throw new NotFoundException('no such member, or their role is too high to remove');
      await audit(tx, user, org, 'member.remove', { user_id: id });
    });
    return {};
  }

  @Operation('read', 'Groups', answers.groups)
  @Get('organizations/:org/groups') async groups(@CurrentUser() user: User, @Param('org') org: string) {
    await managerRole(this.db, user, org);
    return this.db.selectFrom('groups').select(['id', 'name', ids('group_members', 'user_id', 'group_id', 'groups.id').as('users')])
      .where('organization_id', '=', org).orderBy('name').execute();
  }

  @Operation('members', 'Create a group', answers.group)
  @Post('organizations/:org/groups')
  async createGroup(@CurrentUser() user: User, @Param('org') org: string, @Body(new Validate(named)) input: z.infer<typeof named>) {
    await managerRole(this.db, user, org);
    return this.db.transaction().execute(async (tx) => {
      const group = await tx.insertInto('groups').values({ organization_id: org, ...input })
        .returning(['id', 'name']).executeTakeFirstOrThrow();
      await audit(tx, user, org, 'group.create', group);
      return group;
    });
  }

  @Operation('read', 'Networks and who has access to them', answers.networks)
  @Get('organizations/:org/networks') async networks(@CurrentUser() user: User, @Param('org') org: string) {
    await managerRole(this.db, user, org);
    return this.db.selectFrom('networks').select([
      'id', 'name', 'cidr', 'isolated', 'open',
      ids('network_users', 'user_id', 'network_id', 'networks.id').as('users'),
      ids('network_groups', 'group_id', 'network_id', 'networks.id').as('groups'),
    ]).where('organization_id', '=', org).orderBy('name').execute();
  }

  @Operation('networks', 'Create a network', answers.network)
  @Post('organizations/:org/networks')
  async createNetwork(@CurrentUser() user: User, @Param('org') org: string, @Body(new Validate(networkInput)) input: z.infer<typeof networkInput>) {
    await managerRole(this.db, user, org);
    return this.db.transaction().execute(async (tx) => {
      const network = await tx.insertInto('networks').values({ organization_id: org, ...input })
        .returning(['id', 'name', 'cidr', 'open']).executeTakeFirstOrThrow();
      await audit(tx, user, org, 'network.create', network);
      return network;
    });
  }

  /** Devices of all networks, including those whose owner has lost access. */
  @Operation('read', 'Devices', answers.nodes)
  @Get('organizations/:org/nodes') async nodes(@CurrentUser() user: User, @Param('org') org: string) {
    await managerRole(this.db, user, org);
    const nodes = await this.db.selectFrom('nodes').innerJoin('networks', 'networks.id', 'nodes.network_id').leftJoin('users', 'users.id', 'nodes.user_id')
      .leftJoin('active_nodes', 'active_nodes.id', 'nodes.id').leftJoin('enrollment_keys', 'enrollment_keys.id', 'nodes.enrollment_key_id')
      .leftJoin('nodes as gateway', 'gateway.id', 'nodes.gateway_id')
      .select(['nodes.id', 'nodes.name', 'nodes.ip', 'nodes.created_at', 'nodes.network_id', 'networks.name as network', 'users.email as user', 'enrollment_keys.name as key', 'nodes.endpoint', 'nodes.exit', 'nodes.gateway_id', 'gateway.name as gateway'])
      .select((eb) => eb('active_nodes.id', 'is not', null).as('has_access'))
      .where('nodes.organization_id', '=', org).orderBy('networks.name').orderBy('nodes.ip').execute();
    const ids = [...new Set(nodes.map((n) => n.network_id))];
    const names = new Map((await Promise.all(ids.map((id) => networkNames(this.db, id)))).flat().map((r) => [r.nodeId, r.name]));
    return nodes.map((n) => ({ ...n, dns_name: names.get(n.id) ?? null }));
  }

  /** Removes a device and blocks its key, because clients register again on their own. */
  @Operation('networks', 'Remove a device and block its key', answers.nothing)
  @Delete('organizations/:org/nodes/:id')
  async removeNode(@CurrentUser() user: User, @Param('org') org: string, @Param('id') id: string) {
    await managerRole(this.db, user, org);
    await this.db.transaction().execute(async (tx) => {
      const node = await tx.deleteFrom('nodes').where('organization_id', '=', org).where('id', '=', id)
        .returning(['network_id', 'public_key', 'name', 'user_id']).executeTakeFirst();
      if (!node) throw new NotFoundException('not found');
      await tx.insertInto('removed_keys').values({ network_id: node.network_id, public_key: node.public_key })
        .onConflict((c) => c.doNothing()).execute();
      await audit(tx, user, org, 'node.remove', node);
    });
    return {};
  }

  private async remove(user: User, org: string, table: 'groups' | 'networks', id: string) {
    await managerRole(this.db, user, org);
    await this.db.transaction().execute(async (tx) => {
      const row = await tx.deleteFrom(table).where('organization_id', '=', org).where('id', '=', id).returning(['id', 'name']).executeTakeFirst();
      if (!row) throw new NotFoundException('not found');
      await audit(tx, user, org, table === 'groups' ? 'group.delete' : 'network.delete', row);
    });
    return {};
  }
  @Operation('members', 'Delete a group', answers.nothing)
  @Delete('organizations/:org/groups/:id')
  removeGroup(@CurrentUser() u: User, @Param('org') org: string, @Param('id') id: string) { return this.remove(u, org, 'groups', id); }
  @Operation('networks', 'Delete a network and disconnect its devices', answers.nothing)
  @Delete('organizations/:org/networks/:id')
  removeNetwork(@CurrentUser() u: User, @Param('org') org: string, @Param('id') id: string) { return this.remove(u, org, 'networks', id); }

  private async setLink(user: User, org: string, kind: keyof typeof LINKS, owner: string, member: string, add: boolean) {
    await managerRole(this.db, user, org);
    const link = LINKS[kind];
    const row = { organization_id: org, [link.owner]: owner, [link.member]: member };
    await this.db.transaction().execute(async (tx) => {
      const { dynamic } = tx;
      if (add) {
        await tx.insertInto(link.table).values(row as never).onConflict((c) => c.doNothing()).execute();
      } else {
        await tx.deleteFrom(link.table).where('organization_id', '=', org)
          .where(dynamic.ref(link.owner), '=', owner).where(dynamic.ref(link.member), '=', member).execute();
      }
      await audit(tx, user, org, `${kind}.${add ? 'add' : 'remove'}`, row);
    });
    return {};
  }

  @Put('organizations/:org/group-members/:group/:user') @Operation('members', 'Add a member to a group', answers.nothing)
  addGroupMember(@CurrentUser() u: User, @Param('org') org: string, @Param('group') group: string, @Param('user') user: string) { return this.setLink(u, org, 'group-members', group, user, true); }
  @Delete('organizations/:org/group-members/:group/:user') @Operation('members', 'Remove a member from a group', answers.nothing)
  removeGroupMember(@CurrentUser() u: User, @Param('org') org: string, @Param('group') group: string, @Param('user') user: string) { return this.setLink(u, org, 'group-members', group, user, false); }
  @Put('organizations/:org/network-users/:network/:user') @Operation('networks', 'Give a member access to a network', answers.nothing)
  addNetworkUser(@CurrentUser() u: User, @Param('org') org: string, @Param('network') network: string, @Param('user') user: string) { return this.setLink(u, org, 'network-users', network, user, true); }
  @Delete('organizations/:org/network-users/:network/:user') @Operation('networks', 'Take access to a network from a member', answers.nothing)
  removeNetworkUser(@CurrentUser() u: User, @Param('org') org: string, @Param('network') network: string, @Param('user') user: string) { return this.setLink(u, org, 'network-users', network, user, false); }
  @Put('organizations/:org/network-groups/:network/:group') @Operation('networks', 'Give a group access to a network', answers.nothing)
  addNetworkGroup(@CurrentUser() u: User, @Param('org') org: string, @Param('network') network: string, @Param('group') group: string) { return this.setLink(u, org, 'network-groups', network, group, true); }
  @Delete('organizations/:org/network-groups/:network/:group') @Operation('networks', 'Take access to a network from a group', answers.nothing)
  removeNetworkGroup(@CurrentUser() u: User, @Param('org') org: string, @Param('network') network: string, @Param('group') group: string) { return this.setLink(u, org, 'network-groups', network, group, false); }

  /** Connections to networks of the organization, and sign-ins of its members. */
  @Operation('read', 'Sign-ins and connections, the latest first. For the next page give the last id in before', answers.connections)
  @Get('organizations/:org/connections')
  async connections(@CurrentUser() user: User, @Param('org') org: string, @Query(new Validate(page)) query: z.infer<typeof page>) {
    await managerRole(this.db, user, org);
    return listConnections(this.db, query, (q) => q.where((eb) => eb.or([
      eb('organization_id', '=', org),
      eb.and([eb('organization_id', 'is', null), eb('user_id', 'in', eb.selectFrom('organization_members').select('user_id').where('organization_id', '=', org))]),
    ])));
  }

  @Operation('read', 'The latest changes in the organization', answers.auditLog)
  @Get('organizations/:org/audit') async auditLog(@CurrentUser() user: User, @Param('org') org: string) {
    await managerRole(this.db, user, org);
    return this.db.selectFrom('audit_log').leftJoin('users', 'users.id', 'actor_id')
      .select((eb) => ['audit_log.id', 'at', eb.fn.coalesce('users.email', 'actor_name').as('actor'), 'action', 'details'])
      .where('organization_id', '=', org).orderBy('audit_log.id', 'desc').limit(200).execute();
  }
}

export const adminControllers: Type[] = [AdminLoginController, SecondFactorController, PlatformController, KeyController, RoutingController, AccessController, ApiKeyController, CurrentKeyController, AuthorityController, OrganizationController];

/** Describes the API for scripts. */
@Controller('v1/openapi.json')
class OpenApiController {
  private readonly document = openApi(adminControllers);
  @Get() get() { return this.document; }
}
adminControllers.push(OpenApiController);
