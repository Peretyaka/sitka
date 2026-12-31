import { RequestMethod, type Type } from '@nestjs/common';
import { METHOD_METADATA, PATH_METADATA, ROUTE_ARGS_METADATA } from '@nestjs/common/constants.js';
import { RouteParamtypes } from '@nestjs/common/enums/route-paramtypes.enum.js';
import { z, type ZodType } from 'zod';
import { Validate } from './http.js';
import { operationOf } from './operation.js';

const schema = (type: ZodType, io: 'input' | 'output') => {
  const { $schema: _, ...rest } = z.toJSONSchema(type, { io, unrepresentable: 'any' });
  return rest;
};
const ERRORS = {
  400: 'The input is wrong', 401: 'The key is wrong or has expired', 403: 'The key has no right to do this',
  404: 'There is no such object in the organization of the key', 409: 'It conflicts with something that exists',
};

/** Describes every handler with `@Operation`, from the same schemas that check the input. */
export function openApi(controllers: Type[]) {
  const paths: Record<string, Record<string, object>> = {};
  for (const controller of controllers) {
    const base = Reflect.getMetadata(PATH_METADATA, controller) as string;
    for (const name of Object.getOwnPropertyNames(controller.prototype)) {
      const handler = controller.prototype[name] as object;
      const operation = name !== 'constructor' && operationOf(handler);
      if (!operation) continue;
      const path = `/${[base, Reflect.getMetadata(PATH_METADATA, handler)].filter((p) => p && p !== '/').join('/')}`;
      const args = (Reflect.getMetadata(ROUTE_ARGS_METADATA, controller, name) ?? {}) as Record<string, { pipes: unknown[] }>;
      const input = (kind: RouteParamtypes) => Object.entries(args).find(([key]) => key.startsWith(`${kind}:`))?.[1].pipes
        .find((pipe) => pipe instanceof Validate)?.schema;
      const [body, query] = [input(RouteParamtypes.BODY), input(RouteParamtypes.QUERY)];
      const queries = query ? schema(query, 'input') as { properties?: Record<string, object>; required?: string[] } : {};
      const method = RequestMethod[Reflect.getMetadata(METHOD_METADATA, handler) as RequestMethod].toLowerCase();
      (paths[path.replace(/:(\w+)/g, '{$1}')] ??= {})[method] = {
        summary: operation.summary,
        description: operation.scope === 'read' ? 'Any key.' : `A key with the scope \`${operation.scope}\` or \`all\`.`,
        parameters: [
          ...[...path.matchAll(/:(\w+)/g)].map(([, param]) => ({ name: param, in: 'path', required: true, schema: { type: 'string', format: 'uuid' } })),
          ...Object.entries(queries.properties ?? {}).map(([param, type]) => ({ name: param, in: 'query', required: queries.required?.includes(param) ?? false, schema: type })),
        ],
        ...(body && { requestBody: { required: true, content: { 'application/json': { schema: schema(body, 'input') } } } }),
        responses: {
          [method === 'post' ? 201 : 200]: { description: 'Done', content: { 'application/json': { schema: schema(operation.returns, 'output') } } },
          default: { $ref: '#/components/responses/Error' },
        },
      };
    }
  }
  return {
    openapi: '3.1.0',
    info: {
      title: 'Sitka', version: '1',
      description: 'Manages one organization with an API key from the admin panel. Within version 1 fields can be added, but are not removed or renamed.',
    },
    security: [{ key: [] }],
    paths: Object.fromEntries(Object.entries(paths).sort(([a], [b]) => (a < b ? -1 : 1))),
    components: {
      securitySchemes: { key: { type: 'http', scheme: 'bearer' } },
      responses: {
        Error: {
          description: Object.entries(ERRORS).map(([status, text]) => `${status}: ${text}`).join('. '),
          content: { 'application/json': { schema: { type: 'object', properties: { error: { type: 'string' } }, required: ['error'] } } },
        },
      },
    },
  };
}
