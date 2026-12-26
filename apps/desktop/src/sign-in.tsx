import { useEffect, useRef, useState } from 'react';
import { Alert, Brand, Form, useAction } from '@sitka/ui';
import { call, openInBrowser, type SignIn } from './daemon';

export function AddAccount({ first, onCancel, onDone }: { first: boolean; onCancel: () => void; onDone: () => void }) {
  const { busy, error, run } = useAction();
  const [waiting, setWaiting] = useState<SignIn>();
  const current = useRef<SignIn>(undefined); // a cancelled sign-in must not close the next one
  useEffect(() => () => { current.current = undefined; }, []);

  const start = ({ server = '' }: Record<string, string>) => run(async () => {
    const address = server.trim();
    const signIn = await call('signin', { server: address.includes('://') ? address : `https://${address}` });
    current.current = signIn;
    setWaiting(signIn);
    await openInBrowser(signIn.url).catch(() => {}); // the address is on the screen as well
    try {
      await call('signin-wait', { server: signIn.server, secret: signIn.secret });
      if (current.current === signIn) onDone();
    } catch (e) {
      if (current.current === signIn) { setWaiting(undefined); throw e; }
    }
  });

  if (waiting) {
    return (
      <main className="center">
        <div className="card">
          <h1>Continue in the browser</h1>
          <p>The page must show this code:</p>
          <div className="code">{waiting.code}</div>
          <p className="muted">If it did not open, use this address on any device:</p>
          <p><code>{waiting.url}</code></p>
          <div className="row">
            <button onClick={() => openInBrowser(waiting.url)}>Open again</button>
            <button onClick={() => { current.current = undefined; onCancel(); setWaiting(undefined); }}>Cancel</button>
          </div>
        </div>
      </main>
    );
  }
  return (
    <main className="center">
      <div className="card">
        <Brand />
        <h1>{first ? 'Welcome to Sitka' : 'Add account'}</h1>
        <p className="muted">{first ? 'Enter the address of your server. You can add more accounts later.' : 'Accounts you already use stay signed in.'}</p>
        <Alert>{error}</Alert>
        <Form className="stack" onSubmit={start}>
          <label>Server<input name="server" placeholder="vpn.example.com" autoFocus required spellCheck={false} /></label>
          <button className="primary wide" disabled={busy}>Sign in with a browser</button>
          {!first && <button type="button" className="wide" onClick={onCancel}>Cancel</button>}
        </Form>
      </div>
    </main>
  );
}
