import assert from 'node:assert/strict';
import { test, type TestContext } from 'node:test';
import { Code, ConnectError, createClient, type Client } from '@connectrpc/connect';
import { createConnectTransport } from '@connectrpc/connect-node';
import { sql } from 'kysely';
import { forgetConnections } from '../src/connections.js';
import { toLabel } from '../src/dns.js';
import { AccessService, type WatchChangesResponse } from '../src/gen/sitka/v1/coordinator_pb.js';
import { freeIp, parseCidr } from '../src/ip.js';
import { adm, adminDb, adminLogin, call, int, key, login, owner, password, pub, publicDb, setup } from './helpers.js';

const accessWith = (secret: string) => createClient(AccessService, createConnectTransport({
  baseUrl: int, httpVersion: '1.1',
  interceptors: [(next) => (req) => { req.header.set('authorization', `Bearer ${secret}`); return next(req); }],
}));
const names = async (networkId: string) => (await access.getNetworkSnapshot({ networkId })).snapshot!.nodes.map((n) => n.name);
const denied = (call: Promise<unknown>, code: Code) => assert.rejects(call, (e) => e instanceof ConnectError && e.code === code);

async function watchChanges(t: TestContext) {
  const abort = new AbortController();
  const stream = access.watchChanges({}, { signal: abort.signal })[Symbol.asyncIterator]();
  const until = async (match: (c: WatchChangesResponse) => boolean) => {
    const timer = setTimeout(() => abort.abort(new Error('no such change')), 5000);
    for (;;) {
      const { value, done } = await stream.next();
      assert.ok(!done, 'the stream ended');
      if (match(value)) break;
    }
    clearTimeout(timer);
  };
  await until((c) => c.all);
  t.after(async () => { abort.abort(); await stream.next().catch(() => {}); });
  return until;
}

let access: Client<typeof AccessService>;
setup(() => { access = accessWith('secret'); });

test('group access is granted and revoked', async (t) => {
  const root = await adminLogin('root@example.com');
  const org = `/v1/organizations/${(await call(adm, root, 'GET', '/v1/me')).organizations[0].id}`;
  const bob = (await call(adm, root, 'POST', `${org}/members`, { email: 'Bob@example.com', password })).id;
  const group = (await call(adm, root, 'POST', `${org}/groups`, { name: 'dev' })).id;
  const net = (await call(adm, root, 'POST', `${org}/networks`, { name: 'office', cidr: '10.7.0.9/24' })).id;
  let token = await login('bob@example.com');
  const join = `/v1/networks/${net}/join`;

  await call(pub, token, 'POST', join, { name: 'laptop', public_key: key() }, 404);
  await call(adm, root, 'PUT', `${org}/group-members/${group}/${bob}`);
  await call(adm, root, 'PUT', `${org}/network-groups/${net}/${group}`);

  const k = key();
  const first = await call(pub, token, 'POST', join, { name: 'laptop', public_key: k });
  const again = await call(pub, token, 'POST', join, { name: 'renamed', public_key: k });
  assert.equal(first.ip, '10.7.0.1');
  assert.equal(again.id, first.id);
  assert.deepEqual(await names(net), ['renamed']);
  const { sessionId, networkId } = await access.authenticate({ token, nodeId: first.id });
  assert.equal(networkId, net);
  assert.equal((await call(pub, token, 'GET', '/v1/networks'))[0].organization, 'acme');

  // Organization owners get no implicit network access.
  const rootClient = await login('root@example.com');
  await call(pub, rootClient, 'POST', join, { name: 'x', public_key: key() }, 404);
  const rootId = (await call(adm, root, 'GET', '/v1/me')).id;
  await call(adm, root, 'PUT', `${org}/network-users/${net}/${rootId}`);
  await call(pub, rootClient, 'POST', join, { name: 'stolen', public_key: k }, 409);

  await denied(access.authenticate({ token: rootClient, nodeId: first.id }), Code.PermissionDenied); // someone else's node

  const until = await watchChanges(t);
  await call(adm, root, 'DELETE', `${org}/group-members/${group}/${bob}`);
  await until((c) => c.networkIds.includes(net));
  await denied(access.authenticate({ token, nodeId: first.id }), Code.PermissionDenied);
  assert.deepEqual(await names(net), []);

  await call(adm, root, 'PUT', `${org}/group-members/${group}/${bob}`);
  await until((c) => c.networkIds.includes(net));
  assert.deepEqual(await names(net), ['renamed']);
  await call(pub, token, 'POST', '/v1/logout');
  await until((c) => c.closedSessionIds.includes(sessionId));
  token = await login('bob@example.com');
  await call(adm, root, 'PUT', `/v1/platform/users/${bob}/disabled`);
  await until((c) => c.networkIds.includes(net));
  assert.deepEqual(await names(net), []);
  await call(pub, token, 'GET', '/v1/me', undefined, 401);
  await denied(access.authenticate({ token, nodeId: first.id }), Code.Unauthenticated);

  await call(adm, root, 'DELETE', `/v1/platform/users/${bob}/disabled`);
  const actions = (await call(adm, root, 'GET', `${org}/audit`)).map((e: any) => e.action);
  assert.ok(actions.includes('group-members.remove'));
});

