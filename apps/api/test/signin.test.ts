import assert from 'node:assert/strict';
import { execFile } from 'node:child_process';
import { createHash, createSign, generateKeyPairSync, randomUUID } from 'node:crypto';
import { createServer, type Server } from 'node:http';
import type { AddressInfo } from 'node:net';
import { after, before, test } from 'node:test';
import { promisify } from 'node:util';
import { BaseUrls } from '../src/http.js';
import { clientKey } from '../src/limit.js';
import { recheckSessions } from '../src/recheck.js';
import { base32, totp } from '../src/totp.js';
import { adm, adminLogin, adminPassword, call, code, login, owner, ownerUrl, password, pub, publicDb, setCookie, setup } from './helpers.js';

setup();

/** A provider that speaks just enough OIDC and GitHub to sign `person` in. */
const { publicKey, privateKey } = generateKeyPairSync('rsa', { modulusLength: 2048 });
let person: { sub: string; email: string; email_verified?: boolean; groups?: string[] };
let forgeNonce = false;
let idpDown = false;
let lastScope: string | null;
const refresh = { valid: '', next: 0 }; // a token works once
let idp: Server, issuer: string;
const codes = new Map<string, URLSearchParams>();

before(async () => {
  const b64 = (value: unknown) => Buffer.from(JSON.stringify(value)).toString('base64url');
  const idToken = (nonce?: string) => {
    const now = Math.floor(Date.now() / 1000);
    const input = `${b64({ alg: 'RS256', kid: '1' })}.${b64({ iss: issuer, aud: 'sitka', iat: now, exp: now + 60, nonce, ...person })}`;
    return `${input}.${createSign('RSA-SHA256').update(input).sign(privateKey).toString('base64url')}`;
  };
  idp = createServer(async (req, res) => {
    const url = new URL(req.url!, issuer);
    const send = (body: unknown, status = 200) => { res.writeHead(status, { 'content-type': 'application/json' }).end(JSON.stringify(body)); };
    if (url.pathname === '/.well-known/openid-configuration') {
      return send({ issuer, authorization_endpoint: `${issuer}/auth`, token_endpoint: `${issuer}/token`, jwks_uri: `${issuer}/jwks`, scopes_supported: ['openid', 'offline_access'] });
    }
    if (url.pathname === '/jwks') return send({ keys: [{ ...publicKey.export({ format: 'jwk' }), kid: '1', alg: 'RS256', use: 'sig' }] });
    if (url.pathname === '/api/v3/user') return send({ id: 7 });
    if (url.pathname === '/api/v3/user/emails') return send([{ email: person.email, primary: true, verified: person.email_verified ?? false }]);
    let body = '';
    for await (const chunk of req) body += chunk;
    const form = new URLSearchParams(body);
    if (idpDown) return send({ error: 'temporarily_unavailable' }, 503);
    if (form.get('grant_type') === 'refresh_token') {
      if (form.get('refresh_token') !== refresh.valid) return send({ error: 'invalid_grant' }, 400);
      return send({ access_token: 'a', token_type: 'bearer', id_token: idToken(), refresh_token: refresh.valid = `r${++refresh.next}` });
    }
    const asked = codes.get(form.get('code') ?? '');
    const challenge = createHash('sha256').update(form.get('code_verifier') ?? '').digest('base64url');
    if (!asked || asked.get('code_challenge') !== challenge || asked.get('redirect_uri') !== form.get('redirect_uri')) {
      return send({ error: 'invalid_grant' }, 400);
    }
    if (url.pathname === '/login/oauth/access_token') return send({ access_token: 'a', token_type: 'bearer' });
    lastScope = asked.get('scope');
    const lasting = lastScope?.includes('offline_access') ? { refresh_token: refresh.valid = `r${++refresh.next}` } : {};
    send({ access_token: 'a', token_type: 'bearer', id_token: idToken(forgeNonce ? 'forged' : asked.get('nonce')!), ...lasting });
  });
  await new Promise<void>((resolve) => idp.listen(0, '127.0.0.1', resolve));
  issuer = `http://127.0.0.1:${(idp.address() as AddressInfo).port}`;
});
after(() => { idp.close(); });

