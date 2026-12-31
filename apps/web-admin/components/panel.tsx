import { useEffect, useState, type FC } from 'react';
import { Alert, api, FadeScroll, Logo } from '@sitka/ui';
import { Rules } from './access';
import { ApiKeys } from './api-keys';
import { Connections } from './connections';
import { Devices, Groups, Keys, Members, Names, Networks, OrganizationLog, Routers, Routes } from './organization';
import { Organizations, PlatformLog, Providers, Users } from './platform';
import { ProviderRules } from './rules';
import type { Me } from './types';

export interface SectionProps { org: string; me: Me; reloadMe: () => void }

const ORGANIZATION: Record<string, FC<SectionProps>> = {
  Members, Groups, Networks, Rules, Devices, 'Server keys': Keys, Routes, Routers, DNS: Names, 'API keys': ApiKeys, Connections, Log: OrganizationLog,
};
const PLATFORM: Record<string, FC<SectionProps>> = {
  Organizations, Users, 'Sign-in services': Providers, 'Groups of services': ProviderRules, 'Sign-ins': Connections, 'Platform log': PlatformLog,
};

/** The address keeps the place: #<organization id>/<section>, or #platform/<section>. */
function usePlace() {
  const [hash, setHash] = useState('');
  useEffect(() => {
    const read = () => setHash(decodeURIComponent(location.hash.slice(1)));
    read();
    addEventListener('hashchange', read);
    return () => removeEventListener('hashchange', read);
  }, []);
  const [scope = '', section = ''] = hash.split('/');
  return { scope, section };
}

export function Panel({ onSignedOut }: { onSignedOut: () => void }) {
  const [me, setMe] = useState<Me>();
  const [error, setError] = useState('');
  const { scope, section } = usePlace();
  const reloadMe = () => { api<Me>('GET', '/me').then(setMe, (e: Error) => setError(e.message)); };
  useEffect(reloadMe, []);
  if (!me) return <main className="content"><Alert>{error}</Alert></main>;

  const managed = me.organizations.filter((o) => o.role !== 'member');
  const org = managed.find((o) => o.id === scope) ?? managed[0];
  const platform = me.is_platform_admin && (scope === 'platform' || !org);
  const sections = platform ? PLATFORM : ORGANIZATION;
  const current = Object.hasOwn(sections, section) ? section : Object.keys(sections)[0]!;
  const Section = sections[current]!;
  const place = `${platform ? 'platform' : org?.id}/${current}`; // a new place starts from the top

  const links = (names: string[], prefix: string, active: boolean) => names.map((name) => (
    <a key={name} href={`#${prefix}/${encodeURIComponent(name)}`} aria-current={active && name === current ? 'page' : undefined}>{name}</a>
  ));
  return (
    <div className="panel">
      <nav className="side glass">
        <Logo />
        {org && (
          <select aria-label="Organization" value={org.id} onChange={(e) => { location.hash = `${e.target.value}/${platform ? '' : current}`; }}>
            {managed.map((o) => <option key={o.id} value={o.id}>{o.name}</option>)}
          </select>
        )}
        <FadeScroll current={place}>
          {org && links(Object.keys(ORGANIZATION), org.id, !platform)}
          {me.is_platform_admin && <><div className="group">Platform</div>{links(Object.keys(PLATFORM), 'platform', platform)}</>}
        </FadeScroll>
        <div className="bottom">
          {me.email}<br />
          <button className="link" onClick={() => api('POST', '/logout').then(onSignedOut, (e: Error) => setError(e.message))}>Sign out</button>
        </div>
      </nav>
      <main key={place} className="content">
        <h1>{current}</h1>
        <Alert>{error}</Alert>
        <Section org={platform ? '' : `/organizations/${org!.id}`} me={me} reloadMe={reloadMe} />
      </main>
    </div>
  );
}
