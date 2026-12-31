import { useRef, useState } from 'react';
import { Alert, Form, useAction } from '@sitka/ui';
import { exitsOf, nobody, peerState, type Network, type Status } from '@sitka/ui/local-api';
import { call, syncBrowsers } from './daemon';

const INTERNET = '0.0.0.0/0';

function Copy({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  const copy = async () => {
    await navigator.clipboard.writeText(text);
    setCopied(true);
    setTimeout(() => setCopied(false), 1200);
  };
  return <button className="copy" title="Copy" onClick={copy}><code>{text}</code>{copied && <span role="status"> copied</span>}</button>;
}

export function NetworkCard({ network: n, status: s, showAccount, busy, onToggle, onChange, onTrust }: {
  network: Network; status?: Status; showAccount: boolean; busy: boolean; onToggle: () => void; onChange: () => Promise<void>; onTrust: () => Promise<void>;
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
      {last.current && open && <Details network={n} status={last.current} onChange={onChange} onTrust={onTrust} />}
    </section>
  );
}

function Details({ network: n, status: s, onChange, onTrust }: { network: Network; status: Status; onChange: () => Promise<void>; onTrust: () => Promise<void> }) {
  const { busy, error, run } = useAction();
  const network = { network: s.id, email: s.email };
  const change = (action: () => Promise<unknown>) => run(() => action().finally(onChange));
  const trust = () => run(async () => {
    await call(n.trusted ? 'untrust' : 'trust', network).finally(onTrust);
    await syncBrowsers();
  });
  const shared = [...[...s.shared, ...s.shared_sites].map((net) => ({ net, used: true })), ...[...s.offered, ...s.offered_sites].map((net) => ({ net, used: false }))];
  const exits = exitsOf(s);
  return (
    <div className="details">
      <Alert>{error}</Alert>
      {s.local !== s.real && <p className="muted">Addresses {s.real} are shown as {s.local}, because another network uses the same ones.</p>}
      {s.domain && <p className="muted">{s.dns ? `Names end with .${s.domain}` : `Names ending with .${s.domain} need systemd-resolved, which this system does not use.`}</p>}
      {s.peers.length === 0 ? <p className="muted">{nobody(s)}</p> : (
        <table>
          <tbody>
            {s.peers.map((p) => {
              const [kind, text] = peerState(p);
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
      {s.sites.length > 0 && (
        <>
          <h3>Sites</h3>
          <p className="muted">The network offers to open these sites through its devices. They then see which sites you open.</p>
          {s.sites.map((x) => (
            <label key={x.domain} className="check">
              <input type="checkbox" checked={x.used} disabled={busy} onChange={() => change(() => call(x.used ? 'unuse' : 'use', { ...network, site: x.domain }))} />
              <span>{x.domain} <span className="muted">through {x.via}{x.used && !x.ready && ', which is not connected: the site does not open'}</span></span>
            </label>
          ))}
        </>
      )}
      {!!s.domains?.length && (
        <>
          <h3>Names in own domains</h3>
          <p className="muted">With a domain turned on, this network decides where these names lead. Turn on only domains that belong to your organization.</p>
          {s.domains.map((x) => (
            <label key={x.domain} className="check">
              <input type="checkbox" checked={x.used} disabled={busy} onChange={() => change(() => call(x.used ? 'unuse' : 'use', { ...network, site: x.domain }))} />
              <span>{x.domain} <span className="muted">{x.names.join(', ') || 'no names yet'}</span></span>
            </label>
          ))}
        </>
      )}
      {n.authority && (
        <>
          <h3>HTTPS</h3>
          <label className="check">
            <input type="checkbox" checked={!!n.trusted} disabled={busy} onChange={trust} />
            <span>Trust sites of {n.organization} in .sitka <span className="muted">so that browsers open them without warnings. This adds a certificate of the organization to this computer. It works only for names that end with .sitka, not for other sites. Browsers notice it after a restart.</span></span>
          </label>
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
        <p className="muted">Lets this network use a subnet next to this device, a site through it, or its internet access. An administrator must allow it as well.</p>
        {shared.map(({ net, used }) => (
          <div key={net} className="row">
            <span>{net === INTERNET ? 'Internet access' : <code>{net}</code>} <span className="muted">{used ? 'in use' : 'waits for the administrator'}</span></span>
            <button disabled={busy} onClick={() => change(() => call('unshare', { ...network, subnet: net === INTERNET ? 'internet' : net }))}>Stop</button>
          </div>
        ))}
        <Form className="row" onSubmit={({ subnet }) => change(() => call('share', { ...network, subnet: subnet?.trim() }))}>
          <input name="subnet" aria-label="Subnet or site" placeholder="192.168.10.0/24 or crm.example.com" required spellCheck={false} />
          <button disabled={busy}>Share</button>
        </Form>
        {!shared.some((x) => x.net === INTERNET) && (
          <button disabled={busy} onClick={() => change(() => call('share', { ...network, subnet: 'internet' }))}>Share internet access</button>
        )}
      </details>
    </div>
  );
}
