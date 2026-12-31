import { text } from 'node:stream/consumers';
import { email, newPassword } from './auth.js';
import { createAdmin, resetMfa } from './create-admin.js';
import { connect, requireEnv } from './db.js';
import { migrate, migrated } from './migrate.js';

const [command, ...rest] = process.argv.slice(2);
const ssoOnly = command === 'create-admin' && rest.includes('--sso-only');
const args = ssoOnly ? rest.filter((arg) => arg !== '--sso-only') : rest;
if (command === 'migrate' && args.length === 0) {
  await migrate(requireEnv('DATABASE_URL'), process.env.MANAGE_DB_ROLES === 'false' ? undefined : {
    sitka_public: requireEnv('PUBLIC_DB_PASSWORD'),
    sitka_admin: requireEnv('ADMIN_DB_PASSWORD'),
  });
} else if (command === 'wait' && args.length === 0) {
  await migrated(requireEnv('DATABASE_URL'));
} else if (command === 'create-admin' && args[0] && args.length <= 2 && !args.some((arg) => arg.startsWith('-'))) {
  const address = email.parse(args[0]);
  const password = ssoOnly ? null : newPassword.parse((await text(process.stdin)).replace(/\r?\n$/, ''));
  const db = connect(requireEnv('DATABASE_URL'));
  try {
    await createAdmin(db, address, password, args[1] ?? 'default');
    console.log(`created admin ${address}`);
    if (ssoOnly && !await db.selectFrom('identity_providers').select('id').where('enabled', '=', true).executeTakeFirst()) {
      console.log('there are no sign-in services yet: an admin with a password has to add one in the panel first');
    }
  } finally {
    await db.destroy();
  }
} else if (command === 'reset-mfa' && args[0] && args.length === 1) {
  const address = email.parse(args[0]);
  const db = connect(requireEnv('DATABASE_URL'));
  await resetMfa(db, address).finally(() => db.destroy());
  console.log(`${address} will set up two-factor sign-in again`);
} else {
  console.error(`usage:
  cli migrate
  cli wait                                until migrations are applied
  cli create-admin EMAIL [ORGANIZATION]   (password is read from stdin)
      --sso-only                          without a password, to sign in only through a sign-in service
  cli reset-mfa EMAIL                     for an admin who lost the authenticator app`);
  process.exit(2);
}
