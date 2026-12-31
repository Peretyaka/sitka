import { BadGatewayException, Logger, NotFoundException } from '@nestjs/common';
import type { Request, Response } from 'express';
import { sql, type Selectable } from 'kysely';
import * as oidc from 'openid-client';
import { z } from 'zod';
import { cookie, findUser, hashToken, type User } from './auth.js';
import type { Db, ProviderTable } from './db.js';
import type { Contour } from './limit.js';
import { providerPlace, unseal } from './secrets.js';

export type Tokens = oidc.TokenEndpointResponse & oidc.TokenEndpointResponseHelpers;
export type Provider = Selectable<ProviderTable>;
type ProviderConfig = Pick<Provider, 'kind' | 'issuer' | 'client_id' | 'client_secret'>;

const TTL_MS = 10 * 60_000;
const TIMEOUT_S = 10;
const log = new Logger('SSO');

const STATES = { public: 'sso_states', admin: 'admin_sso_states' } as const;
const cookieName = (contour: Contour) => `sitka_sso_${contour}`;

/** Reasons shown to the user; the web apps hold the texts. */
export type SsoFailure = 'expired' | 'provider' | 'email' | 'no_account' | 'other_identity' | 'not_admin';
export class SsoError extends Error {
  /** `email` is the address that the provider named, if it came to that. */
  constructor(readonly reason: SsoFailure, readonly email = '') { super(reason); }
}

/** HTTPS, or HTTP on this machine for development. */
export const issuerUrl = z.url({ protocol: /^https?$/ })
  .refine((url) => url.startsWith('https:') || ['localhost', '127.0.0.1'].includes(new URL(url).hostname), 'must use https')
  .transform((url) => url.replace(/\.well-known\/openid-configuration$/, '')); // people paste either address

/** Connects to a provider. OIDC settings come from its discovery document. */
export async function configure(p: ProviderConfig): Promise<oidc.Configuration> {
  const issuer = new URL(p.issuer);
  const insecure = issuer.protocol === 'http:' ? [oidc.allowInsecureRequests] : [];
  if (p.kind === 'github') {
    const config = new oidc.Configuration({
      issuer: p.issuer,
      authorization_endpoint: `${p.issuer}/login/oauth/authorize`,
      token_endpoint: `${p.issuer}/login/oauth/access_token`,
    }, p.client_id, undefined, oidc.ClientSecretPost(p.client_secret));
    config.timeout = TIMEOUT_S;
    for (const allow of insecure) allow(config);
    return config;
  }
  const authenticate: oidc.ClientAuth = (server, ...rest) => {
    const post = server.token_endpoint_auth_methods_supported?.includes('client_secret_post');
    (post ? oidc.ClientSecretPost : oidc.ClientSecretBasic)(p.client_secret)(server, ...rest);
  };
  return oidc.discovery(issuer, p.client_id, undefined, authenticate, { execute: insecure, timeout: TIMEOUT_S });
}

/**
 * Checks that a provider answers and returns its exact issuer. A trailing slash is
 * significant there (Authentik has one, Keycloak does not) and easy to get wrong.
 */
export async function findIssuer(p: ProviderConfig): Promise<string> {
  const bare = p.issuer.replace(/\/+$/, '');
  if (p.kind === 'github') return bare;
  const options = p.issuer === bare ? [bare, `${bare}/`] : [`${bare}/`, bare];
  let first: unknown;
  for (const issuer of options) {
    try {
      return (await configure({ ...p, issuer })).serverMetadata().issuer;
    } catch (error) {
      first ??= error;
    }
  }
  throw first;
}

/** Providers that people may use there. */
const available = (db: Db, contour: Contour) => db.selectFrom('identity_providers')
  .where('enabled', '=', true).where('place', 'in', ['both', contour === 'admin' ? 'admin' : 'client']);

export const listProviders = (db: Db, contour: Contour) => available(db, contour).select(['id', 'kind', 'name'])
  .orderBy('name').execute();

async function findProvider(db: Db, contour: Contour, id: string): Promise<Provider | undefined> {
  const row = await available(db, contour).selectAll().where('id', '=', id).executeTakeFirst();
  return row && { ...row, client_secret: unseal(row.client_secret, providerPlace(row.id)).toString() };
}

/**
 * The scope, with a refresh token if wanted. It has to outlive the person's session at the
 * provider: an ordinary one of Keycloak dies after half an hour without the browser.
 */
