# The architecture of Sitka

Sitka is a self-hosted layer over WireGuard. The main difference from Tailscale: a client keeps several
accounts and several networks **at the same time**, also from different servers.

## Components

| Component | Technology | Responsibility | State |
|---|---|---|---|
| `apps/api`, process `api-public` | Nest | Sign-in, registration of devices, IP addresses | done |
| `apps/api`, process `api-internal` | Nest | Snapshots of networks and changes for `coordinator` | done |
| `apps/api`, process `api-admin` | Nest | Organizations, members, groups, networks, audit | done |
| `core/cmd/sitkad` | Go | Daemon: accounts, keys, tunnels | done, Linux and Windows |
| `core/cmd/sitka` | Go | CLI, controls the daemon through a Unix socket or a Windows pipe | done |
| `proto/` | Protobuf | The contract client ↔ coordinator ↔ api | done |
| `coordinator` | Go | Live connections, sending snapshots, STUN and relay | done, one replica |
| `apps/web-auth`, `apps/web-admin` | Next, static | Sign-in page; admin panel. Served by `api-public` and `api-admin` | done |
| `desktop` | Tauri, React | Window and tray over the local API of the daemon | done for Linux and Windows |
| `apps/mobile`, `core/mobile` | React Native, Go | Interface over the shared Go core | done for Android |

Only `api` decides about access. `coordinator` receives ready snapshots of networks and contains no business
rules.

## Contours

| Contour | Contents | Access |
|---|---|---|
| Public | `api-public`, `coordinator`, STUN and relay, `web-auth` | Internet |
| Admin | `api-admin`, `web-admin` | localhost or VPN |
| Internal | api ↔ coordinator, PostgreSQL | Only the internal network |

- Admin routes are not registered in `api-public` at all.
- The processes have different PostgreSQL roles (`migrations/grants.sql`). `sitka_public` cannot change access
  or create admin sessions. It reads password hashes, because it checks sign-ins, and can replace them, because
  people change their own passwords. The second factor protects the admin panel of others from that.
- The container `admin-vpn` is an ordinary node of a management network. It accepts connections only at its
  VPN address and passes them to `api-admin`. The port on localhost (an SSH tunnel, `kubectl port-forward`)
  stays as an emergency entrance, so a mistake in network settings cannot close the panel for good.
- Over the VPN all administrators have one address, so they share the limit of attempts per address.

## Sign-in

- **The client** shows a link and a code. A person opens the link in any browser, compares the code and
  confirms with a password or through SSO, and the client picks up the session. Scripts can still sign in with a
  password through the API.
- **SSO**: any OpenID Connect provider (Authentik, Keycloak, Google, GitLab, Entra ID) and GitHub. The first
  sign-in finds the user by a confirmed email, later ones by the identifier at the provider. Authentik and
  Entra ID do not mark emails as confirmed, so trust in their addresses has to be turned on. Accounts are
  created automatically only for people in groups that a platform administrator has named.
- The public process applies rules about groups through two functions in the database (`0013_sso_groups.sql`). They run
  with the rights of the owner but change only what the rules name, so the process itself still cannot change access.
- Only a platform administrator adds providers, because a provider can vouch for any email.
- Secrets of providers and TOTP secrets are encrypted in the database (AES-256-GCM) with `SECRETS_KEY`, which is
  not in the database. A copy of the database alone does not reveal them. If the key is lost, the secrets of
  providers are entered again and administrators go through `reset-mfa`.
- **The account page** `/account/`: people see their devices, sign out on any of them and change their password.
  The session of the page lasts an hour and gives no access to networks. A new password closes all sessions,
  admin ones included; servers with keys are not affected.
- **The admin panel** always requires a second factor (TOTP). The public process cannot read TOTP secrets.
  The session is in a cookie that scripts cannot read, for 12 hours.
- **API keys** let scripts use a part of the admin API. A handler accepts them only if it is marked with `@Operation`, which
  also puts it into the OpenAPI description, so nothing is open to keys by accident. A key acts as an admin of one
  organization, never as an owner, and cannot manage keys. The public process has no access to their table.
