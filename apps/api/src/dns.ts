import { domainToASCII } from 'node:url';
import type { Db } from './db.js';

const LETTERS: Record<string, string> = {
  а: 'a', б: 'b', в: 'v', г: 'h', ґ: 'g', д: 'd', е: 'e', є: 'ie', ж: 'zh', з: 'z', и: 'y', і: 'i', ї: 'i', й: 'i', к: 'k', л: 'l',
  м: 'm', н: 'n', о: 'o', п: 'p', р: 'r', с: 's', т: 't', у: 'u', ф: 'f', х: 'kh', ц: 'ts', ч: 'ch', ш: 'sh', щ: 'shch', ь: '',
  ю: 'iu', я: 'ia', ё: 'e', ъ: '', ы: 'y', э: 'e', "'": '', '’': '',
};

/** Turns any name into a DNS label: "Офіс 2" becomes "ofis-2". Empty if nothing is left. */
export const toLabel = (name: string) => [...name.normalize('NFKC').toLowerCase()].map((c) => LETTERS[c] ?? c).join('')
  .normalize('NFKD').replace(/\p{M}/gu, '').replace(/[^a-z0-9]+/g, '-').slice(0, 50).replace(/^-+|-+$/g, '');

/** Returns the domain of a site as DNS writes it, or undefined. */
export function toDomain(input: string): string | undefined {
  const domain = domainToASCII(input.trim().replace(/^\*\./, '').replace(/\.$/, '')).toLowerCase();
  const label = '[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?';
  if (domain.length > 253 || !new RegExp(`^(${label}\\.)+${label}$`).test(domain)) return;
  // The last one is an address, the other belongs to our own names.
  if (domain.endsWith('.sitka') || /\.\d+$/.test(domain)) return;
  return domain;
}

/** How many nodes of a network can stand in for sites, see 0009_domains.sql. */
export const DOMAIN_SLOTS = 16;

/** Clients accept only such ranges, see core/internal/inet. */
export const domainsCidr = (slot: number) => `198.19.${128 + slot * 4}.0/22`;

/** Real domains with names that only this network knows. */
export async function networkZones(db: Db, networkId: string) {
  const zones = await db.selectFrom('network_zones').select(['id', 'domain']).where('network_id', '=', networkId).orderBy('domain').execute();
  const records = zones.length ? await db.selectFrom('network_records').select(['zone_id', 'name', 'ip']).where('network_id', '=', networkId)
    .where('zone_id', 'is not', null).orderBy('name').execute() : [];
  return zones.map(({ id, domain }) => ({ domain, records: records.filter((r) => r.zone_id === id).map(({ name, ip }) => ({ name, ip })) }));
}

export interface NameRecord { name: string; ip: string; nodeId: string }

/**
 * Names of a network, without its domain. People choose the names of their own
 * devices, so those carry the person's name and cannot pass for a server.
 */
export async function networkNames(db: Db, networkId: string): Promise<NameRecord[]> {
  const records = await db.selectFrom('network_records').select(['name', 'ip']).where('network_id', '=', networkId).where('zone_id', 'is', null).orderBy('name').execute();
  const nodes = await db.selectFrom('active_nodes').innerJoin('nodes', 'nodes.id', 'active_nodes.id')
    .select(['nodes.id', 'nodes.name', 'nodes.ip', 'user_email']).where('active_nodes.network_id', '=', networkId)
    .orderBy('nodes.created_at').orderBy('nodes.id').execute();
  const names: NameRecord[] = records.map((r) => ({ ...r, nodeId: '' }));
  const taken = new Set(records.map((r) => r.name));
  const servers = nodes.filter((n) => !n.user_email);
  for (const node of [...servers, ...nodes.filter((n) => n.user_email)]) {
    const base = [toLabel(node.name) || 'device', ...(node.user_email ? [toLabel(node.user_email.split('@')[0]!).slice(0, 12)] : [])].filter(Boolean).join('-');
    let name = base;
    for (let i = 2; taken.has(name); i++) name = `${base.slice(0, 58)}-${i}`;
    taken.add(name);
    names.push({ name, ip: node.ip, nodeId: node.id });
  }
  return names;
}
