// The order of the documentation. Everything else comes from the files themselves.
export const SITE = 'https://usesitka.com';
export const REPO = 'https://github.com/Peretyaka/sitka';

export const SECTIONS = [
  ['Start', [
    ['quickstart', 'docs/quickstart.md', 'From nothing to two computers in one private network: server, first network, clients, demo.'],
    ['concepts', 'docs/concepts.md', 'Terms, several networks at once, who can reach what, what goes through the VPN.'],
    ['faq', 'docs/faq.md', 'What Sitka is, how it differs from Tailscale and plain WireGuard, limits, maturity.'],
  ]],
  ['Server', [
    ['server', 'docs/server.md', 'Domain and ports, backups, subnets, routers, sites and internet access through a server, names.'],
    ['configuration', 'docs/configuration.md', 'All environment variables, profiles, ports and server commands.'],
    ['kubernetes', 'docs/kubernetes.md', 'Installing with the Helm chart: images, database, relay, ingress controllers.'],
    ['admin', 'docs/admin.md', 'Roles, sections of the admin panel and common tasks.'],
    ['api', 'docs/api.md', 'API keys for scripts, CI and Terraform, what they may do, the OpenAPI description, what stays stable.'],
    ['sso', 'docs/sso.md', 'Google, GitHub, GitLab, Authentik, Keycloak, Entra ID and other OpenID Connect providers.'],
  ]],
  ['Devices', [
    ['client', 'docs/client.md', 'Installing on Linux, Windows and Android, servers without a person, the account page.'],
    ['cli', 'docs/cli.md', 'All commands of sitka, what status shows, options of the daemon sitkad.'],
    ['troubleshooting', 'docs/troubleshooting.md', 'Error messages and common problems with their solutions.'],
  ]],
  ['Inside', [
    ['architecture', 'docs/architecture.md', 'Components, sign-in, data model, tunnels, relay, DNS, sites, routes and the reasons behind them.'],
    ['security', 'SECURITY.md', 'How to report a vulnerability and the known limits.'],
  ]],
];
