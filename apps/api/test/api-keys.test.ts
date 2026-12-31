import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { test } from 'node:test';
import { sql } from 'kysely';
import type { ZodType } from 'zod';
import { adminControllers } from '../src/admin.js';
import * as answers from '../src/answers.js';
import { openApi } from '../src/openapi.js';
import { adm, adminLogin, call, key, login, owner, password, pub, setup } from './helpers.js';

setup();

/** Calls the API as a script does: with the key and nothing else. */
async function script(token: string, method: string, path: string, body?: unknown) {
  const res = await fetch(adm + path, { method, body: body === undefined ? undefined : JSON.stringify(body), headers: { authorization: `Bearer ${token}`, 'content-type': 'application/json' } });
  return { status: res.status, data: await res.json() as any };
}

test('scripts manage an organization with a key', async () => {
  const root = await adminLogin('root@example.com');
  const me = await call(adm, root, 'GET', '/v1/me');
  const orgId = me.organizations[0].id, org = `/v1/organizations/${orgId}`;
  const make = async (scope: string, rest: object = {}) => (await call(adm, root, 'POST', `${org}/api-keys`, { name: scope, scope, ...rest }));
  const { key: all } = await make('all');
  const { key: read } = await make('read');
  const { key: networks } = await make('networks');
  const { key: people, id: peopleId } = await make('members');
  await call(adm, root, 'POST', `${org}/api-keys`, { name: 'all', scope: 'read' }, 409);
  await call(adm, root, 'POST', `${org}/api-keys`, { name: 'x', scope: 'owner' }, 400);

  /** A key gets an answer of the documented form. */
  const ok = async (method: string, path: string, form: ZodType, body?: unknown, token = all) => {
    const { status, data } = await script(token, method, path, body);
    assert.ok(status < 300, `${method} ${path}: ${status} ${JSON.stringify(data)}`);
    const parsed = form.safeParse(data);
    assert.ok(parsed.success, `${method} ${path}: ${parsed.error?.message} in ${JSON.stringify(data)}`);
    return data;
  };
  const refused = async (token: string, method: string, path: string, body: unknown, want: number) =>
    assert.equal((await script(token, method, path, body)).status, want, `${method} ${path}`);

  assert.equal((await ok('GET', '/v1/api-key', answers.apiKey)).organization.id, orgId);
  const net = (await ok('POST', `${org}/networks`, answers.network, { name: 'office', cidr: '10.7.0.0/24' }, networks)).id;
  const group = (await ok('POST', `${org}/groups`, answers.group, { name: 'devs' }, people)).id;
  const ann = (await ok('POST', `${org}/members`, answers.member, { email: 'ann@example.com', password }, people)).id;
  await ok('PUT', `${org}/group-members/${group}/${ann}`, answers.nothing, undefined, people);
  await ok('PUT', `${org}/network-groups/${net}/${group}`, answers.nothing, undefined, networks);
  await ok('PUT', `${org}/network-users/${net}/${ann}`, answers.nothing);
  await ok('PATCH', `${org}/networks/${net}`, answers.nothing, { isolated: false });
  const laptop = (await call(pub, await login('ann@example.com'), 'POST', `/v1/networks/${net}/join`, { name: 'laptop', public_key: key() })).id;
  const { id: serverKey, key: enrollment } = await ok('POST', `${org}/keys`, answers.serverKey, { name: 'git', network_id: net });
  const server = (await call(pub, enrollment, 'POST', `/v1/networks/${net}/join`, { name: 'git', public_key: key() })).id;
  await ok('PUT', `${org}/nodes/${server}/gateway`, answers.nothing, { endpoint: 'vpn.example.com:51820' });
  await ok('PUT', `${org}/nodes/${server}/exit`, answers.nothing, { exit: true });
  await ok('POST', `${org}/wireguard-devices`, answers.wireguardDevice, { name: 'router', gateway_id: server });
  const route = (await ok('POST', `${org}/routes`, answers.created, { node_id: server, cidr: '192.168.1.0/24' })).id;
  const site = (await ok('POST', `${org}/domains`, answers.created, { node_id: server, domain: 'crm.example.com' })).id;
  const zone = (await ok('POST', `${org}/dns-zones`, answers.created, { network_id: net, domain: 'internal.example.com' })).id;
  const record = (await ok('POST', `${org}/dns-records`, answers.created, { network_id: net, zone_id: zone, name: 'crm', ip: '10.7.0.1' })).id;
  const rule = (await ok('POST', `${org}/rules`, answers.created, { network_id: net, from: { kind: 'group', id: group }, to: { kind: 'route', id: route }, protocol: 'tcp', ports: '443' })).id;

  for (const [path, form] of Object.entries({
    members: answers.members, groups: answers.groups, networks: answers.networks, nodes: answers.nodes, keys: answers.serverKeys, rules: answers.rules,
    routes: answers.routes, domains: answers.sites, 'dns-records': answers.records, 'dns-zones': answers.zones, connections: answers.connections, audit: answers.auditLog,
  })) {
    assert.ok((await ok('GET', `${org}/${path}`, form, undefined, read)).length || path === 'connections', path);
  }
  const [listed] = await ok('GET', `${org}/rules`, answers.rules);
  assert.deepEqual([listed.from_id, listed.to_id], [group, route]);
  assert.equal((await ok('GET', `${org}/audit`, answers.auditLog))[0].actor, 'API key all');

  // Each key does only what it is for.
  await refused(read, 'POST', `${org}/groups`, { name: 'x' }, 403);
  await refused(read, 'DELETE', `${org}/networks/${net}`, undefined, 403);
  await refused(networks, 'POST', `${org}/members`, { email: 'x@example.com' }, 403);
  await refused(networks, 'PUT', `${org}/group-members/${group}/${ann}`, undefined, 403);
  await refused(people, 'PUT', `${org}/network-users/${net}/${ann}`, undefined, 403);
  // No key reaches roles, other keys, the platform, or another organization.
  await refused(all, 'PUT', `${org}/members/${ann}/role`, { role: 'admin' }, 403);
  await refused(all, 'POST', `${org}/members`, { email: 'x@example.com', role: 'admin' }, 403);
  await refused(all, 'DELETE', `${org}/members/${me.id}`, undefined, 404);
  await refused(all, 'GET', `${org}/api-keys`, undefined, 401);
  await refused(all, 'POST', `${org}/api-keys`, { name: 'x', scope: 'all' }, 401);
  await refused(all, 'GET', '/v1/me', undefined, 403);
  await refused(all, 'GET', '/v1/platform/users', undefined, 401);
  const other = (await call(adm, root, 'POST', '/v1/platform/organizations', { name: 'other' })).id;
  await refused(all, 'GET', `/v1/organizations/${other}/networks`, undefined, 404);
  await refused(all, 'POST', `/v1/organizations/${other}/networks`, { name: 'x', cidr: '10.1.0.0/24' }, 404);
  await refused('ska_wrong', 'GET', `${org}/networks`, undefined, 401);
  assert.equal((await fetch(`${pub}/v1/networks`, { headers: { authorization: `Bearer ${all}` } })).status, 401);

  for (const [path, form] of Object.entries({ rules: rule, 'dns-records': record, 'dns-zones': zone, domains: site, routes: route, nodes: laptop, keys: serverKey })) {
    await ok('DELETE', `${org}/${path}/${form}`, answers.nothing);
  }
  for (const link of [`network-groups/${net}/${group}`, `network-users/${net}/${ann}`, `group-members/${group}/${ann}`, `networks/${net}`, `groups/${group}`, `members/${ann}`]) {
    await ok('DELETE', `${org}/${link}`, answers.nothing);
  }

  const keys = await call(adm, root, 'GET', `${org}/api-keys`);
  assert.deepEqual(keys.map((k: { name: string; used_at: string | null }) => [k.name, !!k.used_at]), [['all', true], ['members', true], ['networks', true], ['read', true]]);
  assert.ok(!JSON.stringify(keys).includes('hash'));
  await call(adm, root, 'DELETE', `${org}/api-keys/${peopleId}`);
  await refused(people, 'GET', `${org}/groups`, undefined, 401);
  await sql`UPDATE api_keys SET expires_at = now() WHERE name = 'read'`.execute(owner);
  await refused(read, 'GET', `${org}/groups`, undefined, 401);
});

test('the description of the API is complete and up to date', async () => {
  const document = JSON.parse(JSON.stringify(openApi(adminControllers)));
  assert.deepEqual(await (await fetch(`${adm}/v1/openapi.json`)).json(), document);
  const operations = Object.values(document.paths as Record<string, object>).flatMap((p) => Object.values(p));
  assert.equal(operations.length, 42);
  const body = document.paths['/v1/organizations/{org}/networks'].post.requestBody.content['application/json'].schema;
  assert.deepEqual(body.required, ['name', 'cidr']);
  assert.deepEqual(JSON.parse(await readFile(new URL('../../../../docs/openapi.json', import.meta.url), 'utf8')), document,
    'run: pnpm --filter @sitka/api openapi');
});