test('sign-ins and connections are recorded', async () => {
  await owner.deleteFrom('connection_log').execute();
  const root = await adminLogin('root@example.com');
  const org = `/v1/organizations/${(await call(adm, root, 'GET', '/v1/me')).organizations[0].id}`;
  const gil = (await call(adm, root, 'POST', `${org}/members`, { email: 'gil@example.com', password })).id;
  const net = (await call(adm, root, 'POST', `${org}/networks`, { name: 'logged', cidr: '10.44.0.0/24' })).id;
  await call(adm, root, 'PUT', `${org}/network-users/${net}/${gil}`);
  await call(pub, '', 'POST', '/v1/login', { email: 'gil@example.com', password: 'wrong', name: 'tablet' }, 401);
  await call(pub, '', 'POST', '/v1/login', { email: 'nobody@example.com', password }, 401);
  const { token } = await call(pub, '', 'POST', '/v1/login', { email: 'gil@example.com', password, name: 'tablet' });
  const { id: nodeId } = await call(pub, token, 'POST', `/v1/networks/${net}/join`, { name: 'tablet', public_key: key() });
  await access.authenticate({ token, nodeId, address: '198.51.100.9' });
  await access.authenticate({ token, nodeId }); // the coordinator checks again by itself
  await call(adm, root, 'DELETE', `${org}/network-users/${net}/${gil}`);
  for (let i = 0; i < 3; i++) await denied(access.authenticate({ token, nodeId, address: '198.51.100.9' }), Code.PermissionDenied);

  const show = (rows: any[]) => rows.map((e) => [e.event, e.ok, e.who, e.device, e.network, e.address]).reverse();
  const entries = await call(adm, root, 'GET', `${org}/connections`);
  assert.deepEqual(show(entries), [
    ['sign_in', false, 'gil@example.com', 'tablet', null, '127.0.0.1'],
    ['sign_in', true, 'gil@example.com', 'tablet', null, '127.0.0.1'],
    ['connect', true, 'gil@example.com', 'tablet', 'logged', '198.51.100.9'],
    ['connect', false, 'gil@example.com', 'tablet', 'logged', '198.51.100.9'], // once, though the client tries again
  ]);
  assert.equal((await call(adm, root, 'GET', `${org}/connections?before=${entries[1].id}`)).length, 2);
  await call(adm, root, 'GET', `${org}/connections?before=x`, undefined, 400);
  const platform = await call(adm, root, 'GET', '/v1/platform/connections');
  assert.ok(platform.some((e: any) => e.who === 'nobody@example.com') && platform.every((e: any) => e.event === 'sign_in'));
  const other = `/v1/organizations/${(await call(adm, root, 'POST', '/v1/platform/organizations', { name: 'elsewhere' })).id}`;
  assert.ok((await call(adm, root, 'GET', `${other}/connections`)).every((e: any) => e.who === 'root@example.com'));

  await assert.rejects(sql`SELECT 1 FROM connection_log`.execute(publicDb), /permission denied/);
  await owner.updateTable('connection_log').set({ at: new Date(Date.now() - 31 * 24 * 3600_000) }).where('id', '=', entries[0].id).execute();
  await forgetConnections(adminDb, 30);
  assert.equal((await call(adm, root, 'GET', `${org}/connections`)).length, 3);
  await forgetConnections(adminDb, 0);
  assert.equal((await call(adm, root, 'GET', '/v1/platform/connections')).length, 0);
});