- **Certificates for `.sitka`** (`certificates.ts`, `authority.ts`): an organization can have an authority with name constraints
  for `sitka`, all IP addresses excluded, only for TLS servers. A node sends a public key, and the server alone chooses
  the names: those that lead to the node or to a subnet behind it. The key of the authority is encrypted with `SECRETS_KEY`, but the
  public process signs with it. Whoever takes over that process can pose as any site in `.sitka` for people who trust the
  organization, and as no other site.
- Any user of a computer with Sitka may add a server, so `sitkad` does not believe servers: before it adds an authority to the
  system it checks these limits itself (`trust.go`) and refuses anything wider.
- Failed attempts in 15 minutes: 20 per email, 30 per address (per /64 for IPv6), 10 per TOTP code. As a
  consequence, an outsider can block password sign-in for somebody for a while, but not SSO.
- A device removed by an administrator does not come back with its old key. The owner can add it again by
  signing out and in; to prevent that, take away the access.

## Data model

- A user is global and has a role (`owner`, `admin`, `member`) in each organization separately.
- Access to a network is direct or through a group. The source of truth is the view `network_access`.
  Administrators do not get access to networks automatically.
- Composite foreign keys with `organization_id` keep objects of different organizations apart.
- A node is a device in one network, with its own WireGuard key. It belongs to a user or to an enrollment key
  (servers, CI). A key gives access to one network and works until it is deleted; its expiry and single use
  limit only the registration of new nodes.

## Client

iOS and Android allow one active VPN, so the client has one TUN interface and behind it a separate
`wireguard-go` device for each network. Packets are distributed by destination address. If the ranges of networks
overlap, the client replaces the addresses of one of them with a local range (1:1 NAT) from `198.19.0.0/17`,
or from `10.112.0.0/12` if the network is larger than /17. These ranges do not overlap with the defaults of
Tailscale, NetBird and WARP (`100.64.0.0/10`), Clash and sing-box (the start of `198.18.0.0/15`), OrbStack (the end
of `198.19.0.0/16`), Docker and Kubernetes. If Tailscale or something similar runs on the device, all of
`100.64.0.0/10` counts as taken. The same happens if a network overlaps with the local network of the device.
The chosen range is kept between restarts.

Networks are isolated: a packet from a network is accepted only if it is addressed to this node in that very
network, and leaves only from the address of that network.

Only traffic to the ranges of connected networks goes into the VPN, everything else goes directly: the client
adds a system route for each network and subnet. An administrator sets the range, and the client gets it from the
server.

If the server is unreachable, tunnels keep working with the last known configuration. If the server answers
that access is gone, the tunnel is taken down.

Limits: only IPv4 inside networks; address conflicts are checked on connecting, not when the local network
changes.

## Connections

1. The client registers a node through `api-public` and opens a stream to `coordinator`, one per network.
   `coordinator` checks access through `api-internal` and sends a snapshot of the network.
2. PostgreSQL triggers report changes of access, and `coordinator` sends new snapshots at once. A node that has
   lost access is disconnected, and the others remove it from their configuration.
3. A pair of nodes builds a path with ICE (Pion). The node with the smaller key makes the offer, and messages go
   through `coordinator`. WireGuard packets use the chosen path.
4. If a direct path is impossible, traffic goes through TURN in `coordinator` over UDP or TCP. The relay sees only
   encrypted packets and connects only Sitka clients with each other: relay addresses are opened on loopback,
   so no other service can be reached through it.
5. If the port of the relay is closed, the same TURN goes over a WebSocket at the ordinary web address of the
   server (`/relay`, 443 with TLS). The client tries it 0.7 s after port 3478.
6. While the relay is in use, nodes look for a direct path after 30 s, 1 and 2 minutes and then every 5 minutes.
   The new connection is built next to the old one, so the switch does not interrupt traffic.

Limits: every pair of nodes opens its own sockets; nodes do not move by themselves from a direct path to a better
direct one, for example when two devices end up in the same local network.

## Database

PostgreSQL without extensions, bundled or your own. A separate step applies migrations with the rights of the
owner. If the owner may not create roles, create them by hand and set `MANAGE_DB_ROLES=false`:

```sql
CREATE ROLE sitka_public LOGIN PASSWORD '...';
CREATE ROLE sitka_admin LOGIN PASSWORD '...';
```

## Desktop app

`apps/desktop` is a React window and a thin layer in Rust that passes only allowed calls to the daemon through
the Unix socket. Tunnels, keys and tokens stay in the daemon, so the window can be closed at any time. The group
`sitka` has rights to the socket.

On Windows the daemon is a service of the system account:

- The interface is Wintun. Names go through a rule in the Name Resolution Policy Table, which is deleted when it
  is not needed and at every start.
- Control goes through a named pipe under a prefix that only administrators can use, so no program can pose
  as the daemon. Whoever is signed in at the computer may connect to it, over the network nobody may.
- The state directory in `ProgramData` is open only to the system and administrators. If somebody else has created
  it, the daemon refuses to start.
- Routes on Windows have no source address, so with several networks at once it may send from the address of
  another one. The daemon replaces that address and remembers the connection for the answers (`internal/mux`).

macOS needs a daemon that uses the network interface of the system and a signed installer.

## Android app

The process of the app contains the Go core (`core/mobile`, built by gomobile), a `VpnService` and a React Native
interface. The interface makes the same calls as the desktop one, but without a socket.

- Android does not let an app change an interface, only replace it. The core collects changes for a moment and asks
  for a new interface; WireGuard keeps the same device and does not notice (`internal/daemon/iface_vpn.go`).
- All DNS queries of the phone come to the name server of the core. It answers about networks and passes the rest
  on to the servers of the current Wi-Fi or mobile network.
- Sockets of the core are taken out of the VPN with `VpnService.protect`.
- Accounts and keys are in the private directory of the app and are not backed up.

## Kubernetes

- An ordinary Job applies migrations, not a hook: the bundled database starts together with it. Its name depends
  on its contents, so a new Job appears only after changes. API pods wait for the schema they need
  (`cli wait`) under their own restricted role, and only the Job has the password of the database owner.
- `coordinator` has one replica: nodes find each other in its memory. Tunnels keep working while it is updated.
  `api-*` can be scaled.
- The relay has `externalTrafficPolicy: Local`: STUN tells a client the address it sees, which would be wrong
  after the NAT of the cluster.
- A NetworkPolicy closes the database, the internal and the admin API to the rest of the cluster. The admin API is
  neither in the Ingress nor in the Gateway: use `kubectl port-forward` or a node in a management network.

## Networks are the boundary

A client keeps several networks at once and a server can be in several as well, so different access can mean
different networks. Within a network either everybody reaches everything, or only what rules allow can pass.

### Rules

- A rule names a group, a person, a device or everyone, and a device, a subnet, the way out through a device or
  everything, with a protocol and ports. `api-internal` replaces people and groups by their devices in the snapshot.
- `coordinator` leaves out of a node's snapshot the nodes that no rule connects with it in either direction. Neither side
  has the key of the other, so there is no tunnel between them at all.
- The receiving node checks every packet after decryption (`core/internal/mux/filter.go`): WireGuard has tied the source
  address to the key of the peer, so it cannot be forged. The sender is not trusted to check anything. A gateway does
  this for the plain WireGuard devices attached to it.
- The node remembers connections that it has opened itself, and lets answers and ICMP errors about them pass. When a
  rule goes away, connections that it allowed stop at once. After a restart of the daemon TCP connections of this node
  have to be opened again, because the node cannot tell them from those of others.
- A client says in `Hello` that it applies rules. Others are refused in a closed network.
- What the node does not understand in a rule allows nothing.

### Isolation of people

A switch of a network: people see only servers and routers. `coordinator` does not give people the keys of each
other, so they cannot connect.

### Routes to subnets

An administrator assigns a subnet to a node, and the node itself has to allow it separately (`sitka share`), so that
an administrator cannot open somebody's home network. Only private ranges are possible. If a subnet overlaps with
a local one, its addresses are replaced as for networks.