/** Goes through SSO like a browser and returns where it lands. */
async function sso(url: string, path: string, provider: string, cookies = true) {
  const start = await fetch(url + path, {
    method: 'POST', body: JSON.stringify({ provider }), headers: { 'content-type': 'application/json' },
  });
  assert.equal(start.status, 200, await start.clone().text());
  const name = url === adm ? 'sitka_sso_admin' : 'sitka_sso_public';
  const asked = new URL((await start.json() as { url: string }).url).searchParams;
  const id = randomUUID();
  codes.set(id, asked);
  const back = await fetch(`${url}/v1/sso/callback?code=${id}&state=${asked.get('state')}`, {
    redirect: 'manual', headers: cookies ? { cookie: `${name}=${setCookie(start, name)}` } : {},
  });
  return { location: back.headers.get('location'), session: setCookie(back, 'sitka_admin'), web: setCookie(back, 'sitka_account') };
}

const device = () => call(pub, '', 'POST', '/v1/device', { name: 'laptop' });
const poll = (secret: string, want?: number) => call(pub, '', 'POST', '/v1/device/token', { secret }, want);

test('a device is approved with a password', async () => {
  const d = await device();
  assert.equal(d.url, `http://app.test/?code=${d.code}`);
  assert.deepEqual(await poll(d.secret), { pending: true });
  assert.equal((await call(pub, '', 'GET', `/v1/device/${d.code.toLowerCase()}`)).name, 'laptop');
  await call(pub, '', 'POST', `/v1/device/${d.code}/approve`, { email: 'root@example.com', password: 'wrong' }, 401);
  assert.deepEqual(await poll(d.secret), { pending: true });
  await call(pub, '', 'POST', `/v1/device/${d.code}/approve`, { email: 'root@example.com', password });
  await call(pub, '', 'POST', `/v1/device/${d.code}/approve`, { email: 'root@example.com', password }, 404); // only once
  const { token } = await poll(d.secret);
  assert.equal((await call(pub, token, 'GET', '/v1/me')).email, 'root@example.com');
  await poll(d.secret, 404); // the session is handed out once
  await poll('x', 404);
  await call(pub, '', 'GET', '/v1/device/BBBB-BBBB', undefined, 404);
});

