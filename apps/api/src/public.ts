import {
  Body, ConflictException, Controller, ForbiddenException, Get, HttpCode, Inject, NotFoundException, Param, Post, Req, UseGuards,
} from '@nestjs/common';
import type { Request } from 'express';
import { sql } from 'kysely';
import { z } from 'zod';
import { checkCredentials, ClientGuard, credentials, CurrentUser, openSession, SessionHash, type User } from './auth.js';
import { DB, type Db } from './db.js';
import { DeviceController } from './device.js';
import { Validate } from './http.js';
import { freeIp } from './ip.js';

const publicKey = z.string().refine((key) => {
  const raw = Buffer.from(key, 'base64');
  return raw.length === 32 && raw.toString('base64') === key;
}, 'must be a WireGuard public key');
const joinInput = z.object({ name: z.string().trim().min(1).max(100), public_key: publicKey });
const logoutInput = z.object({ public_keys: z.array(publicKey).max(1000).default([]) }).prefault({});

@Controller('v1')
export class LoginController {
  constructor(@Inject(DB) private readonly db: Db) {}

  @Post('login') @HttpCode(200)
  async login(@Req() req: Request, @Body(new Validate(credentials)) input: z.infer<typeof credentials>) {
    const user = await checkCredentials(this.db, 'public', req, input);
    return { token: await openSession(this.db, user), user };
  }
}

@Controller('v1')
@UseGuards(ClientGuard)
export class ClientController {
  constructor(@Inject(DB) private readonly db: Db) {}

  /** Ends the session and removes the nodes whose keys the device is about to forget. */
  @Post('logout') @HttpCode(200)
  async logout(@CurrentUser() user: User, @SessionHash() session: Buffer, @Body(new Validate(logoutInput)) input: z.infer<typeof logoutInput>) {
    if (input.public_keys.length) {
      await this.db.deleteFrom('nodes').where('user_id', '=', user.id).where('public_key', 'in', input.public_keys).execute();
    }
    await this.db.deleteFrom('sessions').where('token_hash', '=', session).execute();
    return {};
  }

  @Get('me') me(@CurrentUser() user: User) { return user; }

  private accessible(db: Db, user: User) {
    return db.selectFrom('networks')
      .innerJoin('network_access', 'network_access.network_id', 'networks.id')
      .innerJoin('organizations', 'organizations.id', 'networks.organization_id')
      .where('network_access.user_id', '=', user.id)
      .select(['networks.id', 'networks.name', 'networks.cidr', 'networks.organization_id', 'organizations.name as organization']);
  }

  @Get('networks') networks(@CurrentUser() user: User) {
    return this.accessible(this.db, user).orderBy('organizations.name').orderBy('networks.name').execute();
  }

  /** Registers a device key in a network. Repeating it with the same key is safe. */
  @Post('networks/:id/join') @HttpCode(200)
  join(@CurrentUser() user: User, @Param('id') id: string, @Body(new Validate(joinInput)) input: z.infer<typeof joinInput>) {
    return this.db.transaction().execute(async (tx) => {
      // Serialises address allocation within a network.
      await sql`SELECT pg_advisory_xact_lock(hashtextextended(${id}::uuid::text, 0))`.execute(tx);
      const network = await this.accessible(tx, user).where('networks.id', '=', id).executeTakeFirst();
      if (!network) throw new NotFoundException('not found');

      const removed = await tx.selectFrom('removed_keys').select('public_key')
        .where('network_id', '=', id).where('public_key', '=', input.public_key).executeTakeFirst();
      if (removed) throw new ForbiddenException('this device was removed by an administrator');

      const nodes = await tx.selectFrom('nodes').select(['id', 'user_id', 'public_key', 'ip'])
        .where('network_id', '=', id).execute();
      const existing = nodes.find((node) => node.public_key === input.public_key);
      if (existing) {
        if (existing.user_id !== user.id) throw new ConflictException('key is already in use');
        await tx.updateTable('nodes').set({ name: input.name }).where('id', '=', existing.id).execute();
        return { id: existing.id, ip: existing.ip, ...input };
      }
      const ip = freeIp(network.cidr, nodes.map((node) => node.ip));
      if (!ip) throw new ConflictException('network has no free addresses');
      const node = await tx.insertInto('nodes')
        .values({ organization_id: network.organization_id, network_id: id, user_id: user.id, ip, ...input })
        .returning('id').executeTakeFirstOrThrow();
      return { id: node.id, ip, ...input };
    });
  }
}

export const publicControllers = [LoginController, DeviceController, ClientController];
