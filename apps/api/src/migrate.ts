import { readdir, readFile } from 'node:fs/promises';
import { setTimeout } from 'node:timers/promises';
import pg from 'pg';
import { sealPlain } from './secrets.js';

const DIR = new URL('../../migrations/', import.meta.url);

const files = async () => (await readdir(DIR)).filter((f) => /^\d+_.*\.sql$/.test(f)).sort();

export interface RolePasswords { sitka_public: string; sitka_admin: string }

/**
 * Applies pending migrations and grants in one transaction. With `roles`, also
 * creates the restricted login roles; otherwise they must already exist.
 */
export async function migrate(url: string, roles?: RolePasswords) {
  const client = new pg.Client({ connectionString: url });
  await client.connect();
  try {
    await client.query('BEGIN');
    await client.query('SELECT pg_advisory_xact_lock(5338314)');
    for (const [role, password] of Object.entries(roles ?? {})) {
      const { rows } = await client.query(
        `SELECT format(CASE WHEN EXISTS (SELECT FROM pg_roles WHERE rolname = $1)
           THEN 'ALTER ROLE %I LOGIN PASSWORD %L' ELSE 'CREATE ROLE %I LOGIN PASSWORD %L' END, $1::text, $2::text) AS sql`,
        [role, password]);
      await client.query(rows[0].sql);
    }
    await client.query('CREATE TABLE IF NOT EXISTS schema_migrations (name text PRIMARY KEY)');
    for (const file of await files()) {
      const { rowCount } = await client.query('INSERT INTO schema_migrations VALUES ($1) ON CONFLICT DO NOTHING', [file]);
      if (!rowCount) continue;
      await client.query(await readFile(new URL(file, DIR), 'utf8'));
      console.log(`applied ${file}`);
    }
    await sealPlain((sql, values) => client.query(sql, values));
    await client.query(await readFile(new URL('grants.sql', DIR), 'utf8'));
    await client.query('COMMIT');
  } finally {
    await client.end(); // rolls back an unfinished transaction
  }
}

/** Resolves once `migrate` has applied everything this build needs. Restricted roles may use it. */
export async function migrated(url: string, pause = 2000) {
  const needed = await files();
  for (let last = ''; ; await setTimeout(pause)) {
    const client = new pg.Client({ connectionString: url, connectionTimeoutMillis: 5000 });
    let problem: string;
    try {
      await client.connect();
      const { rows } = await client.query('SELECT name FROM schema_migrations');
      const missing = needed.filter((name) => !rows.some((r) => r.name === name));
      if (missing.length === 0) return;
      problem = `${missing.length} migrations are missing`;
    } catch (error) {
      problem = (error as Error).message; // the database or the role may not exist yet
    } finally {
      await client.end().catch(() => {});
    }
    if (problem !== last) console.log(`waiting for the database: ${problem}`);
    last = problem;
  }
}
