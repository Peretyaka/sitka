import { randomBytes, randomInt } from 'node:crypto';
import { Body, Controller, Get, HttpCode, Inject, NotFoundException, Param, Post, Req, Res } from '@nestjs/common';
import type { Request, Response } from 'express';
import { z } from 'zod';
import { credentials, findUser, hashToken, openSession, openWebSession, type User } from './auth.js';
import { checkPassword, signedIn, signInRefused } from './connections.js';
import { DB, type Db } from './db.js';
import { BASE_URLS, Validate, type BaseUrls } from './http.js';
import { clientKey, limited } from './limit.js';
import { seal, signinPlace, unseal } from './secrets.js';
import { beginSso, finishSso, listProviders, SsoError, type SsoFailure } from './sso.js';

const TTL_MS = 10 * 60_000;
const LETTERS = 'BCDFGHJKLMNPQRSTVWXZ'; // no vowels: codes do not form words

const startInput = z.object({ name: z.string().trim().min(1).max(100) });
const tokenInput = z.object({ secret: z.string().max(100) });
const ssoInput = z.object({ provider: z.uuid() });

const newCode = () => Array.from({ length: 8 }, () => LETTERS[randomInt(LETTERS.length)]).join('');
const normalize = (code: string) => code.toUpperCase().replace(/[^A-Z]/g, '');
/** How the log calls sign-ins to the page where people manage their account. */
export const ACCOUNT_PAGE = 'account page';

const SSO_REASONS: Record<SsoFailure, string> = {
  expired: 'expired', provider: 'the sign-in service refused or did not answer', email: 'the email address is not confirmed',
  no_account: 'no account', other_identity: 'linked to a different identity', not_admin: 'not an administrator',
};

const show = (code: string) => `${code.slice(0, 4)}-${code.slice(4)}`;

/**
 * Sign-in for clients: the device shows a link, a person approves it in a browser
 * with a password or SSO, and the device picks up its session.
 */
@Controller('v1')
export class DeviceController {
  constructor(@Inject(DB) private readonly db: Db, @Inject(BASE_URLS) private readonly baseUrls: BaseUrls) {}

  @Post('device') @HttpCode(200)
  async start(@Req() req: Request, @Body(new Validate(startInput)) input: z.infer<typeof startInput>) {
    await this.count(req);
    const [secret, code] = [randomBytes(32).toString('base64url'), newCode()];
    await this.db.deleteFrom('device_signins').where('expires_at', '<', new Date()).execute();
    await this.db.insertInto('device_signins').values({
      secret_hash: hashToken(secret), user_code: code, device_name: input.name, user_id: null, expires_at: new Date(Date.now() + TTL_MS),
    }).execute();
    return { secret, code: show(code), url: `${this.baseUrls.of(req)}/?code=${show(code)}`, expires_in: TTL_MS / 1000 };
  }

  /** Polled by the device until a person approves the request. */
  @Post('device/token') @HttpCode(200)
  async token(@Req() req: Request, @Body(new Validate(tokenInput)) input: z.infer<typeof tokenInput>) {
    const hash = hashToken(input.secret);
    const waiting = await this.db.selectFrom('device_signins').select('user_id')
      .where('secret_hash', '=', hash).where('expires_at', '>', new Date()).executeTakeFirst();
    if (waiting && !waiting.user_id) return { pending: true };
    const done = waiting && await this.db.deleteFrom('device_signins').where('secret_hash', '=', hash)
      .returning(['user_id', 'user_code', 'device_name', 'provider_id', 'refresh_token']).executeTakeFirst();
    const user = done?.user_id && await findUser(this.db, { id: done.user_id });
    if (!user) throw new NotFoundException('the sign-in request has expired');
    const provider = done.provider_id === null ? undefined : await this.db.selectFrom('identity_providers').select(['id', 'session_days'])
      .where('id', '=', done.provider_id).executeTakeFirstOrThrow(() => new NotFoundException('the sign-in request has expired'));
    const origin = provider && {
      provider_id: provider.id, session_days: provider.session_days,
      refresh_token: done.refresh_token === null ? undefined : unseal(done.refresh_token, signinPlace(done.user_code)).toString(),
    };
    const token = await openSession(this.db, user, done.device_name, origin);
    await signedIn(this.db, req, user, done.device_name);
    return { token, user };
  }

