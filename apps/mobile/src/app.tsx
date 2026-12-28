import { useCallback, useEffect, useState } from 'react';
import { AppState, BackHandler, Linking, ScrollView, StatusBar, Text, View } from 'react-native';
import { SafeAreaProvider, SafeAreaView } from 'react-native-safe-area-context';
import { accountKey, host, merge, networkKey, type Account, type Network, type State } from '@sitka/ui/local-api';
import { allowed, call, connect } from './core';
import { Disclosure } from './disclosure';
import { NetworkCard } from './network';
import { Alert, Backdrop, Button, Logo, useAction } from './parts';
import { AddAccount } from './sign-in';
import { useTheme } from './theme';

/** Follows the core while the app is on the screen: its state often, lists on servers rarely. */
function useCore() {
  const [state, setState] = useState<State>();
  const [failure, setFailure] = useState('');
  const guard = useCallback(async (load: () => Promise<Partial<State>>) => {
    try {
      const part = await load();
      setState((old) => ({ accounts: [], networks: [], problems: [], status: [], ...old, ...part }));
      setFailure('');
    } catch (e) {
      setFailure((e as Error).message);
    }
  }, []);
  const refresh = useCallback(() => guard(async () => {
    const [accounts, status] = await Promise.all([call('accounts'), call('status')]);
    return { accounts, status };
  }), [guard]);
  const reload = useCallback(async () => {
    await refresh();
    await guard(async () => {
      const { networks, problems } = await call('networks');
      return { networks: networks ?? [], problems: problems ?? [] };
    });
  }, [guard, refresh]);
  useEffect(() => {
    let timers: ReturnType<typeof setInterval>[] = [];
    const follow = (visible: boolean) => {
      timers.forEach(clearInterval);
      timers = [];
      if (!visible) return;
      void reload();
      timers = [setInterval(refresh, 2000), setInterval(reload, 30_000)];
    };
    follow(true);
    const watch = AppState.addEventListener('change', (s) => follow(s === 'active'));
    return () => { follow(false); watch.remove(); };
  }, [refresh, reload]);
  return { state, failure, refresh, reload };
}

export function App() {
  const { c, s } = useTheme();
  return (
    <SafeAreaProvider>
      <StatusBar barStyle={c.dark ? 'light-content' : 'dark-content'} />
      <View style={s.screen}>
        <Backdrop />
        <SafeAreaView style={s.grow}><Main /></SafeAreaView>
      </View>
    </SafeAreaProvider>
  );
}

function Main() {
  const { s } = useTheme();
  const { state, failure, refresh, reload } = useCore();
  const [adding, setAdding] = useState(false);
  const [explaining, explain] = useState<Network>(); // it waits for the consent to a VPN
  const { busy, error, run } = useAction();
  useEffect(() => {
    if (!adding && !explaining) return;
    const back = BackHandler.addEventListener('hardwareBackPress', () => { setAdding(false); explain(undefined); return true; });
    return () => back.remove();
  }, [adding, explaining]);

  if (!state) return <View style={s.center}><Alert>{failure}</Alert></View>;
  const { accounts } = state;
  if (adding || accounts.length === 0) {
    return <AddAccount first={accounts.length === 0} onCancel={() => setAdding(false)} onDone={() => { setAdding(false); void reload(); }} />;
  }
  const request = (n: Network) => ({ network: n.id, email: n.email });
  const up = (n: Network) => run(() => connect(request(n)).finally(refresh));
  if (explaining) {
    return <Disclosure server={host(explaining.server)} onCancel={() => explain(undefined)} onAgree={() => { explain(undefined); void up(explaining); }} />;
  }
  const rows = merge(state);
  return (
    <ScrollView contentContainerStyle={s.page}>
      <View style={{ paddingVertical: 6 }}><Logo height={34} /></View>
      <Alert>{error || failure}</Alert>
      {state.problems.map((p) => <Alert key={p}>{p}</Alert>)}
      {rows.length === 0 && <Text style={s.muted}>No networks yet. An administrator can give this account access.</Text>}
      {rows.map(({ network: n, status }) => (
        <NetworkCard key={networkKey(n)} network={n} status={status} showAccount={accounts.length > 1} busy={busy} onChange={refresh}
          onToggle={async () => {
            if (status) await run(() => call('down', request(n)).finally(refresh));
            else if (await allowed()) await up(n);
            else explain(n);
          }} />
      ))}
      <Text style={[s.h2, { paddingTop: 10 }]}>Accounts</Text>
      {accounts.map((a) => <AccountCard key={accountKey(a)} account={a} busy={busy} onSignOut={() => run(async () => { await call('logout', a); await reload(); })} />)}
      <Button onPress={() => setAdding(true)}>Add account</Button>
    </ScrollView>
  );
}

function AccountCard({ account: a, busy, onSignOut }: { account: Account; busy: boolean; onSignOut: () => void }) {
  const { s } = useTheme();
  const [asking, ask] = useState(false);
  return (
    <View style={s.card}>
      <View><Text style={s.text}>{a.email}</Text><Text style={s.muted}>{host(a.server)}</Text></View>
      {asking && <Text style={s.muted}>Disconnect its networks and sign out?</Text>}
      <View style={s.wrap}>
        {asking ? (
          <><Button danger disabled={busy} onPress={onSignOut}>Sign out</Button><Button onPress={() => ask(false)}>Cancel</Button></>
        ) : (
          <><Button onPress={() => { void Linking.openURL(`${a.server}/account/`).catch(() => {}); }}>Devices and password</Button><Button onPress={() => ask(true)}>Sign out</Button></>
        )}
      </View>
    </View>
  );
}
