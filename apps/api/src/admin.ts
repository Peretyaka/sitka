import {
  Body, ConflictException, Controller, Delete, ForbiddenException, Get, HttpCode, Inject, NotFoundException,
  Param, Post, Put, Req, UseGuards,
} from '@nestjs/common';
import type { Request } from 'express';
import { z } from 'zod';
import {
  AdminGuard, checkCredentials, closeSession, credentials, CurrentUser, email, hashPassword, newPassword, openSession,
  type User,
} from './auth.js';
import { DB, type Db, type Role } from './db.js';
import { Validate } from './http.js';
import { parseCidr } from './ip.js';

const name = z.string().trim().min(1).max(100);
const named = z.object({ name });
const memberInput = z.object({
  email, name: z.string().trim().max(100).default(''), password: newPassword.optional(),
  role: z.enum(['admin', 'member']).default('member'),
});
const networkInput = z.object({
  name,
  cidr: z.string().transform((value, ctx) => {
    const cidr = parseCidr(value);
    if (cidr) return cidr;
    ctx.addIssue({ code: 'custom', message: 'must be an IPv4 prefix between /8 and /30' });
    return z.NEVER;
  }),
});

const audit = (db: Db, actor: User, organization_id: string | null, action: string, details: object) =>
  db.insertInto('audit_log')
    .values({ actor_id: actor.id, organization_id, action, details: JSON.stringify(details) }).execute();

@Controller('v1')
export class AdminLoginController {
  constructor(@Inject(DB) private readonly db: Db) {}

  @Post('login') @HttpCode(200)
  async login(@Body(new Validate(credentials)) input: z.infer<typeof credentials>) {
    const user = await checkCredentials(this.db, input);
    const manages = await this.db.selectFrom('organization_members').select('role')
      .where('user_id', '=', user.id).where('role', 'in', ['owner', 'admin']).executeTakeFirst();
    if (!manages && !user.is_platform_admin) throw new ForbiddenException('admin only');
    return { token: await openSession(this.db, 'admin_sessions', user), user };
  }
}

/** Operations on the whole installation. Gives no access inside organizations. */
@Controller('v1/platform')
@UseGuards(AdminGuard)
export class PlatformController {
  constructor(@Inject(DB) private readonly db: Db) {}

  private check(user: User) {
    if (!user.is_platform_admin) throw new ForbiddenException('platform admin only');
  }

  @Get('organizations') organizations(@CurrentUser() user: User) {
    this.check(user);
    return this.db.selectFrom('organizations').selectAll().orderBy('name').execute();
  }

  @Post('organizations')
  createOrganization(@CurrentUser() user: User, @Body(new Validate(named)) input: z.infer<typeof named>) {
    this.check(user);
    return this.db.transaction().execute(async (tx) => {
      const org = await tx.insertInto('organizations').values(input).returningAll().executeTakeFirstOrThrow();
      await tx.insertInto('organization_members')
        .values({ organization_id: org.id, user_id: user.id, role: 'owner' }).execute();
      await audit(tx, user, org.id, 'organization.create', org);
      return org;
    });
  }

  private async setDisabled(actor: User, id: string, disabled: boolean) {
    this.check(actor);
    if (id === actor.id) throw new ConflictException('cannot change your own account');
    await this.db.transaction().execute(async (tx) => {
      const row = await tx.updateTable('users').set({ disabled_at: disabled ? new Date() : null })
        .where('id', '=', id).returning('id').executeTakeFirst();
      if (!row) throw new NotFoundException('not found');
      await audit(tx, actor, null, disabled ? 'user.disable' : 'user.enable', { user_id: id });
    });
    return {};
  }
  @Put('users/:id/disabled') disable(@CurrentUser() u: User, @Param('id') id: string) { return this.setDisabled(u, id, true); }
  @Delete('users/:id/disabled') enable(@CurrentUser() u: User, @Param('id') id: string) { return this.setDisabled(u, id, false); }
}

/** Links that grant access. Composite foreign keys keep both sides in one organization. */
const LINKS = {
  'group-members': { table: 'group_members', owner: 'group_id', member: 'user_id' },
  'network-users': { table: 'network_users', owner: 'network_id', member: 'user_id' },
  'network-groups': { table: 'network_groups', owner: 'network_id', member: 'group_id' },
} as const;

@Controller('v1')
@UseGuards(AdminGuard)
export class OrganizationController {
  constructor(@Inject(DB) private readonly db: Db) {}

  @Post('logout') @HttpCode(200)
  async logout(@Req() req: Request) {
    await closeSession(this.db, 'admin_sessions', req);
    return {};
  }

  @Get('me') async me(@CurrentUser() user: User) {
    const organizations = await this.db.selectFrom('organization_members')
      .innerJoin('organizations', 'organizations.id', 'organization_members.organization_id')
      .select(['organizations.id', 'organizations.name', 'organization_members.role'])
      .where('user_id', '=', user.id).orderBy('organizations.name').execute();
    return { ...user, organizations };
  }

