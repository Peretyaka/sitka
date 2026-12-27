import { useEffect, useRef, useState } from 'react';
import { Linking, ScrollView, Text, TextInput, View } from 'react-native';
import { serverUrl, type SignIn } from '@sitka/ui/local-api';
import { call } from './core';
import { Alert, Button, Logo, useAction } from './parts';
import { useTheme } from './theme';

export function AddAccount({ first, onCancel, onDone }: { first: boolean; onCancel: () => void; onDone: () => void }) {
  const { c, s } = useTheme();
  const { busy, error, run } = useAction();
  const [server, setServer] = useState('');
  const [waiting, setWaiting] = useState<SignIn>();
  const current = useRef<SignIn>(undefined); // a cancelled sign-in must not close the next one
  useEffect(() => () => { current.current = undefined; }, []);

  const start = () => run(async () => {
    const signIn = await call('signin', { server: serverUrl(server) });
    current.current = signIn;
    setWaiting(signIn);
    await Linking.openURL(signIn.url).catch(() => {}); // the address is on the screen as well
    try {
      await call('signin-wait', { server: signIn.server, secret: signIn.secret });
      if (current.current === signIn) onDone();
    } catch (e) {
      if (current.current === signIn) { setWaiting(undefined); throw e; }
    }
  });
  const cancel = () => { current.current = undefined; setWaiting(undefined); onCancel(); };

  return (
    <ScrollView contentContainerStyle={s.center} keyboardShouldPersistTaps="handled">
      <View style={s.card}>
        {waiting ? (
          <>
            <Text style={s.h1}>Continue in the browser</Text>
            <Text style={s.text}>The page must show this code:</Text>
            <Text style={s.code}>{waiting.code}</Text>
            <Text style={s.muted}>If it did not open, use this address on any device:</Text>
            <Text style={s.mono} selectable>{waiting.url}</Text>
            <Button primary onPress={() => { void Linking.openURL(waiting.url).catch(() => {}); }}>Open again</Button>
            <Button onPress={cancel}>Cancel</Button>
          </>
        ) : (
          <>
            <View style={{ alignItems: 'center', paddingBottom: 14 }}><Logo stacked height={140} /></View>
            <Text style={s.h1}>{first ? 'Welcome to Sitka' : 'Add account'}</Text>
            <Text style={s.muted}>{first ? 'Enter the address of your server. You can add more accounts later.' : 'Accounts you already use stay signed in.'}</Text>
            <Alert>{error}</Alert>
            <TextInput style={s.input} accessibilityLabel="Server" placeholder="vpn.example.com" placeholderTextColor={c.muted}
              autoCapitalize="none" autoCorrect={false} keyboardType="url" value={server} onChangeText={setServer} onSubmitEditing={start} />
            <Button primary disabled={!server.trim()} onPress={() => { if (!busy || !current.current) void start(); }}>Sign in with a browser</Button>
            {!first && <Button onPress={onCancel}>Cancel</Button>}
          </>
        )}
      </View>
    </ScrollView>
  );
}
