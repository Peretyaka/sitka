import 'reflect-metadata';
import assert from 'node:assert/strict';
import { randomBytes } from 'node:crypto';
import { after, before } from 'node:test';
import type { INestApplication } from '@nestjs/common';
import { sql } from 'kysely';
import { adminControllers } from '../src/admin.js';
import { createAdmin } from '../src/create-admin.js';
import { connect, requireEnv, type Db } from '../src/db.js';
import { createApp } from '../src/http.js';
import { accessMiddleware, ChangeFeed } from '../src/internal.js';
import { migrate } from '../src/migrate.js';
import { publicControllers } from '../src/public.js';
import { totpPlace, unseal } from '../src/secrets.js';
import { currentStep, totp } from '../src/totp.js';

export const password = 'correct-horse';
process.env.CONNECTION_LOG_STDOUT = 'false';
process.env.SECRETS_KEY = 'a key that only the tests use, not a secret';
export const ownerUrl = requireEnv('TEST_DATABASE_URL'); // tests need a disposable database
const as = (user: string) => Object.assign(new URL(ownerUrl), { username: user, password: user }).href;

export let owner: Db, publicDb: Db, adminDb: Db;
export let pub: string, adm: string, int: string;
let apps: INestApplication[] = [];
let feed: ChangeFeed;

export const key = () => randomBytes(32).toString('base64');

/** Calls an API. The token works for both: clients send a header, the admin panel a cookie. */
export async function call(url: string, token: string, method: string, path: string, body?: unknown, want?: number): Promise<any> {
  const res = await fetch(url + path, {
    method, body: body === undefined ? undefined : JSON.stringify(body),
    headers: { authorization: `Bearer ${token}`, cookie: `sitka_admin=${token}; sitka_account=${token}`, 'content-type': 'application/json' },
  });
  const data = await res.json();
  if (want ? res.status !== want : !res.ok) assert.fail(`${method} ${path}: ${res.status} ${JSON.stringify(data)}`);
  return data;
}

export const setCookie = (res: Response, name: string) =>
  res.headers.getSetCookie().find((c) => c.startsWith(`${name}=`))?.split(';')[0]?.slice(name.length + 1) ?? '';

export const login = async (email: string) => (await call(pub, '', 'POST', '/v1/login', { email, password })).token as string;

export async function adminPassword(email: string) {
  const res = await fetch(`${adm}/v1/login`, {
    method: 'POST', body: JSON.stringify({ email, password }), headers: { 'content-type': 'application/json' },
  });
  assert.equal(res.status, 200, await res.text());
  return setCookie(res, 'sitka_admin');
}

export async function code(email: string) {
  const row = await owner.selectFrom('admin_totp').innerJoin('users', 'users.id', 'user_id').select(['secret', 'user_id']).where('email', '=', email).executeTakeFirstOrThrow();
  return totp(unseal(row.secret, totpPlace(row.user_id)), currentStep());
}

/** Signs an admin in with both factors, enrolling the second one if needed. */
export async function adminLogin(email: string) {
  const token = await adminPassword(email);
  if ((await call(adm, token, 'GET', '/v1/session')).mfa === 'setup') await call(adm, token, 'POST', '/v1/mfa/setup');
  await sql`UPDATE admin_totp SET last_step = 0`.execute(owner); // tests sign in more often than codes change
  await call(adm, token, 'POST', '/v1/mfa/verify', { code: await code(email) });
  return token;
}

/** Starts the APIs for a test file. `ready` runs once they accept requests. */
export function setup(ready = () => {}) {
  before(async () => {
    const roles = { sitka_public: 'sitka_public', sitka_admin: 'sitka_admin' };
    await migrate(ownerUrl, roles);
    await migrate(ownerUrl, roles); // must be repeatable
    [owner, publicDb, adminDb] = [connect(ownerUrl), connect(as('sitka_public')), connect(as('sitka_admin'))];
    await sql`TRUNCATE users, organizations, audit_log, connection_log, attempts, admin_attempts, identity_providers CASCADE`.execute(owner);
    await createAdmin(owner, 'root@example.com', password, 'acme');
    feed = new ChangeFeed(as('sitka_public'));
    const options = { baseUrl: 'http://app.test' };
    apps = [await createApp(publicDb, publicControllers, options), await createApp(adminDb, adminControllers, options), await createApp(publicDb, [])];
    apps[2]!.use(accessMiddleware(publicDb, feed, 'secret'));
    for (const app of apps) await app.listen(0, '127.0.0.1');
    [pub, adm, int] = (await Promise.all(apps.map((app) => app.getUrl()))) as [string, string, string];
    ready();
  });
  after(async () => {
    await feed?.stop();
    for (const app of apps) await app.close();
    for (const db of [owner, publicDb, adminDb]) await db?.destroy();
  });
}
