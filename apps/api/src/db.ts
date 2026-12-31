import { Kysely, PostgresDialect, type ColumnType, type Generated } from 'kysely';
import pg from 'pg';
import type { Scope } from './operation.js';

export type Role = 'owner' | 'admin' | 'member';

interface ClientSessionTable extends SessionTable {
  id: Generated<string>; kind: Generated<'device' | 'web'>; name: Generated<string>; created_at: Generated<Date>;
  provider_id: string | null; refresh_token: string | null; checked_at: Generated<Date>;
}
interface SessionTable { token_hash: Buffer; user_id: string; expires_at: Date }
interface StateTable {
  state_hash: Buffer; provider_id: string; verifier: string; nonce: string; user_code: string | null; expires_at: Date;
}
interface AttemptTable { key: string; count: number; resets_at: Date }
export interface ProviderTable {
  id: Generated<string>; kind: 'oidc' | 'github'; name: string; issuer: string; client_id: string; client_secret: string;
  trust_email: Generated<boolean>; enabled: Generated<boolean>; session_days: Generated<number>;
  place: Generated<'client' | 'admin' | 'both'>; recheck: Generated<boolean>;
  create_accounts: Generated<boolean>;
}

export interface AccessRuleTable {
  id: Generated<string>; organization_id: string; network_id: string;
  from_kind: 'everyone' | 'group' | 'user' | 'node'; from_group: string | null; from_user: string | null; from_node: string | null;
  to_kind: 'everything' | 'node' | 'route' | 'internet'; to_node: string | null; to_route: string | null;
  protocol: 'tcp' | 'udp' | 'icmp' | null; ports: string | null;
}

export interface Database {
  users: {
    id: Generated<string>; email: string; name: string; password_hash: string | null;
    is_platform_admin: Generated<boolean>; disabled_at: Date | null;
  };
  sessions: ClientSessionTable;
  admin_sessions: SessionTable & { mfa_at: Date | null };
  sso_states: StateTable;
  admin_sso_states: StateTable;
  attempts: AttemptTable;
  admin_attempts: AttemptTable;
  identity_providers: ProviderTable;
  provider_rules: { id: Generated<string>; provider_id: string; external: string; organization_id: string; role: 'admin' | 'member' | null; group_id: string | null };
  user_identities: { provider_id: string; subject: string; user_id: string };
  device_signins: { secret_hash: Buffer; user_code: string; device_name: string; user_id: string | null; provider_id: string | null; refresh_token: string | null; expires_at: Date };
  admin_totp: { user_id: string; secret: string; confirmed: Generated<boolean>; last_step: Generated<string | number> };
  removed_keys: { network_id: string; public_key: string };
  organizations: { id: Generated<string>; name: string };
  organization_members: { organization_id: string; user_id: string; role: Role };
  groups: { id: Generated<string>; organization_id: string; name: string };
  networks: { id: Generated<string>; organization_id: string; name: string; cidr: string; isolated: Generated<boolean>; open: Generated<boolean> };
  access_rules: AccessRuleTable;
  access_rule_nodes: { rule_id: string; node_id: string };
  network_routes: { id: Generated<string>; network_id: string; node_id: string; cidr: string };
  network_domains: { id: Generated<string>; network_id: string; node_id: string; domain: string };
  network_records: { id: Generated<string>; network_id: string; name: string; ip: string; zone_id: string | null };
  network_zones: { id: Generated<string>; network_id: string; domain: string };
  group_members: { organization_id: string; group_id: string; user_id: string };
  network_users: { organization_id: string; network_id: string; user_id: string };
  network_groups: { organization_id: string; network_id: string; group_id: string };
  enrollment_keys: {
    id: Generated<string>; organization_id: string; network_id: string; name: string; token_hash: Buffer;
    reusable: boolean; expires_at: Date; used_at: Date | null;
  };
  nodes: {
    id: Generated<string>; organization_id: string; network_id: string; user_id: string | null;
    enrollment_key_id: string | null; name: string; public_key: string; ip: string;
    created_at: Generated<Date>; endpoint: string | null; gateway_id: string | null; exit: Generated<boolean>;
    session_id: string | null; domains_slot: number | null;
  };
  api_keys: {
    id: Generated<string>; organization_id: string; name: string; token_hash: Buffer; scope: Scope; created_by: string | null;
    created_at: Generated<Date>; expires_at: Date; used_at: Date | null;
  };
  certificate_authorities: {
    organization_id: string; name: string; certificate: string; private_key: string; created_at: Generated<Date>; expires_at: Date;
  };
  audit_log: {
    id: Generated<string>; at: Generated<Date>; organization_id: string | null; actor_id: string; actor_name: string | null;
    action: string; details: ColumnType<unknown, string>;
  };
  connection_log: {
    id: Generated<string>; at: Generated<Date>; event: 'sign_in' | 'connect'; ok: boolean; reason: string | null; user_id: string | null;
    who: string; device: string; organization_id: string | null; network: string | null; address: string | null;
  };
  network_access: { network_id: string; user_id: string };
  active_nodes: { id: string; network_id: string; name: string; user_email: string | null; public_key: string; ip: string; gateway_id: string | null; endpoint: string | null; exit: boolean; domains_slot: number | null };
}

export type Db = Kysely<Database>;

/** Injection token for the Kysely instance. */
export const DB = Symbol('DB');

export function connect(url: string): Db {
  return new Kysely<Database>({ dialect: new PostgresDialect({ pool: new pg.Pool({ connectionString: url }) }) });
}

export function requireEnv(name: string): string {
  const value = process.env[name];
  if (!value) throw new Error(`${name} is required`);
  return value;
}
