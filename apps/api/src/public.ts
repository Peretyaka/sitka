import { isIP } from 'node:net';
import {
  Body, ConflictException, Controller, Get, HttpCode, Inject, NotFoundException, Param, Post, Put, Req, UseGuards,
} from '@nestjs/common';
import type { Request } from 'express';
import { sql } from 'kysely';
import { z } from 'zod';
import { checkCredentials, ClientGuard, closeSession, credentials, CurrentUser, openSession, type User } from './auth.js';
import { DB, type Db } from './db.js';
import { Validate } from './http.js';
import { freeIp } from './ip.js';

const joinInput = z.object({
  name: z.string().trim().min(1).max(100),
  public_key: z.string().refine((key) => {
    const raw = Buffer.from(key, 'base64');
    return raw.length === 32 && raw.toString('base64') === key;
  }, 'must be a WireGuard public key'),
});

const endpoint = z.string().max(64).refine((value) => {
  const match = /^(?:\[([^\]]+)\]|([^:]+)):(\d{1,5})$/.exec(value);
  if (!match) return false;
  const port = Number(match[3]);
  return (match[1] ? isIP(match[1]) === 6 : isIP(match[2]!) === 4) && port > 0 && port < 65536;
}, 'must be ip:port');
const endpointsInput = z.object({ endpoints: z.array(endpoint).max(16) });

@Controller('v1')
export class LoginController {
  constructor(@Inject(DB) private readonly db: Db) {}

  @Post('login') @HttpCode(200)
  async login(@Body(new Validate(credentials)) input: z.infer<typeof credentials>) {
    const user = await checkCredentials(this.db, input);
    return { token: await openSession(this.db, 'sessions', user), user };
  }
}

@Controller('v1')
@UseGuards(ClientGuard)
export class ClientController {
  constructor(@Inject(DB) private readonly db: Db) {}

  @Post('logout') @HttpCode(200)
  async logout(@Req() req: Request) {
    await closeSession(this.db, 'sessions', req);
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

  /** Publishes the addresses at which peers may reach one of the caller's nodes. */
  @Put('nodes/:id/endpoints')
  async setEndpoints(@CurrentUser() user: User, @Param('id') id: string, @Body(new Validate(endpointsInput)) input: z.infer<typeof endpointsInput>) {
    const row = await this.db.updateTable('nodes').set(input)
      .where('id', '=', id).where('user_id', '=', user.id)
      .where('network_id', 'in', this.db.selectFrom('network_access').select('network_id').where('user_id', '=', user.id))
      .returning('id').executeTakeFirst();
    if (!row) throw new NotFoundException('not found');
    return {};
  }

  @Get('networks/:id/netmap')
  async netmap(@CurrentUser() user: User, @Param('id') id: string) {
    const network = await this.accessible(this.db, user).where('networks.id', '=', id).executeTakeFirst();
    if (!network) throw new NotFoundException('not found');
    const nodes = await this.db.selectFrom('active_nodes')
      .select(['id', 'name', 'user_email', 'public_key', 'ip', 'endpoints'])
      .where('network_id', '=', id).orderBy('ip').execute();
    return { network, nodes };
  }
}

export const publicControllers = [LoginController, ClientController];