test('sign-in through providers', async () => {
  const root = await adminLogin('root@example.com');
  const org = `/v1/organizations/${(await call(adm, root, 'GET', '/v1/me')).organizations[0].id}`;
  await call(adm, root, 'POST', `${org}/members`, { email: 'dana@example.com' });
  await call(adm, root, 'POST', `${org}/members`, { email: 'eve@example.com' });
  const base = { client_id: 'sitka', client_secret: 'hush' };
  const add = (body: object, want?: number) => call(adm, root, 'POST', '/v1/platform/providers', { ...base, ...body }, want);
  await add({ kind: 'oidc', name: 'plain', issuer: 'http://idp.example.com' }, 400);
  await add({ kind: 'oidc', name: 'typo', issuer: `${issuer}/nothing` }, 400);
  const { id } = await add({ kind: 'oidc', name: 'Company', issuer: `${issuer}/.well-known/openid-configuration` });
  assert.equal((await call(adm, root, 'GET', '/v1/platform/providers'))[0].issuer, issuer); // stored as the provider spells it
  assert.ok(!JSON.stringify(await call(adm, root, 'GET', '/v1/platform/providers')).includes('hush'));

  const signIn = async (provider = id) => {
    const d = await device();
    const { location } = await sso(pub, `/v1/device/${d.code}/sso`, provider);
    return { location, result: await poll(d.secret) };
  };
  const refused = async (reason: string, provider = id) => {
    const { location, result } = await signIn(provider);
    assert.deepEqual([location, result], [`http://app.test/?error=${reason}`, { pending: true }]);
  };

  person = { sub: 'd1', email: 'dana@example.com', email_verified: false };
  await refused('email'); // anyone could claim this address
  person.email_verified = true;
  forgeNonce = true;
  await refused('provider');
  forgeNonce = false;
  const dana = await signIn();
  assert.equal(dana.location, 'http://app.test/?done=1');
  assert.equal(dana.result.user.email, 'dana@example.com');

  // The provider decides how long a device stays signed in; a password gives 90 days.
  const days = async (token: string) => {
    const { expires_at } = await owner.selectFrom('sessions').select('expires_at')
      .where('token_hash', '=', createHash('sha256').update(token).digest()).executeTakeFirstOrThrow();
    return Math.round((expires_at.getTime() - Date.now()) / (24 * 3600_000));
  };
  assert.equal(await days(dana.result.token), 90);
  for (const session_days of [0, 91, 1.5]) await call(adm, root, 'PATCH', `/v1/platform/providers/${id}`, { session_days }, 400);
  assert.equal((await call(adm, root, 'PATCH', `/v1/platform/providers/${id}`, { session_days: 7 })).session_days, 7);
  assert.equal(await days((await signIn()).result.token), 7);
  assert.equal(await days(await login('root@example.com')), 90);

  person = { sub: 'd1', email: 'eve@example.com', email_verified: true };
  assert.equal((await signIn()).result.user.email, 'dana@example.com'); // the identity decides, not the address
  person = { sub: 'd2', email: 'dana@example.com', email_verified: true };
  await refused('other_identity');
  person = { sub: 'x', email: 'stranger@example.com', email_verified: true };
  await refused('no_account');

  // The same callback serves the account page.
  person = { sub: 'd1', email: 'dana@example.com', email_verified: true };
  const account = await sso(pub, '/v1/account/sso', id);
  assert.equal(account.location, 'http://app.test/account/');
  assert.deepEqual(await call(pub, account.web, 'GET', '/v1/account'), { email: 'dana@example.com', has_password: false });
  person = { sub: 'y', email: 'stranger@example.com', email_verified: true };
  assert.equal((await sso(pub, '/v1/account/sso', id)).location, 'http://app.test/account/?error=no_account');

  // Another browser cannot finish the sign-in: that would sign its owner in as someone else.
  person = { sub: 'd1', email: 'dana@example.com', email_verified: true };
  const d = await device();
  assert.equal((await sso(pub, `/v1/device/${d.code}/sso`, id, false)).location, 'http://app.test/?error=expired');

  const github = (await add({ kind: 'github', name: 'GitHub', issuer })).id;
  person = { sub: '', email: 'eve@example.com', email_verified: true };
  assert.equal((await signIn(github)).result.user.email, 'eve@example.com');

  // The admin panel: members are refused, admins still need the second factor.
  person = { sub: 'd1', email: 'dana@example.com', email_verified: true };
  assert.deepEqual(await sso(adm, '/v1/sso', id), { location: 'http://app.test/?error=not_admin', session: '', web: '' });
  person = { sub: 'r1', email: 'root@example.com', email_verified: true };
  const { session } = await sso(adm, '/v1/sso', id);
  assert.equal((await call(adm, session, 'GET', '/v1/session')).mfa, 'required');
  await call(adm, session, 'GET', '/v1/me', undefined, 403);

  // A provider may serve only the app or only the panel; the other place neither shows nor accepts it.
  const place = (value: string, want?: number) => call(adm, root, 'PATCH', `/v1/platform/providers/${id}`, { place: value }, want);
  const shown = async () => {
    const lists = [(await call(pub, '', 'GET', `/v1/device/${(await device()).code}`)).providers, await call(pub, '', 'GET', '/v1/account/sso'), await call(adm, '', 'GET', '/v1/sso')];
    return lists.map((list) => list.some((p: any) => p.id === id));
  };
  assert.deepEqual(await shown(), [true, true, true]);
  await place('admin');
  assert.deepEqual(await shown(), [false, false, true]);
  await call(pub, '', 'POST', `/v1/device/${(await device()).code}/sso`, { provider: id }, 404);
  await call(pub, '', 'POST', '/v1/account/sso', { provider: id }, 404);
  await place('client');
  assert.deepEqual(await shown(), [true, true, false]);
  await call(adm, '', 'POST', '/v1/sso', { provider: id }, 404);
  await place('nowhere', 400);
  await place('both');

  await call(adm, root, 'PATCH', `/v1/platform/providers/${id}`, { enabled: false });
  const late = await device();
  assert.deepEqual((await call(pub, '', 'GET', `/v1/device/${late.code}`)).providers.map((p: any) => p.name), ['GitHub']);
  await call(pub, '', 'POST', `/v1/device/${late.code}/sso`, { provider: id }, 404);
});

