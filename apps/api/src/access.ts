import { Body, Controller, Delete, Get, Inject, NotFoundException, Param, Post, UseGuards } from '@nestjs/common';
import { z } from 'zod';
import * as answers from './answers.js';
import { audit } from './audit.js';
import { ManagerGuard, CurrentUser, type User } from './auth.js';
import { DB, type AccessRuleTable, type Db } from './db.js';
import { Validate } from './http.js';
import { Operation } from './operation.js';
import { managerRole } from './roles.js';

/** Parses "443, 8000-8100" into sorted ranges without overlaps, or returns undefined. */
export function parsePorts(value: string): [number, number][] | undefined {
  const ranges: [number, number][] = [];
  for (const part of value.split(',')) {
    const match = /^\s*(\d{1,5})\s*(?:-\s*(\d{1,5})\s*)?$/.exec(part);
    if (!match) return;
    const [first, last] = [Number(match[1]), Number(match[2] ?? match[1])];
    if (first < 1 || last > 65535 || first > last) return;
    ranges.push([first, last]);
  }
  ranges.sort((a, b) => a[0] - b[0]);
  const merged: [number, number][] = [];
  for (const range of ranges) {
    const before = merged.at(-1);
    if (before && range[0] <= before[1] + 1) before[1] = Math.max(before[1], range[1]);
    else merged.push(range);
  }
  return merged;
}

const ruleInput = z.object({
  network_id: z.uuid(),
  from: z.discriminatedUnion('kind', [
    z.object({ kind: z.literal('everyone') }),
    z.object({ kind: z.enum(['group', 'user', 'node']), id: z.uuid() }),
  ]),
  /** `internet` stands for sites and the internet through a device. */
  to: z.discriminatedUnion('kind', [
    z.object({ kind: z.literal('everything') }),
    z.object({ kind: z.enum(['node', 'route', 'internet']), id: z.uuid() }),
  ]),
  protocol: z.enum(['tcp', 'udp', 'icmp']).nullable().default(null),
  ports: z.string().max(200).nullable().default(null).transform((value, ctx) => {
    if (!value?.trim()) return null;
    const ports = parsePorts(value);
    if (ports) return ports.map(([first, last]) => (first === last ? `${first}` : `${first}-${last}`)).join(',');
    ctx.addIssue({ code: 'custom', message: 'must be ports, such as 443 or 80, 8000-8100' });
    return z.NEVER;
  }),
}).refine((rule) => !rule.ports || rule.protocol === 'tcp' || rule.protocol === 'udp', { path: ['ports'], message: 'only TCP and UDP have ports' })
  .refine((rule) => !rule.protocol || rule.to.kind !== 'internet', { path: ['protocol'], message: 'sites and the internet open only as a whole' });

/** What may pass in networks that are not open to everybody in them. */
@Controller('v1/organizations/:org/rules')
@UseGuards(ManagerGuard)
export class AccessController {
  constructor(@Inject(DB) private readonly db: Db) {}

  @Operation('read', 'Access rules', answers.rules)
  @Get() async rules(@CurrentUser() user: User, @Param('org') org: string) {
    await managerRole(this.db, user, org);
    return this.db.selectFrom('access_rules as r').innerJoin('networks', 'networks.id', 'r.network_id')
      .leftJoin('groups', 'groups.id', 'r.from_group').leftJoin('users', 'users.id', 'r.from_user').leftJoin('nodes as source', 'source.id', 'r.from_node')
      .leftJoin('nodes as target', 'target.id', 'r.to_node').leftJoin('network_routes as route', 'route.id', 'r.to_route')
      .select(['r.id', 'r.network_id', 'networks.name as network', 'r.from_kind', 'r.to_kind', 'r.protocol', 'r.ports'])
      .select((eb) => [
        eb.fn.coalesce('r.from_group', 'r.from_user', 'r.from_node').as('from_id'), eb.fn.coalesce('r.to_node', 'r.to_route').as('to_id'),
        eb.fn.coalesce('groups.name', 'users.email', 'source.name').as('from'),
        eb.fn.coalesce('target.name', eb.cast<string>('route.cidr', 'text')).as('to'),
      ])
      .where('r.organization_id', '=', org).orderBy('networks.name').orderBy('r.from_kind').orderBy('from').orderBy('to').orderBy('r.id').execute();
  }

  @Operation('networks', 'Add an access rule', answers.created)
  @Post() async addRule(@CurrentUser() user: User, @Param('org') org: string, @Body(new Validate(ruleInput)) input: z.infer<typeof ruleInput>) {
    await managerRole(this.db, user, org);
    const { from, to, network_id, protocol, ports } = input;
    const row: Omit<AccessRuleTable, 'id'> = {
      organization_id: org, network_id, protocol, ports, from_kind: from.kind, to_kind: to.kind,
      from_group: from.kind === 'group' ? from.id : null, from_user: from.kind === 'user' ? from.id : null, from_node: from.kind === 'node' ? from.id : null,
      to_node: to.kind === 'node' || to.kind === 'internet' ? to.id : null, to_route: to.kind === 'route' ? to.id : null,
    };
    return this.db.transaction().execute(async (tx) => {
      const { id } = await tx.insertInto('access_rules').values(row).returning('id').executeTakeFirstOrThrow();
      await audit(tx, user, org, 'rule.create', { id, ...input });
      return { id };
    });
  }

  @Operation('networks', 'Delete an access rule', answers.nothing)
  @Delete(':id') async removeRule(@CurrentUser() user: User, @Param('org') org: string, @Param('id') id: string) {
    await managerRole(this.db, user, org);
    await this.db.transaction().execute(async (tx) => {
      const row = await tx.deleteFrom('access_rules').where('id', '=', id).where('organization_id', '=', org).returningAll().executeTakeFirst();
      if (!row) throw new NotFoundException('not found');
      await audit(tx, user, org, 'rule.delete', row);
    });
    return {};
  }
}
