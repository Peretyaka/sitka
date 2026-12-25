import 'reflect-metadata';
import {
  BadRequestException, Catch, Controller, Get, HttpException, Inject, Logger, Module,
  type ArgumentsHost, type DynamicModule, type ExceptionFilter, type PipeTransform, type Type,
} from '@nestjs/common';
import { NestFactory } from '@nestjs/core';
import type { Request, RequestHandler, Response } from 'express';
import { sql } from 'kysely';
import type { ZodType } from 'zod';
import { connect, DB, requireEnv, type Db } from './db.js';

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

/** Builds an app that contains only the given controllers. */
export async function createApp(db: Db, controllers: Type[]) {
  const module: DynamicModule = {
    module: ApiModule,
    controllers: [HealthController, ...controllers],
    providers: [{ provide: DB, useValue: db }],
  };
  const app = await NestFactory.create(module, { logger: ['error', 'warn'] });
  app.useGlobalFilters(new ErrorFilter());
  return app;
}

/** Runs an API process. `middleware` may add handlers that are not Nest controllers. */
export async function serve(name: string, controllers: Type[], middleware?: (db: Db) => RequestHandler) {
  const db = connect(requireEnv('DATABASE_URL'));
  const app = await createApp(db, controllers);
  if (middleware) app.use(middleware(db));
  app.enableShutdownHooks();
  const port = Number(process.env.PORT ?? 3000);
  await app.listen(port);
  console.log(`${name} listening on ${port}`);
}