test('a provider is asked again about devices', async () => {
  const root = await adminLogin('root@example.com');
  await owner.deleteFrom('identity_providers').execute();
  const { id } = await call(adm, root, 'POST', '/v1/platform/providers', { kind: 'oidc', name: 'Company', issuer, client_id: 'sitka', client_secret: 'hush' });
  person = { sub: 'r1', email: 'root@example.com', email_verified: true };
  const signIn = async () => {
    const d = await device();
    await sso(pub, `/v1/device/${d.code}/sso`, id);
    return (await poll(d.secret)).token as string;
  };
  const row = (token: string) => owner.selectFrom('sessions').selectAll().where('token_hash', '=', createHash('sha256').update(token).digest()).executeTakeFirst();
  const pass = () => owner.updateTable('sessions').set({ checked_at: new Date(Date.now() - 61 * 60_000) }).execute();

  const unchecked = await signIn(); // off unless asked for
  assert.equal(lastScope, 'openid email profile');
  assert.equal((await row(unchecked))!.refresh_token, null);

  await call(adm, root, 'PATCH', `/v1/platform/providers/${id}`, { recheck: true });
  const token = await signIn();
  assert.equal(lastScope, 'openid email profile offline_access');
  const first = (await row(token))!.refresh_token!;
  assert.ok(first.startsWith('v1:'));

  await recheckSessions(publicDb); // too early
  assert.equal((await row(token))!.refresh_token, first);
  await pass();
  await Promise.all([recheckSessions(publicDb), recheckSessions(publicDb)]); // two replicas use the token once
  const second = (await row(token))!.refresh_token!;
  assert.notEqual(second, first);

  await pass();
  idpDown = true;
  await recheckSessions(publicDb);
  idpDown = false;
  assert.equal((await row(token))!.refresh_token, second); // a failure is not a refusal

  await pass();
  refresh.valid = 'revoked';
  const password_ = await login('root@example.com');
  await recheckSessions(publicDb);
  await call(pub, token, 'GET', '/v1/me', undefined, 401);
  for (const other of [unchecked, password_]) await call(pub, other, 'GET', '/v1/me');
  await sso(pub, '/v1/account/sso', id);
  assert.equal(lastScope, 'openid email profile'); // only devices are checked
});

test('groups at a provider decide about groups, roles and new accounts', async () => {
  const root = await adminLogin('root@example.com');
  await owner.deleteFrom('identity_providers').execute();
  const add = async (name: string) => (await call(adm, root, 'POST', '/v1/platform/providers', { kind: 'oidc', name, issuer, client_id: 'sitka', client_secret: 'hush', recheck: true })).id;
  const [id, second] = [await add('Company'), await add('Second')];
  const org = (await call(adm, root, 'GET', '/v1/me')).organizations[0].id;
  const path = `/v1/organizations/${org}`;
  const group = async (name: string) => (await call(adm, root, 'POST', `${path}/groups`, { name })).id as string;
  const [devs, manual] = [await group('devs'), await group('manual')];
  const rule = (body: object, want?: number) => call(adm, root, 'POST', '/v1/platform/rules', { provider_id: id, organization_id: org, ...body }, want);
  await rule({ external: 'Admins', role: 'owner' }, 400);
  await rule({ external: 'Admins', role: 'admin', group_id: devs }, 400);
  await rule({ external: 'Admins', role: 'admin' });
  await rule({ external: 'Developers', group_id: devs });
  await rule({ external: 'Developers', group_id: devs }, 409);
  await rule({ external: 'Others', group_id: devs, provider_id: second }, 409);
  assert.equal((await call(adm, root, 'GET', '/v1/platform/rules')).length, 2);

  const signIn = async () => {
    const d = await device();
    const { location } = await sso(pub, `/v1/device/${d.code}/sso`, id);
    return { location, ...await poll(d.secret) };
  };
  const state = async (email: string) => {
    const member = (await call(adm, root, 'GET', `${path}/members`)).find((m: any) => m.email === email);
    const groups = (await call(adm, root, 'GET', `${path}/groups`)).filter((g: any) => g.users.includes(member?.id)).map((g: any) => g.name);
    return [member?.role, ...groups];
  };

  // Accounts appear only if that is turned on and a rule names a group of the person.
  person = { sub: 'n1', email: 'New@example.com', email_verified: true, groups: ['Developers'] };
  assert.match((await signIn()).location!, /no_account/);
  await call(adm, root, 'PATCH', `/v1/platform/providers/${id}`, { create_accounts: true });
  person.groups = ['Strangers'];
  assert.match((await signIn()).location!, /no_account/);
  person.groups = ['Developers'];
  const { token, user } = await signIn();
  assert.deepEqual(await state('new@example.com'), ['member', 'devs']);

  // Later the provider changes what rules name, and only that.
  await call(adm, root, 'PUT', `${path}/group-members/${manual}/${user.id}`);
  const recheck = async () => {
    await owner.updateTable('sessions').set({ checked_at: new Date(0) }).execute();
    await recheckSessions(publicDb);
  };
  person.groups = ['Admins'];
  await recheck();
  assert.deepEqual(await state('new@example.com'), ['admin', 'manual']);
  delete person.groups; // no claim: no groups
  await recheck();
  assert.deepEqual(await state('new@example.com'), ['member', 'manual']);
  await call(pub, token, 'GET', '/v1/me');
  assert.ok((await call(adm, root, 'GET', `${path}/audit`)).some((e: any) => e.action === 'sso.group.remove' && e.actor === 'new@example.com'));

  // Owners stay, a disabled account does not come back, and the panel sees a new role at once.
  person = { sub: 'own', email: 'root@example.com', email_verified: true, groups: [] };
  await signIn();
  assert.deepEqual(await state('root@example.com'), ['owner']);
  person = { sub: 'n2', email: 'boss@example.com', email_verified: true, groups: ['Admins'] };
  assert.equal((await sso(adm, '/v1/sso', id)).location, 'http://app.test/');
  await call(adm, root, 'PUT', `/v1/platform/users/${user.id}/disabled`);
  person = { sub: 'n3', email: 'new@example.com', email_verified: true, groups: ['Admins'] };
  assert.match((await signIn()).location!, /no_account/);
});

