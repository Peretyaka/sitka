import type { Db } from './db.js';

const LETTERS: Record<string, string> = {
  а: 'a', б: 'b', в: 'v', г: 'h', ґ: 'g', д: 'd', е: 'e', є: 'ie', ж: 'zh', з: 'z', и: 'y', і: 'i', ї: 'i', й: 'i', к: 'k', л: 'l',
  м: 'm', н: 'n', о: 'o', п: 'p', р: 'r', с: 's', т: 't', у: 'u', ф: 'f', х: 'kh', ц: 'ts', ч: 'ch', ш: 'sh', щ: 'shch', ь: '',
  ю: 'iu', я: 'ia', ё: 'e', ъ: '', ы: 'y', э: 'e', "'": '', '’': '',
};

/** Turns any name into a DNS label: "Офіс 2" becomes "ofis-2". Empty if nothing is left. */
export const toLabel = (name: string) => [...name.normalize('NFKC').toLowerCase()].map((c) => LETTERS[c] ?? c).join('')
  .normalize('NFKD').replace(/\p{M}/gu, '').replace(/[^a-z0-9]+/g, '-').slice(0, 50).replace(/^-+|-+$/g, '');

export interface NameRecord { name: string; ip: string; nodeId: string }

/**
 * Names of a network, without its domain. People choose the names of their own
 * devices, so those carry the person's name and cannot pass for a server.
 */
export async function networkNames(db: Db, networkId: string): Promise<NameRecord[]> {
  const records = await db.selectFrom('network_records').select(['name', 'ip']).where('network_id', '=', networkId).orderBy('name').execute();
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
