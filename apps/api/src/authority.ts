import { ConflictException, Controller, Delete, Get, Inject, NotFoundException, Param, Post, UseGuards } from '@nestjs/common';
import type { KeyObject } from 'node:crypto';
import { audit } from './audit.js';
import { CurrentUser, ManagerGuard, type User } from './auth.js';
import { fingerprint, newAuthority, siteCertificate } from './certificates.js';
import { DB, type Db } from './db.js';
import { networkNames, toLabel } from './dns.js';
import { overlaps } from './ip.js';
import { managerRole } from './roles.js';
import { authorityPlace, seal, unseal } from './secrets.js';

/** HTTPS for sites in .sitka. People manage it, API keys do not. */
@Controller('v1/organizations/:org/authority')
@UseGuards(ManagerGuard)
export class AuthorityController {
  constructor(@Inject(DB) private readonly db: Db) {}

  @Get() async get(@CurrentUser() user: User, @Param('org') org: string) {
    await managerRole(this.db, user, org);
    const row = await this.db.selectFrom('certificate_authorities').select(['name', 'certificate', 'created_at', 'expires_at'])
      .where('organization_id', '=', org).executeTakeFirst();
    return { authority: row ? { ...row, fingerprint: fingerprint(row.certificate) } : null };
  }

  @Post() async create(@CurrentUser() user: User, @Param('org') org: string) {
    await managerRole(this.db, user, org);
    await this.db.transaction().execute(async (tx) => {
      const { name: organization } = await tx.selectFrom('organizations').select('name').where('id', '=', org).executeTakeFirstOrThrow();
      const { private_key, ...authority } = newAuthority(organization);
      const row = await tx.insertInto('certificate_authorities')
        .values({ organization_id: org, ...authority, private_key: seal(private_key, authorityPlace(org)) })
        .onConflict((c) => c.doNothing()).returning('name').executeTakeFirst();
      if (!row) throw new ConflictException('HTTPS is already on');
      await audit(tx, user, org, 'authority.create', { name: row.name, fingerprint: fingerprint(authority.certificate) });
    });
    return {};
  }

  @Delete() async remove(@CurrentUser() user: User, @Param('org') org: string) {
    await managerRole(this.db, user, org);
    await this.db.transaction().execute(async (tx) => {
      const row = await tx.deleteFrom('certificate_authorities').where('organization_id', '=', org).returning('name').executeTakeFirst();
      if (!row) throw new NotFoundException('not found');
      await audit(tx, user, org, 'authority.delete', row);
    });
    return {};
  }
}

/** Names that lead to a node or to a subnet behind it: it carries their traffic anyway. */
async function siteNames(db: Db, node: { id: string; ip: string; network_id: string }) {
  const network = await db.selectFrom('networks').innerJoin('organizations', 'organizations.id', 'organization_id')
    .select(['networks.name', 'organizations.name as organization']).where('networks.id', '=', node.network_id).executeTakeFirstOrThrow();
  const [zone, organization] = [networkLabel(node.network_id, network.name), organizationLabel(network.organization)];
  const routes = await db.selectFrom('network_routes').select('cidr').where('node_id', '=', node.id).execute();
  const own = [`${node.ip}/32`, ...routes.map((r) => r.cidr)];
  const names = (await networkNames(db, node.network_id)).filter((r) => own.some((cidr) => overlaps(cidr, `${r.ip}/32`)));
  // The one of the node itself first.
  return names.sort((a, b) => Number(b.nodeId === node.id) - Number(a.nodeId === node.id))
    .flatMap(({ name }) => [`${name}.${zone}.${organization}.sitka`, `${name}.${zone}.sitka`]);
}

/** How names in DNS call a network and an organization. */
export const networkLabel = (id: string, name: string) => toLabel(name) || `net-${id.slice(0, 8)}`;
export const organizationLabel = (name: string) => toLabel(name) || 'org';

/** Makes a certificate for the sites of a node. The names come from us, never from the node. */
export async function issue(db: Db, node: { id: string; ip: string; network_id: string; organization_id: string }, key: KeyObject) {
  const authority = await db.selectFrom('certificate_authorities').select(['name', 'private_key'])
    .where('organization_id', '=', node.organization_id).executeTakeFirst();
  if (!authority) throw new ConflictException('HTTPS for names in .sitka is off in this organization; an administrator turns it on in DNS');
  const names = await siteNames(db, node);
  const { pem, expires_at } = siteCertificate({ name: authority.name, private_key: unseal(authority.private_key, authorityPlace(node.organization_id)) }, key, names);
  return { certificate: pem, names, expires_at };
}
