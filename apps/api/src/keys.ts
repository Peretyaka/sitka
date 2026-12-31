import { randomBytes } from 'node:crypto';
import { Body, Controller, Delete, Get, Inject, NotFoundException, Param, Post, UseGuards } from '@nestjs/common';
import { z } from 'zod';
import * as answers from './answers.js';
import { audit } from './audit.js';
import { ManagerGuard, CurrentUser, hashToken, type User } from './auth.js';
import { DB, type Db } from './db.js';
import { Validate } from './http.js';
import { Operation } from './operation.js';
import { managerRole } from './roles.js';

const keyInput = z.object({
  network_id: z.uuid(), name: z.string().trim().min(1).max(100),
  reusable: z.boolean().default(false), days: z.number().int().min(1).max(365).default(1),
});

/** Keys that connect servers without a person behind them. */
@Controller('v1/organizations/:org/keys')
@UseGuards(ManagerGuard)
export class KeyController {
  constructor(@Inject(DB) private readonly db: Db) {}

  @Operation('read', 'Server keys', answers.serverKeys)
  @Get() async list(@CurrentUser() user: User, @Param('org') org: string) {
    await managerRole(this.db, user, org);
    return this.db.selectFrom('enrollment_keys').innerJoin('networks', 'networks.id', 'enrollment_keys.network_id')
      .select(['enrollment_keys.id', 'enrollment_keys.name', 'network_id', 'networks.name as network', 'reusable', 'used_at', 'expires_at'])
      .where('enrollment_keys.organization_id', '=', org).orderBy('networks.name').orderBy('enrollment_keys.name').execute();
  }

  /** The key itself is returned only here. */
  @Operation('networks', 'Create a key that adds servers to a network', answers.serverKey)
  @Post() async create(@CurrentUser() user: User, @Param('org') org: string, @Body(new Validate(keyInput)) input: z.infer<typeof keyInput>) {
    await managerRole(this.db, user, org);
    const { days, ...values } = input;
    const key = `ske_${randomBytes(32).toString('base64url')}`;
    return this.db.transaction().execute(async (tx) => {
      const { id } = await tx.insertInto('enrollment_keys').values({
        ...values, organization_id: org, token_hash: hashToken(key), expires_at: new Date(Date.now() + days * 24 * 3600_000),
      }).returning('id').executeTakeFirstOrThrow();
      await audit(tx, user, org, 'key.create', { id, ...input });
      return { id, key };
    });
  }

  /** Also disconnects every server that uses the key. */
  @Operation('networks', 'Delete a server key and disconnect its servers', answers.nothing)
  @Delete(':id') async remove(@CurrentUser() user: User, @Param('org') org: string, @Param('id') id: string) {
    await managerRole(this.db, user, org);
    await this.db.transaction().execute(async (tx) => {
      const row = await tx.deleteFrom('enrollment_keys').where('organization_id', '=', org).where('id', '=', id)
        .returning(['id', 'name']).executeTakeFirst();
      if (!row) throw new NotFoundException('not found');
      await audit(tx, user, org, 'key.delete', row);
    });
    return {};
  }
}
