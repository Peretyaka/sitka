'use client';

import { useCallback, useEffect, useState } from 'react';
import { Alert, api, ApiError, Brand, Form, Logo, SignIn, ssoError, useAction, type Provider } from '@sitka/ui';

interface Account { email: string; has_password: boolean }
interface Device {
  id: string; name: string; created_at: string; signed_in: boolean;
  networks: { organization: string; network: string; ip: string }[];
}

interface Authority { id: string; organization: string }

/** People see their own devices and change their own password here. */
export default function Page() {
  const action = useAction();
  const [account, setAccount] = useState<Account | null>(); // null: not signed in
  const [providers, setProviders] = useState<Provider[]>([]);
  const [devices, setDevices] = useState<Device[]>([]);
  const [authorities, setAuthorities] = useState<Authority[]>([]);
  const [changed, setChanged] = useState(false);

  const load = useCallback(async () => {
    try {
      const [mine, list, certificates] = await Promise.all([api<Account>('GET', '/account'), api<Device[]>('GET', '/account/devices'), api<Authority[]>('GET', '/account/authorities')]);
      setAuthorities(certificates);
      setDevices(list);
      setAccount(mine);
    } catch (e) {
      if (!(e instanceof ApiError && e.status === 401)) throw e;
      setProviders(await api('GET', '/account/sso'));
      setAccount(null);
    }
  }, []);
  /** Runs an action; if the hour of this session is over, asks to sign in again. */
  const run = (f: () => Promise<unknown>) => action.run(async () => {
    try {
      await f();
    } catch (e) {
      if (!(e instanceof ApiError && e.status === 401)) throw e;
      await load();
    }
  });

  useEffect(() => {
    const error = ssoError(new URLSearchParams(location.search).get('error'));
    history.replaceState(null, '', '/account/');
    void action.run(load).then((ok) => { if (ok && error) action.setError(error); });
  }, []);

  if (!account) {
    return (
      <main className="center">
        <div className="card">
          <Brand />
          <h1>Your account</h1>
          {account === undefined ? <Alert>{action.error}</Alert> : (
            <SignIn providers={providers} action={action} ssoPath="/account/sso"
              onPassword={async (values) => { await api('POST', '/account/login', values); await load(); }} />
          )}
        </div>
      </main>
    );
  }
  return (
    <main className="page">
      <Logo />
      <header>
        <div><h1>Your account</h1><div className="muted">{account.email}</div></div>
        <button disabled={action.busy} onClick={() => run(async () => { await api('POST', '/account/logout'); await load(); })}>Sign out</button>
      </header>
      <Alert>{action.error}</Alert>
      <section className="card">
        <h2>Devices</h2>
        {devices.length === 0 && <p className="muted">No device is signed in.</p>}
        {devices.map((d) => (
          <DeviceRow key={d.id} device={d} busy={action.busy}
            onRemove={() => run(async () => { await api('DELETE', `/account/devices/${d.id}`); await load(); })} />
        ))}
      </section>
      {authorities.length > 0 && (
        <section className="card">
          <h2>HTTPS for sites in .sitka</h2>
          <p className="muted">
            On Windows and Linux turn it on in the Sitka app, in the details of a network. On other devices add the certificate of the organization yourself. It works only for names that end with .sitka.
          </p>
          {authorities.map((a) => (
            <div key={a.id} className="device"><b>{a.organization}</b><a href={`/v1/account/authorities/${a.id}`} download>Download the certificate</a></div>
          ))}
          <details>
            <summary>How to add it</summary>
            <ul>
              <li>Android: in Settings search for “CA certificate”, choose to install one, agree with the warning and open the file. Browsers use it, most other apps do not.</li>
              <li>iPhone and iPad: open the file, then Settings → Profile downloaded → Install, and turn it on in General → About → Certificate Trust Settings.</li>
              <li>Mac: open the file, then in Keychain Access open the certificate and choose Trust → Always Trust.</li>
            </ul>
          </details>
        </section>
      )}
      <section className="card">
        <h2>Password</h2>
        {account.has_password ? (
          <>
            <p className="muted">After the change, all your devices disconnect until you sign in on them again.</p>
            {changed && <p className="done" role="status">The password is changed.</p>}
            <Form className="stack" onSubmit={({ current, password, repeat }) => {
              setChanged(false);
              return run(async () => {
                if (password !== repeat) throw new Error('The new passwords do not match');
                await api('PUT', '/account/password', { current, password });
                setChanged(true);
                await load();
              });
            }}>
              <input type="hidden" name="email" autoComplete="username" value={account.email} />
              <label>Current password<input name="current" type="password" autoComplete="current-password" required /></label>
              <label>New password, at least 10 characters<input name="password" type="password" autoComplete="new-password" minLength={10} required /></label>
              <label>New password again<input name="repeat" type="password" autoComplete="new-password" required /></label>
              <button className="primary" disabled={action.busy}>Change password</button>
            </Form>
          </>
        ) : <p className="muted">You sign in through your organization, so there is no password here.</p>}
      </section>
    </main>
  );
}

function DeviceRow({ device: d, busy, onRemove }: { device: Device; busy: boolean; onRemove: () => void }) {
  const [asking, ask] = useState(false);
  const networks = d.networks.map((n) => `${n.organization}/${n.network} (${n.ip})`).join(', ');
  return (
    <div className="device">
      <div>
        <b>{d.name}</b>
        <p className="muted">
          {d.signed_in ? `Signed in ${new Date(d.created_at).toLocaleDateString()}` : 'Signed out'}{networks && ` · ${networks}`}
        </p>
      </div>
      {asking ? <button className="danger" disabled={busy} onClick={onRemove}>{d.signed_in ? 'Confirm sign-out' : 'Confirm removal'}</button>
        : <button disabled={busy} onClick={() => ask(true)}>{d.signed_in ? 'Sign out' : 'Remove'}</button>}
    </div>
  );
}
