import { invoke } from '@tauri-apps/api/core';

// The local API of sitkad, see core/internal/daemon.
export interface Account { server: string; email: string }
export interface Network extends Account { id: string; name: string; organization: string; cidr: string; up: boolean }
export interface Peer {
  name: string; user: string; ip: string; online: boolean; connected: boolean;
  path: string; via?: string; rx: number; tx: number;
}
export interface Status extends Account {
  id: string; network: string; ip: string; local: string; real: string; error?: string; domain?: string; dns: boolean;
  peers: Peer[]; routes: { real: string; local: string; via: string }[];
  shared: string[]; offered: string[]; exits: string[]; exit?: string; exit_ready: boolean;
}
export interface SignIn { server: string; url: string; code: string; secret: string; expires_in: number }

interface Calls {
  accounts: Account[];
  networks: { networks: Network[] | null; problems: string[] | null };
  status: Status[];
  signin: SignIn;
  'signin-wait': Account;
  enroll: Account;
  logout: null; up: Status; down: null; share: null; unshare: null; exit: null;
}
interface Request { server?: string; email?: string; network?: string; secret?: string; subnet?: string; device?: string }

/** `stopped`: the service does not run. `denied`: this user may not control it. */
export class DaemonError extends Error {
  constructor(readonly kind: 'stopped' | 'denied' | 'failed', message: string) { super(message); }
}

export async function call<K extends keyof Calls>(name: K, request: Request = {}): Promise<Calls[K]> {
  try {
    return await invoke<Calls[K]>('call', { name, request });
  } catch (e) {
    const { kind, message } = e as { kind: DaemonError['kind']; message: string };
    const text = message ?? String(e);
    throw new DaemonError(kind ?? 'failed', text.charAt(0).toUpperCase() + text.slice(1));
  }
}

export const openInBrowser = (url: string) => invoke('open_in_browser', { url });

export interface TrayItem { id: string; label: string; up: boolean }
export const setTray = (items: TrayItem[]) => invoke('set_tray', { items });

export const accountKey = (a: Account) => `${a.server} ${a.email}`;
export const networkKey = (n: Account & { id: string }) => `${accountKey(n)} ${n.id}`;