function lasting(provider: Provider, config: oidc.Configuration, wanted: boolean): Record<string, string> {
  const scope = 'openid email profile';
  if (!wanted) return { scope };
  if (provider.issuer === 'https://accounts.google.com') return { scope, access_type: 'offline', prompt: 'consent' };
  return { scope: config.serverMetadata().scopes_supported?.includes('offline_access') ? `${scope} offline_access` : scope };
}

/** Starts a sign-in and returns the provider's address to send the browser to. */
export async function beginSso(db: Db, contour: Contour, baseUrl: string, res: Response, providerId: string, userCode: string | null) {
  const provider = await findProvider(db, contour, providerId);
  if (!provider) throw new NotFoundException('not found');
  const config = await configure(provider).catch((error: Error) => {
    log.error(`${provider.name}: ${error.message}`);
    throw new BadGatewayException('the sign-in service is unavailable');
  });
  const [state, nonce, verifier] = [oidc.randomState(), oidc.randomNonce(), oidc.randomPKCECodeVerifier()];
  await db.deleteFrom(STATES[contour]).where('expires_at', '<', new Date()).execute();
  await db.insertInto(STATES[contour]).values({
    state_hash: hashToken(state), provider_id: provider.id, verifier, nonce, user_code: userCode, expires_at: new Date(Date.now() + TTL_MS),
  }).execute();
  // Ties the answer to this browser. Lax, because the provider sends the browser back.
  res.cookie(cookieName(contour), state, {
    httpOnly: true, sameSite: 'lax', secure: baseUrl.startsWith('https:'), path: '/v1/sso', maxAge: TTL_MS,
  });
  const recheck = provider.recheck && userCode !== null;
  const url = oidc.buildAuthorizationUrl(config, {
    redirect_uri: `${baseUrl}/v1/sso/callback`, state,
    code_challenge: await oidc.calculatePKCECodeChallenge(verifier), code_challenge_method: 'S256',
    ...(provider.kind === 'github' ? { scope: 'read:user user:email' } : { nonce, ...lasting(provider, config, recheck) }),
  });
  return { url: url.href };
}

interface Profile { subject: string; email?: string; groups?: string[] }

const githubUser = z.object({ id: z.number() });
const githubEmails = z.array(z.object({ email: z.string(), primary: z.boolean(), verified: z.boolean() }));

async function githubProfile(issuer: string, accessToken: string): Promise<Profile> {
  const api = issuer === 'https://github.com' ? 'https://api.github.com' : `${issuer}/api/v3`;
  const get = async (path: string) => {
    const res = await fetch(api + path, {
      headers: { authorization: `Bearer ${accessToken}`, accept: 'application/vnd.github+json', 'user-agent': 'sitka' },
      signal: AbortSignal.timeout(TIMEOUT_S * 1000),
    });
    if (!res.ok) throw new Error(`GitHub ${path}: ${res.status}`);
    return res.json();
  };
  const [user, emails] = await Promise.all([get('/user').then((v) => githubUser.parse(v)), get('/user/emails').then((v) => githubEmails.parse(v))]);
  return { subject: String(user.id), email: emails.find((e) => e.primary && e.verified)?.email };
}

async function oidcProfile(p: Provider, config: oidc.Configuration, tokens: Awaited<ReturnType<typeof oidc.authorizationCodeGrant>>): Promise<Profile> {
  const claims = tokens.claims();
  if (!claims) throw new Error('no ID token');
  // Some providers put the address only into the userinfo response.
  const source = claims.email === undefined && config.serverMetadata().userinfo_endpoint
    ? await oidc.fetchUserInfo(config, tokens.access_token, claims.sub) : claims;
  const trusted = p.trust_email || source.email_verified === true || source.email_verified === 'true';
  return { subject: claims.sub, email: trusted && typeof source.email === 'string' ? source.email : undefined };
}

export const hasRules = async (db: Db, provider: string) =>
  await db.selectFrom('provider_rules').select('id').where('provider_id', '=', provider).limit(1).executeTakeFirst() !== undefined;

/**
 * Groups of the person at the provider. Undefined: it did not say, so nothing may change.
 * A provider that answers without the claim means that there are no groups.
 */
