import { HttpException } from '@nestjs/common';
import { sql } from 'kysely';
import type { Db } from './db.js';

/** Which process is asking. Each has its own tables, so one cannot affect the other. */
export type Contour = 'public' | 'admin';

const WINDOW_MS = 15 * 60_000;

/** One counter per IPv4 address or IPv6 /64, which is what one customer usually gets. */
export function clientKey(ip = ''): string {
  const address = ip.replace(/^::ffff:(?=\d+\.)/, '');
  if (!address.includes(':')) return `ip:${address}`;
  const [head = [], tail = []] = address.split('::').map((part) => part.split(':').filter(Boolean));
  const zeros = Array(Math.max(0, 8 - head.length - tail.length)).fill('0');
  return `ip:${[...head, ...zeros, ...tail].slice(0, 4).join(':')}`;
}

/**
 * Runs an action that is limited to a number of failures per 15 minutes. Attempts
 * are counted before the action, so parallel guesses cannot slip through. With
 * `refund` off, successes count too.
 */
export async function limited<T>(
  db: Db, contour: Contour, limits: Record<string, number>, action: () => Promise<T>, refund = true,
): Promise<T> {
  const table = contour === 'admin' ? 'admin_attempts' : 'attempts';
  const now = new Date();
  await sql`DELETE FROM ${sql.table(table)} WHERE key IN
    (SELECT key FROM ${sql.table(table)} WHERE resets_at < ${now} FOR UPDATE SKIP LOCKED)`.execute(db);
  for (const [key, max] of Object.entries(limits)) {
    const { count } = await db.insertInto(table)
      .values({ key, count: 1, resets_at: new Date(now.getTime() + WINDOW_MS) })
      .onConflict((c) => c.column('key').doUpdateSet((eb) => ({ count: eb(`${table}.count`, '+', 1) })))
      .returning('count').executeTakeFirstOrThrow();
    if (count > max) throw new HttpException('too many attempts, try again in 15 minutes', 429);
  }
  const result = await action();
  if (refund) await db.updateTable(table).set((eb) => ({ count: eb('count', '-', 1) }))
    .where('key', 'in', Object.keys(limits)).where('count', '>', 0).execute();
  return result;
}
