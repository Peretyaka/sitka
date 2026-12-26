import { createRoot } from 'react-dom/client';
import '@sitka/ui/theme.css';
import './app.css';
import { App } from './app';

createRoot(document.getElementById('root')!).render(<App />);
