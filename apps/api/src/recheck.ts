import { Logger } from '@nestjs/common';
import { sql } from 'kysely';
import * as oidc from 'openid-client';
import type { Db } from './db.js';
import { providerPlace, sessionPlace, seal, unseal } from './secrets.js';
import { applyRules, configure, hasRules, readGroups, type Tokens } from './sso.js';

const log = new Logger('Recheck');
const BATCH = 20;

/** The answer means that the person may not sign in, not that something is broken. */
const refused = (error: unknown) => error instanceof oidc.ResponseBodyError && error.error === 'invalid_grant';

/**
 * Asks providers about devices that were not checked for an hour and closes the sessions that
 * a provider refuses. If a provider does not answer, its devices stay connected until the next
 * check: a failure there must not take the VPN away from everybody.
 */
export async function recheckSessions(db: Db) {
  const configs = new Map<string, Promise<oidc.Configuration>>();
  for (let more = true; more;) {
    // Taking a session moves its time forward, so replicas do not use one token twice.
    const { rows } = await sql<{ id: string; user_id: string; provider_id: string; refresh_token: string }>`
      UPDATE sessions SET checked_at = now() WHERE id IN (
        SELECT s.id FROM sessions s JOIN identity_providers p ON p.id = s.provider_id
        WHERE s.refresh_token IS NOT NULL AND s.checked_at < now() - interval '1 hour' AND s.expires_at > now() AND p.recheck AND p.enabled
        ORDER BY s.checked_at LIMIT ${BATCH} FOR UPDATE OF s SKIP LOCKED)
      RETURNING id, user_id, provider_id, refresh_token`.execute(db);
    more = rows.length === BATCH;
    await Promise.all(rows.map(async (session) => {
      try {
        if (!configs.has(session.provider_id)) configs.set(session.provider_id, connect(db, session.provider_id));
        const token = unseal(session.refresh_token, sessionPlace(session.id)).toString();
        const config = await configs.get(session.provider_id)!;
        const tokens = await oidc.refreshTokenGrant(config, token);
        // Many providers accept a refresh token only once and send the next one.
        if (tokens.refresh_token && tokens.refresh_token !== token) {
          await db.updateTable('sessions').set({ refresh_token: seal(tokens.refresh_token, sessionPlace(session.id)) }).where('id', '=', session.id).execute();
        }
        await syncGroups(db, config, session, tokens);
      } catch (error) {
        if (!refused(error)) return log.error(`cannot check a session: ${(error as Error).message}`);
        await db.deleteFrom('sessions').where('id', '=', session.id).execute();
        log.warn(`closed the session ${session.id}: the sign-in service refused it`);
      }
    }));
  }
}

async function syncGroups(
  db: Db, config: oidc.Configuration, { user_id, provider_id }: { user_id: string; provider_id: string }, tokens: Tokens,
) {
  if (!await hasRules(db, provider_id)) return;
  const identity = await db.selectFrom('user_identities').select('subject')
    .where('provider_id', '=', provider_id).where('user_id', '=', user_id).executeTakeFirst();
  if (!identity || (tokens.claims()?.sub ?? identity.subject) !== identity.subject) throw new Error('the provider answered about another person');
  const groups = await readGroups(config, tokens, identity.subject);
  if (groups) await applyRules(db, provider_id, user_id, groups);
}

async function connect(db: Db, id: string) {
  const provider = await db.selectFrom('identity_providers').selectAll().where('id', '=', id).executeTakeFirstOrThrow();
  return configure({ ...provider, client_secret: unseal(provider.client_secret, providerPlace(id)).toString() });
}
