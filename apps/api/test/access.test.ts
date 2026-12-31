import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createClient } from '@connectrpc/connect';
import { createConnectTransport } from '@connectrpc/connect-node';
import { sql } from 'kysely';
import { parsePorts } from '../src/access.js';
import { AccessService } from '../src/gen/sitka/v1/coordinator_pb.js';
import { adm, adminLogin, call, int, key, login, owner, password, pub, setup } from './helpers.js';

setup();

test('ports are read and put in order', () => {
  assert.deepEqual(parsePorts('443'), [[443, 443]]);
  assert.deepEqual(parsePorts(' 8000-8100, 80 ,81, 8050-8200'), [[80, 81], [8000, 8200]]);
  for (const bad of ['', '0', '65536', '9-1', '80,', 'http', '1-2-3']) assert.equal(parsePorts(bad), undefined, bad);
});

test('rules say who reaches what in a network', async () => {
  const access = createClient(AccessService, createConnectTransport({
    baseUrl: int, httpVersion: '1.1', interceptors: [(next) => (req) => { req.header.set('authorization', 'Bearer secret'); return next(req); }],
  }));
  const root = await adminLogin('root@example.com');
  const org = `/v1/organizations/${(await call(adm, root, 'GET', '/v1/me')).organizations[0].id}`;
  const net = (await call(adm, root, 'POST', `${org}/networks`, { name: 'closed', cidr: '10.7.0.0/24' })).id;
  const other = (await call(adm, root, 'POST', `${org}/networks`, { name: 'other', cidr: '10.7.0.0/24', open: true })).id;
  const snapshot = async (id = net) => (await access.getNetworkSnapshot({ networkId: id })).snapshot!;
  const rules = async () => (await snapshot()).rules.map(({ $typeName: _, ports, ...r }) => ({ ...r, ports: ports.map((p) => `${p.first}-${p.last}`).join() }));
  assert.equal((await snapshot()).closed, true);
  assert.equal((await snapshot(other)).closed, false);

  const join = async (email: string, network = net) => {
    const id = (await call(adm, root, 'GET', `${org}/members`)).find((m: { email: string }) => m.email === email)?.id
      ?? (await call(adm, root, 'POST', `${org}/members`, { email, password })).id;
    await call(adm, root, 'PUT', `${org}/network-users/${network}/${id}`);
    return { id, node: (await call(pub, await login(email), 'POST', `/v1/networks/${network}/join`, { name: email.split('@')[0], public_key: key() })).id };
  };
  const [ann, ben] = [await join('ann@example.com'), await join('ben@example.com')];
  const away = await join('ann@example.com', other);
  const group = (await call(adm, root, 'POST', `${org}/groups`, { name: 'devs' })).id;
  const route = (await call(adm, root, 'POST', `${org}/routes`, { node_id: ben.node, cidr: '192.168.1.0/24' })).id;

  const add = (from: object, to: object, rest: object = {}, want?: number) => call(adm, root, 'POST', `${org}/rules`, { network_id: net, from, to, ...rest }, want);
  const everyone = { kind: 'everyone' }, everything = { kind: 'everything' };
  await add({ kind: 'group', id: group }, { kind: 'node', id: ben.node }, { protocol: 'tcp', ports: '8000-8100, 443' });
  await add({ kind: 'group', id: group }, { kind: 'node', id: ben.node }, { protocol: 'tcp', ports: '443,8000-8100' }, 409);
  assert.deepEqual(await rules(), []); // nobody is in the group

  await call(adm, root, 'PUT', `${org}/group-members/${group}/${ann.id}`);
  const base = { fromEveryone: false, fromNodeIds: [ann.node], toEverything: false, toNodeId: ben.node, toRoute: '', toInternet: false, protocol: '', ports: '' };
  assert.deepEqual(await rules(), [{ ...base, protocol: 'tcp', ports: '443-443,8000-8100' }]);
  await call(adm, root, 'DELETE', `${org}/group-members/${group}/${ann.id}`);
  assert.deepEqual(await rules(), []);

  await add({ kind: 'user', id: ann.id }, { kind: 'route', id: route });
  assert.deepEqual(await rules(), [{ ...base, toRoute: '192.168.1.0/24' }]);
  await call(adm, root, 'DELETE', `${org}/routes/${route}`); // the rule must not turn into one about the device
  assert.deepEqual(await rules(), []);

  await add({ kind: 'node', id: ann.node }, { kind: 'internet', id: ben.node });
  assert.deepEqual(await rules(), [{ ...base, toInternet: true }]);
  const { id } = await add(everyone, everything, { protocol: 'icmp' });
  assert.equal((await rules()).length, 2);
  const listed = await call(adm, root, 'GET', `${org}/rules`);
  assert.deepEqual(listed.map((r: { from: string; to: string }) => [r.from, r.to]).sort(), [['ann', 'ben'], ['devs', 'ben'], [null, null]].sort());
  await call(adm, root, 'DELETE', `${org}/rules/${id}`);
  await call(adm, root, 'DELETE', `${org}/rules/${id}`, undefined, 404);

  // Mistakes, and things of another network or organization.
  await add(everyone, everything, { ports: '80' }, 400);
  await add(everyone, everything, { protocol: 'icmp', ports: '80' }, 400);
  await add(everyone, { kind: 'internet', id: ben.node }, { protocol: 'tcp' }, 400);
  await add(everyone, { kind: 'node' }, {}, 400);
  await add({ kind: 'node', id: away.node }, everything, {}, 404);
  await add(everyone, { kind: 'node', id: away.node }, {}, 404);
  const foreign = (await call(adm, root, 'POST', '/v1/platform/organizations', { name: 'elsewhere' })).id;
  await call(adm, root, 'POST', `/v1/organizations/${foreign}/rules`, { network_id: net, from: everyone, to: everything }, 404);
  const outsider = await sql<{ id: string }>`INSERT INTO users (email) VALUES ('out@example.com') RETURNING id`.execute(owner);
  await add({ kind: 'user', id: outsider.rows[0]!.id }, everything, {}, 404);
  await call(adm, root, 'DELETE', `/v1/organizations/${foreign}/rules/${listed[0].id}`, undefined, 404);

  // An open network has no use for its rules but keeps them.
  await call(adm, root, 'PATCH', `${org}/networks/${net}`, { open: true });
  assert.deepEqual([(await snapshot()).closed, (await snapshot()).rules.length], [false, 0]);
  await call(adm, root, 'PATCH', `${org}/networks/${net}`, {}, 400);
  await call(adm, root, 'PATCH', `${org}/networks/${net}`, { open: false });
  assert.equal((await rules()).length, 1);

  // Without access to the network a rule gives nothing.
  await call(adm, root, 'DELETE', `${org}/network-users/${net}/${ann.id}`);
  assert.deepEqual(await rules(), []);
});
