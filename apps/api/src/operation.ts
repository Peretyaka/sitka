import type { ZodType } from 'zod';

/** What an API key may do. Every scope can read, `all` is both others. No scope reaches roles of admins or API keys. */
export const SCOPES = ['read', 'networks', 'members', 'all'] as const;
export type Scope = (typeof SCOPES)[number];

export interface OperationInfo { scope: Exclude<Scope, 'all'>; summary: string; returns: ZodType }
const KEY = Symbol('operation');

/**
 * Opens a handler to API keys and puts it into the documented API, see openapi.ts. What is there
 * stays compatible: fields can be added, but not renamed, removed or given another meaning.
 */
export const Operation = (scope: OperationInfo['scope'], summary: string, returns: ZodType): MethodDecorator =>
  (_target, _name, descriptor) => { Reflect.defineMetadata(KEY, { scope, summary, returns } satisfies OperationInfo, descriptor.value as object); };

export const operationOf = (handler: object) => Reflect.getMetadata(KEY, handler) as OperationInfo | undefined;

export const covers = (key: Scope, needed: OperationInfo['scope']) => needed === 'read' || key === 'all' || key === needed;
