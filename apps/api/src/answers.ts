import { z } from 'zod';
import { SCOPES } from './operation.js';

/** What the documented API answers. The tests compare real answers with these. */
const id = z.uuid();
const time = z.iso.datetime();
const list = <T extends z.ZodRawShape>(shape: T) => z.array(z.strictObject(shape));

export const nothing = z.strictObject({});
export const created = z.strictObject({ id });

export const members = list({ id, email: z.string(), name: z.string(), role: z.enum(['owner', 'admin', 'member']), disabled_at: time.nullable() });
export const member = z.strictObject({ id, email: z.string(), role: z.enum(['owner', 'admin', 'member']) });
export const groups = list({ id, name: z.string(), users: z.array(id) });
export const group = z.strictObject({ id, name: z.string() });
export const networks = list({ id, name: z.string(), cidr: z.string(), isolated: z.boolean(), open: z.boolean(), users: z.array(id), groups: z.array(id) });
export const network = z.strictObject({ id, name: z.string(), cidr: z.string(), open: z.boolean() });
export const nodes = list({
  id, name: z.string(), ip: z.ipv4(), created_at: time, network_id: id, network: z.string(),
  user: z.string().nullable().describe('Email of the owner, for a device of a person'), key: z.string().nullable().describe('Name of the server key, for a server'),
  gateway_id: id.nullable().describe('For a plain WireGuard device'), gateway: z.string().nullable(),
  endpoint: z.string().nullable().describe('Public address, for a gateway'), exit: z.boolean(), has_access: z.boolean(), dns_name: z.string().nullable(),
});
export const connections = list({
  id: z.string(), at: time, event: z.enum(['sign_in', 'connect']), ok: z.boolean(), reason: z.string().nullable(), who: z.string(),
  device: z.string(), network: z.string().nullable(), address: z.string().nullable(),
});
export const auditLog = list({ id: z.string(), at: time, actor: z.string().nullable(), action: z.string(), details: z.record(z.string(), z.unknown()) });
export const serverKeys = list({ id, name: z.string(), network_id: id, network: z.string(), reusable: z.boolean(), used_at: time.nullable(), expires_at: time });
export const serverKey = z.strictObject({ id, key: z.string().describe('Shown only once') });
export const rules = list({
  id, network_id: id, network: z.string(), from_kind: z.enum(['everyone', 'group', 'user', 'node']), from_id: id.nullable(), from: z.string().nullable(),
  to_kind: z.enum(['everything', 'node', 'route', 'internet']), to_id: id.nullable(), to: z.string().nullable(),
  protocol: z.enum(['tcp', 'udp', 'icmp']).nullable(), ports: z.string().nullable(),
});
export const routes = list({ id, cidr: z.string(), node_id: id, node: z.string(), network_id: id, network: z.string() });
export const sites = list({ id, domain: z.string(), node_id: id, node: z.string(), network_id: id, network: z.string() });
export const records = list({ id, name: z.string(), ip: z.ipv4(), network_id: id, network: z.string(), zone_id: id.nullable(), domain: z.string().nullable() });
export const zones = list({ id, domain: z.string(), network_id: id, network: z.string() });
export const wireguardDevice = z.strictObject({ id, ip: z.ipv4(), config: z.string().describe('Configuration for WireGuard. The private key in it is shown only once') });
export const apiKey = z.strictObject({
  id, name: z.string(), scope: z.enum(SCOPES), expires_at: time, organization: z.strictObject({ id, name: z.string() }),
});
