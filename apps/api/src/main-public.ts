import { requireEnv } from './db.js';
import { serve } from './http.js';
import { publicControllers } from './public.js';

await serve('api-public', publicControllers, requireEnv('BASE_URL'));