export async function readGroups(config: oidc.Configuration, tokens: Tokens, subject: string): Promise<string[] | undefined> {
  let source: Record<string, unknown> | undefined = tokens.claims();
  if (source?.groups === undefined && config.serverMetadata().userinfo_endpoint) {
    source = { ...source, ...await oidc.fetchUserInfo(config, tokens.access_token, subject) };
  }
  if (!source) return undefined;
  // Entra ID sends a link instead of the groups when there are too many.
  if (source.groups === undefined && (source._claim_names || source.hasgroups)) {
    log.error('the provider did not list the groups of a person who is in too many');
    return undefined;
  }
  return [source.groups ?? []].flat().filter((g) => typeof g === 'string');
}

/** Makes roles and groups of a person follow the provider, as far as its rules go. */
export const applyRules = (db: Db, provider: string, user: string, groups: string[]) =>
  sql`SELECT apply_provider_rules(${provider}, ${user}, ${groups}::text[])`.execute(db);

/** An account for somebody new, if the rules let them in. */
async function createUser(db: Db, provider: Provider, profile: Profile): Promise<User | undefined> {
  const { rows: [row] } = await sql<{ id: string | null }>`SELECT create_provider_user(${provider.id}, ${profile.email!.trim().toLowerCase()}, ${profile.groups ?? []}::text[]) AS id`.execute(db);
  return row?.id ? findUser(db, { id: row.id }) : undefined;
}

/** Finds the account by a known identity or, the first time, by a verified address. */
async function resolveUser(db: Db, provider: Provider, profile: Profile): Promise<User> {
  const known = await db.selectFrom('user_identities').select('user_id')
    .where('provider_id', '=', provider.id).where('subject', '=', profile.subject).executeTakeFirst();
  if (!known && !profile.email) throw new SsoError('email');
  const user = await findUser(db, known ? { id: known.user_id } : { email: profile.email!.trim().toLowerCase() })
    ?? (known ? undefined : await createUser(db, provider, profile));
  if (!user) throw new SsoError('no_account', profile.email);
  if (!known) {
    const added = await db.insertInto('user_identities')
      .values({ provider_id: provider.id, subject: profile.subject, user_id: user.id })
      .onConflict((c) => c.doNothing()).returning('user_id').executeTakeFirst();
    // The account belongs to another identity of this provider, e.g. a reissued address.
    if (!added) throw new SsoError('other_identity', profile.email);
  }
  if (profile.groups) await applyRules(db, provider.id, user.id, profile.groups);
  return user;
}

/**
 * Handles the browser coming back from the provider. Throws only SsoError. `known` hears
 * what the sign-in was for as soon as that is clear, even if it fails later.
 */
export async function finishSso(
  db: Db, contour: Contour, baseUrl: string, req: Request, res: Response, known: (userCode: string | null) => void = () => {},
) {
  const url = new URL(req.originalUrl, baseUrl);
  const state = cookie(req, cookieName(contour));
  res.clearCookie(cookieName(contour), { path: '/v1/sso' });
  if (!state || state !== url.searchParams.get('state')) throw new SsoError('expired');
  const saved = await db.deleteFrom(STATES[contour]).where('state_hash', '=', hashToken(state)).returningAll().executeTakeFirst();
  if (saved) known(saved.user_code);
  const provider = saved && saved.expires_at > new Date() && await findProvider(db, contour, saved.provider_id);
  if (!provider) throw new SsoError('expired');
  try {
    const config = await configure(provider);
    const github = provider.kind === 'github';
    if (github) url.searchParams.delete('iss'); // there is no discovery document to compare it with
    const tokens = await oidc.authorizationCodeGrant(config, url, {
      expectedState: state, pkceCodeVerifier: saved.verifier, ...(github ? {} : { expectedNonce: saved.nonce, idTokenExpected: true }),
    });
    const profile = github ? await githubProfile(provider.issuer, tokens.access_token) : await oidcProfile(provider, config, tokens);
    if (!github && await hasRules(db, provider.id)) profile.groups = await readGroups(config, tokens, profile.subject);
    const user = await db.transaction().execute((tx) => resolveUser(tx, provider, profile));
    const wanted = provider.recheck && !github && saved.user_code !== null;
    if (wanted && !tokens.refresh_token) log.warn(`${provider.name} gave no refresh token, so this device will not be checked again`);
    return { user, userCode: saved.user_code, providerId: provider.id, refreshToken: wanted ? tokens.refresh_token : undefined };
  } catch (error) {
    if (error instanceof SsoError) throw error;
    log.error(`${provider.name}: ${(error as Error).message} ${String((error as Error).cause ?? '')}`);
    throw new SsoError('provider');
  }
}
