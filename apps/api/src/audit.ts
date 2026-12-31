import type { User } from './auth.js';
import type { Db } from './db.js';

/** What a script does is recorded under the name of its key. */
export const audit = (db: Db, actor: User, organization_id: string | null, action: string, details: object) =>
  db.insertInto('audit_log')
    .values({ actor_id: actor.id, actor_name: actor.api_key ? `API key ${actor.name}` : null, organization_id, action, details: JSON.stringify(details) }).execute();
