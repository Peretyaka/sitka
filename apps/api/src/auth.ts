import { createHash, randomBytes } from 'node:crypto';
import {
  createParamDecorator, Inject, Injectable, UnauthorizedException,
  type CanActivate, type ExecutionContext, type Type,
} from '@nestjs/common';
import { hash, verify } from '@node-rs/argon2';
import type { Request } from 'express';
import { z } from 'zod';
import { DB, type Db } from './db.js';

export interface User { id: string; email: string; name: string; is_platform_admin: boolean }
type SessionTable = 'sessions' | 'admin_sessions';

const TTL_MS: Record<SessionTable, number> = {
  sessions: 90 * 24 * 3600_000,
  admin_sessions: 12 * 3600_000,
};

export const email = z.string().trim().toLowerCase().pipe(z.email());
export const newPassword = z.string().min(10).max(200);
export const credentials = z.object({ email, password: z.string().max(200) });

export const hashPassword = (password: string) => hash(password); // argon2id
const dummyHash = hashPassword(randomBytes(16).toString('hex'));

export const hashToken = (token: string) => createHash('sha256').update(token).digest();
const bearer = (req: Request) => /^Bearer (\S+)$/.exec(req.headers.authorization ?? '')?.[1] ?? '';

/** Checks a password. Unknown emails take the same time as wrong passwords. */
export async function checkCredentials(db: Db, input: z.infer<typeof credentials>): Promise<User> {
  const row = await db.selectFrom('users')
    .select(['id', 'email', 'name', 'is_platform_admin', 'password_hash'])
    .where('email', '=', input.email).where('disabled_at', 'is', null)
    .executeTakeFirst();
  const ok = await verify(row?.password_hash ?? (await dummyHash), input.password);
  if (!ok || !row?.password_hash) throw new UnauthorizedException('wrong email or password');
  const { password_hash: _, ...user } = row;
  return user;
}

export async function openSession(db: Db, table: SessionTable, user: User): Promise<string> {
  const token = `stk_${randomBytes(32).toString('base64url')}`;
  await db.insertInto(table)
    .values({ token_hash: hashToken(token), user_id: user.id, expires_at: new Date(Date.now() + TTL_MS[table]) })
    .execute();
  return token;
}

export async function closeSession(db: Db, table: SessionTable, req: Request) {
  await db.deleteFrom(table).where('token_hash', '=', hashToken(bearer(req))).execute();
}

function sessionGuard(table: SessionTable): Type<CanActivate> {
  @Injectable()
  class SessionGuard implements CanActivate {
    constructor(@Inject(DB) private readonly db: Db) {}
    async canActivate(context: ExecutionContext) {
      const req = context.switchToHttp().getRequest<Request & { user?: User }>();
      req.user = await this.db.selectFrom(table)
        .innerJoin('users', 'users.id', `${table}.user_id`)
        .select(['users.id', 'users.email', 'users.name', 'users.is_platform_admin'])
        .where(`${table}.token_hash`, '=', hashToken(bearer(req)))
        .where(`${table}.expires_at`, '>', new Date())
        .where('users.disabled_at', 'is', null)
        .executeTakeFirst();
      if (!req.user) throw new UnauthorizedException('not signed in');
      return true;
    }
  }
  return SessionGuard;
}

export const ClientGuard = sessionGuard('sessions');
export const AdminGuard = sessionGuard('admin_sessions');

export const CurrentUser = createParamDecorator(
  (_: unknown, context: ExecutionContext) => context.switchToHttp().getRequest<{ user: User }>().user,
);
