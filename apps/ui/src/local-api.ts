// The local API of the core, see core/internal/daemon. Shared by the desktop and
// phone apps, so nothing here depends on the DOM.
export interface Account { server: string; email: string }
export interface Network extends Account {
  id: string; name: string; organization: string; cidr: string; up: boolean;
  /** The organization has HTTPS for names in .sitka, and whether this device trusts it. */
  authority?: string; trusted?: boolean;
}
export interface Peer {
  name: string; user: string; ip: string; online: boolean; connected: boolean;
  path: string; via?: string; rx: number; tx: number;
}
/** A domain that the network offers to open through one of its devices. */
export interface Site { domain: string; via: string; used: boolean; ready: boolean }
/** A real domain in which the network has names of its own. */
export interface OwnDomain { domain: string; names: string[]; used: boolean }
export interface Status extends Account {
  id: string; network: string; ip: string; local: string; real: string; error?: string; domain?: string; dns: boolean;
  peers: Peer[]; routes: { real: string; local: string; via: string }[];
  domains?: OwnDomain[]; sites: Site[]; shared_sites: string[]; offered_sites: string[];
  shared: string[]; offered: string[]; exits: string[]; exit?: string; exit_ready: boolean;
  /** Only what the rules of the network allow can pass. */
  closed?: boolean;
}
export interface SignIn { server: string; url: string; code: string; secret: string; expires_in: number }

export interface Calls {
  accounts: Account[];
  networks: { networks: Network[] | null; problems: string[] | null };
  status: Status[];
  signin: SignIn;
  'signin-wait': Account;
  enroll: Account;
  logout: null; up: Status; down: null; share: null; unshare: null; use: null; unuse: null; exit: null; trust: null; untrust: null;
}
export interface Request { server?: string; email?: string; network?: string; secret?: string; subnet?: string; device?: string; site?: string }

export interface State { accounts: Account[]; networks: Network[]; problems: string[]; status: Status[] }
export interface Row { network: Network; status?: Status }

export const accountKey = (a: Account) => `${a.server} ${a.email}`;
export const networkKey = (n: Account & { id: string }) => `${accountKey(n)} ${n.id}`;
export const host = (server: string) => server.replace(/^https?:\/\//, '');
export const serverUrl = (typed: string) => { const s = typed.trim(); return s.includes('://') ? s : `https://${s}`; };
export const nobody = (s: Status) => (s.closed ? 'No rule gives you access to devices here yet. Ask the administrator.' : 'No other devices yet.');
export const sentence = (text: string) => text.charAt(0).toUpperCase() + text.slice(1);

/** Networks of the servers, and connected ones whose server does not answer now. */
export function merge({ networks, status }: State): Row[] {
  const byKey = new Map(status.map((s) => [networkKey(s), s]));
  const rows: Row[] = networks.map((n) => ({ network: n, status: byKey.get(networkKey(n)) }));
  const listed = new Set(networks.map(networkKey));
  for (const s of status) {
    if (listed.has(networkKey(s))) continue;
    const [organization = '', name = ''] = s.network.split('/');
    rows.push({ network: { ...s, organization, name, cidr: s.real, up: true }, status: s });
  }
  return rows;
}

/** How a device is connected: the meaning of the colour, and words. */
export function peerState(p: Peer): ['on' | 'relay' | 'off', string] {
  if (p.via) return p.connected ? ['on', `behind ${p.via}`] : ['off', `behind ${p.via}, which is not connected`];
  if (p.connected) return p.path === 'relay' ? ['relay', 'through relay'] : ['on', 'direct'];
  return p.online ? ['relay', 'connecting'] : ['off', 'offline'];
}

/** Devices to choose from for internet access; the chosen one stays even if it is no longer offered. */
export const exitsOf = (s: Status) => (s.exit && !s.exits.includes(s.exit) ? [s.exit, ...s.exits] : s.exits);