test('an admin without a password signs in only through a service', async () => {
  const cli = (...args: string[]) => promisify(execFile)(process.execPath, ['dist/src/cli.js', ...args], { env: { ...process.env, DATABASE_URL: ownerUrl } });
  await owner.deleteFrom('identity_providers').execute();
  assert.match((await cli('create-admin', '--sso-only', 'sso@example.com', 'acme')).stdout, /created admin sso@example\.com\n.*no sign-in services/);
  await assert.rejects(cli('create-admin', '--sso-onyl', 'typo@example.com'), /usage/);
  await call(adm, '', 'POST', '/v1/login', { email: 'sso@example.com', password: '' }, 401);

  const root = await adminLogin('root@example.com');
  const { id } = await call(adm, root, 'POST', '/v1/platform/providers', { kind: 'oidc', name: 'Company', issuer, client_id: 'sitka', client_secret: 'hush' });
  person = { sub: 's1', email: 'sso@example.com', email_verified: true };
  const { session } = await sso(adm, '/v1/sso', id);
  await call(adm, session, 'POST', '/v1/mfa/setup');
  await call(adm, session, 'POST', '/v1/mfa/verify', { code: await code('sso@example.com') });
  assert.equal((await call(adm, session, 'GET', '/v1/me')).email, 'sso@example.com');
  const user = (await call(adm, root, 'GET', '/v1/platform/users')).find((u: any) => u.email === 'sso@example.com');
  assert.deepEqual([user.is_platform_admin, user.has_password], [true, false]);
});

