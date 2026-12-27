import { StyleSheet, useColorScheme } from 'react-native';

// The palette of apps/ui/src/theme.css, where the meaning of each colour is described.
const light = {
  bg: '#f1efe9', text: '#2a2110', muted: '#5c5038', accent: '#ffb224', onAccent: '#2a1c00', link: '#7a4900',
  ok: '#1d7550', relay: '#6a4bb5', danger: '#b3261e', logo1: '#f59a00', logo2: '#e2502a', glow1: '#ffd98a', glow2: '#f8c9b6',
  line: 'rgba(42,33,16,.16)', card: 'rgba(255,255,255,.74)', field: 'rgba(255,255,255,.85)', rim: 'rgba(255,255,255,.95)', dark: false,
};
const dark: typeof light = {
  bg: '#15120b', text: '#f4eee0', muted: '#bfb39b', accent: '#ffbe45', onAccent: '#2a1c00', link: '#ffbe45',
  ok: '#66d2a0', relay: '#b9a2f5', danger: '#f5958d', logo1: '#ffb832', logo2: '#ff7d55', glow1: '#6b4a08', glow2: '#55281a',
  line: 'rgba(244,238,224,.16)', card: 'rgba(255,255,255,.06)', field: 'rgba(255,255,255,.08)', rim: 'rgba(255,255,255,.18)', dark: true,
};

const build = (c: typeof light) => ({
  c,
  s: StyleSheet.create({
    screen: { flex: 1, backgroundColor: c.bg },
    page: { padding: 16, gap: 12 },
    center: { flexGrow: 1, justifyContent: 'center', padding: 16 },
    card: { backgroundColor: c.card, borderColor: c.rim, borderWidth: StyleSheet.hairlineWidth, borderRadius: 22, padding: 18, gap: 10 },
    row: { flexDirection: 'row', alignItems: 'center', gap: 12 },
    wrap: { flexDirection: 'row', flexWrap: 'wrap', gap: 8 },
    grow: { flex: 1 },
    h1: { color: c.text, fontSize: 22, fontWeight: '700' },
    h2: { color: c.text, fontSize: 17, fontWeight: '600' },
    text: { color: c.text, fontSize: 15, lineHeight: 22 },
    muted: { color: c.muted, fontSize: 14, lineHeight: 20 },
    mono: { color: c.text, fontFamily: 'monospace', fontSize: 14 },
    code: { color: c.text, fontFamily: 'monospace', fontSize: 28, fontWeight: '700', letterSpacing: 2, textAlign: 'center' },
    alert: { color: c.danger, borderColor: c.danger, borderWidth: 1, borderRadius: 12, padding: 10, fontSize: 14 },
    input: { color: c.text, backgroundColor: c.field, borderColor: c.line, borderWidth: 1, borderRadius: 14, paddingHorizontal: 14, minHeight: 48, fontSize: 16 },
    button: { minHeight: 48, borderRadius: 24, paddingHorizontal: 18, alignItems: 'center', justifyContent: 'center', backgroundColor: c.field, borderColor: c.line, borderWidth: 1 },
    primary: { backgroundColor: c.accent, borderColor: 'transparent' },
    chosen: { borderColor: c.link, borderWidth: 2 },
    buttonText: { color: c.text, fontSize: 16, fontWeight: '500' },
    line: { borderTopColor: c.line, borderTopWidth: StyleSheet.hairlineWidth, paddingTop: 10 },
    dot: { width: 9, height: 9, borderRadius: 5 },
  }),
});
const themes = { light: build(light), dark: build(dark) };
export const useTheme = () => themes[useColorScheme() === 'dark' ? 'dark' : 'light'];
