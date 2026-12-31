import { randomBytes } from 'node:crypto';
import { Body, Controller, Delete, Get, Inject, NotFoundException, Param, Post, UseGuards } from '@nestjs/common';
import { z } from 'zod';
import * as answers from './answers.js';
import { audit } from './audit.js';
import { AdminGuard, API_KEY_PREFIX, CurrentUser, hashToken, ManagerGuard, type User } from './auth.js';
import { DB, type Db } from './db.js';
import { Validate } from './http.js';
import { Operation, SCOPES } from './operation.js';
import { managerRole } from './roles.js';

const keyInput = z.object({
  name: z.string().trim().min(1).max(100), scope: z.enum(SCOPES), days: z.number().int().min(1).max(365).default(90),
});

/** Keys for scripts. Only people manage them: a key must not be able to outlive itself. */
@Controller('v1/organizations/:org/api-keys')
@UseGuards(AdminGuard)
export class ApiKeyController {
  constructor(@Inject(DB) private readonly db: Db) {}

  @Get() async list(@CurrentUser() user: User, @Param('org') org: string) {
    await managerRole(this.db, user, org);
    return this.db.selectFrom('api_keys').leftJoin('users', 'users.id', 'created_by')
      .select(['api_keys.id', 'api_keys.name', 'scope', 'users.email as created_by', 'api_keys.created_at', 'expires_at', 'used_at'])
      .where('organization_id', '=', org).orderBy('api_keys.name').execute();
  }

  /** The key itself is returned only here. */
  @Post() async create(@CurrentUser() user: User, @Param('org') org: string, @Body(new Validate(keyInput)) input: z.infer<typeof keyInput>) {
    await managerRole(this.db, user, org);
    const { days, ...values } = input;
    const key = `${API_KEY_PREFIX}${randomBytes(32).toString('base64url')}`;
    return this.db.transaction().execute(async (tx) => {
      const { id } = await tx.insertInto('api_keys').values({
        ...values, organization_id: org, created_by: user.id, token_hash: hashToken(key), expires_at: new Date(Date.now() + days * 24 * 3600_000),
      }).returning('id').executeTakeFirstOrThrow();
      await audit(tx, user, org, 'api_key.create', { id, ...input });
      return { id, key };
    });
  }

  @Delete(':id') async remove(@CurrentUser() user: User, @Param('org') org: string, @Param('id') id: string) {
    await managerRole(this.db, user, org);
    await this.db.transaction().execute(async (tx) => {
      const row = await tx.deleteFrom('api_keys').where('organization_id', '=', org).where('id', '=', id).returning(['id', 'name']).executeTakeFirst();
      if (!row) throw new NotFoundException('not found');
      await audit(tx, user, org, 'api_key.delete', row);
    });
    return {};
  }
}

/** Tells a script which organization its key belongs to. */
@Controller('v1/api-key')
@UseGuards(ManagerGuard)
export class CurrentKeyController {
  constructor(@Inject(DB) private readonly db: Db) {}

  @Get() @Operation('read', 'The key that is used, and its organization', answers.apiKey)
  async current(@CurrentUser() user: User) {
    const row = user.api_key && await this.db.selectFrom('api_keys').innerJoin('organizations', 'organizations.id', 'organization_id')
      .select(['api_keys.id', 'api_keys.name', 'scope', 'expires_at', 'organization_id', 'organizations.name as organization'])
      .where('api_keys.id', '=', user.id).executeTakeFirst();
    if (!row) throw new NotFoundException('this is not an API key');
    const { organization_id, organization, ...key } = row;
    return { ...key, organization: { id: organization_id, name: organization } };
  }
}
