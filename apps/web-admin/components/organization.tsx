import { useState } from 'react';
import { Alert, Form } from '@sitka/ui';
import { DangerButton, date, Links, Log, Table, useData } from './common';
import type { SectionProps } from './panel';
import type { Device, EnrollmentKey, Group, LogEntry, Member, Network, Role } from './types';

export function Members({ org, me }: SectionProps) {
  const { data, change, busy, error } = useData<{ members: Member[] }>({ members: `${org}/members` });
  const owner = me.organizations.some((o) => org.endsWith(o.id) && o.role === 'owner');
  const editable = (m: Member) => m.id !== me.id && (owner || m.role === 'member');
  return (
    <>
      <Alert>{error}</Alert>
      <Form className="card row" onSubmit={({ password, ...rest }) => change('POST', `${org}/members`, { ...rest, password: password || undefined })}>
        <label>Email<input name="email" type="email" required /></label>
        <label>Name<input name="name" maxLength={100} /></label>
        <label>Password<input name="password" type="password" autoComplete="new-password" minLength={10} placeholder="Empty: only sign-in services" /></label>
        {owner && <label>Role<select name="role"><option value="member">member</option><option value="admin">admin</option></select></label>}
        <button className="primary" disabled={busy}>Add member</button>
      </Form>
      {data && (
        <Table head={['Email', 'Name', 'Role', '']} empty="No members.">
          {data.members.map((m) => (
            <tr key={m.id}>
              <td>{m.email}{m.disabled_at && <span className="muted"> (disabled)</span>}</td>
              <td>{m.name}</td>
              <td>
                {owner && m.id !== me.id ? (
                  <select aria-label={`Role of ${m.email}`} value={m.role} disabled={busy} onChange={(e) => change('PUT', `${org}/members/${m.id}/role`, { role: e.target.value as Role })}>
                    <option>owner</option><option>admin</option><option>member</option>
                  </select>
                ) : m.role}
              </td>
              <td className="actions">
                {editable(m) && m.role !== 'owner' && (
                  <DangerButton disabled={busy} confirm={`Remove ${m.email} from the organization? Their devices will be disconnected.`} onClick={() => change('DELETE', `${org}/members/${m.id}`)}>Remove</DangerButton>
                )}
              </td>
            </tr>
          ))}
        </Table>
      )}
    </>
  );
}

const options = (members: Member[]) => members.map((m) => ({ id: m.id, label: m.email }));

export function Groups({ org }: SectionProps) {
  const { data, change, busy, error } = useData<{ groups: Group[]; members: Member[] }>({ groups: `${org}/groups`, members: `${org}/members` });
  return (
    <>
      <Alert>{error}</Alert>
      <Form className="card row" onSubmit={(values) => change('POST', `${org}/groups`, values)}>
        <label>Name<input name="name" maxLength={100} required /></label>
        <button className="primary" disabled={busy}>Create group</button>
      </Form>
      <div className="list">
        {data?.groups.map((g) => (
          <section key={g.id} className="card">
            <div className="head">
              <h2>{g.name}</h2>
              <DangerButton disabled={busy} confirm={`Delete the group ${g.name}? Its members lose the access it gives.`} onClick={() => change('DELETE', `${org}/groups/${g.id}`)}>Delete</DangerButton>
            </div>
            <Links title="Members" all={options(data.members)} linked={g.users} busy={busy} onChange={(method, id) => change(method, `${org}/group-members/${g.id}/${id}`)} />
          </section>
        ))}
        {data?.groups.length === 0 && <p className="muted">No groups. A group gives several people access to the same networks.</p>}
      </div>
    </>
  );
}