  @Get('device/:code')
  async show(@Req() req: Request, @Param('code') code: string) {
    return limited(this.db, 'public', { [`code:${clientKey(req.ip)}`]: 30 }, async () => {
      const row = await this.pending(code);
      return { code: show(row.user_code), name: row.device_name, providers: await listProviders(this.db, 'public') };
    });
  }

  @Post('device/:code/approve') @HttpCode(200)
  async approve(@Req() req: Request, @Param('code') code: string, @Body(new Validate(credentials)) input: z.infer<typeof credentials>) {
    const { device_name } = await this.pending(code);
    const user = await checkPassword(this.db, req, input, device_name);
    if (!await this.confirm(normalize(code), user, null)) throw new NotFoundException('the sign-in request has expired');
    return {};
  }

  @Post('device/:code/sso') @HttpCode(200)
  async sso(
    @Req() req: Request, @Res({ passthrough: true }) res: Response,
    @Param('code') code: string, @Body(new Validate(ssoInput)) input: z.infer<typeof ssoInput>,
  ) {
    await this.count(req);
    const row = await this.pending(code);
    return beginSso(this.db, 'public', this.baseUrls.of(req), res, input.provider, row.user_code);
  }

  /** Ends SSO for devices and, without a device code, for the account page. */
  @Get('sso/callback')
  async callback(@Req() req: Request, @Res() res: Response) {
    let page = '/';
    try {
      const { user, userCode, providerId, refreshToken } = await finishSso(this.db, 'public', this.baseUrls.of(req), req, res, (code) => { if (!code) page = '/account/'; });
      if (!userCode) {
        await openWebSession(this.db, user, res, this.baseUrls.secure(req));
        await signedIn(this.db, req, user, ACCOUNT_PAGE);
        return res.redirect(`${this.baseUrls.of(req)}${page}`);
      }
      if (!await this.confirm(userCode, user, providerId, refreshToken)) throw new SsoError('expired');
      res.redirect(`${this.baseUrls.of(req)}/?done=1`);
    } catch (error) {
      if (!(error instanceof SsoError)) throw error;
      // Anybody can cause this one without limits, and it says nothing.
      if (error.reason !== 'expired') await signInRefused(this.db, req, error.email.toLowerCase(), page === '/' ? 'a new device' : ACCOUNT_PAGE, SSO_REASONS[error.reason]);
      res.redirect(`${this.baseUrls.of(req)}${page}?error=${error.reason}`);
    }
  }

  /** Bounds requests that cost us a row or an outgoing connection, successful or not. */
  private count(req: Request) {
    return limited(this.db, 'public', { [`start:${clientKey(req.ip)}`]: 100 }, async () => {}, false);
  }

  private async pending(code: string) {
    const row = await this.db.selectFrom('device_signins').select(['user_code', 'device_name'])
      .where('user_code', '=', normalize(code)).where('user_id', 'is', null).where('expires_at', '>', new Date())
      .executeTakeFirst();
    if (!row) throw new NotFoundException('the sign-in request has expired');
    return row;
  }

  /** `provider` is null after a password. */
  private async confirm(code: string, user: User, provider: string | null, refreshToken?: string) {
    const row = await this.db.updateTable('device_signins').set({ user_id: user.id, provider_id: provider, refresh_token: refreshToken ? seal(refreshToken, signinPlace(code)) : null })
      .where('user_code', '=', code).where('user_id', 'is', null).where('expires_at', '>', new Date())
      .returning('user_code').executeTakeFirst();
    return row !== undefined;
  }
}
