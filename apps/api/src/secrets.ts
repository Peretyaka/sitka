import { createCipheriv, createDecipheriv, hkdfSync, randomBytes } from 'node:crypto';
import { requireEnv } from './db.js';

/**
 * Secrets that must be read back, unlike passwords, are stored encrypted with a key
 * that is not in the database. `place` says where a value belongs, so one cannot be
 * moved to another row.
 */
export const providerPlace = (id: string) => `identity_providers/${id}`;
export const signinPlace = (userCode: string) => `device_signins/${userCode}`;
export const sessionPlace = (id: string) => `sessions/${id}`;
export const authorityPlace = (organizationId: string) => `certificate_authorities/${organizationId}`;
export const totpPlace = (userId: string) => `admin_totp/${userId}`;

const VERSION = 'v1:';
const PLAIN = 'plain:';
const [IV, TAG] = [12, 16];

let cached: { from: string; key: Buffer } | undefined;

/** Derives the key; processes call this at start to fail early. */
export function secretsKey(): Buffer {
  const from = requireEnv('SECRETS_KEY');
  if (from.length < 32) throw new Error('SECRETS_KEY must have at least 32 characters');
  if (cached?.from !== from) cached = { from, key: Buffer.from(hkdfSync('sha256', from, '', 'sitka secrets', 32)) };
  return cached.key;
}

export function seal(value: Buffer | string, place: string): string {
  const iv = randomBytes(IV);
  const cipher = createCipheriv('aes-256-gcm', secretsKey(), iv).setAAD(Buffer.from(place));
  const text = Buffer.concat([cipher.update(value), cipher.final()]);
  return VERSION + Buffer.concat([iv, cipher.getAuthTag(), text]).toString('base64');
}

export function unseal(sealed: string, place: string): Buffer {
  const data = Buffer.from(sealed.startsWith(VERSION) ? sealed.slice(VERSION.length) : '', 'base64');
  try {
    const decipher = createDecipheriv('aes-256-gcm', secretsKey(), data.subarray(0, IV), { authTagLength: TAG })
      .setAAD(Buffer.from(place)).setAuthTag(data.subarray(IV, IV + TAG));
    return Buffer.concat([decipher.update(data.subarray(IV + TAG)), decipher.final()]);
  } catch {
    throw new Error(`cannot decrypt ${place}: SECRETS_KEY differs from the one it was saved with`);
  }
}

/** Encrypts what a migration has marked as not encrypted yet. */
export async function sealPlain(query: (sql: string, values?: unknown[]) => Promise<{ rows: any[] }>) {
  for (const [table, id, column, place] of [
    ['identity_providers', 'id', 'client_secret', providerPlace],
    ['admin_totp', 'user_id', 'secret', totpPlace],
  ] as const) {
    const { rows } = await query(`SELECT ${id} AS id, ${column} AS value FROM ${table} WHERE starts_with(${column}, '${PLAIN}')`);
    for (const row of rows) {
      const value = Buffer.from(row.value.slice(PLAIN.length), 'base64');
      await query(`UPDATE ${table} SET ${column} = $1 WHERE ${id} = $2`, [seal(value, place(row.id)), row.id]);
    }
  }
}