export function Networks({ org }: SectionProps) {
  const { data, change, busy, error } = useData<{ networks: Network[]; groups: Group[]; members: Member[] }>({
    networks: `${org}/networks`, groups: `${org}/groups`, members: `${org}/members`,
  });
  return (
    <>
      <Alert>{error}</Alert>
      <Form className="card row" onSubmit={(values) => change('POST', `${org}/networks`, values)}>
        <label>Name<input name="name" maxLength={100} required /></label>
        <label>Addresses<input name="cidr" placeholder="10.7.0.0/24" required /></label>
        <button className="primary" disabled={busy}>Create network</button>
      </Form>
      <div className="list">
        {data?.networks.map((n) => (
          <section key={n.id} className="card">
            <div className="head">
              <h2>{n.name} <code className="muted">{n.cidr}</code></h2>
              <DangerButton disabled={busy} confirm={`Delete the network ${n.name}? All its devices will be disconnected.`} onClick={() => change('DELETE', `${org}/networks/${n.id}`)}>Delete</DangerButton>
            </div>
            <Links title="Groups" all={data.groups.map((g) => ({ id: g.id, label: g.name }))} linked={n.groups} busy={busy} onChange={(method, id) => change(method, `${org}/network-groups/${n.id}/${id}`)} />
            <Links title="People" all={options(data.members)} linked={n.users} busy={busy} onChange={(method, id) => change(method, `${org}/network-users/${n.id}/${id}`)} />
          </section>
        ))}
        {data?.networks.length === 0 && <p className="muted">No networks yet.</p>}
      </div>
    </>
  );
}

export function Devices({ org }: SectionProps) {
  const { data, change, busy, error } = useData<{ devices: Device[] }>({ devices: `${org}/nodes` });
  return (
    <>
      <p className="muted">
        A removed device is disconnected and cannot return with the same key. Its owner can add it again by signing in anew; to prevent that, remove their access.
      </p>
      <Alert>{error}</Alert>
      {data && (
        <Table head={['Device', 'Network', 'Address', 'Owner', 'Added', '']} empty="No devices.">
          {data.devices.map((d) => (
            <tr key={d.id}>
              <td>{d.name}</td><td>{d.network}</td><td><code>{d.ip}</code></td>
              <td>{d.user ?? `key ${d.key}`}{!d.has_access && <span className="muted"> (no access)</span>}</td><td>{date(d.created_at)}</td>
              <td className="actions">
                <DangerButton disabled={busy} confirm={`Remove ${d.name} from ${d.network}?`} onClick={() => change('DELETE', `${org}/nodes/${d.id}`)}>Remove</DangerButton>
              </td>
            </tr>
          ))}
        </Table>
      )}
    </>
  );
}

export function Keys({ org }: SectionProps) {
  const { data, change, busy, error } = useData<{ keys: EnrollmentKey[]; networks: Network[] }>({ keys: `${org}/keys`, networks: `${org}/networks` });
  const [created, setCreated] = useState('');
  return (
    <>
      <p className="muted">A key connects a server to one network without a person’s account. Keep it secret: the server uses it for as long as it is connected.</p>
      <Alert>{error}</Alert>
      {created && (
        <div className="card" style={{ marginBottom: '1rem' }}>
          <p>Copy the key now, it will not be shown again:</p>
          <p><code>{created}</code></p>
          <button onClick={() => setCreated('')}>Done</button>
        </div>
      )}
      <Form className="card row" onSubmit={({ reusable, days, ...values }) =>
        change('POST', `${org}/keys`, { ...values, days: Number(days), reusable: reusable === 'on' }, (result: { key: string }) => setCreated(result.key))}>
        <label>Name<input name="name" maxLength={100} required /></label>
        <label>Network<select name="network_id" required>{data?.networks.map((n) => <option key={n.id} value={n.id}>{n.name}</option>)}</select></label>
        <label>Accepts new servers, days<input name="days" type="number" min={1} max={365} defaultValue={1} required /></label>
        <label className="check"><input name="reusable" type="checkbox" /> Several servers</label>
        <button className="primary" disabled={busy || !data?.networks.length}>Create key</button>
      </Form>
      {data && (
        <Table head={['Name', 'Network', 'New servers', '']} empty="No keys.">
          {data.keys.map((k) => (
            <tr key={k.id}>
              <td>{k.name}</td><td>{k.network}</td>
              <td>{k.used_at && !k.reusable ? 'no, already used' : new Date(k.expires_at) < new Date() ? 'no, expired' : `until ${date(k.expires_at)}`}</td>
              <td className="actions">
                <DangerButton disabled={busy} confirm={`Delete the key ${k.name}? Servers connected with it will be disconnected.`} onClick={() => change('DELETE', `${org}/keys/${k.id}`)}>Delete</DangerButton>
              </td>
            </tr>
          ))}
        </Table>
      )}
    </>
  );
}

export function OrganizationLog({ org }: SectionProps) {
  const { data, error } = useData<{ log: LogEntry[] }>({ log: `${org}/audit` });
  return <><Alert>{error}</Alert>{data && <Log entries={data.log} />}</>;
}
