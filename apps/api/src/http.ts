import 'reflect-metadata';
import {
  BadRequestException, Catch, Controller, Get, HttpException, Inject, Logger, Module,
  type ArgumentsHost, type DynamicModule, type ExceptionFilter, type PipeTransform, type Type,
} from '@nestjs/common';
import { NestFactory } from '@nestjs/core';
import type { NestExpressApplication } from '@nestjs/platform-express';
import type { Request, RequestHandler, Response } from 'express';
import { sql } from 'kysely';
import type { ZodType } from 'zod';
import { connect, DB, requireEnv, type Db } from './db.js';
import { securityHeaders } from './web.js';

/** Validates a request body against a schema. */
export class Validate<T> implements PipeTransform<unknown, T> {
  constructor(private readonly schema: ZodType<T>) {}
  transform(value: unknown): T {
    const result = this.schema.safeParse(value);
    if (result.success) return result.data;
    throw new BadRequestException(result.error.issues.map((i) => `${i.path.join('.') || 'body'}: ${i.message}`).join('; '));
  }
}

const PG_ERRORS: Record<string, [number, string]> = {
  '23505': [409, 'already exists'],
  '23503': [404, 'not found'], // missing reference
  '22P02': [404, 'not found'], // malformed uuid
};

@Catch()
export class ErrorFilter implements ExceptionFilter {
  private readonly log = new Logger('HTTP');
  catch(error: unknown, host: ArgumentsHost) {
    const req = host.switchToHttp().getRequest<Request>();
    const res = host.switchToHttp().getResponse<Response>();
    let [status, message] = PG_ERRORS[(error as { code?: string })?.code ?? ''] ?? [500, 'internal error'];
    if (error instanceof HttpException) [status, message] = [error.getStatus(), error.message];
    if (status >= 500) this.log.error(`${req.method} ${req.path}`, (error as Error)?.stack);
    res.status(status).json({ error: message });
  }
}

@Controller()
class HealthController {
  constructor(@Inject(DB) private readonly db: Db) {}
  @Get('healthz') async health() {
    await sql`SELECT 1`.execute(this.db);
    return {};
  }
}

@Module({})
class ApiModule {}

/** Injection token for `BaseUrls`. */
export const BASE_URLS = Symbol('BASE_URLS');

/** Addresses at which browsers reach this process. */
export class BaseUrls {
  readonly all: string[];
  constructor(list = '') { this.all = list.split(',').map((url) => url.trim().replace(/\/+$/, '')).filter(Boolean); }
  /** The configured address the browser is using, or the first one. Never made from request headers. */
  of(req: Request): string {
    return this.all.find((url) => new URL(url).host === req.headers.host) ?? this.all[0] ?? '';
  }
  /** Whether cookies may be limited to HTTPS. */
  secure(req: Request): boolean { return this.of(req).startsWith('https:'); }
}

export interface AppOptions {
  /** Comma-separated addresses for links and SSO redirects. */
  baseUrl?: string;
  /** Directory with a static web app to serve next to the API. */
  webRoot?: string;
  /** Number of reverse proxies in front, which set X-Forwarded-For. */
  proxies?: number;
}

/** Builds an app that contains only the given controllers. */
export async function createApp(db: Db, controllers: Type[], options: AppOptions = {}) {
  const module: DynamicModule = {
    module: ApiModule,
    controllers: [HealthController, ...controllers],
    providers: [{ provide: DB, useValue: db }, { provide: BASE_URLS, useValue: new BaseUrls(options.baseUrl) }],
  };
  const app = await NestFactory.create<NestExpressApplication>(module, { logger: ['error', 'warn'] });
  app.set('trust proxy', options.proxies ?? 0);
  app.disable('x-powered-by');
  app.use(await securityHeaders(options.webRoot));
  if (options.webRoot) app.useStaticAssets(options.webRoot);
  app.useGlobalFilters(new ErrorFilter());
  return app;
}

/** Repeats a job a minute after it has finished. A failure is logged and does not stop it. */
export function everyMinute(name: string, job: () => Promise<void>) {
  const run = async () => {
    await job().catch((error: Error) => new Logger(name).error(error.message));
    setTimeout(run, 60_000).unref();
  };
  void run();
}

/** Runs an API process. `middleware` may add handlers that are not Nest controllers, `ready` starts background jobs. */
export async function serve(
  name: string, controllers: Type[], baseUrl?: string, middleware?: (db: Db) => RequestHandler, ready?: (db: Db) => void,
) {
  const db = connect(requireEnv('DATABASE_URL'));
  const app = await createApp(db, controllers, {
    baseUrl, webRoot: process.env.WEB_ROOT, proxies: Number(process.env.PROXIES ?? 0),
  });
  if (middleware) app.use(middleware(db));
  app.enableShutdownHooks();
  const port = Number(process.env.PORT ?? 3000);
  await app.listen(port);
  console.log(`${name} listening on ${port}`);
  ready?.(db);
}
