import { requireEnv } from './db.js';
import { everyMinute, serve } from './http.js';
import { publicControllers } from './public.js';
import { recheckSessions } from './recheck.js';
import { secretsKey } from './secrets.js';

secretsKey();
await serve('api-public', publicControllers, requireEnv('BASE_URL'), undefined,
  (db) => everyMinute('Recheck', () => recheckSessions(db)));
