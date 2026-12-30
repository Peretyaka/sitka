import { randomUUID } from 'node:crypto';
import {
  BadRequestException, Body, ConflictException, Controller, Delete, ForbiddenException, Get, Inject, Injectable,
  NotFoundException, Param, Patch, Post, Put, Query, UseGuards, type CanActivate, type ExecutionContext,
} from '@nestjs/common';
import { z } from 'zod';
import { audit } from './audit.js';
import { AdminGuard, CurrentUser, hashPassword, newPassword, type User } from './auth.js';
import { listConnections, page } from './connections.js';
import { DB, type Db } from './db.js';
import { BASE_URLS, Validate, BaseUrls } from './http.js';
import { providerPlace, seal } from './secrets.js';
import { findIssuer, issuerUrl } from './sso.js';

const name = z.string().trim().min(1).max(100);
const orgInput = z.object({ name });
const passwordInput = z.object({ password: newPassword });
const providerInput = z.object({
  kind: z.enum(['oidc', 'github']), name, issuer: issuerUrl,
  client_id: z.string().trim().min(1).max(500), client_secret: z.string().trim().min(1).max(2000),
  trust_email: z.boolean().default(false), session_days: z.int().min(1).max(90).default(90),
  place: z.enum(['client', 'admin', 'both']).default('both'), recheck: z.boolean().default(false),
  create_accounts: z.boolean().default(false),
});
// The kind and issuer are fixed: known identities belong to them.
const providerPatch = z.object({
  name, client_id: providerInput.shape.client_id, client_secret: providerInput.shape.client_secret,
  trust_email: z.boolean(), enabled: z.boolean(), session_days: providerInput.shape.session_days.unwrap(),
  place: providerInput.shape.place.unwrap(), recheck: z.boolean(), create_accounts: z.boolean(),
}).partial().refine((patch) => Object.keys(patch).length > 0, 'nothing to change');

const ruleInput = z.object({
  provider_id: z.uuid(), external: z.string().trim().min(1).max(500), organization_id: z.uuid(),
  role: z.enum(['admin', 'member']).optional(), group_id: z.uuid().optional(),
}).refine((rule) => (rule.role === undefined) !== (rule.group_id === undefined), 'needs either role or group_id');

const PROVIDER = ['id', 'kind', 'name', 'issuer', 'client_id', 'trust_email', 'enabled', 'session_days', 'place', 'recheck', 'create_accounts'] as const; // never the secret

@Injectable()
class PlatformGuard implements CanActivate {
  canActivate(context: ExecutionContext) {
    if (!context.switchToHttp().getRequest<{ user: User }>().user.is_platform_admin) throw new ForbiddenException('platform admin only');
    return true;
  }
}

/** Operations on the whole installation. Gives no access inside organizations. */
@Controller('v1/platform')
@UseGuards(AdminGuard, PlatformGuard)
export class PlatformController {
  constructor(@Inject(DB) private readonly db: Db, @Inject(BASE_URLS) private readonly baseUrls: BaseUrls) {}

  @Get('organizations') organizations() {
    return this.db.selectFrom('organizations').selectAll().orderBy('name').execute();
  }

  @Post('organizations')
  createOrganization(@CurrentUser() user: User, @Body(new Validate(orgInput)) input: z.infer<typeof orgInput>) {
    return this.db.transaction().execute(async (tx) => {
      const org = await tx.insertInto('organizations').values(input).returningAll().executeTakeFirstOrThrow();
      await tx.insertInto('organization_members')
        .values({ organization_id: org.id, user_id: user.id, role: 'owner' }).execute();
      await audit(tx, user, org.id, 'organization.create', org);
      return org;
    });
  }

  @Get('users') users() {
    return this.db.selectFrom('users').leftJoin('admin_totp', 'admin_totp.user_id', 'users.id')
      .select(['users.id', 'users.email', 'users.name', 'users.is_platform_admin', 'users.disabled_at'])
      .select((eb) => [
        eb('users.password_hash', 'is not', null).as('has_password'),
        eb.fn.coalesce('admin_totp.confirmed', eb.lit(false)).as('has_mfa'),
      ]).orderBy('users.email').execute();
  }

