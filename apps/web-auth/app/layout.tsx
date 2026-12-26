import type { ReactNode } from 'react';
import '@sitka/ui/theme.css';
import './account.css';

export const metadata = { title: 'Sitka' };

export default function Layout({ children }: { children: ReactNode }) {
  return <html lang="en"><body>{children}</body></html>;
}
