import { NotFoundException } from '@nestjs/common';
import type { User } from './auth.js';
import type { Db, Role } from './db.js';

/** Returns the caller's role, or 404 when they do not manage the organization. An API key is never an owner. */
export async function managerRole(db: Db, user: User, org: string): Promise<Role> {
  if (user.api_key?.organization_id === org) return 'admin';
  const row = await db.selectFrom('organization_members').select('role')
    .where('organization_id', '=', org).where('user_id', '=', user.id)
    .where('role', 'in', ['owner', 'admin']).executeTakeFirst();
  if (!row) throw new NotFoundException('not found');
  return row.role;
}
