import { useState } from 'react';
import { Pressable, Switch, Text, View } from 'react-native';
import { exitsOf, peerState, type Network, type Status } from '@sitka/ui/local-api';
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
      {st?.ip && open && <Details status={st} onChange={onChange} />}
    </View>
  );
}

function Details({ status: st, onChange }: { status: Status; onChange: () => Promise<void> }) {
  const { c, s } = useTheme();
  const { busy, error, run } = useAction();
  const exits = exitsOf(st);
  const exit = (device?: string) => run(() => call('exit', device ? { network: st.id, email: st.email, device } : {}).finally(onChange));
  return (
    <>
      <Alert>{error}</Alert>
      {st.local !== st.real && <Text style={s.muted}>Addresses {st.real} are shown as {st.local}, because another network uses the same ones.</Text>}
      {st.domain && <Text style={s.muted}>Names end with .{st.domain}</Text>}
      {st.peers.length === 0 && <Text style={s.muted}>No other devices yet.</Text>}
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
