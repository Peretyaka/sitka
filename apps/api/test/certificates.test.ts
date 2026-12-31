import assert from 'node:assert/strict';
import { createPrivateKey, generateKeyPairSync, X509Certificate, type KeyObject } from 'node:crypto';
import { test } from 'node:test';
import { connect as dial, createServer, type TLSSocket } from 'node:tls';
import { newAuthority, siteCertificate, siteKey } from '../src/certificates.js';
import { authorityPlace, unseal } from '../src/secrets.js';
import { adm, adminLogin, call, key, login, owner, password, pub, setup } from './helpers.js';

setup();

const pair = () => generateKeyPairSync('ec', { namedCurve: 'P-256' });
const spki = (k: KeyObject) => k.export({ type: 'spki', format: 'der' }).toString('base64');

/** Opens a site as a program that trusts the authority. Returns the reason if it refuses. */
async function visit(name: string, cert: string, privateKey: KeyObject, ca: string): Promise<string> {
  const server = createServer({ cert, key: privateKey.export({ type: 'pkcs8', format: 'pem' }) });
  await new Promise<void>((resolve) => { server.listen(0, '127.0.0.1', resolve); });
  let socket: TLSSocket | undefined;
  try {
    return await new Promise((resolve) => {
      socket = dial({ port: (server.address() as { port: number }).port, host: '127.0.0.1', servername: name, ca }, () => resolve(''));
      socket.on('error', (e: NodeJS.ErrnoException) => resolve(e.message));
    });
  } finally {
    socket?.destroy();
    server.close();
  }
}

test('an authority vouches only for names in .sitka', async () => {
  const ca = newAuthority(`Ünï "cörp", O=x ${'y'.repeat(80)}`);
  const root = new X509Certificate(ca.certificate);
  assert.ok(root.ca && root.verify(root.publicKey));
  assert.ok(ca.name.length <= 64);
  assert.notEqual(newAuthority('acme').name, newAuthority('acme').name);
  const { publicKey, privateKey } = pair();
  const cert = (names: string[]) => siteCertificate(ca, publicKey, names).pem;
  assert.equal(await visit('git.office.sitka', cert(['git.office.acme.sitka', 'git.office.sitka']), privateKey, ca.certificate), '');
  assert.equal(await visit('example.com', cert(['example.com']), privateKey, ca.certificate), 'permitted subtree violation');
  assert.equal(await visit('git.office.sitka', cert(['git.office.sitka', 'notsitka']), privateKey, ca.certificate), 'permitted subtree violation');
  assert.notEqual(await visit('git.office.sitka', cert(['git.office.sitka']), privateKey, newAuthority('other').certificate), '');

  assert.ok(siteKey(spki(publicKey)));
  assert.equal(siteKey(spki(generateKeyPairSync('ec', { namedCurve: 'P-384' }).publicKey)), undefined);
  assert.equal(siteKey(spki(generateKeyPairSync('rsa', { modulusLength: 1024 }).publicKey)), undefined);
  assert.equal(siteKey('bm90IGEga2V5'), undefined);
});

test('nodes get certificates for their own names', async () => {
  const root = await adminLogin('root@example.com');
  const orgId = (await call(adm, root, 'GET', '/v1/me')).organizations[0].id, org = `/v1/organizations/${orgId}`;
  const post = (path: string, body?: unknown, want?: number) => call(adm, root, 'POST', `${org}/${path}`, body, want);
  const net = (await post('networks', { name: 'office', cidr: '10.7.0.0/24' })).id;
  const { id: ann } = await post('members', { email: 'ann@example.com', password });
  await post('members', { email: 'eve@example.com', password });
  await call(adm, root, 'PUT', `${org}/network-users/${net}/${ann}`);
  const { key: enrollment } = await post('keys', { name: 'servers', network_id: net, reusable: true });
  const join = async (token: string, name: string) => {
    const public_key = key();
    return { public_key, token, ...await call(pub, token, 'POST', `/v1/networks/${net}/join`, { name, public_key }) };
  };
  const git = await join(enrollment, 'git'), wiki = await join(enrollment, 'wiki'), user = await login('ann@example.com');
  const laptop = await join(user, 'laptop');
  await post('dns-records', { network_id: net, name: 'code', ip: git.ip });
  await post('routes', { node_id: git.id, cidr: '192.168.1.0/24' });
  await post('dns-records', { network_id: net, name: 'nas', ip: '192.168.1.5' });

  const { publicKey, privateKey } = pair();
  const ask = (node: { token: string; public_key: string }, want?: number, token = node.token) =>
    call(pub, token, 'POST', `/v1/networks/${net}/certificate`, { public_key: node.public_key, certificate_key: spki(publicKey) }, want);
  assert.equal((await call(pub, enrollment, 'GET', '/v1/networks'))[0].authority, null);
  await ask(git, 409);

  assert.deepEqual(await call(adm, root, 'GET', `${org}/authority`), { authority: null });
  await post('authority');
  await post('authority', undefined, 409);
  const { authority } = await call(adm, root, 'GET', `${org}/authority`);
  assert.deepEqual(Object.keys(authority).sort(), ['certificate', 'created_at', 'expires_at', 'fingerprint', 'name']);
  assert.equal((await call(pub, enrollment, 'GET', '/v1/networks'))[0].authority, authority.certificate);
  const { private_key } = await owner.selectFrom('certificate_authorities').select('private_key').executeTakeFirstOrThrow();
  createPrivateKey({ key: unseal(private_key, authorityPlace(orgId)), format: 'der', type: 'pkcs8' }); // sealed

  const full = (names: string[]) => names.flatMap((n) => [`${n}.office.acme.sitka`, `${n}.office.sitka`]);
  const issued = await ask(git);
  assert.deepEqual(issued.names, full(['git', 'code', 'nas']));
  assert.equal(await visit('nas.office.sitka', issued.certificate, privateKey, authority.certificate), '');
  assert.deepEqual((await ask(wiki)).names, full(['wiki']));
  assert.deepEqual((await ask(laptop)).names, full(['laptop-ann']));
  await ask(git, 404, user); // somebody else's node
  await call(pub, enrollment, 'POST', `/v1/networks/${net}/certificate`, { public_key: git.public_key, certificate_key: 'x' }, 400);

  // People add the authority to a device by hand from the page of their account.
  const get = (token: string, path: string) => fetch(`${pub}/v1/account/authorities${path}`, { headers: { cookie: `sitka_account=${token}` } });
  const web = async (email: string) => {
    const res = await fetch(`${pub}/v1/account/login`, { method: 'POST', body: JSON.stringify({ email, password }), headers: { 'content-type': 'application/json' } });
    return res.headers.getSetCookie()[0]!.split(';')[0]!.split('=')[1]!;
  };
  const [mine, foreign] = [await web('ann@example.com'), await web('eve@example.com')];
  assert.deepEqual(await (await get(mine, '')).json(), [{ id: orgId, organization: 'acme' }]);
  const file = await get(mine, `/${orgId}`);
  assert.equal(await file.text(), authority.certificate);
  assert.match(file.headers.get('content-disposition')!, /filename="sitka-acme-[0-9a-f]{8}\.crt"/);
  assert.deepEqual(await (await get(foreign, '')).json(), []);
  assert.equal((await get(foreign, `/${orgId}`)).status, 404);

  await call(adm, root, 'DELETE', `${org}/authority`);
  await ask(git, 409);
  await call(adm, root, 'DELETE', `${org}/authority`, undefined, 404);
});
