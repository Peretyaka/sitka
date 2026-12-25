import { text } from 'node:stream/consumers';
import { email, newPassword } from './auth.js';
import { createAdmin, resetMfa } from './create-admin.js';
import { connect, requireEnv } from './db.js';
import { migrate, migrated } from './migrate.js';

const [command, ...args] = process.argv.slice(2);
if (command === 'migrate' && args.length === 0) {
  await migrate(requireEnv('DATABASE_URL'), process.env.MANAGE_DB_ROLES === 'false' ? undefined : {
    sitka_public: requireEnv('PUBLIC_DB_PASSWORD'),
    sitka_admin: requireEnv('ADMIN_DB_PASSWORD'),
  });
} else if (command === 'wait' && args.length === 0) {
  await migrated(requireEnv('DATABASE_URL'));
} else if (command === 'create-admin' && args[0] && args.length <= 2) {
  const address = email.parse(args[0]);
  const password = newPassword.parse((await text(process.stdin)).replace(/\r?\n$/, ''));
  const db = connect(requireEnv('DATABASE_URL'));
  await createAdmin(db, address, password, args[1] ?? 'default').finally(() => db.destroy());
  console.log(`created admin ${address}`);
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
  cli reset-mfa EMAIL                     for an admin who lost the authenticator app`);
  process.exit(2);
}
