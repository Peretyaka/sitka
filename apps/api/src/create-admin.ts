import { hashPassword } from './auth.js';
import type { Db } from './db.js';

/** Creates a platform admin, who owns the given organization. Without a password they sign in only through SSO. */
export async function createAdmin(db: Db, email: string, password: string | null, organization: string) {
  const password_hash = password === null ? null : await hashPassword(password);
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

/** Lets an admin enrol a new second factor and ends their admin sessions. */
export async function resetMfa(db: Db, email: string) {
  await db.transaction().execute(async (tx) => {
    const { id } = await tx.selectFrom('users').select('id').where('email', '=', email)
      .executeTakeFirstOrThrow(() => new Error(`no such user: ${email}`));
    await tx.deleteFrom('admin_totp').where('user_id', '=', id).execute();
    await tx.deleteFrom('admin_sessions').where('user_id', '=', id).execute();
  });
}
