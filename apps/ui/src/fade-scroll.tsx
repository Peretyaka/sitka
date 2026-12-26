import { useEffect, useRef, type ReactNode } from 'react';

/**
 * A list that scrolls without a scrollbar: an edge fades out while there is more behind it.
 * When `current` changes, the item marked with aria-current comes into view.
 */
export function FadeScroll({ children, current }: { children: ReactNode; current?: string }) {
  const ref = useRef<HTMLDivElement>(null);
  const update = () => {
    const e = ref.current;
    if (!e) return;
    e.toggleAttribute('data-above', e.scrollTop > 1);
    e.toggleAttribute('data-below', e.scrollTop + e.clientHeight < e.scrollHeight - 1);
  };
  useEffect(update); // the list may have changed
  useEffect(() => {
    const observer = new ResizeObserver(update);
    observer.observe(ref.current!);
    return () => observer.disconnect();
  }, []);
  useEffect(() => {
    ref.current?.querySelector('[aria-current]:not([aria-current=false])')?.scrollIntoView({ block: 'nearest' });
  }, [current]);
  return <div ref={ref} className="fade-scroll" onScroll={update}>{children}</div>;
}