The node opens connections into the subnet itself, from a separate network stack (gVisor), so neither packet
forwarding in the system nor NAT rules are needed. TCP, UDP and ping work; connections from the subnet to clients do
not. Services on 127.0.0.1 of the node are out of reach.

### Plain WireGuard devices

A router connects to a gateway node with an open UDP port, and the gateway passes packets to other nodes. The gateway
sees this traffic decrypted. A route through a router works in both directions. The configuration on the
router does not update itself: new routes have to be added to `AllowedIPs`.

### Names

Servers, routers and records added by an administrator have names such as `git.office`. Devices of people are
called `laptop-bob.office`, so that nobody can take the name of a server for their own device. The forms are
`git.office`, `git.office.sitka` and the full `git.office.acme.sitka`. Names are transliterated: «Офіс 2» becomes
`ofis-2`.

- If a name means different devices in different networks, there is no answer: one network cannot take over the names
  of another. The full form still works.
- A network named like a real top-level domain (`dev`, `prod`) has no short form, or an administrator could
  replace the sites of others. The exception is `office`: that domain belongs to Microsoft and has no sites.
- The name server runs inside the client, at `198.19.127.53` behind the interface `sitka0`, and opens no
  ports in the system. It answers only about its own domains, everything else goes to the usual DNS.
- A network can also have names in a real domain (`internal.example.com`). They work only after the person turns the
  domain on (`sitka use`), as with sites. The system is told to ask about each name rather than about the domain, so the
  rest of it does not depend on Sitka. A `*` needs the whole domain. Names of the Sitka server itself are never replaced.
- Linux needs systemd-resolved. Without it networks work, but only by address.

### Sites

An administrator offers a domain through a node, the owner of the node allows it (`sitka share NETWORK crm.example.com`),
and each person turns it on (`sitka use`). Otherwise an administrator could quietly collect which sites people open.

- Each such node has a range `198.19.128.0/22`, `198.19.132.0/22` and so on, at most 16 in a network. Clients accept
  only these ranges and treat them as subnets, so they are replaced too if they collide.
- The client asks the name server of the node, the first address of its range, about the domain. The node gives an
  address of the range that stands for the name. It resolves the name itself when a connection comes, so changes
  of the site's addresses do not matter. The site sees the address of the node.
- Answers of a node are accepted only from its range. If it is silent, the lookup fails: the site does not open directly.
- A name that points to a private address works only if the owner shares that subnet. Otherwise whoever controls the
  domain could lead people into the network of the node.
- The most specific domain wins. In two networks the last choice of the user does. A domain with a server of Sitka in it
  cannot be used, or the network would depend on itself.
- The node keeps names in memory. After its restart a program may have to look the name up again.
- Browsers with their own encrypted DNS, "Private DNS" of Android with a chosen provider, and programs that use
  addresses go past it.

### Internet access

An administrator allows a node, its owner agrees (`sitka share NETWORK internet`), and a user turns it on for their
device (`sitka exit`), one node at a time. Windows cannot use it yet, but can offer it.

- If the node disappears, the internet is blocked and does not silently go directly. IPv6 is always blocked,
  because the node does not pass it on. The block works while the daemon runs: before it starts after a reboot, and
  after an ordinary stop, traffic goes directly.
- Names are resolved by the name server of the node, so that queries do not go to the local provider. This does not
  work without systemd-resolved.
- The local network of the user stays reachable. The network of the node does not, nor do its own addresses:
  connections would otherwise bypass its firewall.
- The node opens connections itself, as for subnets: TCP, UDP and ping. The owner of the node's address answers
  for the traffic.
- Sockets of Sitka itself are marked and go past the tunnel (`internal/direct`). The last addresses of servers are
  stored, to find them when DNS is unavailable.

## Roadmap

Done: the server, the daemon, CLI and app for Linux and Windows, the Android app, direct connections and relay, SSO and the admin panel, routes, names,
sites, routers, internet access, Compose and Helm.

Next, in this order:

1. Checks with a real domain and certificate; published images and packages.
2. iOS, then macOS.

Later: IPv6 inside networks, SAML and SCIM, several replicas of `coordinator`.
