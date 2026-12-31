import { createHash, randomBytes, randomUUID } from 'node:crypto';
import {
  createParamDecorator, ForbiddenException, Inject, Injectable, NotFoundException, UnauthorizedException,
  type CanActivate, type ExecutionContext,
} from '@nestjs/common';
import { hash, verify } from '@node-rs/argon2';
import type { Request, Response } from 'express';
import { sql } from 'kysely';
import { z } from 'zod';
import { DB, type Db } from './db.js';
import { covers, operationOf } from './operation.js';
import { clientKey, limited, type Contour } from './limit.js';
import { seal, sessionPlace } from './secrets.js';

export interface User {
  id: string; email: string; name: string; is_platform_admin: boolean;
  /** Set if this is not a person but a key, whose id and name are above. */
  api_key?: { organization_id: string };
}

const DAY_MS = 24 * 3600_000;
const CLIENT_TTL_DAYS = 90;
const ADMIN_TTL_MS = 12 * 3600_000;
const WEB_TTL_MS = 3600_000;
const ADMIN_COOKIE = 'sitka_admin';
const WEB_COOKIE = 'sitka_account';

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

function newSession(user: User, ttl: number) {
  const token = `stk_${randomBytes(32).toString('base64url')}`;
  return { token, row: { token_hash: hashToken(token), user_id: user.id, expires_at: new Date(Date.now() + ttl) } };
}

function setCookie(res: Response, name: string, token: string, ttl: number, secure: boolean) {
  res.cookie(name, token, { httpOnly: true, sameSite: 'strict', secure, path: '/', maxAge: ttl });
}

/** How a person signed in through a provider. The refresh token is there if it should be asked again. */
export interface SsoOrigin { provider_id: string; session_days: number; refresh_token?: string }

/** `name` is what the person will see in the list of their devices. */
export async function openSession(db: Db, user: User, name: string, origin?: SsoOrigin) {
  const { token, row } = newSession(user, (origin?.session_days ?? CLIENT_TTL_DAYS) * DAY_MS);
  const id = randomUUID();
  await db.insertInto('sessions').values({
    ...row, id, name, provider_id: origin?.provider_id ?? null,
    refresh_token: origin?.refresh_token ? seal(origin.refresh_token, sessionPlace(id)) : null,
  }).execute();
  return token;
}

/** A short session for the account page. It cannot connect to networks. */
export async function openWebSession(db: Db, user: User, res: Response, secure: boolean) {
  await db.deleteFrom('sessions').where('expires_at', '<', new Date()).execute();
  const { token, row } = newSession(user, WEB_TTL_MS);
  await db.insertInto('sessions').values({ ...row, kind: 'web' }).execute();
  setCookie(res, WEB_COOKIE, token, WEB_TTL_MS, secure);
}

/** Admin sessions live in a cookie that scripts cannot read. */
export async function openAdminSession(db: Db, user: User, res: Response, secure: boolean) {
  await db.deleteFrom('admin_sessions').where('expires_at', '<', new Date()).execute();
  const { token, row } = newSession(user, ADMIN_TTL_MS);
  await db.insertInto('admin_sessions').values(row).execute();
  setCookie(res, ADMIN_COOKIE, token, ADMIN_TTL_MS, secure);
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

/** Browsers send cookies along with requests made by other sites. */
function sameOrigin(req: Request) {
  const { origin, host } = req.headers;
  if (origin && URL.parse(origin)?.host !== host) throw new ForbiddenException('cross-origin request');
}

const findSession = (db: Db, tokenHash: Buffer, kind: 'device' | 'web') =>
  db.selectFrom('sessions').innerJoin('users', 'users.id', 'sessions.user_id').select(USER)
    .where('token_hash', '=', tokenHash).where('kind', '=', kind).where('expires_at', '>', new Date()).where('users.disabled_at', 'is', null)
    .executeTakeFirst();

/** Accepts a client session or an enrollment key. */
@Injectable()
export class ClientGuard implements CanActivate {
  constructor(@Inject(DB) private readonly db: Db) {}
  async canActivate(context: ExecutionContext) {
    const req = context.switchToHttp().getRequest<SignedInRequest>();
    req.sessionHash = hashToken(bearer(req));
    req.user = await findSession(this.db, req.sessionHash, 'device') ?? await findMachine(this.db, req.sessionHash);
    if (!req.user) throw new UnauthorizedException('not signed in');
    return true;
  }
}

/** Accepts the session of the account page. */
@Injectable()
export class AccountGuard implements CanActivate {
  constructor(@Inject(DB) private readonly db: Db) {}
  async canActivate(context: ExecutionContext) {
    const req = context.switchToHttp().getRequest<SignedInRequest>();
    sameOrigin(req);
    req.sessionHash = hashToken(cookie(req, WEB_COOKIE) ?? '');
    req.user = await findSession(this.db, req.sessionHash, 'web');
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
    sameOrigin(req);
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

export const API_KEY_PREFIX = 'ska_';

/** Accepts an admin, and API keys where a handler is marked with `@Operation`. */
@Injectable()
export class ManagerGuard extends AdminGuard {
  constructor(@Inject(DB) db: Db) { super(db); }
  override async canActivate(context: ExecutionContext) {
    const req = context.switchToHttp().getRequest<SignedInRequest>();
    const token = bearer(req);
    if (!token.startsWith(API_KEY_PREFIX)) return super.canActivate(context);
    const key = await this.db.selectFrom('api_keys').select(['id', 'name', 'scope', 'organization_id', 'used_at'])
      .where('token_hash', '=', hashToken(token)).where('expires_at', '>', new Date()).executeTakeFirst();
    if (!key) throw new UnauthorizedException('this API key is wrong or has expired');
    if (req.params.org !== undefined && req.params.org !== key.organization_id) throw new NotFoundException('not found');
    const operation = operationOf(context.getHandler());
    if (!operation) throw new ForbiddenException('API keys cannot do this');
    if (!covers(key.scope, operation.scope)) throw new ForbiddenException(`this API key has the scope ${key.scope}, ${operation.scope} is needed`);
    if (!key.used_at || key.used_at.getTime() < Date.now() - 60_000) {
      await this.db.updateTable('api_keys').set({ used_at: new Date() }).where('id', '=', key.id).execute();
    }
    req.user = { id: key.id, email: '', name: key.name, is_platform_admin: false, api_key: { organization_id: key.organization_id } };
    return true;
  }
}

export const CurrentUser = createParamDecorator(
  (_: unknown, context: ExecutionContext) => context.switchToHttp().getRequest<{ user: User }>().user,
);
export const SessionHash = createParamDecorator(
  (_: unknown, context: ExecutionContext) => context.switchToHttp().getRequest<{ sessionHash: Buffer }>().sessionHash,
);
