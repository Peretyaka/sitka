import { Kysely, PostgresDialect, type ColumnType, type Generated } from 'kysely';
import pg from 'pg';

export type Role = 'owner' | 'admin' | 'member';

interface SessionTable { token_hash: Buffer; user_id: string; expires_at: Date }

export interface Database {
  users: {
    id: Generated<string>; email: string; name: string; password_hash: string | null;
    is_platform_admin: Generated<boolean>; disabled_at: Date | null;
  };
  sessions: SessionTable;
  admin_sessions: SessionTable;
  organizations: { id: Generated<string>; name: string };
  organization_members: { organization_id: string; user_id: string; role: Role };
  groups: { id: Generated<string>; organization_id: string; name: string };
  networks: { id: Generated<string>; organization_id: string; name: string; cidr: string };
  group_members: { organization_id: string; group_id: string; user_id: string };
  network_users: { organization_id: string; network_id: string; user_id: string };
  network_groups: { organization_id: string; network_id: string; group_id: string };
  nodes: {
    id: Generated<string>; organization_id: string; network_id: string; user_id: string | null;
    enrollment_key_id: string | null; name: string; public_key: string; ip: string;
    endpoints: Generated<string[]>;
  };
  audit_log: {
    id: Generated<string>; at: Generated<Date>; organization_id: string | null; actor_id: string;
    action: string; details: ColumnType<unknown, string>;
  };
  network_access: { network_id: string; user_id: string };
  active_nodes: { id: string; network_id: string; name: string; user_email: string | null; public_key: string; ip: string; endpoints: string[] };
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
