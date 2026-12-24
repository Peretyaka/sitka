import 'reflect-metadata';
import assert from 'node:assert/strict';
import { randomBytes } from 'node:crypto';
import { after, before, test } from 'node:test';
import type { INestApplication } from '@nestjs/common';
import { sql } from 'kysely';
import { adminControllers } from '../src/admin.js';
import { createAdmin } from '../src/create-admin.js';
import { connect, requireEnv, type Db } from '../src/db.js';
import { createApp } from '../src/http.js';
import { freeIp, parseCidr } from '../src/ip.js';
import { migrate } from '../src/migrate.js';
import { publicControllers } from '../src/public.js';

const password = 'correct-horse';
const ownerUrl = requireEnv('TEST_DATABASE_URL'); // tests need a disposable database
const as = (user: string) => Object.assign(new URL(ownerUrl), { username: user, password: user }).href;

let owner: Db, publicDb: Db, adminDb: Db;
let apps: INestApplication[];
let pub: string, adm: string;

const key = () => randomBytes(32).toString('base64');

async function call(url: string, token: string, method: string, path: string, body?: unknown, want?: number): Promise<any> {
  const res = await fetch(url + path, {
    method, body: body === undefined ? undefined : JSON.stringify(body),
    headers: { authorization: `Bearer ${token}`, 'content-type': 'application/json' },
  });
  const data = await res.json();
  if (want ? res.status !== want : !res.ok) assert.fail(`${method} ${path}: ${res.status} ${JSON.stringify(data)}`);
  return data;
}
const login = async (url: string, email: string) => (await call(url, '', 'POST', '/v1/login', { email, password })).token as string;

before(async () => {
  const roles = { sitka_public: 'sitka_public', sitka_admin: 'sitka_admin' };
  await migrate(ownerUrl, roles);
  await migrate(ownerUrl, roles); // must be repeatable
  [owner, publicDb, adminDb] = [connect(ownerUrl), connect(as('sitka_public')), connect(as('sitka_admin'))];
  await sql`TRUNCATE users, organizations, audit_log CASCADE`.execute(owner);
  await createAdmin(owner, 'root@example.com', password, 'acme');
  apps = [await createApp(publicDb, publicControllers), await createApp(adminDb, adminControllers)];
  for (const app of apps) await app.listen(0, '127.0.0.1');
  [pub, adm] = (await Promise.all(apps.map((app) => app.getUrl()))) as [string, string];
});
after(async () => {
  for (const app of apps ?? []) await app.close();
  for (const db of [owner, publicDb, adminDb]) await db?.destroy();
});

test('group access is granted and revoked', async () => {
  const root = await login(adm, 'root@example.com');
  const org = `/v1/organizations/${(await call(adm, root, 'GET', '/v1/me')).organizations[0].id}`;
  const bob = (await call(adm, root, 'POST', `${org}/members`, { email: 'Bob@example.com', password })).id;
  const group = (await call(adm, root, 'POST', `${org}/groups`, { name: 'dev' })).id;
  const net = (await call(adm, root, 'POST', `${org}/networks`, { name: 'office', cidr: '10.7.0.9/24' })).id;
  const token = await login(pub, 'bob@example.com');
  const [join, netmap] = [`/v1/networks/${net}/join`, `/v1/networks/${net}/netmap`];

  await call(pub, token, 'POST', join, { name: 'laptop', public_key: key() }, 404);
  await call(adm, root, 'PUT', `${org}/group-members/${group}/${bob}`);
  await call(adm, root, 'PUT', `${org}/network-groups/${net}/${group}`);

  const k = key();
  const first = await call(pub, token, 'POST', join, { name: 'laptop', public_key: k });
  const again = await call(pub, token, 'POST', join, { name: 'renamed', public_key: k });
  assert.equal(first.ip, '10.7.0.1');
  assert.equal(again.id, first.id);
  const endpoints = `/v1/nodes/${first.id}/endpoints`;
  await call(pub, token, 'PUT', endpoints, { endpoints: ['192.0.2.1:51820', '[2001:db8::1]:51820'] });
  for (const bad of ['example.com:1', '192.0.2.1', '192.0.2.1:70000', '[192.0.2.1]:1', '2001:db8::1:1', '1.1.1.1:1\nx']) {
    await call(pub, token, 'PUT', endpoints, { endpoints: [bad] }, 400);
  }
  const nodes = (await call(pub, token, 'GET', netmap)).nodes;
  assert.deepEqual(nodes.map((n: any) => [n.name, n.endpoints.length]), [['renamed', 2]]);
  assert.equal((await call(pub, token, 'GET', '/v1/networks'))[0].organization, 'acme');

  // Organization owners get no implicit network access.
  const rootClient = await login(pub, 'root@example.com');
  await call(pub, rootClient, 'GET', netmap, undefined, 404);
  const rootId = (await call(adm, root, 'GET', '/v1/me')).id;
  await call(adm, root, 'PUT', `${org}/network-users/${net}/${rootId}`);
  await call(pub, rootClient, 'PUT', endpoints, { endpoints: [] }, 404);
  await call(pub, rootClient, 'POST', join, { name: 'stolen', public_key: k }, 409);

  await call(adm, root, 'DELETE', `${org}/group-members/${group}/${bob}`);
  await call(pub, token, 'GET', netmap, undefined, 404);
  await call(pub, token, 'PUT', endpoints, { endpoints: [] }, 404);
  assert.deepEqual((await call(pub, rootClient, 'GET', netmap)).nodes, []);

  await call(adm, root, 'PUT', `/v1/platform/users/${bob}/disabled`);
  await call(pub, token, 'GET', '/v1/me', undefined, 401);
  const actions = (await call(adm, root, 'GET', `${org}/audit`)).map((e: any) => e.action);
  assert.ok(actions.includes('group-members.remove'));
});

