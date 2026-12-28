import { DOT, LINE, STACK, WORD } from './logo-paths';

const COLORS = ['var(--logo-1)', 'var(--logo-2)', 'currentColor'];

export function Logo({ stacked, className = '' }: { stacked?: boolean; className?: string }) {
  return (
    <svg className={`logo ${className}`} viewBox={stacked ? '0 0 122 190' : '-76 7 198 60'} role="img" aria-label="Sitka">
      <g fill="none" strokeWidth={stacked ? 14.5 : 7}>
        {(stacked ? STACK : LINE).map((d, i) => <path key={d} d={d} stroke={COLORS[i]} />)}
      </g>
      <g transform={stacked ? 'translate(0 136)' : undefined}>
        <path d={WORD} fill="none" stroke="currentColor" strokeWidth="7" strokeMiterlimit="10" />
        <path d={DOT} fill="var(--logo-1)" />
      </g>
    </svg>
  );
}

/** Above sign-in forms: in one line, or stacked on a phone. The hidden one is not read aloud. */
export const Brand = () => <div className="brand"><Logo className="on-wide" /><Logo stacked className="on-phone" /></div>;
