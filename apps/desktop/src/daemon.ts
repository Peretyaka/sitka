import { invoke } from '@tauri-apps/api/core';
import { sentence, type Calls, type Request } from '@sitka/ui/local-api';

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
    throw new DaemonError(kind ?? 'failed', sentence(text));
  }
}

export const openInBrowser = (url: string) => invoke('open_in_browser', { url });

export interface TrayItem { id: string; label: string; up: boolean }
export const setTray = (items: TrayItem[]) => invoke('set_tray', { items });
