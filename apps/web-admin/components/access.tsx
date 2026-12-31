import { useState } from 'react';
import { Alert, Form } from '@sitka/ui';
import { DangerButton, Table, useData } from './common';
import type { SectionProps } from './panel';
import type { AccessRule, Device, Group, Member, Network, Route } from './types';

const PROTOCOLS = { tcp: 'TCP', udp: 'UDP', icmp: 'Ping (ICMP)' };
const from = (r: AccessRule) => ({ everyone: 'Everyone in the network', group: `Group ${r.from}`, user: r.from, node: `Device ${r.from}` })[r.from_kind];
const to = (r: AccessRule) => ({ everything: 'Everything', node: r.to, route: `Subnet ${r.to}`, internet: `Sites and the internet through ${r.to}` })[r.to_kind];

/** An option's value is its kind and id. */
const target = (value: string) => { const [kind, id] = value.split(' '); return id ? { kind, id } : { kind }; };

/** Who reaches what in networks that are not open to everybody in them. */
export function Rules({ org }: SectionProps) {
  const { data, change, busy, error } = useData<{ rules: AccessRule[]; networks: Network[]; groups: Group[]; members: Member[]; devices: Device[]; routes: Route[] }>({
    rules: `${org}/rules`, networks: `${org}/networks`, groups: `${org}/groups`, members: `${org}/members`, devices: `${org}/nodes`, routes: `${org}/routes`,
  });
  const [selected, setSelected] = useState('');
  const [destination, setDestination] = useState('everything');
  const [protocol, setProtocol] = useState('');
  if (!data) return <Alert>{error}</Alert>;
  const network = data.networks.find((n) => n.id === selected) ?? data.networks.find((n) => !n.open) ?? data.networks[0];
  if (!network) return <><Alert>{error}</Alert><p className="muted">First create a network.</p></>;

  const groups = data.groups.filter((g) => network.groups.includes(g.id));
  const people = data.members.filter((m) => network.users.includes(m.id) || groups.some((g) => g.users.includes(m.id)));
  const devices = data.devices.filter((d) => d.network_id === network.id);
  const servers = devices.filter((d) => !d.user);
  const own = devices.filter((d) => d.user);
  const routes = data.routes.filter((r) => r.network === network.name);
  const rules = data.rules.filter((r) => r.network_id === network.id);
  const ways = devices.filter((d) => !d.gateway);
  const internet = destination.startsWith('internet');
  const option = (kind: string, label: string) => (d: { id: string; name: string }) => <option key={d.id} value={`${kind} ${d.id}`}>{label}{d.name}</option>;
  return (
    <>
      <p className="muted">
        A rule lets connections be opened in one direction; answers need no rule. It does not give access to the network itself: that is in Networks.
      </p>
      <Alert>{error}</Alert>
      <div className="card row" style={{ marginBottom: '1rem' }}>
        <label>Network
          <select value={network.id} onChange={(e) => { setSelected(e.target.value); setDestination('everything'); }}>
            {data.networks.map((n) => <option key={n.id} value={n.id}>{n.name}</option>)}
          </select>
        </label>
        <label>Access
          <select value={network.open ? 'open' : 'rules'} disabled={busy} onChange={(e) => {
            const open = e.target.value === 'open';
            const text = open ? `Open ${network.name}? Everybody in it will reach every device on all ports.`
              : `Only rules will apply in ${network.name}. Now there are ${rules.length}. Connections that are open will have to be opened again, and devices with an old version of Sitka will be disconnected.`;
            setSelected(network.id); // the default choice depends on access
            if (confirm(text)) change('PATCH', `${org}/networks/${network.id}`, { open });
          }}>
            <option value="rules">By rules</option>
            <option value="open">Full: everybody reaches everything</option>
          </select>
        </label>
      </div>
      <Form key={network.id} className="card row" onSubmit={(values) => change('POST', `${org}/rules`, {
        network_id: network.id, from: target(values.from!), to: target(destination),
        protocol: internet ? null : protocol || null, ports: internet ? null : values.ports || null,
      })}>
        <label>Who
          <select name="from">
            <option value="everyone">Everyone in the network</option>
            {groups.length > 0 && <optgroup label="Groups">{groups.map(option('group', ''))}</optgroup>}
            {people.length > 0 && <optgroup label="People">{people.map((m) => <option key={m.id} value={`user ${m.id}`}>{m.email}</option>)}</optgroup>}
            {servers.length > 0 && <optgroup label="Servers and routers">{servers.map(option('node', ''))}</optgroup>}
          </select>
        </label>
        <label>Reaches
          <select value={destination} onChange={(e) => setDestination(e.target.value)}>
            <option value="everything">Everything</option>
            {servers.length > 0 && <optgroup label="Servers and routers">{servers.map(option('node', ''))}</optgroup>}
            {routes.length > 0 && <optgroup label="Subnets">{routes.map((r) => <option key={r.id} value={`route ${r.id}`}>{r.cidr} through {r.node}</option>)}</optgroup>}
            {own.length > 0 && <optgroup label="Devices of people">{own.map((d) => <option key={d.id} value={`node ${d.id}`}>{d.name}, {d.user}</option>)}</optgroup>}
            {ways.length > 0 && <optgroup label="Sites and the internet">{ways.map(option('internet', 'through '))}</optgroup>}
          </select>
        </label>
        {!internet && (
          <label>Protocol
            <select value={protocol} onChange={(e) => setProtocol(e.target.value)}>
              <option value="">Any</option>
              {Object.entries(PROTOCOLS).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
            </select>
          </label>
        )}
        {!internet && (protocol === 'tcp' || protocol === 'udp') && <label>Ports<input name="ports" placeholder="all, or 443, 8000-8100" maxLength={200} /></label>}
        <button className="primary" disabled={busy}>Add rule</button>
      </Form>
      {network.open && <p className="muted" style={{ marginTop: '1rem' }}>This network has full access, so its rules do nothing yet. You can prepare them here and then choose “By rules”.</p>}
      <Table head={['Who', 'Reaches', 'Protocol', 'Ports', '']} empty={network.open ? 'No rules.' : 'No rules: nobody in this network reaches anything.'}>
        {rules.map((r) => (
          <tr key={r.id}>
            <td>{from(r)}</td><td>{to(r)}</td><td>{r.protocol ? PROTOCOLS[r.protocol] : 'Any'}</td><td>{r.ports?.replaceAll(',', ', ') ?? (r.protocol === 'icmp' ? '' : 'All')}</td>
            <td className="actions"><DangerButton disabled={busy} confirm="Delete this rule? Connections that it allows will stop." onClick={() => change('DELETE', `${org}/rules/${r.id}`)}>Delete</DangerButton></td>
          </tr>
        ))}
      </Table>
    </>
  );
}
