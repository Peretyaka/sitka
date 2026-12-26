'use client';

import { useEffect, useState } from 'react';
import { Alert, api, Brand, Form, SignIn, ssoError, useAction, type Provider } from '@sitka/ui';

interface Device { code: string; name: string; providers: Provider[] }

/** Approves a sign-in that was started on a device. */
export default function Page() {
  const action = useAction();
  const [ready, setReady] = useState(false);
  const [device, setDevice] = useState<Device>();
  const [done, setDone] = useState(false);

  const open = (code: string) => action.run(async () => setDevice(await api('GET', `/device/${encodeURIComponent(code)}`)));

  useEffect(() => {
    const params = new URLSearchParams(location.search);
    history.replaceState(null, '', '/'); // a reload must not repeat an old result
    if (params.has('done')) setDone(true);
    action.setError(ssoError(params.get('error')));
    const code = params.get('code');
    void (code ? open(code) : Promise.resolve()).then(() => setReady(true));
  }, []);

  if (!ready) return null;
  return (
    <main className="center">
      <div className="card">
        <Brand />
        {done ? (
          <>
            <h1>You are signed in</h1>
            <p>Return to the device. You can close this page.</p>
          </>
        ) : device ? (
          <>
            <h1>Sign in on “{device.name}”</h1>
            <p>Continue only if you have just started this yourself and the device shows the same code:</p>
            <div className="code">{device.code}</div>
            <SignIn
              providers={device.providers} action={action} ssoPath={`/device/${device.code}/sso`}
              onPassword={async (values) => { await api('POST', `/device/${device.code}/approve`, values); setDone(true); }}
            />
          </>
        ) : (
          <>
            <h1>Sign in on a device</h1>
            <Alert>{action.error}</Alert>
            <Form className="stack" onSubmit={({ code }) => open(code ?? '')}>
              <label>Code shown on the device<input name="code" autoComplete="off" autoFocus required /></label>
              <button className="primary wide" disabled={action.busy}>Continue</button>
            </Form>
            <p className="aside"><a href="/account/">Your devices and password</a></p>
          </>
        )}
      </div>
    </main>
  );
}