  /** Changes another user's account and records it. `change` reports whether the user exists. */
  private async onUser(actor: User, id: string, action: string, change: (tx: Db) => Promise<unknown>) {
    if (id === actor.id) throw new ConflictException('cannot change your own account');
    await this.db.transaction().execute(async (tx) => {
      const row = await tx.selectFrom('users').select('id').where('id', '=', id).forUpdate().executeTakeFirst();
      if (!row) throw new NotFoundException('not found');
      await change(tx);
      await audit(tx, actor, null, action, { user_id: id });
    });
    return {};
  }

  private async signOut(tx: Db, id: string) {
    await tx.deleteFrom('sessions').where('user_id', '=', id).execute();
    await tx.deleteFrom('admin_sessions').where('user_id', '=', id).execute();
  }

  @Put('users/:id/disabled') disable(@CurrentUser() actor: User, @Param('id') id: string) {
    return this.onUser(actor, id, 'user.disable', async (tx) => {
      await tx.updateTable('users').set({ disabled_at: new Date() }).where('id', '=', id).execute();
      await this.signOut(tx, id);
    });
  }

  @Delete('users/:id/disabled') enable(@CurrentUser() actor: User, @Param('id') id: string) {
    return this.onUser(actor, id, 'user.enable', (tx) =>
      tx.updateTable('users').set({ disabled_at: null }).where('id', '=', id).execute());
  }

  /** Signs the user out on every device, e.g. when one is lost. */
  @Delete('users/:id/sessions') endSessions(@CurrentUser() actor: User, @Param('id') id: string) {
    return this.onUser(actor, id, 'user.sign_out', (tx) => this.signOut(tx, id));
  }

  @Delete('users/:id/mfa') resetMfa(@CurrentUser() actor: User, @Param('id') id: string) {
    return this.onUser(actor, id, 'user.mfa_reset', async (tx) => {
      await tx.deleteFrom('admin_totp').where('user_id', '=', id).execute();
      await tx.deleteFrom('admin_sessions').where('user_id', '=', id).execute();
    });
  }

  @Put('users/:id/password')
  async setPassword(@CurrentUser() actor: User, @Param('id') id: string, @Body(new Validate(passwordInput)) input: z.infer<typeof passwordInput>) {
    const password_hash = await hashPassword(input.password);
    return this.onUser(actor, id, 'user.password_set', (tx) => // the database ends all sessions
      tx.updateTable('users').set({ password_hash }).where('id', '=', id).execute());
  }

  @Get('providers') async providers() {
    return this.db.selectFrom('identity_providers').select(PROVIDER).orderBy('name').execute();
  }

  @Post('providers')
  async createProvider(@CurrentUser() user: User, @Body(new Validate(providerInput)) input: z.infer<typeof providerInput>) {
    const issuer = await findIssuer(input).catch((error: Error) => {
      throw new BadRequestException(`cannot read the provider's settings from ${input.issuer}: ${error.message}`);
    });
    return this.db.transaction().execute(async (tx) => {
      const id = randomUUID();
      const client_secret = seal(input.client_secret, providerPlace(id));
      const provider = await tx.insertInto('identity_providers').values({ ...input, id, issuer, client_secret }).returning(PROVIDER).executeTakeFirstOrThrow();
      await audit(tx, user, null, 'provider.create', provider);
      return provider;
    });
  }

  @Patch('providers/:id')
  updateProvider(@CurrentUser() user: User, @Param('id') id: string, @Body(new Validate(providerPatch)) input: z.infer<typeof providerPatch>) {
    return this.db.transaction().execute(async (tx) => {
      const { client_secret, ...rest } = input;
      const change = client_secret === undefined ? rest : { ...rest, client_secret: seal(client_secret, providerPlace(id)) };
      const provider = await tx.updateTable('identity_providers').set(change).where('id', '=', id).returning(PROVIDER).executeTakeFirst();
      if (!provider) throw new NotFoundException('not found');
      await audit(tx, user, null, 'provider.update', { ...provider, secret_changed: input.client_secret !== undefined });
      return provider;
    });
  }

