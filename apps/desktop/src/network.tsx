import { useRef, useState } from 'react';
import { Alert, Form, useAction } from '@sitka/ui';
import { call, type Network, type Peer, type Status } from './daemon';

const INTERNET = '0.0.0.0/0';

function state(p: Peer): [string, string] {
  if (p.via) return p.connected ? ['on', `behind ${p.via}`] : ['off', `behind ${p.via}, which is not connected`];
  if (p.connected) return p.path === 'relay' ? ['relay', 'through relay'] : ['on', 'direct'];
  return p.online ? ['relay', 'connecting'] : ['off', 'offline'];
}

function Copy({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  const copy = async () => {
    await navigator.clipboard.writeText(text);
    setCopied(true);
    setTimeout(() => setCopied(false), 1200);
  };
  return <button className="copy" title="Copy" onClick={copy}><code>{text}</code>{copied && <span role="status"> copied</span>}</button>;
}

export function NetworkCard({ network: n, status: s, showAccount, busy, onToggle, onChange }: {
  network: Network; status?: Status; showAccount: boolean; busy: boolean; onToggle: () => void; onChange: () => Promise<void>;
}) {
  const [open, setOpen] = useState(false);
  const ready = !!s?.ip;
  // A change of settings reconnects the network. The details stay on the screen meanwhile.
  const last = useRef<Status>(undefined);
  if (ready || !s) last.current = s;
  const online = last.current?.peers.filter((p) => p.connected).length ?? 0;
  return (
    <section className="card network" aria-label={`${n.organization} / ${n.name}`}>
      <div className="head">
        <input type="checkbox" role="switch" aria-label={`Connect to ${n.organization} / ${n.name}`} checked={!!s} disabled={busy} onChange={onToggle} />
        <div className="title">
          <h2>{n.name} <span className="muted">{n.organization}</span></h2>
          <div className="muted">
            {!s ? n.cidr : ready ? <>This device: <Copy text={s.ip} /></> : 'Connecting…'}
            {showAccount && <> · {n.email}</>}
          </div>
        </div>
        {last.current && <button className="link" aria-expanded={open} onClick={() => setOpen(!open)}>{open ? 'Hide' : `${online} of ${last.current.peers.length} devices`}</button>}
      </div>
      {s?.error && <Alert>{s.error}</Alert>}
      {s?.exit && (
        <p className={s.exit_ready ? 'note' : 'alert'}>
          {s.exit_ready ? `Internet traffic goes through ${s.exit}.` : `Internet traffic is blocked: ${s.exit} is not connected.`}
        </p>
      )}
      {last.current && open && <Details status={last.current} onChange={onChange} />}
    </section>
  );
}

function Details({ status: s, onChange }: { status: Status; onChange: () => Promise<void> }) {
  const { busy, error, run } = useAction();
  const network = { network: s.id, email: s.email };
  const change = (action: () => Promise<unknown>) => run(() => action().finally(onChange));
  const shared = [...s.shared.map((net) => ({ net, used: true })), ...s.offered.map((net) => ({ net, used: false }))];
  const exits = s.exit && !s.exits.includes(s.exit) ? [s.exit, ...s.exits] : s.exits;
  return (
    <div className="details">
      <Alert>{error}</Alert>
      {s.local !== s.real && <p className="muted">Addresses {s.real} are shown as {s.local}, because another network uses the same ones.</p>}
      {s.domain && <p className="muted">{s.dns ? `Names end with .${s.domain}` : `Names ending with .${s.domain} need systemd-resolved, which this system does not use.`}</p>}
      {s.peers.length === 0 ? <p className="muted">No other devices yet.</p> : (
        <table>
          <tbody>
            {s.peers.map((p) => {
              const [kind, text] = state(p);
              return (
                <tr key={p.ip}>
                  <td><span className={`dot ${kind}`} />{p.name}</td><td className="muted">{p.user}</td>
                  <td><Copy text={p.ip} /></td><td className="muted" title={p.path}>{text}</td>
                </tr>
              );
            })}
          </tbody>
        </table>
      )}
      {s.routes.length > 0 && (
        <>
          <h3>Subnets</h3>
          {s.routes.map((r) => <p key={r.real}><code>{r.real}</code> through {r.via}{r.local !== r.real && <>, shown as <code>{r.local}</code></>}</p>)}
        </>
      )}
      {exits.length > 0 && (
        <label className="exit">Internet access
          <select value={s.exit ?? ''} disabled={busy}
            onChange={(e) => { const device = e.target.value; void change(() => call('exit', device ? { ...network, device } : {})); }}>
            <option value="">Directly</option>
            {exits.map((name) => <option key={name} value={name}>Through {name}</option>)}
          </select>
        </label>
      )}
      <details className="sharing">
        <summary>Share from this device</summary>
        <p className="muted">Lets this network use a subnet next to this device, or its internet access. An administrator must allow it as well.</p>
        {shared.map(({ net, used }) => (
          <div key={net} className="row">
            <span>{net === INTERNET ? 'Internet access' : <code>{net}</code>} <span className="muted">{used ? 'in use' : 'waits for the administrator'}</span></span>
            <button disabled={busy} onClick={() => change(() => call('unshare', { ...network, subnet: net === INTERNET ? 'internet' : net }))}>Stop</button>
          </div>
        ))}
        <Form className="row" onSubmit={({ subnet }) => change(() => call('share', { ...network, subnet: subnet?.trim() }))}>
          <input name="subnet" aria-label="Subnet" placeholder="192.168.10.0/24" required spellCheck={false} />
          <button disabled={busy}>Share subnet</button>
        </Form>
        {!shared.some((x) => x.net === INTERNET) && (
          <button disabled={busy} onClick={() => change(() => call('share', { ...network, subnet: 'internet' }))}>Share internet access</button>
        )}
      </details>
    </div>
  );
}
