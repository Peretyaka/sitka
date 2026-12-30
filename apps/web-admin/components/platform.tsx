import { useState } from 'react';
import { Alert, Form } from '@sitka/ui';
import { DangerButton, Log, Table, useData } from './common';
import type { SectionProps } from './panel';
import type { IdentityProvider, LogEntry, PlatformUser } from './types';

export function Organizations({ reloadMe }: SectionProps) {
  const { data, change, busy, error } = useData<{ organizations: { id: string; name: string }[] }>({ organizations: '/platform/organizations' });
  return (
    <>
      <Alert>{error}</Alert>
      <Form className="card row" onSubmit={async (values) => {
        const ok = await change('POST', '/platform/organizations', values);
        if (ok) reloadMe();
        return ok;
      }}>
        <label>Name<input name="name" maxLength={100} required /></label>
        <button className="primary" disabled={busy}>Create organization</button>
      </Form>
      {data && (
        <Table head={['Name']} empty="No organizations.">
          {data.organizations.map((o) => <tr key={o.id}><td>{o.name}</td></tr>)}
        </Table>
      )}
    </>
  );
}

export function Users({ me }: SectionProps) {
  const { data, change, busy, error } = useData<{ users: PlatformUser[] }>({ users: '/platform/users' });
  const [target, setTarget] = useState<PlatformUser>();
  const path = (u: PlatformUser, what: string) => `/platform/users/${u.id}/${what}`;
  return (
    <>
      <p className="muted">People are added in the members of an organization.</p>
      <Alert>{error}</Alert>
      {target && (
        <Form className="card row" onSubmit={async ({ password }) => {
          const ok = await change('PUT', path(target, 'password'), { password });
          if (ok) setTarget(undefined);
          return ok;
        }}>
          <label>New password for {target.email}<input name="password" type="password" autoComplete="new-password" minLength={10} autoFocus required /></label>
          <button className="primary" disabled={busy}>Set and sign out everywhere</button>
          <button type="button" onClick={() => setTarget(undefined)}>Cancel</button>
        </Form>
      )}
      {data && (
        <Table head={['Email', 'Name', 'Sign-in', '']} empty="No users.">
          {data.users.map((u) => (
            <tr key={u.id}>
              <td>{u.email}{u.is_platform_admin && <span className="muted"> (platform admin)</span>}{u.disabled_at && <span className="muted"> (disabled)</span>}</td>
              <td>{u.name}</td>
              <td>{u.has_password ? 'password' : 'services only'}{u.has_mfa && ', two-factor'}</td>
              <td className="actions">
                {u.id !== me.id && (
                  <>
                    <button disabled={busy} onClick={() => setTarget(u)}>Password</button>
                    {u.has_mfa && <DangerButton disabled={busy} confirm={`Reset two-factor sign-in of ${u.email}? Make sure it is really them asking.`} onClick={() => change('DELETE', path(u, 'mfa'))}>Reset 2FA</DangerButton>}
                    <DangerButton disabled={busy} confirm={`Sign ${u.email} out on all devices?`} onClick={() => change('DELETE', path(u, 'sessions'))}>Sign out</DangerButton>
                    {u.disabled_at
                      ? <button disabled={busy} onClick={() => change('DELETE', path(u, 'disabled'))}>Enable</button>
                      : <DangerButton disabled={busy} confirm={`Disable ${u.email}? They lose access to all networks.`} onClick={() => change('PUT', path(u, 'disabled'))}>Disable</DangerButton>}
                  </>
                )}
              </td>
            </tr>
          ))}
        </Table>
      )}
    </>
  );
}

const UNVERIFIED = 'reports addresses as unverified, so people cannot sign in until you trust them. Do that only if they cannot change their own address there.';
const PRESETS: Record<string, { label: string; kind: 'oidc' | 'github'; issuer: string; hint?: string }> = {
  google: { label: 'Google', kind: 'oidc', issuer: 'https://accounts.google.com' },
  github: { label: 'GitHub', kind: 'github', issuer: 'https://github.com' },
  gitlab: { label: 'GitLab', kind: 'oidc', issuer: 'https://gitlab.com' },
  authentik: {
    label: 'Authentik', kind: 'oidc', issuer: 'https://AUTHENTIK/application/o/APPLICATION/',
    hint: `Use the OpenID Configuration Issuer of the provider. By default Authentik ${UNVERIFIED}`,
  },
  keycloak: { label: 'Keycloak', kind: 'oidc', issuer: 'https://KEYCLOAK/realms/REALM' },
  microsoft: { label: 'Microsoft Entra ID', kind: 'oidc', issuer: 'https://login.microsoftonline.com/TENANT-ID/v2.0', hint: `Entra ID ${UNVERIFIED}` },
  oidc: { label: 'Other (OpenID Connect)', kind: 'oidc', issuer: '' },
};

const PLACES = { both: 'App and admin panel', client: 'App only', admin: 'Admin panel only' };

