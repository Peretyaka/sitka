import { listen } from '@tauri-apps/api/event';
import { useCallback, useEffect, useRef, useState } from 'react';
import { Alert, Brand, FadeScroll, Logo, useAction } from '@sitka/ui';
import { accountKey, call, DaemonError, networkKey, openInBrowser, setTray, type Account, type Network, type Status } from './daemon';
import { NetworkCard } from './network';
import { AddAccount } from './sign-in';

const host = (server: string) => server.replace(/^https?:\/\//, '');

interface State { accounts: Account[]; networks: Network[]; problems: string[]; status: Status[] }

/** Follows the daemon: its state often, lists on servers rarely. */
function useDaemon() {
  const [state, setState] = useState<State>();
  const [failure, setFailure] = useState<DaemonError>();
  const guard = useCallback(async (load: () => Promise<Partial<State>>) => {
    try {
      const part = await load();
      setState((old) => ({ accounts: [], networks: [], problems: [], status: [], ...old, ...part }));
      setFailure(undefined);
    } catch (e) {
      setFailure(e as DaemonError);
    }
  }, []);
  const refresh = useCallback(() => guard(async () => {
    const [accounts, status] = await Promise.all([call('accounts'), call('status')]);
    return { accounts, status };
  }), [guard]);
  const reload = useCallback(async () => {
    await refresh();
    await guard(async () => {
      const { networks, problems } = await call('networks');
      return { networks: networks ?? [], problems: problems ?? [] };
    });
  }, [guard, refresh]);
  useEffect(() => {
    void reload();
    const often = setInterval(refresh, 2000);
    const rarely = setInterval(reload, 30_000);
    window.addEventListener('focus', reload);
    return () => { clearInterval(often); clearInterval(rarely); window.removeEventListener('focus', reload); };
  }, [refresh, reload]);
  return { state, failure, refresh, reload };
}

/** Networks of the servers, and connected ones whose server does not answer now. */
function merge({ networks, status }: State) {
  const byKey = new Map(status.map((s) => [networkKey(s), s]));
  const rows = networks.map((n) => ({ network: n, status: byKey.get(networkKey(n)) }));
  const listed = new Set(networks.map(networkKey));
  for (const s of status) {
    if (listed.has(networkKey(s))) continue;
    const [organization = '', name = ''] = s.network.split('/');
    rows.push({ network: { ...s, organization, name, cidr: s.real, up: true }, status: s });
  }
  return rows;
}

export function App() {
  const { state, failure, refresh, reload } = useDaemon();
  const [selected, select] = useState('');
  const [adding, setAdding] = useState(false);
  const { busy, error, run } = useAction();

  const rows = state ? merge(state) : [];
  const toggle = (key: string) => run(async () => {
    const row = rows.find((r) => networkKey(r.network) === key);
    if (!row) return;
    await call(row.status ? 'down' : 'up', { network: row.network.id, email: row.network.email }).finally(refresh);
  });
  const latest = useRef(toggle);
  latest.current = toggle;
  useEffect(() => {
    const off = listen<string>('toggle', (e) => latest.current(e.payload));
    return () => { void off.then((f) => f()); };
  }, []);

  const many = (state?.accounts.length ?? 0) > 1;
  const tray = JSON.stringify(rows.map(({ network: n, status }) => ({
    id: networkKey(n), label: `${n.organization} / ${n.name}${many ? ` (${n.email})` : ''}`, up: !!status,
  })));
  useEffect(() => { setTray(JSON.parse(tray)).catch(() => {}); }, [tray]);

  if (failure && failure.kind !== 'failed') return <Unavailable failure={failure} />;
  if (!state) return failure ? <main className="center"><Alert>{failure.message}</Alert></main> : null;

  const { accounts } = state;
  if (adding || accounts.length === 0) {
    return <AddAccount first={accounts.length === 0} onCancel={() => setAdding(false)} onDone={() => { setAdding(false); void reload(); }} />;
  }
  const account = accounts.find((a) => accountKey(a) === selected);
  const shown = rows.filter((r) => !account || accountKey(r.network) === accountKey(account));
  const connected = (a: Account) => rows.filter((r) => r.status && accountKey(r.network) === accountKey(a)).length;
  const signOut = (a: Account) => run(async () => { await call('logout', a); select(''); await reload(); });

  return (
    <div className="layout">
      <nav className="glass" aria-label="Accounts">
        <Logo />
        <FadeScroll current={selected}>
          <button className="account" aria-current={!account} onClick={() => select('')}>
            <span className="avatar all">∗</span><span className="who"><b>All networks</b></span>
          </button>
          {accounts.map((a, i) => (
            <button key={accountKey(a)} className="account" title={`${a.email} – ${host(a.server)}`} aria-current={account === a} onClick={() => select(accountKey(a))}>
              <span className={`avatar c${i % 6}`}>{a.email.charAt(0).toUpperCase()}</span>
              <span className="who"><b>{a.email}</b><small>{host(a.server)}</small></span>
              {connected(a) > 0 && <span className="count" title="Connected networks">{connected(a)}</span>}
            </button>
          ))}
        </FadeScroll>
        <button className="add" onClick={() => setAdding(true)}>Add account</button>
      </nav>
      <main>
        <header>
          <div><h1>{account ? account.email : 'All networks'}</h1>{account && <div className="muted">{host(account.server)}</div>}</div>
          {account && !account.email.startsWith('key:') && (
            <button onClick={() => run(() => openInBrowser(`${account.server}/account/`))}>Devices and password</button>
          )}
          {account && <SignOut key={accountKey(account)} busy={busy} onConfirm={() => signOut(account)} />}
        </header>
        <Alert>{error || failure?.message}</Alert>
        {state.problems.map((p) => <Alert key={p}>{p}</Alert>)}
        {shown.length === 0 && <p className="muted">No networks yet. An administrator can give this account access.</p>}
        {shown.map(({ network, status }) => (
          <NetworkCard key={networkKey(network)} network={network} status={status} showAccount={!account && many}
            busy={busy} onToggle={() => toggle(networkKey(network))} onChange={refresh} />
        ))}
      </main>
    </div>
  );
}

function SignOut({ busy, onConfirm }: { busy: boolean; onConfirm: () => void }) {
  const [asking, ask] = useState(false);
  if (!asking) return <button disabled={busy} onClick={() => ask(true)}>Sign out</button>;
  return (
    <div className="ask">
      <span>Disconnect its networks and sign out?</span>
      <button className="danger" disabled={busy} onClick={onConfirm}>Sign out</button>
      <button onClick={() => ask(false)}>Cancel</button>
    </div>
  );
}

function Unavailable({ failure }: { failure: DaemonError }) {
  const denied = failure.kind === 'denied';
  const windows = navigator.userAgent.includes('Windows');
  const [text, command] = denied
    ? windows
      ? ['Only people who are signed in at this computer can control its networks.']
      : ['To control networks on this computer, join the group sitka, then log out and back in:', 'sudo usermod -aG sitka $USER']
    : windows
      ? ['Open Terminal as an administrator and start it with this command:', 'net start sitkad']
      : ['Start it with this command:', 'sudo systemctl enable --now sitkad'];
  return (
    <main className="center">
      <div className="card">
        <Brand />
        <h1>{denied ? 'Permission needed' : 'The Sitka service is not running'}</h1>
        <p>{text}</p>
        {command && <code className="command">{command}</code>}
        {!denied && <p className="muted">This window continues by itself once the service runs.</p>}
      </div>
    </main>
  );
}
