import { requireEnv } from './db.js';
import { serve } from './http.js';
import { publicControllers } from './public.js';
import { secretsKey } from './secrets.js';

secretsKey();
await serve('api-public', publicControllers, requireEnv('BASE_URL'));
