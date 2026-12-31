import { useState } from 'react';
import { Alert, Form } from '@sitka/ui';
import { DangerButton, date, Links, Log, Table, useData } from './common';
import type { SectionProps } from './panel';
import type { Authority, Device, EnrollmentKey, Group, DnsRecord, DnsZone, LogEntry, Member, Network, Role, Route, Site } from './types';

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
      <Form className="card row" onSubmit={({ access, ...values }) => change('POST', `${org}/networks`, { ...values, open: access === 'open' })}>
        <label>Name<input name="name" maxLength={100} required /></label>
        <label>Addresses<input name="cidr" placeholder="10.7.0.0/24" required /></label>
        <label>Access inside
          <select name="access"><option value="rules">By rules</option><option value="open">Full: everybody reaches everything</option></select>
        </label>
        <button className="primary" disabled={busy}>Create network</button>
      </Form>
      <div className="list">
        {data?.networks.map((n) => (
          <section key={n.id} className="card">
            <div className="head">
              <h2>{n.name} <code className="muted">{n.cidr}</code></h2>
              <DangerButton disabled={busy} confirm={`Delete the network ${n.name}? All its devices will be disconnected.`} onClick={() => change('DELETE', `${org}/networks/${n.id}`)}>Delete</DangerButton>
            </div>
            <p className="muted">
              {n.open ? 'Everybody here reaches everything' : <>Only what <a href={`#${org.split('/').at(-1)}/Rules`}>rules</a> allow can pass</>}
            </p>
            <Links title="Groups" all={data.groups.map((g) => ({ id: g.id, label: g.name }))} linked={n.groups} busy={busy} onChange={(method, id) => change(method, `${org}/network-groups/${n.id}/${id}`)} />
            <label className="check" style={{ marginTop: '.6rem' }}>
              <input type="checkbox" checked={n.isolated} disabled={busy} onChange={(e) => change('PATCH', `${org}/networks/${n.id}`, { isolated: e.target.checked })} />
              People see only servers and routers, not each other
            </label>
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
        <Table head={['Device', 'DNS name', 'Network', 'Address', 'Owner', 'Added', '']} empty="No devices.">
          {data.devices.map((d) => (
            <tr key={d.id}>
              <td>{d.name}</td><td>{d.dns_name}</td><td>{d.network}</td><td><code>{d.ip}</code></td>
              <td>{d.user ?? (d.gateway ? `WireGuard through ${d.gateway}` : `key ${d.key}`)}{!d.has_access && <span className="muted"> (no access)</span>}</td><td>{date(d.created_at)}</td>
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

const nodeOption = (d: Device) => <option key={d.id} value={d.id}>{d.network} / {d.name}</option>;

export function Routes({ org }: SectionProps) {
  const { data, change, busy, error } = useData<{ routes: Route[]; sites: Site[]; devices: Device[] }>({ routes: `${org}/routes`, sites: `${org}/domains`, devices: `${org}/nodes` });
  const own = data?.devices.filter((d) => !d.gateway) ?? [];
  return (
    <>
      <p className="muted">
        A route opens a subnet next to a device to everyone in its network. On a server with Sitka also run <code>sitka share NETWORK SUBNET</code>; a router needs nothing more.
      </p>
      <Alert>{error}</Alert>
      <Form className="card row" onSubmit={(values) => change('POST', `${org}/routes`, values)}>
        <label>Subnet<input name="cidr" placeholder="192.168.10.0/24" required /></label>
        <label>Through<select name="node_id" required>{data?.devices.map(nodeOption)}</select></label>
        <button className="primary" disabled={busy || !data?.devices.length}>Add route</button>
      </Form>
      {data && (
        <Table head={['Subnet', 'Network', 'Through', '']} empty="No routes. Networks reach only their own devices.">
          {data.routes.map((r) => (
            <tr key={r.id}>
              <td><code>{r.cidr}</code></td><td>{r.network}</td><td>{r.node}</td>
              <td className="actions"><DangerButton disabled={busy} confirm={`Remove the route to ${r.cidr}?`} onClick={() => change('DELETE', `${org}/routes/${r.id}`)}>Remove</DangerButton></td>
            </tr>
          ))}
        </Table>
      )}
      <h2 style={{ marginTop: '1.5rem' }}>Sites</h2>
      <p className="muted">
        A site, with everything below its domain, can open through a device, for example if it lets in only the address of the office. Allow it on the device too: <code>sitka share NETWORK SITE</code>. Each person turns it on in the app. Other sites open as before.
      </p>
      <Form className="card row" onSubmit={(values) => change('POST', `${org}/domains`, values)}>
        <label>Site<input name="domain" placeholder="crm.example.com" required /></label>
        <label>Through<select name="node_id" required>{own.map(nodeOption)}</select></label>
        <button className="primary" disabled={busy || !own.length}>Add site</button>
      </Form>
      {data && (
        <Table head={['Site', 'Network', 'Through', '']} empty="No sites. They open directly.">
          {data.sites.map((s) => (
            <tr key={s.id}>
              <td>{s.domain}</td><td>{s.network}</td><td>{s.node}</td>
              <td className="actions"><DangerButton disabled={busy} confirm={`Remove ${s.domain}? It will open directly.`} onClick={() => change('DELETE', `${org}/domains/${s.id}`)}>Remove</DangerButton></td>
            </tr>
          ))}
        </Table>
      )}
      <h2 style={{ marginTop: '1.5rem' }}>Internet access</h2>
      <p className="muted">
        People can send all their internet traffic through these devices: <code>sitka exit NETWORK DEVICE</code>. Allow it on the device too: <code>sitka share NETWORK internet</code>. Websites will see its address.
      </p>
      <Form className="card row" onSubmit={({ id }) => change('PUT', `${org}/nodes/${id}/exit`, { exit: true })}>
        <label>Device<select name="id" required>{own.filter((d) => !d.exit).map(nodeOption)}</select></label>
        <button className="primary" disabled={busy || own.every((d) => d.exit)}>Allow</button>
      </Form>
      {data && (
        <Table head={['Device', 'Network', 'Owner', '']} empty="No device gives internet access.">
          {own.filter((d) => d.exit).map((d) => (
            <tr key={d.id}>
              <td>{d.name}</td><td>{d.network}</td><td>{d.user ?? `key ${d.key}`}</td>
              <td className="actions"><DangerButton disabled={busy} confirm={`Stop internet access through ${d.name}? People who use it stay offline until they turn it off.`} onClick={() => change('PUT', `${org}/nodes/${d.id}/exit`, { exit: false })}>Stop</DangerButton></td>
            </tr>
          ))}
        </Table>
      )}
    </>
  );
}

export function Names({ org }: SectionProps) {
  const { data, change, busy, error } = useData<{ records: DnsRecord[]; zones: DnsZone[]; networks: Network[] }>({
    records: `${org}/dns-records`, zones: `${org}/dns-zones`, networks: `${org}/networks`,
  });
  const full = (r: DnsRecord) => (r.domain ? (r.name === '@' ? r.domain : `${r.name}.${r.domain}`) : r.name);
  return (
    <>
      <p className="muted">
        In a network called “office” the name <code>git</code> works as <code>git.office</code>. If a person’s other networks have the same name, or the network is called like a real domain, such as “dev”, the full name works: <code>git.dev.acme.sitka</code>, where “acme” is the organization. Devices have names already, see Devices; add others here, such as hosts behind a route.
      </p>
      <Alert>{error}</Alert>
      <Form className="card row" onSubmit={({ place, ...values }) => {
        const zone = data?.zones.find((z) => z.id === place);
        return change('POST', `${org}/dns-records`, { ...values, network_id: zone?.network_id ?? place, zone_id: zone?.id ?? null });
      }}>
        <label>Name<input name="name" placeholder="git" required /></label>
        <label>In
          <select name="place" required>
            {data?.networks.map((n) => <option key={n.id} value={n.id}>{n.name}</option>)}
            {data?.zones.map((z) => <option key={z.id} value={z.id}>{z.domain} ({z.network})</option>)}
          </select>
        </label>
        <label>Address<input name="ip" placeholder="192.168.10.5" required /></label>
        <button className="primary" disabled={busy || !data?.networks.length}>Add name</button>
      </Form>
      {data && (
        <Table head={['Name', 'Network', 'Address', '']} empty="No names added.">
          {data.records.map((r) => (
            <tr key={r.id}>
              <td>{full(r)}</td><td>{r.network}</td><td><code>{r.ip}</code></td>
              <td className="actions"><DangerButton disabled={busy} confirm={`Remove the name ${full(r)}?`} onClick={() => change('DELETE', `${org}/dns-records/${r.id}`)}>Remove</DangerButton></td>
            </tr>
          ))}
        </Table>
      )}
      <h2 style={{ marginTop: '2rem' }}>Own domains</h2>
      <p className="muted">
        A network can also have names in a real domain of yours, such as <code>crm.internal.example.com</code>, without publishing them. Each person has to turn the domain on in the app. Only names added here change; all others in the domain work as usual. In such a domain <code>*</code> stands for all names, and <code>@</code> for the domain itself.
      </p>
      <Form className="card row" onSubmit={(values) => change('POST', `${org}/dns-zones`, values)}>
        <label>Domain<input name="domain" placeholder="internal.example.com" required /></label>
        <label>Network<select name="network_id" required>{data?.networks.map((n) => <option key={n.id} value={n.id}>{n.name}</option>)}</select></label>
        <button className="primary" disabled={busy || !data?.networks.length}>Add domain</button>
      </Form>
      {data && (
        <Table head={['Domain', 'Network', '']} empty="No own domains.">
          {data.zones.map((z) => (
            <tr key={z.id}>
              <td>{z.domain}</td><td>{z.network}</td>
              <td className="actions"><DangerButton disabled={busy} confirm={`Remove ${z.domain} and its names from ${z.network}?`} onClick={() => change('DELETE', `${org}/dns-zones/${z.id}`)}>Remove</DangerButton></td>
            </tr>
          ))}
        </Table>
      )}
      <Https org={org} />
    </>
  );
}

/** The certificate authority of the organization. */
function Https({ org }: { org: string }) {
  const { data, change, busy, error } = useData<{ https: { authority: Authority | null } }>({ https: `${org}/authority` });
  const authority = data?.https.authority;
  return (
    <>
      <h2 style={{ marginTop: '2rem' }}>HTTPS</h2>
      <p className="muted">
        Public authorities give no certificates for names in .sitka. The organization can have an authority of its own: servers with Sitka then get certificates by themselves, and each person decides in the app whether to trust them. It works only for names that end with .sitka, and cannot stand for any other site.
      </p>
      <Alert>{error}</Alert>
      {data && !authority && <button className="primary" disabled={busy} onClick={() => change('POST', `${org}/authority`)}>Turn on HTTPS</button>}
      {authority && (
        <div className="card">
          <p><b>{authority.name}</b> <span className="muted">works until {date(authority.expires_at)}</span></p>
          <p className="muted">SHA-256: <code style={{ overflowWrap: 'anywhere' }}>{authority.fingerprint}</code></p>
          <div className="row">
            <a href={`data:application/x-x509-ca-cert;base64,${btoa(authority.certificate)}`} download={`${authority.name}.crt`}>Download the certificate</a>
            <DangerButton disabled={busy} confirm="Turn off HTTPS? Devices stop trusting the certificate, and servers get no new ones. If you turn it on again, everybody has to agree again." onClick={() => change('DELETE', `${org}/authority`)}>Turn off</DangerButton>
          </div>
        </div>
      )}
    </>
  );
}

export function Routers({ org }: SectionProps) {
  const { data, change, busy, error } = useData<{ devices: Device[] }>({ devices: `${org}/nodes` });
  const [config, setConfig] = useState('');
  const servers = data?.devices.filter((d) => d.key !== null) ?? [];
  const gateways = servers.filter((d) => d.endpoint);
  return (
    <>
      <p className="muted">
        Routers and other devices with plain WireGuard connect to a gateway: a server of yours with Sitka and an open UDP port. The gateway sees their traffic decrypted.
      </p>
      <Alert>{error}</Alert>
      {config && (
        <div className="card" style={{ marginBottom: '1rem' }}>
          <p>Copy the configuration now, it will not be shown again. After adding routes, extend AllowedIPs on the device yourself.</p>
          <pre><code>{config}</code></pre>
          <button onClick={() => setConfig('')}>Done</button>
        </div>
      )}
      <Form className="card row" onSubmit={({ public_key, ...values }) =>
        change('POST', `${org}/wireguard-devices`, { ...values, public_key: public_key || undefined }, (result: { config: string }) => setConfig(result.config))}>
        <label>Name<input name="name" maxLength={100} required /></label>
        <label>Gateway<select name="gateway_id" required>{gateways.map(nodeOption)}</select></label>
        <label>Public key<input name="public_key" placeholder="Empty: create a key pair" /></label>
        <button className="primary" disabled={busy || !gateways.length}>Add device</button>
      </Form>
      {data && (
        <Table head={['Device', 'Network', 'Address', 'Gateway', '']} empty="No WireGuard devices.">
          {data.devices.filter((d) => d.gateway).map((d) => (
            <tr key={d.id}>
              <td>{d.name}</td><td>{d.network}</td><td><code>{d.ip}</code></td><td>{d.gateway}</td>
              <td className="actions"><DangerButton disabled={busy} confirm={`Remove ${d.name}?`} onClick={() => change('DELETE', `${org}/nodes/${d.id}`)}>Remove</DangerButton></td>
            </tr>
          ))}
        </Table>
      )}
      <h2 style={{ marginTop: '1.5rem' }}>Gateways</h2>
      <Form className="card row" onSubmit={({ id, endpoint }) => change('PUT', `${org}/nodes/${id}/gateway`, { endpoint })}>
        <label>Server<select name="id" required>{servers.map(nodeOption)}</select></label>
        <label>Public address<input name="endpoint" placeholder="vpn.example.com:51820" required /></label>
        <button className="primary" disabled={busy || !servers.length}>Make a gateway</button>
      </Form>
      {data && (
        <Table head={['Server', 'Network', 'Public address', '']} empty="No gateways. Add a server with a server key first.">
          {gateways.map((d) => (
            <tr key={d.id}>
              <td>{d.name}</td><td>{d.network}</td><td><code>{d.endpoint}</code></td>
              <td className="actions"><button disabled={busy} onClick={() => change('PUT', `${org}/nodes/${d.id}/gateway`, { endpoint: null })}>Stop</button></td>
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
