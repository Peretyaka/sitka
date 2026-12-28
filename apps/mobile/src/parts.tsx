import { useState, type ReactNode } from 'react';
import { Pressable, StyleSheet, Text, useWindowDimensions } from 'react-native';
import Svg, { Defs, G, Path, RadialGradient, Rect, Stop } from 'react-native-svg';
import { DOT, LINE, STACK, WORD } from '@sitka/ui/logo-paths';
import { useTheme } from './theme';

export function Logo({ stacked, height }: { stacked?: boolean; height: number }) {
  const { c } = useTheme();
  const [w, h] = stacked ? [122, 190] : [198, 60];
  return (
    <Svg width={height * w / h} height={height} viewBox={stacked ? '0 0 122 190' : '-76 7 198 60'} accessibilityLabel="Sitka">
      <G fill="none" strokeWidth={stacked ? 14.5 : 7}>
        {(stacked ? STACK : LINE).map((d, i) => <Path key={d} d={d} stroke={[c.logo1, c.logo2, c.text][i]} />)}
      </G>
      <G y={stacked ? 136 : 0}>
        <Path d={WORD} fill="none" stroke={c.text} strokeWidth={7} strokeMiterlimit={10} />
        <Path d={DOT} fill={c.logo1} />
      </G>
    </Svg>
  );
}

/** The light behind the glass. */
export function Backdrop() {
  const { c } = useTheme();
  const { width, height } = useWindowDimensions();
  const glow = (id: string, color: string) => (
    <RadialGradient key={id} id={id} cx="50%" cy="50%" r="50%">
      <Stop offset="0" stopColor={color} stopOpacity={1} /><Stop offset="1" stopColor={color} stopOpacity={0} />
    </RadialGradient>
  );
  return (
    <Svg style={StyleSheet.absoluteFill} width={width} height={height} pointerEvents="none" importantForAccessibility="no-hide-descendants">
      <Defs>{glow('a', c.glow1)}{glow('b', c.glow2)}</Defs>
      <Rect x={-width * .7} y={-height * .25} width={width * 1.6} height={height * .6} fill="url(#a)" />
      <Rect x={width * .1} y={height * .68} width={width * 1.5} height={height * .6} fill="url(#b)" />
    </Svg>
  );
}

export function Button({ children, primary, danger, chosen, disabled, onPress }: {
  children: string; primary?: boolean; danger?: boolean; chosen?: boolean; disabled?: boolean; onPress: () => void;
}) {
  const { c, s } = useTheme();
  return (
    <Pressable accessibilityRole="button" accessibilityState={{ disabled, selected: chosen }} disabled={disabled} onPress={onPress}
      style={({ pressed }) => [s.button, primary && s.primary, chosen && s.chosen, (disabled || pressed) && { opacity: .6 }]}>
      <Text style={[s.buttonText, primary && { color: c.onAccent }, danger && { color: c.danger }]}>{children}</Text>
    </Pressable>
  );
}

export function Alert({ children }: { children?: ReactNode }) {
  const { s } = useTheme();
  return children ? <Text accessibilityRole="alert" style={s.alert}>{children}</Text> : null;
}

/** Runs one action at a time and keeps its error for the screen. */
export function useAction() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const run = async (action: () => Promise<unknown>) => {
    setBusy(true);
    setError('');
    try { await action(); } catch (e) { setError((e as Error).message); } finally { setBusy(false); }
  };
  return { busy, error, run };
}
