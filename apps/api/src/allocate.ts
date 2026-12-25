import { ConflictException } from '@nestjs/common';
import { sql } from 'kysely';
import type { Db } from './db.js';
import { freeIp } from './ip.js';

/** Serialises changes to the addresses and routes of a network until the transaction ends. */
export const lockNetwork = (tx: Db, id: string) =>
  sql`SELECT pg_advisory_xact_lock(hashtextextended(${id}::uuid::text, 0))`.execute(tx);

/** Picks an address. The caller holds the lock. */
export async function allocateIp(tx: Db, network: { id: string; cidr: string }): Promise<string> {
  const nodes = await tx.selectFrom('nodes').select('ip').where('network_id', '=', network.id).execute();
  const ip = freeIp(network.cidr, nodes.map((node) => node.ip));
  if (!ip) throw new ConflictException('network has no free addresses');
  return ip;
}
