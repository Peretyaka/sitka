import { createHash, randomBytes } from 'node:crypto';
import {
  createParamDecorator, ForbiddenException, Inject, Injectable, UnauthorizedException,
  type CanActivate, type ExecutionContext,
} from '@nestjs/common';
import { hash, verify } from '@node-rs/argon2';
import type { Request, Response } from 'express';
import { sql } from 'kysely';
import { z } from 'zod';
import { DB, type Db } from './db.js';
import { clientKey, limited, type Contour } from './limit.js';

export interface User { id: string; email: string; name: string; is_platform_admin: boolean }

const CLIENT_TTL_MS = 90 * 24 * 3600_000;
const ADMIN_TTL_MS = 12 * 3600_000;
const ADMIN_COOKIE = 'sitka_admin';

export const email = z.string().trim().toLowerCase().pipe(z.email());
export const newPassword = z.string().min(10).max(200);
export const credentials = z.object({ email, password: z.string().max(200) });

export const hashPassword = (password: string) => hash(password); // argon2id
const dummyHash = hashPassword(randomBytes(16).toString('hex'));

export const hashToken = (token: string) => createHash('sha256').update(token).digest();
const bearer = (req: Request) => /^Bearer (\S+)$/.exec(req.headers.authorization ?? '')?.[1] ?? '';

export function cookie(req: Request, name: string): string | undefined {
  return req.headers.cookie?.split('; ').find((c) => c.startsWith(`${name}=`))?.slice(name.length + 1);
}

const USER = ['users.id', 'users.email', 'users.name', 'users.is_platform_admin'] as const;

/** Finds an account that may sign in. */
export const findUser = (db: Db, by: { id: string } | { email: string }): Promise<User | undefined> =>
  db.selectFrom('users').select(USER).where('disabled_at', 'is', null)
    .where((eb) => ('id' in by ? eb('id', '=', by.id) : eb('email', '=', by.email))).executeTakeFirst();

/** Checks a password. Unknown emails take the same time as wrong passwords. */
export function checkCredentials(db: Db, contour: Contour, req: Request, input: z.infer<typeof credentials>): Promise<User> {
  return limited(db, contour, { [clientKey(req.ip)]: 30, [`email:${input.email}`]: 20 }, async () => {
    const row = await db.selectFrom('users').select([...USER, 'password_hash'])
      .where('email', '=', input.email).where('disabled_at', 'is', null)
      .executeTakeFirst();
    const ok = await verify(row?.password_hash ?? (await dummyHash), input.password);
    if (!ok || !row?.password_hash) throw new UnauthorizedException('wrong email or password');
    const { password_hash: _, ...user } = row;
    return user;
  });
}

async function insertSession(db: Db, table: 'sessions' | 'admin_sessions', user: User, ttl: number): Promise<string> {
  const token = `stk_${randomBytes(32).toString('base64url')}`;
  await db.insertInto(table)
    .values({ token_hash: hashToken(token), user_id: user.id, expires_at: new Date(Date.now() + ttl) }).execute();
  return token;
}

export const openSession = (db: Db, user: User) => insertSession(db, 'sessions', user, CLIENT_TTL_MS);

/** Admin sessions live in a cookie that scripts cannot read. */
export async function openAdminSession(db: Db, user: User, res: Response, secure: boolean) {
  await db.deleteFrom('admin_sessions').where('expires_at', '<', new Date()).execute();
  const token = await insertSession(db, 'admin_sessions', user, ADMIN_TTL_MS);
  res.cookie(ADMIN_COOKIE, token, { httpOnly: true, sameSite: 'strict', secure, path: '/', maxAge: ADMIN_TTL_MS });
}

/** A server connected with an enrollment key instead of a person's account. */
export interface Machine { key_id: string; network_id: string; email: string; reusable: boolean; expires_at: Date }
export type Principal = User | Machine;
export const isMachine = (p: Principal): p is Machine => 'key_id' in p;

/** `email` stands in for an address, so clients can tell their accounts apart. */
export const findMachine = (db: Db, tokenHash: Buffer): Promise<Machine | undefined> =>
  db.selectFrom('enrollment_keys').innerJoin('networks', 'networks.id', 'enrollment_keys.network_id')
    .innerJoin('organizations', 'organizations.id', 'networks.organization_id')
    .select(['enrollment_keys.id as key_id', 'network_id', 'reusable', 'expires_at'])
    .select(sql<string>`'key:' || organizations.name || '/' || networks.name || '/' || enrollment_keys.name`.as('email'))
    .where('token_hash', '=', tokenHash).executeTakeFirst();

type SignedInRequest = Request & { user?: Principal; sessionHash?: Buffer };

/** Accepts a client session or an enrollment key. */
@Injectable()
export class ClientGuard implements CanActivate {
  constructor(@Inject(DB) private readonly db: Db) {}
  async canActivate(context: ExecutionContext) {
    const req = context.switchToHttp().getRequest<SignedInRequest>();
    req.sessionHash = hashToken(bearer(req));
    req.user = await this.db.selectFrom('sessions').innerJoin('users', 'users.id', 'sessions.user_id').select(USER)
      .where('token_hash', '=', req.sessionHash).where('expires_at', '>', new Date()).where('users.disabled_at', 'is', null)
      .executeTakeFirst() ?? await findMachine(this.db, req.sessionHash);
    if (!req.user) throw new UnauthorizedException('not signed in');
    return true;
  }
}

/** Accepts an admin who has not passed the second factor yet. */
@Injectable()
export class FirstFactorGuard implements CanActivate {
  constructor(@Inject(DB) protected readonly db: Db) {}
  async canActivate(context: ExecutionContext) {
    const req = context.switchToHttp().getRequest<SignedInRequest>();
    const { origin, host } = req.headers;
    if (origin && URL.parse(origin)?.host !== host) throw new ForbiddenException('cross-origin request');
    req.sessionHash = hashToken(cookie(req, ADMIN_COOKIE) ?? '');
    const row = await this.db.selectFrom('admin_sessions').innerJoin('users', 'users.id', 'admin_sessions.user_id')
      .select([...USER, 'mfa_at'])
      .where('token_hash', '=', req.sessionHash).where('expires_at', '>', new Date()).where('users.disabled_at', 'is', null)
      .executeTakeFirst();
    if (!row) throw new UnauthorizedException('not signed in');
    const { mfa_at, ...user } = row;
    req.user = user;
    return this.accept(mfa_at !== null);
  }
  protected accept(_mfa: boolean): boolean { return true; }
}

@Injectable()
export class AdminGuard extends FirstFactorGuard {
  constructor(@Inject(DB) db: Db) { super(db); }
  protected override accept(mfa: boolean) {
    if (!mfa) throw new ForbiddenException('two-factor code required');
    return true;
  }
}

export const CurrentUser = createParamDecorator(
  (_: unknown, context: ExecutionContext) => context.switchToHttp().getRequest<{ user: User }>().user,
);
export const SessionHash = createParamDecorator(
  (_: unknown, context: ExecutionContext) => context.switchToHttp().getRequest<{ sessionHash: Buffer }>().sessionHash,
);