test('organizations are isolated', async () => {
  const root = await login(adm, 'root@example.com');
  const make = async (name: string) => {
    const org = `/v1/organizations/${(await call(adm, root, 'POST', '/v1/platform/organizations', { name })).id}`;
    const email = `admin@${name}.example`;
    const id = (await call(adm, root, 'POST', `${org}/members`, { email, password, role: 'admin' })).id;
    const net = (await call(adm, root, 'POST', `${org}/networks`, { name: 'n', cidr: '10.9.0.0/24' })).id;
    return { org, id, net, token: await login(adm, email) };
  };
  const [a, b] = [await make('aaa'), await make('bbb')];
  await call(adm, a.token, 'GET', `${b.org}/networks`, undefined, 404);
  await call(adm, a.token, 'PUT', `${a.org}/network-users/${b.net}/${a.id}`, undefined, 404); // foreign network
  await call(adm, a.token, 'PUT', `${a.org}/network-users/${a.net}/${b.id}`, undefined, 404); // foreign user
  await call(adm, a.token, 'GET', '/v1/platform/organizations', undefined, 403);
  await call(adm, a.token, 'POST', `${a.org}/members`, { email: 'x@example.com', role: 'admin' }, 403);
  await call(adm, a.token, 'POST', `${a.org}/members`, { email: 'admin@bbb.example', password }, 409);
});

test('public and admin surfaces are separate', async () => {
  const [client, admin] = [await login(pub, 'root@example.com'), await login(adm, 'root@example.com')];
  await call(pub, admin, 'GET', '/v1/me', undefined, 401);
  await call(adm, client, 'GET', '/v1/me', undefined, 401);
  await call(pub, client, 'GET', '/v1/platform/organizations', undefined, 404);
  for (const statement of [
    sql`SELECT 1 FROM admin_sessions`, sql`DELETE FROM networks`, sql`INSERT INTO organizations (name) VALUES ('x')`,
    sql`UPDATE users SET is_platform_admin = true`, sql`INSERT INTO network_users SELECT * FROM network_users`,
  ]) await assert.rejects(statement.execute(publicDb), /permission denied/);
});

test('sign-in and sign-out', async () => {
  await call(pub, '', 'POST', '/v1/login', { email: 'root@example.com', password: 'wrong' }, 401);
  await call(pub, '', 'POST', '/v1/login', { email: 'nobody@example.com', password }, 401);
  await call(pub, '', 'POST', '/v1/login', { email: 1 }, 400);
  await call(pub, '', 'GET', '/v1/me', undefined, 401);
  const token = await login(pub, 'root@example.com');
  await call(pub, token, 'POST', '/v1/logout');
  await call(pub, token, 'GET', '/v1/me', undefined, 401);
});

test('concurrent joins get distinct addresses', async () => {
  const root = await login(adm, 'root@example.com');
  const me = await call(adm, root, 'GET', '/v1/me');
  const org = `/v1/organizations/${me.organizations[0].id}`;
  const net = (await call(adm, root, 'POST', `${org}/networks`, { name: 'small', cidr: '10.8.0.0/28' })).id;
  await call(adm, root, 'PUT', `${org}/network-users/${net}/${me.id}`);
  const token = await login(pub, 'root@example.com');
  const join = (want?: number) => call(pub, token, 'POST', `/v1/networks/${net}/join`, { name: 'd', public_key: key() }, want);
  const ips = (await Promise.all(Array.from({ length: 14 }, () => join()))).map((n) => n.ip);
  assert.equal(new Set(ips).size, 14);
  await join(409); // full
});

test('addresses', () => {
  assert.equal(parseCidr('10.7.3.9/16'), '10.7.0.0/16');
  assert.equal(parseCidr('192.168.1.130/25'), '192.168.1.128/25');
  for (const bad of ['10.0.0.0/31', '10.0.0.0/7', '300.0.0.0/8', '10.0.0/8', '::/64']) assert.equal(parseCidr(bad), undefined);
  assert.equal(freeIp('10.0.0.0/30', ['10.0.0.1']), '10.0.0.2');
  assert.equal(freeIp('10.0.0.0/30', ['10.0.0.1', '10.0.0.2']), undefined);
});
