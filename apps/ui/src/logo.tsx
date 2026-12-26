/**
 * The mark is a heraldic fret: two bands woven through a diamond. The letters share its
 * weight, flat ends and 45 degree corners. In LINE, the top of the mark meets the top of
 * the k, and its centre is the middle of the small letters. In STACK both are equally wide.
 */
const WORD = 'M22 25.5H8.5L3.5 30.5V32L8.5 37H17L22 42V43.5L17 48.5H2.5M33 22V52M48 10V43.5L53 48.5H60M40.5 25.5H60M70.5 8V52M89 21.5 73.5 37 89 52.5M118.5 22V52M118.5 25.5H105.5L98.5 32.5V41.5L105.5 48.5H118.5';
const LINE = [
  'M-72.52 10.48L-61.91 21.09M-54.14 28.86L-37.86 45.14M-30.09 52.91L-19.48 63.52',
  'M-19.48 10.48L-42.11 33.11M-49.89 40.89L-72.52 63.52',
  'M-37.86 21.09L-46 12.95L-70.05 37L-61.91 45.14M-54.14 52.91L-46 61.05L-21.95 37L-30.09 28.86',
];
const STACK = [
  'M6.13 6.13L28.17 28.17M44.08 44.08L77.92 77.92M93.83 93.83L115.87 115.87',
  'M115.87 6.13L68.95 53.05M53.05 68.95L6.13 115.87',
  'M77.92 28.17L61 11.25L11.25 61L28.17 77.92M44.08 93.83L61 110.75L110.75 61L93.83 44.08',
];
const COLORS = ['var(--logo-1)', 'var(--logo-2)', 'currentColor'];

export function Logo({ stacked, className = '' }: { stacked?: boolean; className?: string }) {
  return (
    <svg className={`logo ${className}`} viewBox={stacked ? '0 0 122 190' : '-76 7 198 60'} role="img" aria-label="Sitka">
      <g fill="none" strokeWidth={stacked ? 14.5 : 7}>
        {(stacked ? STACK : LINE).map((d, i) => <path key={d} d={d} stroke={COLORS[i]} />)}
      </g>
      <g transform={stacked ? 'translate(0 136)' : undefined}>
        <path d={WORD} fill="none" stroke="currentColor" strokeWidth="7" strokeMiterlimit="10" />
        <path d="M33 8l5.7 5.7-5.7 5.7-5.7-5.7Z" fill="var(--logo-1)" />
      </g>
    </svg>
  );
}

/** Above sign-in forms: in one line, or stacked on a phone. The hidden one is not read aloud. */
export const Brand = () => <div className="brand"><Logo className="on-wide" /><Logo stacked className="on-phone" /></div>;
