import { ScrollView, Text, View } from 'react-native';
import { Button } from './parts';
import { useTheme } from './theme';

/** What Google Play asks to tell before the first VPN: why it is needed and where data goes. Keep it in line with docs/privacy.md. */
export function Disclosure({ server, onAgree, onCancel }: { server: string; onAgree: () => void; onCancel: () => void }) {
  const { s } = useTheme();
  return (
    <ScrollView contentContainerStyle={s.center}>
      <View style={s.card}>
        <Text style={s.h1} accessibilityRole="header">Sitka needs a VPN</Text>
        <Text style={s.text}>Sitka uses the VPN service of Android to connect this phone to the devices in your networks. The tunnels are encrypted with WireGuard.</Text>
        <Text style={s.text}>Only traffic to your networks goes through the VPN. Other internet traffic does so only if you choose a device for internet access, and that device can then see it.</Text>
        <Text style={s.text}>Your server, {server}, receives your email, the name of this phone, its public key and network addresses, and when it is online. Other devices in a network see some of this too. The server cannot read the traffic between devices.</Text>
        <Text style={s.text}>The developers of Sitka receive nothing. There are no ads and no analytics.</Text>
        <Button primary onPress={onAgree}>Agree and continue</Button>
        <Button onPress={onCancel}>Not now</Button>
      </View>
    </ScrollView>
  );
}
