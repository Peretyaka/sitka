import type { ReactNode } from 'react';
import '@sitka/ui/theme.css';
import './admin.css';

export const metadata = { title: 'Sitka admin' };

export default function Layout({ children }: { children: ReactNode }) {
  return <html lang="en"><body>{children}</body></html>;
}
