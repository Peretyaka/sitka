import { text } from 'node:stream/consumers';
import { email, newPassword } from './auth.js';
import { createAdmin } from './create-admin.js';
import { connect, requireEnv } from './db.js';
import { migrate } from './migrate.js';

const [command, ...args] = process.argv.slice(2);
if (command === 'migrate' && args.length === 0) {
  await migrate(requireEnv('DATABASE_URL'), process.env.MANAGE_DB_ROLES === 'false' ? undefined : {
    sitka_public: requireEnv('PUBLIC_DB_PASSWORD'),
    sitka_admin: requireEnv('ADMIN_DB_PASSWORD'),
  });
} else if (command === 'create-admin' && args[0] && args.length <= 2) {
  const address = email.parse(args[0]);
  const password = newPassword.parse((await text(process.stdin)).replace(/\r?\n$/, ''));
  const db = connect(requireEnv('DATABASE_URL'));
  await createAdmin(db, address, password, args[1] ?? 'default').finally(() => db.destroy());
  console.log(`created admin ${address}`);
} else {
  console.error('usage: cli migrate | cli create-admin EMAIL [ORGANIZATION]  (password is read from stdin)');
  process.exit(2);
}
