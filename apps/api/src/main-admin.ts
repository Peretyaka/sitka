import { adminControllers } from './admin.js';
import { requireEnv } from './db.js';
import { serve } from './http.js';

await serve('api-admin', adminControllers, requireEnv('BASE_URL'));
