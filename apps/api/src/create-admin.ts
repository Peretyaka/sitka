import { hashPassword } from './auth.js';
import type { Db } from './db.js';

/** Creates the first platform admin, who owns the given organization. */
export async function createAdmin(db: Db, email: string, password: string, organization: string) {
  const password_hash = await hashPassword(password);
  return db.transaction().execute(async (tx) => {
    const user = await tx.insertInto('users').values({ email, name: '', password_hash, is_platform_admin: true })
      .returning('id').executeTakeFirstOrThrow();
    const org = await tx.insertInto('organizations').values({ name: organization })
      .onConflict((c) => c.column('name').doUpdateSet({ name: organization }))
      .returning('id').executeTakeFirstOrThrow();
    await tx.insertInto('organization_members')
      .values({ organization_id: org.id, user_id: user.id, role: 'owner' }).execute();
    return { user_id: user.id, organization_id: org.id };
  });
}
