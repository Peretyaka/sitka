import { randomBytes } from 'node:crypto';
import {
  Body, ConflictException, Controller, ForbiddenException, Get, HttpCode, Inject, Post, Req, Res, UnauthorizedException, UseGuards,
} from '@nestjs/common';
import type { Request, Response } from 'express';
import { z } from 'zod';
import {
  checkCredentials, credentials, CurrentUser, FirstFactorGuard, openAdminSession, SessionHash, type User,
} from './auth.js';
import { audit } from './audit.js';
import { DB, type Db } from './db.js';
import { BASE_URLS, Validate, type BaseUrls } from './http.js';
import { clientKey, limited } from './limit.js';
import { seal, totpPlace, unseal } from './secrets.js';
import { beginSso, finishSso, listProviders, SsoError } from './sso.js';
import { base32, matchStep } from './totp.js';

const ssoInput = z.object({ provider: z.uuid() });
const codeInput = z.object({ code: z.string().regex(/^\d{6}$/, 'must be 6 digits') });

/** First factor: a password or SSO. */
@Controller('v1')
export class AdminLoginController {
  constructor(@Inject(DB) private readonly db: Db, @Inject(BASE_URLS) private readonly baseUrls: BaseUrls) {}

  private async manages(user: User) {
    return user.is_platform_admin || (await this.db.selectFrom('organization_members').select('role')
      .where('user_id', '=', user.id).where('role', 'in', ['owner', 'admin']).executeTakeFirst()) !== undefined;
  }

  private open(user: User, req: Request, res: Response) {
    return openAdminSession(this.db, user, res, this.baseUrls.secure(req));
  }

  @Post('login') @HttpCode(200)
  async login(@Req() req: Request, @Res({ passthrough: true }) res: Response, @Body(new Validate(credentials)) input: z.infer<typeof credentials>) {
    const user = await checkCredentials(this.db, 'admin', req, input);
    if (!await this.manages(user)) throw new ForbiddenException('admin only');
    await this.open(user, req, res);
    return {};
  }

  @Get('sso') providers() { return listProviders(this.db, 'admin'); }

  @Post('sso') @HttpCode(200)
  sso(@Req() req: Request, @Res({ passthrough: true }) res: Response, @Body(new Validate(ssoInput)) input: z.infer<typeof ssoInput>) {
    return limited(this.db, 'admin', { [`start:${clientKey(req.ip)}`]: 100 },
      () => beginSso(this.db, 'admin', this.baseUrls.of(req), res, input.provider, null), false);
  }

  @Get('sso/callback')
  async callback(@Req() req: Request, @Res() res: Response) {
    try {
      const { user } = await finishSso(this.db, 'admin', this.baseUrls.of(req), req, res);
      if (!await this.manages(user)) throw new SsoError('not_admin');
      await this.open(user, req, res);
      res.redirect(`${this.baseUrls.of(req)}/`);
    } catch (error) {
      if (!(error instanceof SsoError)) throw error;
      res.redirect(`${this.baseUrls.of(req)}/?error=${error.reason}`);
    }
  }
}

/** Second factor, and what an admin may do before passing it. */
@Controller('v1')
@UseGuards(FirstFactorGuard)
export class SecondFactorController {
  constructor(@Inject(DB) private readonly db: Db) {}

  @Post('logout') @HttpCode(200)
  async logout(@SessionHash() session: Buffer) {
    await this.db.deleteFrom('admin_sessions').where('token_hash', '=', session).execute();
    return {};
  }

  /** `mfa` tells the interface what to ask for next. */
  @Get('session') async session(@CurrentUser() user: User, @SessionHash() session: Buffer) {
    const { mfa_at } = await this.db.selectFrom('admin_sessions').select('mfa_at').where('token_hash', '=', session).executeTakeFirstOrThrow();
    const enrolled = await this.db.selectFrom('admin_totp').select('user_id')
      .where('user_id', '=', user.id).where('confirmed', '=', true).executeTakeFirst();
    return { email: user.email, mfa: mfa_at ? 'passed' : enrolled ? 'required' : 'setup' };
  }

  @Post('mfa/setup') @HttpCode(200)
  async setup(@CurrentUser() user: User) {
    const secret = randomBytes(20);
    const sealed = seal(secret, totpPlace(user.id));
    const row = await this.db.insertInto('admin_totp').values({ user_id: user.id, secret: sealed })
      .onConflict((c) => c.column('user_id').doUpdateSet({ secret: sealed }).where('admin_totp.confirmed', '=', false))
      .returning('user_id').executeTakeFirst();
    if (!row) throw new ConflictException('two-factor sign-in is already set up');
    const encoded = base32(secret);
    return { secret: encoded, uri: `otpauth://totp/Sitka:${encodeURIComponent(user.email)}?secret=${encoded}&issuer=Sitka` };
  }

  @Post('mfa/verify') @HttpCode(200)
  verify(@CurrentUser() user: User, @SessionHash() session: Buffer, @Body(new Validate(codeInput)) input: z.infer<typeof codeInput>) {
    return limited(this.db, 'admin', { [`totp:${user.id}`]: 10 }, async () => {
      const row = await this.db.selectFrom('admin_totp').select('secret').where('user_id', '=', user.id).executeTakeFirst();
      const step = row && matchStep(unseal(row.secret, totpPlace(user.id)), input.code);
      // The secret is compared again in case it was replaced meanwhile.
      const accepted = step && await this.db.updateTable('admin_totp').set({ confirmed: true, last_step: step })
        .where('user_id', '=', user.id).where('secret', '=', row.secret).where('last_step', '<', step)
        .returning('user_id').executeTakeFirst();
      if (!accepted) throw new UnauthorizedException('wrong code, or it has already been used');
      await this.db.updateTable('admin_sessions').set({ mfa_at: new Date() }).where('token_hash', '=', session).execute();
      await audit(this.db, user, null, 'admin.sign_in', {});
      return {};
    });
  }
}
