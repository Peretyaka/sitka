import assert from 'node:assert/strict';
import { test } from 'node:test';
import { sql } from 'kysely';
import { migrate } from '../src/migrate.js';
import { providerPlace, seal, unseal } from '../src/secrets.js';
import { adm, adminLogin, call, key, login, owner, ownerUrl, password, pub, publicDb, setCookie, setup } from './helpers.js';

setup();

const web = async (email: string, secret = password) => {
  const res = await fetch(`${pub}/v1/account/login`, {
    method: 'POST', body: JSON.stringify({ email, password: secret }), headers: { 'content-type': 'application/json' },
  });
  assert.equal(res.status, 200, await res.text());
  return setCookie(res, 'sitka_account');
};

test('people manage their own devices and password', async () => {
  const root = await adminLogin('root@example.com');
  const org = `/v1/organizations/${(await call(adm, root, 'GET', '/v1/me')).organizations[0].id}`;
  const add = async (email: string) => (await call(adm, root, 'POST', `${org}/members`, { email, password })).id as string;
  const net = (await call(adm, root, 'POST', `${org}/networks`, { name: 'own', cidr: '10.50.0.0/24' })).id;
  for (const email of ['ann@example.com', 'ben@example.com']) await call(adm, root, 'PUT', `${org}/network-users/${net}/${await add(email)}`);

  const signIn = async (email: string, name: string) => (await call(pub, '', 'POST', '/v1/login', { email, password, name })).token as string;
  const [laptop, phone, bens] = [await signIn('ann@example.com', 'laptop'), await signIn('ann@example.com', 'phone'), await signIn('ben@example.com', 'ben')];
  const join = (token: string, name: string, public_key = key()) => call(pub, token, 'POST', `/v1/networks/${net}/join`, { name, public_key });
  const laptopKey = key();
  await join(laptop, 'laptop', laptopKey);
  await join(phone, 'phone');
  await join(bens, 'ben');

  const page = await web('ann@example.com');
  assert.deepEqual(await call(pub, page, 'GET', '/v1/account'), { email: 'ann@example.com', has_password: true });
  const devices = async (token = page): Promise<any[]> => call(pub, token, 'GET', '/v1/account/devices');
  assert.deepEqual((await devices()).map((d) => [d.name, d.signed_in, d.networks.length]), [['phone', true, 1], ['laptop', true, 1]]);

  // The page and devices have different rights.
  await call(pub, page, 'GET', '/v1/networks', undefined, 401);
  await call(pub, laptop, 'GET', '/v1/account', undefined, 401);
  const crossSite = await fetch(`${pub}/v1/account`, { headers: { cookie: `sitka_account=${page}`, origin: 'https://evil.example' } });
  assert.equal(crossSite.status, 403);

  // Someone else's device is not there.
  const [foreign] = await devices(await web('ben@example.com'));
  await call(pub, page, 'DELETE', `/v1/account/devices/${foreign.id}`, undefined, 404);
  await call(pub, bens, 'GET', '/v1/me');

  const lost = (await devices()).find((d) => d.name === 'phone');
  await call(pub, page, 'DELETE', `/v1/account/devices/${lost.id}`);
  await call(pub, phone, 'GET', '/v1/me', undefined, 401);
  assert.deepEqual((await devices()).map((d) => d.name), ['laptop']);

  // Signing in again keeps the node; one without a session can still be removed.
  await call(pub, laptop, 'POST', '/v1/logout', {});
  assert.deepEqual((await devices()).map((d) => [d.name, d.signed_in]), [['laptop', false]]);
  await join(await signIn('ann@example.com', 'laptop'), 'laptop', laptopKey);
  assert.deepEqual((await devices()).map((d) => [d.name, d.signed_in]), [['laptop', true]]);

  await call(pub, page, 'PUT', '/v1/account/password', { current: 'wrong', password: 'another-horse' }, 403);
  await call(pub, page, 'PUT', '/v1/account/password', { current: password, password: 'short' }, 400);
  const changed = await fetch(`${pub}/v1/account/password`, {
    method: 'PUT', body: JSON.stringify({ current: password, password: 'another-horse' }),
    headers: { 'content-type': 'application/json', cookie: `sitka_account=${page}` },
  });
  assert.equal(changed.status, 200, await changed.text());
  await call(pub, page, 'GET', '/v1/account', undefined, 401); // replaced by a new session
  const next = setCookie(changed, 'sitka_account');
  const [old] = await devices(next);
  assert.equal(old.signed_in, false); // every device has to sign in again
  await call(pub, next, 'DELETE', `/v1/account/devices/${old.id}`);
  assert.deepEqual(await devices(next), []);
  await call(pub, '', 'POST', '/v1/login', { email: 'ann@example.com', password }, 401);
  await call(pub, await web('ann@example.com', 'another-horse'), 'POST', '/v1/account/logout');
});

test('a new password also ends admin sessions, which the public process cannot see', async () => {
  const root = await adminLogin('root@example.com');
  const page = await web('root@example.com');
  await call(pub, page, 'PUT', '/v1/account/password', { current: password, password: 'another-horse' });
  await call(adm, root, 'GET', '/v1/session', undefined, 401);
  await call(pub, await web('root@example.com', 'another-horse'), 'PUT', '/v1/account/password', { current: 'another-horse', password });
  await assert.rejects(sql`UPDATE users SET email = 'x'`.execute(publicDb), /permission denied/);
  await login('root@example.com');
});

test('secrets are encrypted in the database', async () => {
  const row = await owner.selectFrom('admin_totp').select('secret').executeTakeFirstOrThrow();
  assert.match(row.secret, /^v1:/);

  const { id } = await owner.insertInto('identity_providers').values({
    kind: 'oidc', name: 'old', issuer: 'https://idp.example.com', client_id: 'x', client_secret: `plain:${Buffer.from('пароль').toString('base64')}`,
  }).returning('id').executeTakeFirstOrThrow();
  await migrate(ownerUrl);
  const saved = async () => (await owner.selectFrom('identity_providers').select('client_secret').where('id', '=', id).executeTakeFirstOrThrow()).client_secret;
  const sealed = await saved();
  assert.equal(unseal(sealed, providerPlace(id)).toString(), 'пароль');
  await migrate(ownerUrl);
  assert.equal(await saved(), sealed);

  assert.throws(() => unseal(sealed, providerPlace('another')), /cannot decrypt/);
  assert.throws(() => unseal('plain:eA==', providerPlace(id)), /cannot decrypt/);
  const before = process.env.SECRETS_KEY;
  process.env.SECRETS_KEY = 'x'.repeat(32);
  assert.throws(() => unseal(sealed, providerPlace(id)), /SECRETS_KEY differs/);
  process.env.SECRETS_KEY = 'short';
  assert.throws(() => seal('x', 'y'), /32 characters/);
  process.env.SECRETS_KEY = before;
});
