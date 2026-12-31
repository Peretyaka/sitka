import { useEffect, useState } from 'react';
import { Alert, api, useAction } from '@sitka/ui';
import { date, Table } from './common';
import type { SectionProps } from './panel';
import type { Connection } from './types';

const PAGE = 200;

/** Who signed in and connected, from where and when. */
export function Connections({ org }: SectionProps) {
  const [entries, setEntries] = useState<Connection[]>();
  const [more, setMore] = useState(false);
  const { run, busy, error } = useAction();
  const load = (before?: string) => run(async () => {
    const next = await api<Connection[]>('GET', `${org || '/platform'}/connections${before ? `?before=${before}` : ''}`);
    setEntries((old) => (before ? [...old ?? [], ...next] : next));
    setMore(next.length === PAGE);
  });
  useEffect(() => { void load(); }, []);
  return (
    <>
      <p className="muted">
        {org ? 'Sign-ins of members and connections of devices to networks of this organization.' : 'Sign-ins to this server. Connections to networks are in the organizations.'}
      </p>
      <Alert>{error}</Alert>
      {entries && (
        <Table head={['Time', 'Who', 'Device', 'Address', 'What', 'Result']} empty="Nobody has connected yet.">
          {entries.map((e) => (
            <tr key={e.id}>
              <td>{date(e.at)}</td><td>{e.who}</td><td>{e.device}</td><td><code>{e.address}</code></td>
              <td>{e.event === 'connect' ? `Connected to ${e.network}` : 'Signed in'}</td><td>{e.ok ? 'ok' : `refused: ${e.reason}`}</td>
            </tr>
          ))}
        </Table>
      )}
      {more && <button disabled={busy} onClick={() => load(entries!.at(-1)!.id)}>Older</button>}
    </>
  );
}
