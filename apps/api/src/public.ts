import {
  Body, ConflictException, Controller, ForbiddenException, Get, HttpCode, Inject, NotFoundException, Param, Post, Req, UseGuards,
} from '@nestjs/common';
import type { Request } from 'express';
import type { ExpressionBuilder } from 'kysely';
import { z } from 'zod';
import { AccountController, AccountLoginController } from './account.js';
import { allocateIp, lockNetwork } from './allocate.js';
import { issue } from './authority.js';
import {
  ClientGuard, credentials, CurrentUser, isMachine, openSession, SessionHash, type Principal,
} from './auth.js';
import { siteKey } from './certificates.js';
import { checkPassword, signedIn } from './connections.js';
import { DB, type Database, type Db } from './db.js';
import { DeviceController } from './device.js';
import { Validate } from './http.js';
import { wireguardKey } from './validation.js';

const loginInput = credentials.extend({ name: z.string().trim().max(100).default('') });
const joinInput = z.object({ name: z.string().trim().min(1).max(100), public_key: wireguardKey });
const certificateInput = z.object({
  public_key: wireguardKey, // tells which node of the caller asks
  certificate_key: z.string().max(500).transform((value, ctx) => {
    const key = siteKey(value);
    if (key) return key;
    ctx.addIssue({ code: 'custom', message: 'must be a P-256 public key' });
    return z.NEVER;
  }),
});
const logoutInput = z.object({ public_keys: z.array(wireguardKey).max(1000).default([]) }).prefault({});

@Controller('v1')
export class LoginController {
  constructor(@Inject(DB) private readonly db: Db) {}

  @Post('login') @HttpCode(200)
  async login(@Req() req: Request, @Body(new Validate(loginInput)) input: z.infer<typeof loginInput>) {
    const user = await checkPassword(this.db, req, input, input.name);
    const token = await openSession(this.db, user, input.name);
    await signedIn(this.db, req, user, input.name);
    return { token, user };
  }
}

@Controller('v1')
@UseGuards(ClientGuard)
export class ClientController {
  constructor(@Inject(DB) private readonly db: Db) {}

  /** Ends the session and removes the nodes whose keys the device is about to forget. */
  @Post('logout') @HttpCode(200)
  async logout(@CurrentUser() user: Principal, @SessionHash() session: Buffer, @Body(new Validate(logoutInput)) input: z.infer<typeof logoutInput>) {
    if (input.public_keys.length) {
      await this.db.deleteFrom('nodes').where((eb) => this.owned(eb, user)).where('public_key', 'in', input.public_keys).execute();
    }
    await this.db.deleteFrom('sessions').where('token_hash', '=', session).execute();
    return {};
  }

  @Get('me') me(@CurrentUser() user: Principal) { return isMachine(user) ? { email: user.email } : user; }

  private owned(eb: ExpressionBuilder<Database, 'nodes'>, user: Principal) {
    return isMachine(user) ? eb('enrollment_key_id', '=', user.key_id) : eb('user_id', '=', user.id);
  }

  private accessible(db: Db, user: Principal) {
    return db.selectFrom('networks')
      .innerJoin('organizations', 'organizations.id', 'networks.organization_id')
      .where((eb) => (isMachine(user) ? eb('networks.id', '=', user.network_id)
        : eb('networks.id', 'in', eb.selectFrom('network_access').select('network_id').where('user_id', '=', user.id))))
      .select(['networks.id', 'networks.name', 'networks.cidr', 'networks.organization_id', 'organizations.name as organization']);
  }

  @Get('networks') networks(@CurrentUser() user: Principal) {
    return this.accessible(this.db, user).leftJoin('certificate_authorities as ca', 'ca.organization_id', 'networks.organization_id')
      .select('ca.certificate as authority').orderBy('organizations.name').orderBy('networks.name').execute();
  }

  /** A certificate for sites on a node, with all names that lead to it. */
  @Post('networks/:id/certificate') @HttpCode(200)
  async certificate(@CurrentUser() user: Principal, @Param('id') id: string, @Body(new Validate(certificateInput)) input: z.infer<typeof certificateInput>) {
    const node = await this.db.selectFrom('nodes').innerJoin('active_nodes', 'active_nodes.id', 'nodes.id')
      .select(['nodes.id', 'nodes.ip', 'nodes.network_id', 'nodes.organization_id'])
      .where('nodes.network_id', '=', id).where('nodes.public_key', '=', input.public_key).where((eb) => this.owned(eb, user)).executeTakeFirst();
    if (!node) throw new NotFoundException('not found');
    return issue(this.db, node, input.certificate_key);
  }

  /** Registers a device key in a network. Repeating it with the same key is safe. */
  @Post('networks/:id/join') @HttpCode(200)
  join(@CurrentUser() user: Principal, @SessionHash() session: Buffer, @Param('id') id: string,
    @Body(new Validate(joinInput)) input: z.infer<typeof joinInput>) {
    return this.db.transaction().execute(async (tx) => {
      await lockNetwork(tx, id);
      const network = await this.accessible(tx, user).where('networks.id', '=', id).executeTakeFirst();
      if (!network) throw new NotFoundException('not found');

      const removed = await tx.selectFrom('removed_keys').select('public_key')
        .where('network_id', '=', id).where('public_key', '=', input.public_key).executeTakeFirst();
      if (removed) throw new ForbiddenException('this device was removed by an administrator');

      const session_id = isMachine(user) ? null
        : (await tx.selectFrom('sessions').select('id').where('token_hash', '=', session).executeTakeFirstOrThrow()).id;
      const existing = await tx.selectFrom('nodes').select((eb) => ['id', 'public_key', 'ip', this.owned(eb, user).as('owned')])
        .where('network_id', '=', id).where('public_key', '=', input.public_key).executeTakeFirst();
      if (existing) {
        if (!existing.owned) throw new ConflictException('key is already in use');
        await tx.updateTable('nodes').set({ name: input.name, session_id }).where('id', '=', existing.id).execute();
        return { id: existing.id, ip: existing.ip, ...input };
      }
      if (isMachine(user)) {
        if (user.expires_at < new Date()) throw new ForbiddenException('the enrollment key has expired');
        const claimed = await tx.updateTable('enrollment_keys').set({ used_at: new Date() }).where('id', '=', user.key_id)
          .where((eb) => eb.or([eb('used_at', 'is', null), eb('reusable', '=', true)])).returning('id').executeTakeFirst();
        if (!claimed) throw new ForbiddenException('the enrollment key has already been used');
      }
      const ip = await allocateIp(tx, network);
      const node = await tx.insertInto('nodes')
        .values({ organization_id: network.organization_id, network_id: id, ip, session_id, ...input, ...(isMachine(user) ? { user_id: null, enrollment_key_id: user.key_id } : { user_id: user.id, enrollment_key_id: null }) })
        .returning('id').executeTakeFirstOrThrow();
      return { id: node.id, ip, ...input };
    });
  }
}

export const publicControllers = [LoginController, DeviceController, ClientController, AccountLoginController, AccountController];
