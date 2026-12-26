import { useState, type FormEvent, type ReactNode } from 'react';

export { FadeScroll } from './fade-scroll';
export { Brand, Logo } from './logo';

export class ApiError extends Error {
  constructor(readonly status: number, message: string) { super(message); }
}

/** Calls the API that serves this page. */
export async function api<T = unknown>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(`/v1${path}`, {
    method, body: body === undefined ? undefined : JSON.stringify(body), headers: { 'content-type': 'application/json' },
  }).catch(() => { throw new ApiError(0, 'The server is unreachable'); });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    const text = String(data.error ?? `unexpected response: ${res.status}`);
    throw new ApiError(res.status, text.charAt(0).toUpperCase() + text.slice(1));
  }
  return data as T;
}

export interface Provider { id: string; kind: string; name: string }

const SSO_ERRORS: Record<string, string> = {
  expired: 'This sign-in has expired. Start again.',
  provider: 'The sign-in service refused or did not answer. Try again.',
  email: 'The sign-in service did not confirm your email address.',
  no_account: 'There is no account for your email address. Ask an administrator to add you.',
  other_identity: 'Your account is linked to a different identity. Ask an administrator.',
  not_admin: 'This account does not manage any organization.',
};
export const ssoError = (reason: string | null) => (reason ? SSO_ERRORS[reason] ?? 'Sign-in failed.' : '');

/** Runs one action at a time and keeps its error. */
export function useAction() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const run = async (action: () => Promise<unknown>) => {
    setBusy(true);
    setError('');
    try {
      await action();
      return true;
    } catch (e) {
      setError((e as Error).message);
      return false;
    } finally {
      setBusy(false);
    }
  };
  return { busy, error, setError, run };
}

/** A form that hands its fields over as strings and is cleared on success. */
export function Form({ onSubmit, children, className }: {
  onSubmit: (values: Record<string, string>) => Promise<boolean>; children: ReactNode; className?: string;
}) {
  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const form = event.currentTarget;
    if (await onSubmit(Object.fromEntries(new FormData(form)) as Record<string, string>)) form.reset();
  };
  return <form className={className} onSubmit={submit}>{children}</form>;
}

export const Alert = ({ children }: { children?: ReactNode }) => (children ? <p className="alert" role="alert">{children}</p> : null);

/** Password form with provider buttons, shared by both sign-in pages. */
export function SignIn({ providers, action, onPassword, ssoPath }: {
  providers: Provider[]; action: ReturnType<typeof useAction>; ssoPath: string;
  onPassword: (values: Record<string, string>) => Promise<unknown>;
}) {
  const sso = (provider: string) => action.run(async () => {
    location.assign((await api<{ url: string }>('POST', ssoPath, { provider })).url);
  });
  return (
    <>
      <Alert>{action.error}</Alert>
      {providers.map((p) => (
        <button key={p.id} type="button" className="wide" disabled={action.busy} onClick={() => sso(p.id)}>Continue with {p.name}</button>
      ))}
      {providers.length > 0 && <div className="or">or</div>}
      <Form className="stack" onSubmit={(values) => action.run(() => onPassword(values))}>
        <label>Email<input name="email" type="email" autoComplete="username" required /></label>
        <label>Password<input name="password" type="password" autoComplete="current-password" required /></label>
        <button className="primary wide" disabled={action.busy}>Sign in</button>
      </Form>
    </>
  );
}
