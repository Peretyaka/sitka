import { useState } from 'react';
import { Alert, Form } from '@sitka/ui';
import { DangerButton, date, Table, useData } from './common';
import type { SectionProps } from './panel';
import type { ApiKey } from './types';

const SCOPES: Record<ApiKey['scope'], string> = {
  read: 'Only read', networks: 'Networks, rules, devices, routes, names', members: 'Members and groups', all: 'Networks, members and groups',
};

/** Keys with which scripts manage the organization. */
export function ApiKeys({ org }: SectionProps) {
  const { data, change, busy, error } = useData<{ keys: ApiKey[] }>({ keys: `${org}/api-keys` });
  const [created, setCreated] = useState('');
  return (
    <>
      <p className="muted">
        An API key lets a script manage this organization without a password. It does not connect to networks: for that see Server keys. No key can appoint administrators or create other keys. Everything that a key can do is described at <a href="/v1/openapi.json">/v1/openapi.json</a>.
      </p>
      <Alert>{error}</Alert>
      {created && (
        <div className="card" style={{ marginBottom: '1rem' }}>
          <p>Copy the key now, it will not be shown again:</p>
          <p><code>{created}</code></p>
          <button onClick={() => setCreated('')}>Done</button>
        </div>
      )}
      <Form className="card row" onSubmit={({ days, ...values }) =>
        change('POST', `${org}/api-keys`, { ...values, days: Number(days) }, (result: { key: string }) => setCreated(result.key))}>
        <label>Name<input name="name" maxLength={100} placeholder="terraform" required /></label>
        <label>May change<select name="scope">{Object.entries(SCOPES).map(([scope, label]) => <option key={scope} value={scope}>{label}</option>)}</select></label>
        <label>Works for, days<input name="days" type="number" min={1} max={365} defaultValue={90} required /></label>
        <button className="primary" disabled={busy}>Create key</button>
      </Form>
      {data && (
        <Table head={['Name', 'May change', 'Created by', 'Last used', 'Works until', '']} empty="No API keys.">
          {data.keys.map((k) => (
            <tr key={k.id}>
              <td>{k.name}</td><td>{SCOPES[k.scope]}</td><td>{k.created_by ?? 'deleted user'}</td><td>{k.used_at ? date(k.used_at) : 'never'}</td>
              <td>{new Date(k.expires_at) < new Date() ? 'expired' : date(k.expires_at)}</td>
              <td className="actions"><DangerButton disabled={busy} confirm={`Delete the key ${k.name}? Scripts that use it will stop working.`} onClick={() => change('DELETE', `${org}/api-keys/${k.id}`)}>Delete</DangerButton></td>
            </tr>
          ))}
        </Table>
      )}
    </>
  );
}
