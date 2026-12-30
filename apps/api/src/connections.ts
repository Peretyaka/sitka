import { Logger, UnauthorizedException } from '@nestjs/common';
import type { Request } from 'express';
import { sql, type Insertable, type SelectQueryBuilder } from 'kysely';
import { z } from 'zod';
import { checkCredentials, findUser, type credentials } from './auth.js';
import type { Database, Db } from './db.js';

type Entry = Omit<Insertable<Database['connection_log']>, 'address'> & { address?: string };

const log = new Logger('Connections');

/** Records a sign-in or a connection. A failure to do so does not stop people from working. */
export async function record(db: Db, { address, ...entry }: Entry) {
  const row = { ...entry, address: address?.replace(/^::ffff:(?=\d+\.)/, '') || null };
  if (process.env.CONNECTION_LOG_STDOUT !== 'false') console.log(JSON.stringify({ at: new Date().toISOString(), ...row }));
  await db.insertInto('connection_log').values(row).execute()
    .catch((error: Error) => log.error(`cannot record a connection: ${error.message}`));
}

export const signedIn = (db: Db, req: Request, user: { id: string; email: string }, device: string) =>
  record(db, { event: 'sign_in', ok: true, user_id: user.id, who: user.email, device, address: req.ip });

export async function signInRefused(db: Db, req: Request, email: string, device: string, reason: string) {
  const user = await findUser(db, { email });
  await record(db, { event: 'sign_in', ok: false, reason, user_id: user?.id, who: email, device, address: req.ip });
}

/**
 * Checks a password for `device` and records a wrong one. Attempts over the limit are not
 * recorded, or anybody could fill the database.
 */
export async function checkPassword(db: Db, req: Request, input: z.infer<typeof credentials>, device: string) {
  try {
    return await checkCredentials(db, 'public', req, input);
  } catch (error) {
    if (error instanceof UnauthorizedException) await signInRefused(db, req, input.email, device, 'wrong email or password');
    throw error;
  }
}

/** Deletes entries older than CONNECTION_LOG_DAYS. */
export async function forgetConnections(db: Db, days = Number(process.env.CONNECTION_LOG_DAYS || 90)) {
  if (!Number.isInteger(days) || days < 0) throw new Error('CONNECTION_LOG_DAYS must be a whole number of days');
  await db.deleteFrom('connection_log').where('at', '<', sql<Date>`now() - make_interval(days => ${days})`).execute();
}

export const page = z.object({ before: z.string().regex(/^\d{1,18}$/).optional() });

/** A page of the log, the latest first. */
export const listConnections = (
  db: Db, { before }: z.infer<typeof page>,
  scope: <O>(query: SelectQueryBuilder<Database, 'connection_log', O>) => SelectQueryBuilder<Database, 'connection_log', O>,
) => scope(db.selectFrom('connection_log').select(['id', 'at', 'event', 'ok', 'reason', 'who', 'device', 'network', 'address']))
  .$if(before !== undefined, (q) => q.where('id', '<', before!)).orderBy('id', 'desc').limit(200).execute();
