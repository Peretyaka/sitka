export type Role = 'owner' | 'admin' | 'member';
export interface Me { id: string; email: string; is_platform_admin: boolean; organizations: { id: string; name: string; role: Role }[] }
export interface Member { id: string; email: string; name: string; role: Role; disabled_at: string | null }
export interface Group { id: string; name: string; users: string[] }
export interface Network { id: string; name: string; cidr: string; isolated: boolean; open: boolean; users: string[]; groups: string[] }
export interface Device { id: string; name: string; ip: string; network_id: string; network: string; user: string | null; key: string | null; endpoint: string | null; gateway: string | null; exit: boolean; dns_name: string | null; created_at: string; has_access: boolean }
export interface EnrollmentKey { id: string; name: string; network: string; reusable: boolean; used_at: string | null; expires_at: string }
export interface Route { id: string; cidr: string; node: string; network: string }
export interface Site { id: string; domain: string; node: string; network: string }
export interface ApiKey {
  id: string; name: string; scope: 'read' | 'networks' | 'members' | 'all'; created_by: string | null; used_at: string | null; expires_at: string;
}
export interface AccessRule {
  id: string; network_id: string; network: string; from_kind: 'everyone' | 'group' | 'user' | 'node'; from: string | null;
  to_kind: 'everything' | 'node' | 'route' | 'internet'; to: string | null; protocol: 'tcp' | 'udp' | 'icmp' | null; ports: string | null;
}
export interface DnsRecord { id: string; name: string; ip: string; network: string; domain: string | null }
export interface Authority { name: string; certificate: string; fingerprint: string; created_at: string; expires_at: string }
export interface DnsZone { id: string; domain: string; network_id: string; network: string }
export interface LogEntry { id: string; at: string; actor: string | null; action: string; details: Record<string, unknown> }
export interface Connection {
  id: string; at: string; event: 'sign_in' | 'connect'; ok: boolean; reason: string | null; who: string; device: string; network: string | null; address: string | null;
}
export interface PlatformUser {
  id: string; email: string; name: string; is_platform_admin: boolean; disabled_at: string | null; has_password: boolean; has_mfa: boolean;
}
export interface IdentityProvider {
  id: string; kind: 'oidc' | 'github'; name: string; issuer: string; client_id: string; trust_email: boolean; enabled: boolean; session_days: number;
  place: 'client' | 'admin' | 'both'; recheck: boolean; create_accounts: boolean;
}
export interface PlatformGroup { id: string; organization_id: string; name: string }
export interface ProviderRule { id: string; provider: string; external: string; organization: string; role: 'admin' | 'member' | null; group: string | null }