  /** Returns the caller's role, or 404 when they do not manage the organization. */
  private async role(user: User, org: string): Promise<Role> {
    const row = await this.db.selectFrom('organization_members').select('role')
      .where('organization_id', '=', org).where('user_id', '=', user.id)
      .where('role', 'in', ['owner', 'admin']).executeTakeFirst();
    if (!row) throw new NotFoundException('not found');
    return row.role;
  }

  @Get('organizations/:org/members') async members(@CurrentUser() user: User, @Param('org') org: string) {
    await this.role(user, org);
    return this.db.selectFrom('organization_members').innerJoin('users', 'users.id', 'user_id')
      .select(['users.id', 'users.email', 'users.name', 'role', 'users.disabled_at'])
      .where('organization_id', '=', org).orderBy('users.email').execute();
  }

  @Post('organizations/:org/members')
  async addMember(@CurrentUser() user: User, @Param('org') org: string, @Body(new Validate(memberInput)) input: z.infer<typeof memberInput>) {
    if ((await this.role(user, org)) !== 'owner' && input.role !== 'member') throw new ForbiddenException('owner only');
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

  @Delete('organizations/:org/members/:id')
  async removeMember(@CurrentUser() user: User, @Param('org') org: string, @Param('id') id: string) {
    const removable: Role[] = (await this.role(user, org)) === 'owner' ? ['admin', 'member'] : ['member'];
    await this.db.transaction().execute(async (tx) => {
      const row = await tx.deleteFrom('organization_members')
        .where('organization_id', '=', org).where('user_id', '=', id).where('role', 'in', removable)
        .returning('user_id').executeTakeFirst();
      if (!row) throw new NotFoundException('no such member, or their role is too high to remove');
      await audit(tx, user, org, 'member.remove', { user_id: id });
    });
    return {};
  }

  @Get('organizations/:org/groups') async groups(@CurrentUser() user: User, @Param('org') org: string) {
    await this.role(user, org);
    return this.db.selectFrom('groups').select(['id', 'name']).where('organization_id', '=', org).orderBy('name').execute();
  }

  @Post('organizations/:org/groups')
  async createGroup(@CurrentUser() user: User, @Param('org') org: string, @Body(new Validate(named)) input: z.infer<typeof named>) {
    await this.role(user, org);
    return this.db.transaction().execute(async (tx) => {
      const group = await tx.insertInto('groups').values({ organization_id: org, ...input })
        .returning(['id', 'name']).executeTakeFirstOrThrow();
      await audit(tx, user, org, 'group.create', group);
      return group;
    });
  }

  @Get('organizations/:org/networks') async networks(@CurrentUser() user: User, @Param('org') org: string) {
    await this.role(user, org);
    return this.db.selectFrom('networks').select(['id', 'name', 'cidr']).where('organization_id', '=', org).orderBy('name').execute();
  }

  @Post('organizations/:org/networks')
  async createNetwork(@CurrentUser() user: User, @Param('org') org: string, @Body(new Validate(networkInput)) input: z.infer<typeof networkInput>) {
    await this.role(user, org);
    return this.db.transaction().execute(async (tx) => {
      const network = await tx.insertInto('networks').values({ organization_id: org, ...input })
        .returning(['id', 'name', 'cidr']).executeTakeFirstOrThrow();
      await audit(tx, user, org, 'network.create', network);
      return network;
    });
  }

  private async setLink(user: User, org: string, kind: string, owner: string, member: string, add: boolean) {
    await this.role(user, org);
    if (!Object.hasOwn(LINKS, kind)) throw new NotFoundException('not found');
    const link = LINKS[kind as keyof typeof LINKS];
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

  @Put('organizations/:org/:kind/:owner/:member')
  link(@CurrentUser() u: User, @Param('org') org: string, @Param('kind') kind: string, @Param('owner') owner: string, @Param('member') member: string) {
    return this.setLink(u, org, kind, owner, member, true);
  }

  @Delete('organizations/:org/:kind/:owner/:member')
  unlink(@CurrentUser() u: User, @Param('org') org: string, @Param('kind') kind: string, @Param('owner') owner: string, @Param('member') member: string) {
    return this.setLink(u, org, kind, owner, member, false);
  }

  @Get('organizations/:org/audit') async auditLog(@CurrentUser() user: User, @Param('org') org: string) {
    await this.role(user, org);
    return this.db.selectFrom('audit_log').select(['id', 'at', 'actor_id', 'action', 'details'])
      .where('organization_id', '=', org).orderBy('id', 'desc').limit(200).execute();
  }
}

export const adminControllers = [AdminLoginController, PlatformController, OrganizationController];
