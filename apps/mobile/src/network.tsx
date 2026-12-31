import { useState } from 'react';
import { Linking, Pressable, Switch, Text, View } from 'react-native';
import { exitsOf, nobody, peerState, type Network, type Status } from '@sitka/ui/local-api';
import { call } from './core';
import { Alert, Button, useAction } from './parts';
import { useTheme } from './theme';

export function NetworkCard({ network: n, status: st, showAccount, busy, onToggle, onChange }: {
  network: Network; status?: Status; showAccount: boolean; busy: boolean; onToggle: () => void; onChange: () => Promise<void>;
}) {
  const { c, s } = useTheme();
  const [open, setOpen] = useState(false);
  const online = st?.peers.filter((p) => p.connected).length ?? 0;
  return (
    <View style={s.card}>
      <View style={s.row}>
        <View style={s.grow}>
          <Text style={s.h2}>{n.name} <Text style={s.muted}>{n.organization}</Text></Text>
          <Text style={s.muted} selectable={!!st?.ip}>{!st ? n.cidr : st.ip ? `This device: ${st.ip}` : 'Connecting…'}</Text>
          {showAccount && <Text style={s.muted}>{n.email}</Text>}
        </View>
        <Switch accessibilityLabel={`Connect to ${n.organization} / ${n.name}`} value={!!st} disabled={busy} onValueChange={onToggle}
          trackColor={{ true: c.accent, false: c.line }} thumbColor="#fff" />
      </View>
      {st?.error && <Alert>{st.error}</Alert>}
      {st?.exit && (st.exit_ready
        ? <Text style={s.muted}>Internet traffic goes through {st.exit}.</Text>
        : <Alert>Internet traffic is blocked: {st.exit} is not connected.</Alert>)}
      {st?.ip && (
        <Pressable accessibilityRole="button" accessibilityState={{ expanded: open }} hitSlop={8} onPress={() => setOpen(!open)}>
          <Text style={[s.text, { color: c.link }]}>{open ? 'Hide details' : `${online} of ${st.peers.length} devices`}</Text>
        </Pressable>
      )}
      {st?.ip && open && <Details network={n} status={st} onChange={onChange} />}
    </View>
  );
}

function Details({ network: n, status: st, onChange }: { network: Network; status: Status; onChange: () => Promise<void> }) {
  const { c, s } = useTheme();
  const { busy, error, run } = useAction();
  const exits = exitsOf(st);
  const exit = (device?: string) => run(() => call('exit', device ? { network: st.id, email: st.email, device } : {}).finally(onChange));
  return (
    <>
      <Alert>{error}</Alert>
      {st.local !== st.real && <Text style={s.muted}>Addresses {st.real} are shown as {st.local}, because another network uses the same ones.</Text>}
      {st.domain && <Text style={s.muted}>Names end with .{st.domain}</Text>}
      {st.peers.length === 0 && <Text style={s.muted}>{nobody(st)}</Text>}
      {st.peers.map((p) => {
        const [kind, text] = peerState(p);
        return (
          <View key={p.ip} style={[s.row, s.line]}>
            <View style={[s.dot, { backgroundColor: { on: c.ok, relay: c.relay, off: c.line }[kind] }]} />
            <View style={s.grow}>
              <Text style={s.text}>{p.name}</Text>
              <Text style={s.muted}>{[p.user, text].filter(Boolean).join(' · ')}</Text>
            </View>
            <Text style={s.mono} selectable>{p.ip}</Text>
          </View>
        );
      })}
      {st.routes.map((r) => (
        <Text key={r.real} style={s.muted}>Subnet {r.real} through {r.via}{r.local !== r.real && `, shown as ${r.local}`}</Text>
      ))}
      {st.sites.length > 0 && (
        <View style={[s.line, { gap: 8 }]}>
          <Text style={s.h2}>Sites</Text>
          <Text style={s.muted}>The network offers to open these sites through its devices. They then see which sites you open.</Text>
          {st.sites.map((x) => (
            <View key={x.domain} style={s.row}>
              <View style={s.grow}>
                <Text style={s.text}>{x.domain}</Text>
                <Text style={s.muted}>through {x.via}{x.used && !x.ready && ', which is not connected: the site does not open'}</Text>
              </View>
              <Switch accessibilityLabel={`Open ${x.domain} through ${x.via}`} value={x.used} disabled={busy}
                onValueChange={() => run(() => call(x.used ? 'unuse' : 'use', { network: st.id, email: st.email, site: x.domain }).finally(onChange))}
                trackColor={{ true: c.accent, false: c.line }} thumbColor="#fff" />
            </View>
          ))}
        </View>
      )}
      {!!st.domains?.length && (
        <View style={[s.line, { gap: 8 }]}>
          <Text style={s.h2}>Names in own domains</Text>
          <Text style={s.muted}>With a domain turned on, this network decides where these names lead. Turn on only domains that belong to your organization.</Text>
          {st.domains.map((x) => (
            <View key={x.domain} style={s.row}>
              <View style={s.grow}>
                <Text style={s.text}>{x.domain}</Text>
                <Text style={s.muted}>{x.names.join(', ') || 'no names yet'}</Text>
              </View>
              <Switch accessibilityLabel={`Use the names of ${st.network} in ${x.domain}`} value={x.used} disabled={busy}
                onValueChange={() => run(() => call(x.used ? 'unuse' : 'use', { network: st.id, email: st.email, site: x.domain }).finally(onChange))}
                trackColor={{ true: c.accent, false: c.line }} thumbColor="#fff" />
            </View>
          ))}
        </View>
      )}
      {n.authority && (
        <View style={[s.line, { gap: 8 }]}>
          <Text style={s.h2}>HTTPS</Text>
          <Text style={s.muted}>To open sites of {n.organization} in .sitka without warnings, add its certificate to this phone. Android lets only you do this; the page of your account has the file and the steps.</Text>
          <Button onPress={() => { void Linking.openURL(`${n.server}/account/`).catch(() => {}); }}>Open the page</Button>
        </View>
      )}
      {exits.length > 0 && (
        <View style={[s.line, { gap: 8 }]}>
          <Text style={s.h2}>Internet access</Text>
          <View style={s.wrap}>
            <Button chosen={!st.exit} disabled={busy} onPress={() => exit()}>Directly</Button>
            {exits.map((name) => <Button key={name} chosen={st.exit === name} disabled={busy} onPress={() => exit(name)}>{`Through ${name}`}</Button>)}
          </View>
        </View>
      )}
    </>
  );
}
