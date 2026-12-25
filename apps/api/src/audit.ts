import type { User } from './auth.js';
import type { Db } from './db.js';

export const audit = (db: Db, actor: User, organization_id: string | null, action: string, details: object) =>
  db.insertInto('audit_log')
    .values({ actor_id: actor.id, organization_id, action, details: JSON.stringify(details) }).execute();
