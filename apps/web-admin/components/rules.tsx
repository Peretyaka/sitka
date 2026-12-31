import { useState } from 'react';
import { Alert, Form } from '@sitka/ui';
import { DangerButton, Table, useData } from './common';
import type { IdentityProvider, PlatformGroup, ProviderRule } from './types';

/** What groups at a sign-in service mean here. */
export function ProviderRules() {
  const { data, change, busy, error } = useData<{
    providers: IdentityProvider[]; rules: ProviderRule[]; organizations: { id: string; name: string }[]; groups: PlatformGroup[];
  }>({ providers: '/platform/providers', rules: '/platform/rules', organizations: '/platform/organizations', groups: '/platform/groups' });
  const [organization, setOrganization] = useState('');
  if (!data) return <Alert>{error}</Alert>;
  const providers = data.providers.filter((p) => p.kind === 'oidc');
  const org = organization || data.organizations[0]?.id;
  if (!providers.length || !org) return <><Alert>{error}</Alert><p className="muted">First add a service with OpenID Connect and an organization.</p></>;
  return (
    <>
      <p className="muted">
        At every sign-in and hourly check, groups at the service decide who is in the groups and has the role admin that are named here.
        Changes made by hand to those do not last. Owners are never changed.
      </p>
      <Alert>{error}</Alert>
      <Form className="card row" onSubmit={({ target, ...values }) => change('POST', '/platform/rules', {
        ...values, organization_id: org, ...(target === 'admin' || target === 'member' ? { role: target } : { group_id: target }),
      })}>
        <label>Service
          <select name="provider_id">{providers.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}</select>
        </label>
        <label>Group at the service<input name="external" maxLength={500} required /></label>
        <label>Organization
          <select value={org} onChange={(e) => setOrganization(e.target.value)}>{data.organizations.map((o) => <option key={o.id} value={o.id}>{o.name}</option>)}</select>
        </label>
        <label>Gives
          <select name="target" key={org}>
            <option value="member">Membership</option>
            <option value="admin">Role admin</option>
            {data.groups.filter((g) => g.organization_id === org).map((g) => <option key={g.id} value={g.id}>Group {g.name}</option>)}
          </select>
        </label>
        <button className="primary" disabled={busy}>Add rule</button>
      </Form>
      <Table head={['Service', 'Group there', 'Organization', 'Gives', '']} empty="No rules. Groups are managed by hand.">
        {data.rules.map((r) => (
          <tr key={r.id}>
            <td>{r.provider}</td><td><code>{r.external}</code></td><td>{r.organization}</td>
            <td>{r.group ? `Group ${r.group}` : r.role === 'admin' ? 'Role admin' : 'Membership'}</td>
            <td className="actions"><DangerButton disabled={busy} confirm="Delete this rule? What it has given to people stays." onClick={() => change('DELETE', `/platform/rules/${r.id}`)}>Delete</DangerButton></td>
          </tr>
        ))}
      </Table>
      {providers.map((p) => (
        <p key={p.id} style={{ marginTop: '1rem' }}><label className="check">
          <input type="checkbox" checked={p.create_accounts} disabled={busy} onChange={(e) => change('PATCH', `/platform/providers/${p.id}`, { create_accounts: e.target.checked })} />
          {p.name}: create accounts for new people who are in one of these groups
        </label></p>
      ))}
    </>
  );
}