test('the admin API requires a second factor', async () => {
  const root = await adminLogin('root@example.com');
  const org = `/v1/organizations/${(await call(adm, root, 'GET', '/v1/me')).organizations[0].id}`;
  const { id } = await call(adm, root, 'POST', `${org}/members`, { email: 'olga@example.com', password, role: 'admin' });
  await call(adm, root, 'POST', `${org}/members`, { email: 'user@example.com', password });
  await call(adm, '', 'POST', '/v1/login', { email: 'user@example.com', password }, 403);

  const first = await adminPassword('olga@example.com');
  assert.equal((await call(adm, first, 'GET', '/v1/session')).mfa, 'setup');
  await call(adm, first, 'GET', `${org}/members`, undefined, 403);
  await call(adm, first, 'POST', '/v1/mfa/verify', { code: '000000' }, 401);
  const { secret, uri } = await call(adm, first, 'POST', '/v1/mfa/setup');
  assert.ok(uri.startsWith('otpauth://totp/Sitka:olga%40example.com?secret=') && uri.includes(secret));
  const used = await code('olga@example.com');
  await call(adm, first, 'POST', '/v1/mfa/verify', { code: used });
  await call(adm, first, 'GET', `${org}/members`);

  const second = await adminPassword('olga@example.com');
  await call(adm, second, 'POST', '/v1/mfa/setup', undefined, 409); // a password alone cannot replace the factor
  await call(adm, second, 'POST', '/v1/mfa/verify', { code: used }, 401); // a code works once
  for (let i = 0; i < 8; i++) await call(adm, second, 'POST', '/v1/mfa/verify', { code: '000000' }, 401);
  await call(adm, second, 'POST', '/v1/mfa/verify', { code: '000000' }, 429);

  await call(adm, first, 'GET', '/v1/platform/users', undefined, 403);
  await call(adm, root, 'DELETE', `/v1/platform/users/${id}/mfa`);
  await call(adm, first, 'GET', `${org}/members`, undefined, 401);
  assert.equal((await call(adm, await adminPassword('olga@example.com'), 'GET', '/v1/session')).mfa, 'setup');

  const foreign = await fetch(`${adm}/v1/me`, { headers: { cookie: `sitka_admin=${root}`, origin: 'http://localhost:5000' } });
  assert.equal(foreign.status, 403);
});

test('roles and platform actions on users', async () => {
  const root = await adminLogin('root@example.com');
  const me = await call(adm, root, 'GET', '/v1/me');
  const org = `/v1/organizations/${me.organizations[0].id}`;
  const { id } = await call(adm, root, 'POST', `${org}/members`, { email: 'zoe@example.com', password });
  await call(adm, root, 'PUT', `${org}/members/${id}/role`, { role: 'admin' });
  await call(adm, root, 'PUT', `${org}/members/${me.id}/role`, { role: 'member' }, 409);
  await call(adm, await adminLogin('zoe@example.com'), 'PUT', `${org}/members/${id}/role`, { role: 'owner' }, 403);

  const token = await login('zoe@example.com');
  await call(adm, root, 'DELETE', `/v1/platform/users/${id}/sessions`);
  await call(pub, token, 'GET', '/v1/me', undefined, 401);
  await call(adm, root, 'PUT', `/v1/platform/users/${id}/password`, { password: 'another-password' });
  await call(pub, '', 'POST', '/v1/login', { email: 'zoe@example.com', password }, 401);
  const zoe = (await call(adm, root, 'GET', '/v1/platform/users')).find((u: any) => u.id === id);
  assert.deepEqual([zoe.has_password, zoe.has_mfa], [true, true]);
  assert.ok((await call(adm, root, 'GET', '/v1/platform/audit')).some((e: any) => e.action === 'user.password_set' && e.actor === 'root@example.com'));
});

test('the address comes from the settings, never from the request', () => {
  const urls = new BaseUrls('http://localhost:8421/, http://10.255.0.1');
  const at = (host: string) => urls.of({ headers: { host } } as any);
  assert.equal(at('10.255.0.1'), 'http://10.255.0.1');
  assert.equal(at('evil.example'), 'http://localhost:8421');
});

test('password guessing is limited', async () => {
  await owner.deleteFrom('attempts').execute();
  const guess = (want: number, pass = 'wrong') => call(pub, '', 'POST', '/v1/login', { email: 'root@example.com', password: pass }, want);
  for (let i = 0; i < 25; i++) await guess(200, password); // successes do not count
  await Promise.all(Array.from({ length: 20 }, () => guess(401)));
  await guess(429);
  await guess(429, password);
  await owner.updateTable('attempts').set({ resets_at: new Date(0) }).execute();
  await guess(200, password);
});

test('codes and address keys', () => {
  const secret = Buffer.from('12345678901234567890'); // RFC 6238 test vectors
  assert.equal(totp(secret, Math.floor(59 / 30)), '287082');
  assert.equal(totp(secret, Math.floor(1111111109 / 30)), '081804');
  assert.equal(base32(secret), 'GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ');
  assert.equal(clientKey('::ffff:192.0.2.1'), 'ip:192.0.2.1');
  assert.equal(clientKey('2001:db8:1:2:3:4:5:6'), clientKey('2001:db8:1:2::9'));
  assert.notEqual(clientKey('2001:db8:1:2::9'), clientKey('2001:db8:1:3::9'));
});
