import {
  Body, Controller, Delete, ForbiddenException, Get, HttpCode, Inject, NotFoundException, Param, Post, Put, Req, Res,
  UnauthorizedException, UseGuards,
} from '@nestjs/common';
import type { Request, Response } from 'express';
import { z } from 'zod';
import {
  AccountGuard, checkCredentials, credentials, CurrentUser, hashPassword, newPassword, openWebSession, SessionHash, type User,
} from './auth.js';
import { checkPassword, signedIn } from './connections.js';
import { DB, type Db } from './db.js';
import { toLabel } from './dns.js';
import { ACCOUNT_PAGE } from './device.js';
import { BASE_URLS, Validate, type BaseUrls } from './http.js';
import { clientKey, limited } from './limit.js';
import { beginSso, listProviders } from './sso.js';

const ssoInput = z.object({ provider: z.uuid() });
const passwordInput = z.object({ current: z.string().max(200), password: newPassword });

/** Sign-in to the page where people manage their own account. */
@Controller('v1/account')
export class AccountLoginController {
  constructor(@Inject(DB) private readonly db: Db, @Inject(BASE_URLS) private readonly baseUrls: BaseUrls) {}

  @Post('login') @HttpCode(200)
  async login(@Req() req: Request, @Res({ passthrough: true }) res: Response, @Body(new Validate(credentials)) input: z.infer<typeof credentials>) {
    const user = await checkPassword(this.db, req, input, ACCOUNT_PAGE);
    await openWebSession(this.db, user, res, this.baseUrls.secure(req));
    await signedIn(this.db, req, user, ACCOUNT_PAGE);
    return {};
  }

  @Get('sso') providers() { return listProviders(this.db, 'public'); }

  /** The provider sends the browser to the same callback as for devices. */
  @Post('sso') @HttpCode(200)
  sso(@Req() req: Request, @Res({ passthrough: true }) res: Response, @Body(new Validate(ssoInput)) input: z.infer<typeof ssoInput>) {
    return limited(this.db, 'public', { [`start:${clientKey(req.ip)}`]: 100 },
      () => beginSso(this.db, 'public', this.baseUrls.of(req), res, input.provider, null), false);
  }
}

/** People manage their own password and devices here, and nothing else. */
@Controller('v1/account')
@UseGuards(AccountGuard)
export class AccountController {
  constructor(@Inject(DB) private readonly db: Db, @Inject(BASE_URLS) private readonly baseUrls: BaseUrls) {}

  @Get() async account(@CurrentUser() user: User) {
    const { has_password } = await this.db.selectFrom('users').select((eb) => eb('password_hash', 'is not', null).as('has_password'))
      .where('id', '=', user.id).executeTakeFirstOrThrow();
    return { email: user.email, has_password };
  }

  /** Devices that are signed in, and nodes left by those that are not any more. */
  @Get('devices') async devices(@CurrentUser() user: User) {
    const sessions = await this.db.selectFrom('sessions').select(['id', 'name', 'created_at'])
      .where('user_id', '=', user.id).where('kind', '=', 'device').where('expires_at', '>', new Date())
      .orderBy('created_at', 'desc').execute();
    const nodes = await this.db.selectFrom('nodes').innerJoin('networks', 'networks.id', 'nodes.network_id')
      .innerJoin('organizations', 'organizations.id', 'networks.organization_id')
      .select(['nodes.id', 'nodes.name', 'nodes.session_id', 'nodes.ip', 'nodes.created_at', 'networks.name as network', 'organizations.name as organization'])
      .where('nodes.user_id', '=', user.id).orderBy('organizations.name').orderBy('networks.name').execute();
    const show = ({ organization, network, ip }: (typeof nodes)[number]) => ({ organization, network, ip });
    const live = new Set(sessions.map((s) => s.id));
    return [
      ...sessions.map((s) => {
        const own = nodes.filter((n) => n.session_id === s.id);
        return { id: s.id, name: s.name || own[0]?.name || 'unnamed device', created_at: s.created_at, signed_in: true, networks: own.map(show) };
      }),
      ...nodes.filter((n) => !n.session_id || !live.has(n.session_id))
        .map((n) => ({ id: n.id, name: n.name, created_at: n.created_at, signed_in: false, networks: [show(n)] })),
    ];
  }

  /** Certificates that a person can add to a device by hand, for sites in .sitka. */
  @Get('authorities') authorities(@CurrentUser() user: User) {
    return this.reachable(user).select(['organizations.id', 'organizations.name as organization']).orderBy('organizations.name').execute();
  }

  @Get('authorities/:id')
  async authority(@CurrentUser() user: User, @Param('id') id: string, @Res() res: Response) {
    const row = await this.reachable(user).select(['certificate', 'ca.name']).where('organizations.id', '=', id).executeTakeFirst();
    if (!row) throw new NotFoundException('not found');
    // Android and iOS recognise the type, others the extension.
    res.set({ 'content-type': 'application/x-x509-ca-cert', 'content-disposition': `attachment; filename="${toLabel(row.name)}.crt"` }).send(row.certificate);
  }

  private reachable(user: User) {
    return this.db.selectFrom('certificate_authorities as ca').innerJoin('organizations', 'organizations.id', 'ca.organization_id')
      .where((eb) => eb('ca.organization_id', 'in', eb.selectFrom('network_access').innerJoin('networks', 'networks.id', 'network_id')
        .select('networks.organization_id').where('user_id', '=', user.id)));
  }

  /** Signs a device out and removes it from its networks. */
  @Delete('devices/:id')
  async removeDevice(@CurrentUser() user: User, @Param('id') id: string) {
    await this.db.transaction().execute(async (tx) => {
      const nodes = await tx.deleteFrom('nodes').where('user_id', '=', user.id)
        .where((eb) => eb.or([eb('session_id', '=', id), eb('id', '=', id)])).returning('id').execute();
      const session = await tx.deleteFrom('sessions').where('user_id', '=', user.id).where('id', '=', id).where('kind', '=', 'device')
        .returning('id').executeTakeFirst();
      if (!session && nodes.length === 0) throw new NotFoundException('not found');
    });
    return {};
  }

  /** Every session ends, except for this page: a password is often changed because someone knows it. */
  @Put('password')
  async password(
    @CurrentUser() user: User, @Req() req: Request, @Res({ passthrough: true }) res: Response,
    @Body(new Validate(passwordInput)) input: z.infer<typeof passwordInput>,
  ) {
    await checkCredentials(this.db, 'public', req, { email: user.email, password: input.current }).catch((error) => {
      // 401 would mean that this page is signed out.
      throw error instanceof UnauthorizedException ? new ForbiddenException('the current password is wrong') : error;
    });
    const password_hash = await hashPassword(input.password);
    await this.db.updateTable('users').set({ password_hash }).where('id', '=', user.id).execute();
    await openWebSession(this.db, user, res, this.baseUrls.secure(req));
    return {};
  }

  @Post('logout') @HttpCode(200)
  async logout(@SessionHash() session: Buffer) {
    await this.db.deleteFrom('sessions').where('token_hash', '=', session).execute();
    return {};
  }
}