  @Delete('providers/:id')
  async deleteProvider(@CurrentUser() user: User, @Param('id') id: string) {
    await this.db.transaction().execute(async (tx) => {
      const provider = await tx.deleteFrom('identity_providers').where('id', '=', id).returning(PROVIDER).executeTakeFirst();
      if (!provider) throw new NotFoundException('not found');
      await audit(tx, user, null, 'provider.delete', provider);
    });
    return {};
  }

  /** Groups of all organizations, to choose from in rules. */
  @Get('groups') groups() {
    return this.db.selectFrom('groups').select(['id', 'organization_id', 'name']).orderBy('name').execute();
  }

  @Get('rules') rules() {
    return this.db.selectFrom('provider_rules').innerJoin('identity_providers', 'identity_providers.id', 'provider_id')
      .innerJoin('organizations', 'organizations.id', 'provider_rules.organization_id').leftJoin('groups', 'groups.id', 'group_id')
      .select(['provider_rules.id', 'identity_providers.name as provider', 'external', 'organizations.name as organization', 'role', 'groups.name as group'])
      .orderBy('provider').orderBy('external').orderBy('organization').execute();
  }

  @Post('rules')
  createRule(@CurrentUser() user: User, @Body(new Validate(ruleInput)) input: z.infer<typeof ruleInput>) {
    return this.db.transaction().execute(async (tx) => {
      const provider = await tx.selectFrom('identity_providers').select('kind').where('id', '=', input.provider_id).executeTakeFirst();
      if (!provider) throw new NotFoundException('not found');
      if (provider.kind !== 'oidc') throw new BadRequestException('this service does not tell groups');
      await tx.selectFrom('organizations').select('id').where('id', '=', input.organization_id).forUpdate().execute();
      // Two services would take the same group away from each other's people.
      const other = input.role !== 'member' && await tx.selectFrom('provider_rules').select('id').where('provider_id', '!=', input.provider_id)
        .where('organization_id', '=', input.organization_id)
        .where((eb) => (input.role ? eb('role', '=', input.role) : eb('group_id', '=', input.group_id!))).executeTakeFirst();
      if (other) throw new ConflictException('another sign-in service already manages it');
      const rule = await tx.insertInto('provider_rules').values(input).returningAll().executeTakeFirstOrThrow();
      await audit(tx, user, input.organization_id, 'rule.create', rule);
      return rule;
    });
  }

  @Delete('rules/:id')
  async deleteRule(@CurrentUser() user: User, @Param('id') id: string) {
    await this.db.transaction().execute(async (tx) => {
      const rule = await tx.deleteFrom('provider_rules').where('id', '=', id).returningAll().executeTakeFirst();
      if (!rule) throw new NotFoundException('not found');
      await audit(tx, user, rule.organization_id, 'rule.delete', rule);
    });
    return {};
  }

  /** All sign-ins, also of people who have no account. Networks belong to organizations. */
  @Get('connections') connections(@Query(new Validate(page)) query: z.infer<typeof page>) {
    return listConnections(this.db, query, (q) => q.where('organization_id', 'is', null));
  }

  /** Actions on the installation itself; organizations have their own logs. */
  @Get('audit') auditLog() {
    return this.db.selectFrom('audit_log').leftJoin('users', 'users.id', 'actor_id')
      .select(['audit_log.id', 'at', 'users.email as actor', 'action', 'details'])
      .where('organization_id', 'is', null).orderBy('audit_log.id', 'desc').limit(200).execute();
  }

  /** Redirect addresses to register with a provider: for clients and for this panel. */
  @Get('settings') settings() {
    return { callbacks: [...new BaseUrls(process.env.PUBLIC_URL).all, ...this.baseUrls.all].map((url) => `${url}/v1/sso/callback`) };
  }
}