test('organizations are isolated', async () => {
  const root = await adminLogin('root@example.com');
  const make = async (name: string) => {
    const org = `/v1/organizations/${(await call(adm, root, 'POST', '/v1/platform/organizations', { name })).id}`;
    const email = `admin@${name}.example`;
    const id = (await call(adm, root, 'POST', `${org}/members`, { email, password, role: 'admin' })).id;
    const net = (await call(adm, root, 'POST', `${org}/networks`, { name: 'n', cidr: '10.9.0.0/24' })).id;
    return { org, id, net, token: await adminLogin(email) };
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
  const [client, admin] = [await login('root@example.com'), await adminLogin('root@example.com')];
  await call(pub, admin, 'GET', '/v1/me', undefined, 401);
  await call(adm, client, 'GET', '/v1/me', undefined, 401);
  await call(pub, client, 'GET', '/v1/platform/organizations', undefined, 404);
  for (const statement of [
    sql`SELECT 1 FROM admin_sessions`, sql`DELETE FROM networks`, sql`INSERT INTO organizations (name) VALUES ('x')`,
    sql`UPDATE users SET is_platform_admin = true`, sql`SELECT 1 FROM admin_totp`, sql`UPDATE identity_providers SET enabled = true`, sql`INSERT INTO network_users SELECT * FROM network_users`,
    sql`INSERT INTO group_members SELECT * FROM group_members`, sql`DELETE FROM provider_rules`,
  ]) await assert.rejects(statement.execute(publicDb), /permission denied/);
});

test('the internal API requires its secret and valid ids', async () => {
  await denied(accessWith('wrong').getNetworkSnapshot({ networkId: 'x' }), Code.Unauthenticated);
  await denied(access.getNetworkSnapshot({ networkId: 'x' }), Code.NotFound);
  await denied(access.authenticate({ token: 'x', nodeId: 'x' }), Code.Unauthenticated);
});

test('sign-in and sign-out', async () => {
  await call(pub, '', 'POST', '/v1/login', { email: 'root@example.com', password: 'wrong' }, 401);
  await call(pub, '', 'POST', '/v1/login', { email: 'nobody@example.com', password }, 401);
  await call(pub, '', 'POST', '/v1/login', { email: 1 }, 400);
  await call(pub, '', 'GET', '/v1/me', undefined, 401);
  const token = await login('root@example.com');
  await call(pub, token, 'POST', '/v1/logout');
  await call(pub, token, 'GET', '/v1/me', undefined, 401);
});

test('a removed device cannot come back with the same key', async () => {
  const root = await adminLogin('root@example.com');
  const me = await call(adm, root, 'GET', '/v1/me');
  const org = `/v1/organizations/${me.organizations[0].id}`;
  const net = (await call(adm, root, 'POST', `${org}/networks`, { name: 'devices', cidr: '10.6.0.0/24' })).id;
  await call(adm, root, 'PUT', `${org}/network-users/${net}/${me.id}`);
  const token = await login('root@example.com');
  const join = (public_key: string, want?: number) => call(pub, token, 'POST', `/v1/networks/${net}/join`, { name: 'laptop', public_key }, want);

  const [lost, kept] = [key(), key()];
  const { id } = await join(lost);
  await call(adm, root, 'DELETE', `${org}/nodes/${id}`);
  await join(lost, 403);
  await join(kept);
  const nodes = async () => (await call(adm, root, 'GET', `${org}/nodes`)).filter((n: any) => n.network_id === net);
  assert.deepEqual((await nodes()).map((n: any) => [n.ip, n.user, n.has_access]), [['10.6.0.1', 'root@example.com', true]]);

  await call(pub, token, 'POST', '/v1/logout', { public_keys: [kept] }); // a device cleans up after itself
  assert.deepEqual(await nodes(), []);
  await call(adm, root, 'DELETE', `${org}/networks/${net}`);
  await call(adm, root, 'DELETE', `${org}/networks/${net}`, undefined, 404);
});

test('servers connect with enrollment keys', async (t) => {
  const root = await adminLogin('root@example.com');
  const me = await call(adm, root, 'GET', '/v1/me');
  const org = `/v1/organizations/${me.organizations[0].id}`;
  const network = async (name: string) => (await call(adm, root, 'POST', `${org}/networks`, { name, cidr: '10.5.0.0/24' })).id;
  const [net, other] = [await network('servers'), await network('other')];
  const create = (body: object) => call(adm, root, 'POST', `${org}/keys`, { network_id: net, ...body });
  const join = (token: string, public_key: string, want?: number, id = net) =>
    call(pub, token, 'POST', `/v1/networks/${id}/join`, { name: 'srv', public_key }, want);

  const once = await create({ name: 'db' });
  assert.deepEqual(await call(pub, once.key, 'GET', '/v1/me'), { email: `key:${me.organizations[0].name}/servers/db` });
  assert.deepEqual((await call(pub, once.key, 'GET', '/v1/networks')).map((n: any) => n.id), [net]);
  const k = key();
  const node = await join(once.key, k);
  await owner.updateTable('enrollment_keys').set({ expires_at: new Date(0) }).execute();
  assert.equal((await join(once.key, k)).id, node.id); // a registered server keeps working
  await join(once.key, key(), 403);
  await join(once.key, key(), 404, other);

  const many = await create({ name: 'ci', reusable: true });
  await join(many.key, k, 409); // someone else's node
  await join(many.key, key());
  await join(many.key, key());
  const single = await create({ name: 'web' });
  await join(single.key, key());
  await join(single.key, key(), 403);

  assert.equal((await access.authenticate({ token: once.key, nodeId: node.id })).networkId, net);
  await denied(access.authenticate({ token: many.key, nodeId: node.id }), Code.PermissionDenied);
  assert.equal((await names(net)).length, 4);
  const listed = await call(adm, root, 'GET', `${org}/keys`);
  assert.ok(!JSON.stringify(listed).includes('ske_') && listed.length === 3);

  const until = await watchChanges(t);
  await call(adm, root, 'DELETE', `${org}/keys/${once.id}`);
  await until((c) => c.networkIds.includes(net));
  assert.equal((await names(net)).length, 3);
  await denied(access.authenticate({ token: once.key, nodeId: node.id }), Code.Unauthenticated);
  await call(adm, once.key, 'GET', '/v1/me', undefined, 401);
});

test('routes, gateways and isolation', async () => {
  const root = await adminLogin('root@example.com');
  const me = await call(adm, root, 'GET', '/v1/me');
  const org = `/v1/organizations/${me.organizations[0].id}`;
  const net = (await call(adm, root, 'POST', `${org}/networks`, { name: 'sites', cidr: '10.4.0.0/24' })).id;
  const enroll = async (name: string) => {
    const { key: token } = await call(adm, root, 'POST', `${org}/keys`, { network_id: net, name });
    return (await call(pub, token, 'POST', `/v1/networks/${net}/join`, { name, public_key: key() })).id;
  };
  const [server, gate] = [await enroll('server'), await enroll('gate')];
  const nodes = async () => (await access.getNetworkSnapshot({ networkId: net })).snapshot!;
  const route = (node_id: string, cidr: string, want?: number) => call(adm, root, 'POST', `${org}/routes`, { node_id, cidr }, want);

  const { id: routeId } = await route(server, '192.168.10.7/24');
  for (const cidr of ['192.168.10.128/25', '10.0.0.0/8']) await route(gate, cidr, 409);
  for (const cidr of ['8.8.8.0/24', '0.0.0.0/0', '172.0.0.0/8']) await route(gate, cidr, 400);
  await route(key(), '192.168.11.0/24', 400);

  const device = (body: object, want?: number) => call(adm, root, 'POST', `${org}/wireguard-devices`, { name: 'router', gateway_id: gate, ...body }, want);
  await device({}, 400);
  for (const endpoint of ['vpn.example.com', 'a b:1', 'x:70000', 'x:1\nPostUp = y']) {
    await call(adm, root, 'PUT', `${org}/nodes/${gate}/gateway`, { endpoint }, 400);
  }
  await call(adm, root, 'PUT', `${org}/nodes/${gate}/gateway`, { endpoint: 'vpn.example.com:51820' });
  const router = await device({});
  assert.equal(router.ip, '10.4.0.3');
  assert.match(router.config, /Endpoint = vpn\.example\.com:51820\nAllowedIPs = 10\.4\.0\.0\/24, 192\.168\.10\.0\/24\n/);
  await route(router.id, '192.168.88.0/24');
  await call(adm, root, 'PUT', `${org}/nodes/${gate}/gateway`, { endpoint: null }, 409);
  await call(adm, root, 'PUT', `${org}/nodes/${router.id}/gateway`, { endpoint: 'x:1' }, 409);
  const own = key();
  assert.ok(!(await device({ name: 'second', public_key: own })).config.includes(own));

  await call(adm, root, 'PATCH', `${org}/networks/${net}`, { isolated: true });
  await call(adm, root, 'PUT', `${org}/nodes/${router.id}/exit`, { exit: true }, 409);
  await call(adm, root, 'PUT', `${org}/nodes/${gate}/exit`, { exit: true });
  assert.deepEqual((await nodes()).nodes.filter((n) => n.exit).map((n) => n.id), [gate]);
  await call(adm, root, 'PUT', `${org}/nodes/${gate}/exit`, { exit: false });
  assert.ok((await nodes()).nodes.every((n) => !n.exit));

  const snapshot = await nodes();
  assert.equal(snapshot.isolated, true);
  assert.deepEqual(snapshot.nodes.map((n) => [n.name, n.routes, n.gatewayNodeId, n.gatewayPort]), [
    ['server', ['192.168.10.0/24'], '', 0], ['gate', [], '', 51820], ['router', ['192.168.88.0/24'], gate, 0], ['second', [], gate, 0],
  ]);
  const record = (name: string, ip: string, want?: number) => call(adm, root, 'POST', `${org}/dns-records`, { network_id: net, name, ip }, want);
  await record('git', '192.168.10.5');
  await record('Git', '10.4.0.1', 409);
  await record('a.b', '10.4.0.1', 400);
  await record('bank', '8.8.8.8', 409);
  // Names in a real domain are apart from those of the network.
  const zone = (await call(adm, root, 'POST', `${org}/dns-zones`, { network_id: net, domain: 'Internal.Example.com.' })).id;
  await call(adm, root, 'POST', `${org}/dns-zones`, { network_id: net, domain: 'internal.example.com' }, 409);
  for (const domain of ['com', 'office.sitka', '10.0.0.1']) await call(adm, root, 'POST', `${org}/dns-zones`, { network_id: net, domain }, 400);
  const inZone = (name: string, ip = '10.4.0.1', want?: number, network_id = net) => call(adm, root, 'POST', `${org}/dns-records`, { network_id, zone_id: zone, name, ip }, want);
  for (const name of ['git', 'a.b', '*', '*.dev', '@']) await inZone(name);
  await inZone('GIT', '10.4.0.2', 409);
  for (const name of ['', 'a..b', 'a.*', '@.a', '**', 'a b', '-a']) await inZone(name, '10.4.0.1', 400);
  await inZone('bank', '8.8.8.8', 409);
  const second = (await call(adm, root, 'POST', `${org}/networks`, { name: 'zoneless', cidr: '10.4.0.0/24' })).id;
  await inZone('x', '10.4.0.1', 404, second);
  assert.deepEqual((await nodes()).zones.map((z) => [z.domain, z.records.map((r) => r.name).sort()]), [['internal.example.com', ['*', '*.dev', '@', 'a.b', 'git']]]);
  assert.equal((await nodes()).records.filter((r) => !r.nodeId).length, 1);
  assert.deepEqual((await call(adm, root, 'GET', `${org}/dns-records`)).map((r: { domain: string | null }) => r.domain).slice(0, 2), [null, 'internal.example.com']);
  await call(adm, root, 'DELETE', `${org}/dns-zones/${zone}`);
  assert.deepEqual((await nodes()).zones, []);
  await call(adm, root, 'DELETE', `${org}/networks/${second}`);

  // A person cannot take a server's name by calling a laptop so.
  await call(adm, root, 'PUT', `${org}/network-users/${net}/${me.id}`);
  const token = await login('root@example.com');
  for (const name of ['git', 'server', 'server']) await call(pub, token, 'POST', `/v1/networks/${net}/join`, { name, public_key: key() });
  const named = await nodes();
  assert.equal(named.dnsName, 'sites');
  assert.deepEqual(named.records.map((r) => r.name), ['git', 'server', 'gate', 'router', 'second', 'git-root', 'server-root', 'server-root-2']);
  await call(adm, root, 'DELETE', `${org}/network-users/${net}/${me.id}`);

  const site = (node_id: string, domain: string, want?: number) => call(adm, root, 'POST', `${org}/domains`, { node_id, domain }, want);
  const { id: siteId } = await site(server, ' *.CRM.example.com. ');
  await site(server, 'bücher.example');
  await site(gate, 'crm.example.com', 409);
  await site(router.id, 'example.org', 409);
  for (const domain of ['com', '10.0.0.1', 'git.office.sitka', 'a b.com', 'https://example.com', '-a.com', '']) await site(gate, domain, 400);
  await site(key(), 'example.org', 400);
  await site(gate, 'example.com');
  const led = async () => (await nodes()).nodes.filter((n) => n.domainsCidr).map((n) => [n.name, n.domains, n.domainsCidr]);
  assert.deepEqual(await led(), [
    ['server', ['crm.example.com', 'xn--bcher-kva.example'], '198.19.128.0/22'], ['gate', ['example.com'], '198.19.132.0/22'],
  ]);
  const sites = await call(adm, root, 'GET', `${org}/domains`);
  assert.deepEqual(sites.map((s: { domain: string; node: string }) => [s.domain, s.node]), [
    ['crm.example.com', 'server'], ['example.com', 'gate'], ['xn--bcher-kva.example', 'server'],
  ]);
  for (const s of sites) if (s.node === 'server') await call(adm, root, 'DELETE', `${org}/domains/${s.id}`);
  await call(adm, root, 'DELETE', `${org}/domains/${siteId}`, undefined, 404);
  assert.deepEqual(await led(), [['gate', ['example.com'], '198.19.132.0/22']]);

  await call(adm, root, 'DELETE', `${org}/routes/${routeId}`);
  await call(adm, root, 'DELETE', `${org}/nodes/${gate}`); // takes its devices and their routes along
  assert.deepEqual((await nodes()).nodes.map((n) => [n.name, n.routes]), [['server', []]]);
});

test('concurrent joins get distinct addresses', async () => {
  const root = await adminLogin('root@example.com');
  const me = await call(adm, root, 'GET', '/v1/me');
  const org = `/v1/organizations/${me.organizations[0].id}`;
  const net = (await call(adm, root, 'POST', `${org}/networks`, { name: 'small', cidr: '10.8.0.0/28' })).id;
  await call(adm, root, 'PUT', `${org}/network-users/${net}/${me.id}`);
  const token = await login('root@example.com');
  const join = (want?: number) => call(pub, token, 'POST', `/v1/networks/${net}/join`, { name: 'd', public_key: key() }, want);
  const ips = (await Promise.all(Array.from({ length: 14 }, () => join()))).map((n) => n.ip);
  assert.equal(new Set(ips).size, 14);
  await join(409); // full
});

test('addresses', () => {
  assert.equal(toLabel('Офіс № 2 – Київ'), 'ofis-no-2-kyiv');
  assert.equal(toLabel('Zoë’s MacBook.local'), 'zoes-macbook-local');
  assert.equal(toLabel('办公室'), '');
  assert.equal(parseCidr('10.7.3.9/16'), '10.7.0.0/16');
  assert.equal(parseCidr('192.168.1.130/25'), '192.168.1.128/25');
  for (const bad of ['10.0.0.0/31', '10.0.0.0/7', '300.0.0.0/8', '10.0.0/8', '::/64']) assert.equal(parseCidr(bad), undefined);
  assert.equal(freeIp('10.0.0.0/30', ['10.0.0.1']), '10.0.0.2');
  assert.equal(freeIp('10.0.0.0/30', ['10.0.0.1', '10.0.0.2']), undefined);
});
