import { requireEnv } from './db.js';
import { serve } from './http.js';
import { accessMiddleware, ChangeFeed } from './internal.js';

const feed = new ChangeFeed(requireEnv('DATABASE_URL'));
await serve('api-internal', [], undefined, (db) => accessMiddleware(db, feed, requireEnv('INTERNAL_SECRET')));
