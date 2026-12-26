'use client';

import { useEffect, useState } from 'react';
import { renderSVG } from 'uqr';
import { Alert, api, ApiError, Brand, Form, SignIn, ssoError, useAction, type Provider } from '@sitka/ui';
import { Panel } from '../components/panel';

interface Session { email: string; mfa: 'setup' | 'required' | 'passed' }

export default function Page() {
  const [session, setSession] = useState<Session | null>(); // undefined: not known yet
  const [problem, setProblem] = useState('');

  const load = () => api<Session>('GET', '/session').then(setSession, (e: ApiError) => {
    if (e.status === 401) setSession(null);
    else setProblem(e.message);
  });
  useEffect(() => { void load(); }, []);

  if (session?.mfa === 'passed') return <Panel onSignedOut={load} />;
  return (
    <main className="center">
      {problem ? <div className="card"><Alert>{problem}</Alert></div>
        : session === undefined ? null
          : session === null ? <FirstFactor onDone={load} />
            : <SecondFactor session={session} onDone={load} />}
    </main>
  );
}

function FirstFactor({ onDone }: { onDone: () => Promise<void> }) {
  const action = useAction();
  const [providers, setProviders] = useState<Provider[]>([]);
  useEffect(() => {
    action.setError(ssoError(new URLSearchParams(location.search).get('error')));
    history.replaceState(null, '', location.pathname + location.hash);
    api<Provider[]>('GET', '/sso').then(setProviders, () => {}); // a password still works
  }, []);
  return (
    <div className="card">
      <Brand />
      <h1>Administration</h1>
      <SignIn
        providers={providers} action={action} ssoPath="/sso"
        onPassword={async (values) => { await api('POST', '/login', values); await onDone(); }}
      />
    </div>
  );
}

function SecondFactor({ session, onDone }: { session: Session; onDone: () => Promise<void> }) {
  const action = useAction();
  const [setup, setSetup] = useState<{ secret: string; uri: string }>();
  const begin = () => action.run(async () => setSetup(await api('POST', '/mfa/setup')));
  const signOut = () => action.run(async () => { await api('POST', '/logout'); await onDone(); });

  return (
    <div className="card">
      <Brand />
      <h1>Two-factor sign-in</h1>
      {session.mfa === 'setup' && !setup ? (
        <>
          <p>Administrators need a second factor. You will need an authenticator app on your phone.</p>
          <Alert>{action.error}</Alert>
          <button className="primary wide" disabled={action.busy} onClick={begin}>Set up</button>
        </>
      ) : (
        <>
          {setup && (
            <>
              <p>Scan this with the authenticator app:</p>
              <img className="qr" alt="QR code" src={`data:image/svg+xml,${encodeURIComponent(renderSVG(setup.uri))}`} />
              <p className="muted">Or enter the key: <code>{setup.secret}</code></p>
            </>
          )}
          <Alert>{action.error}</Alert>
          <Form className="stack" onSubmit={({ code }) => action.run(async () => {
            await api('POST', '/mfa/verify', { code: code?.replace(/\s/g, '') });
            await onDone();
          })}>
            <label>6-digit code<input name="code" inputMode="numeric" autoComplete="one-time-code" autoFocus required /></label>
            <button className="primary wide" disabled={action.busy}>Confirm</button>
          </Form>
        </>
      )}
      <p className="muted" style={{ margin: '1rem 0 0' }}>
        {session.email} <button className="link" onClick={signOut}>Sign out</button>
      </p>
    </div>
  );
}
