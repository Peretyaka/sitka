import { useEffect, useRef, useState, type ReactNode } from 'react';
import { api, useAction } from '@sitka/ui';
import type { LogEntry } from './types';

/** Loads several lists together. `change` runs an edit and loads them again. */
export function useData<T extends Record<string, unknown>>(paths: { [K in keyof T]: string }) {
  const [data, setData] = useState<T>();
  const action = useAction();
  const latest = useRef(0);
  const load = async () => {
    const request = ++latest.current;
    const entries = Object.entries(paths).map(async ([key, path]) => [key, await api('GET', path as string)]);
    const loaded = Object.fromEntries(await Promise.all(entries)) as T;
    if (request === latest.current) setData(loaded); // a slow older answer must not undo an edit
  };
  useEffect(() => { void action.run(load); }, []);
  const change = (method: string, path: string, body?: unknown, onResult?: (result: any) => void) =>
    action.run(async () => {
      const result = await api(method, path, body);
      onResult?.(result);
      await load();
    });
  return { data, change, busy: action.busy, error: action.error };
}

export function Table({ head, children, empty }: { head: string[]; children: ReactNode[]; empty: string }) {
  if (!children.length) return <p className="muted" style={{ marginTop: '1rem' }}>{empty}</p>;
  return (
    <div className="scroll">
      <table>
        <thead><tr>{head.map((h, i) => <th key={i}>{h}</th>)}</tr></thead>
        <tbody>{children}</tbody>
      </table>
    </div>
  );
}

/** A button that asks first. `confirm` says what will happen. */
export function DangerButton({ confirm: text, onClick, children, disabled }: {
  confirm: string; onClick: () => void; children: ReactNode; disabled?: boolean;
}) {
  return <button type="button" className="danger" disabled={disabled} onClick={() => { if (confirm(text)) onClick(); }}>{children}</button>;
}

export interface Option { id: string; label: string }

/** Linked items as chips, with a list of what can be added. */
export function Links({ title, all, linked, onChange, busy }: {
  title: string; all: Option[]; linked: string[]; busy: boolean; onChange: (method: 'PUT' | 'DELETE', id: string) => void;
}) {
  const free = all.filter((o) => !linked.includes(o.id));
  return (
    <div className="chips">
      <span className="muted">{title}</span>
      {all.filter((o) => linked.includes(o.id)).map((o) => (
        <span key={o.id} className="chip">
          {o.label} <button className="link" disabled={busy} aria-label={`Remove ${o.label}`} onClick={() => onChange('DELETE', o.id)}>×</button>
        </span>
      ))}
      {free.length > 0 && (
        <select aria-label={`Add to ${title.toLowerCase()}`} value="" disabled={busy} onChange={(e) => onChange('PUT', e.target.value)}>
          <option value="">Add…</option>
          {free.map((o) => <option key={o.id} value={o.id}>{o.label}</option>)}
        </select>
      )}
    </div>
  );
}

export const date = (value: string) => new Date(value).toLocaleString();

export function Log({ entries }: { entries: LogEntry[] }) {
  return (
    <Table head={['Time', 'Who', 'Action', 'Details']} empty="Nothing has happened yet.">
      {entries.map((e) => (
        <tr key={e.id}><td>{date(e.at)}</td><td>{e.actor ?? 'deleted user'}</td><td>{e.action}</td><td><code>{JSON.stringify(e.details)}</code></td></tr>
      ))}
    </Table>
  );
}