function SessionDays({ provider, busy, save }: { provider: IdentityProvider; busy: boolean; save: (days: number) => Promise<unknown> }) {
  const [days, setDays] = useState(String(provider.session_days));
  return (
    <form className="row" onSubmit={(e) => { e.preventDefault(); void save(Number(days)); }}>
      <label className="check">
        <input type="number" min={1} max={90} required value={days} disabled={busy} aria-label={`Days until devices sign in to ${provider.name} again`} onChange={(e) => setDays(e.target.value)} /> days
      </label>
      {days !== String(provider.session_days) && <button disabled={busy}>Save</button>}
    </form>
  );
}

export function Providers() {
  const { data, change, busy, error } = useData<{ providers: IdentityProvider[]; settings: { callbacks: string[] } }>({
    providers: '/platform/providers', settings: '/platform/settings',
  });
  const [preset, setPreset] = useState('google');
  const { kind, issuer, label, hint } = PRESETS[preset]!;
  return (
    <>
      <p>Register an application with the service, then add it here. Redirect addresses to allow there:</p>
      <ul>{data?.settings.callbacks.map((url) => <li key={url}><code>{url}</code></li>)}</ul>
      <p className="muted">These services confirm who people are, so add only ones you trust. People have to be added as members first, unless <b>Groups of services</b> let them in.</p>
      <Alert>{error}</Alert>
      <Form className="card row" onSubmit={({ trust_email, recheck, session_days, ...values }) => change('POST', '/platform/providers', { ...values, kind, trust_email: trust_email === 'on', recheck: recheck === 'on', session_days: Number(session_days) })}>
        <label>Service
          <select value={preset} onChange={(e) => setPreset(e.target.value)}>
            {Object.entries(PRESETS).map(([key, p]) => <option key={key} value={key}>{p.label}</option>)}
          </select>
        </label>
        <label>Button name<input key={`name-${preset}`} name="name" defaultValue={preset === 'oidc' ? '' : label} maxLength={100} required /></label>
        <label>Address (issuer)<input key={preset} name="issuer" type="url" defaultValue={issuer} required /></label>
        <label>Client ID<input name="client_id" autoComplete="off" required /></label>
        <label>Client secret<input name="client_secret" type="password" autoComplete="off" required /></label>
        <label>Shown in
          <select name="place" defaultValue="both">
            {Object.entries(PLACES).map(([key, text]) => <option key={key} value={key}>{text}</option>)}
          </select>
        </label>
        <label>Devices sign in again after, days<input name="session_days" type="number" min={1} max={90} defaultValue={90} required /></label>
        {kind === 'oidc' && (
          <>
            <label className="check">
              <input name="trust_email" type="checkbox" /> Trust unverified addresses
            </label>
            <label className="check">
              <input name="recheck" type="checkbox" defaultChecked /> Check devices every hour
            </label>
          </>
        )}
        <button className="primary" disabled={busy}>Add service</button>
        {hint && <p className="muted" style={{ flexBasis: '100%', margin: 0 }}>{hint}</p>}
      </Form>
      {data && (
        <Table head={['Service', 'Unverified addresses', 'Sign in again after', 'Every hour', 'Shown in', '']} empty="No services. People sign in with passwords.">
          {data.providers.map((p) => (
            <tr key={p.id}>
              <td>
                {p.name}{!p.enabled && <span className="muted"> (off)</span>}<br />
                <small className="muted" style={{ overflowWrap: 'anywhere' }}>{p.issuer}<br />{p.client_id}</small>
              </td>
              <td>
                {p.kind === 'oidc' ? (
                  <label className="check">
                    <input type="checkbox" checked={p.trust_email} disabled={busy} onChange={(e) => change('PATCH', `/platform/providers/${p.id}`, { trust_email: e.target.checked })} /> trusted
                  </label>
                ) : 'refused'}
              </td>
              <td><SessionDays provider={p} busy={busy} save={(session_days) => change('PATCH', `/platform/providers/${p.id}`, { session_days })} /></td>
              <td>
                {p.kind === 'oidc' && (
                  <label className="check">
                    <input type="checkbox" checked={p.recheck} disabled={busy} onChange={(e) => change('PATCH', `/platform/providers/${p.id}`, { recheck: e.target.checked })} /> checked
                  </label>
                )}
              </td>
              <td>
                <select aria-label={`Where ${p.name} is shown`} value={p.place} disabled={busy} onChange={(e) => change('PATCH', `/platform/providers/${p.id}`, { place: e.target.value })}>
                  {Object.entries(PLACES).map(([key, text]) => <option key={key} value={key}>{text}</option>)}
                </select>
              </td>
              <td className="actions">
                <button disabled={busy} onClick={() => change('PATCH', `/platform/providers/${p.id}`, { enabled: !p.enabled })}>{p.enabled ? 'Turn off' : 'Turn on'}</button>
                <DangerButton disabled={busy} confirm={`Delete ${p.name}? People without a password will not be able to sign in.`} onClick={() => change('DELETE', `/platform/providers/${p.id}`)}>Delete</DangerButton>
              </td>
            </tr>
          ))}
        </Table>
      )}
    </>
  );
}

export function PlatformLog() {
  const { data, error } = useData<{ log: LogEntry[] }>({ log: '/platform/audit' });
  return <><Alert>{error}</Alert>{data && <Log entries={data.log} />}</>;
}
