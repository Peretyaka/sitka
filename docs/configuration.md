# Configuration reference

## Docker Compose

The settings are in `deploy/compose/.env`. After a change run `docker compose up -d --build`. Create passwords with
`openssl rand -hex 24`: they become parts of addresses, so only characters that are safe in a URL are allowed.

### Required

| Variable | What for |
|---|---|
| `PUBLIC_DB_PASSWORD` | Database password of the public API |
| `ADMIN_DB_PASSWORD` | Database password of the admin API |
| `INTERNAL_SECRET` | Shared by `api-internal` and `coordinator` |
| `SECRETS_KEY` | Encrypts secrets of sign-in services and two-factor codes, and keys of certificate authorities. Keep a copy apart from database backups |
| `DB_PASSWORD` | Password of the bundled database. Not needed with your own |

### Addresses

| Variable | Default | What for |
|---|---|---|
| `SITKA_ADDRESS` | `:80` | The domain for which Caddy gets a certificate, such as `vpn.example.com` |
| `PUBLIC_URL` | `http://localhost:8420` | The address that people enter in the app |
| `HTTP_BIND` | `127.0.0.1:8420` | Where port 80 listens. For a real domain `0.0.0.0:80` |
| `HTTPS_BIND` | `127.0.0.1:8443` | Where port 443 listens. For a real domain `0.0.0.0:443` |
| `RELAY_BIND` | `127.0.0.1:3478` | Where STUN and the relay listen, udp and tcp. For a real domain `0.0.0.0:3478` |
| `RELAY_HOST` | the host of the server's address | The address of the relay, if the domain does not lead straight to the server, for example behind a CDN |
| `ADMIN_PORT` | `8421` | The port of the admin panel, only on 127.0.0.1 |
| `ADMIN_URL` | `http://localhost:8421` | Addresses where the panel is opened, separated by commas. Needed for SSO |

### The log of connections

| Variable | Default | What for |
|---|---|---|
| `CONNECTION_LOG_DAYS` | `90` | How many days the panel keeps sign-ins and connections with their addresses. `0` keeps nothing |
| `CONNECTION_LOG_STDOUT` | `true` | Also print them as JSON lines, see [Connections](admin.md#connections) |

### Parts that can be turned on

`COMPOSE_PROFILES` lists them, separated by commas.

| Profile | What it adds | Its variables |
|---|---|---|
| `bundled-db` | PostgreSQL. On in `.env.example` | `DB_PASSWORD` |
| `admin-vpn` | [The admin panel over the VPN](server.md#the-admin-panel-over-the-vpn) | `ADMIN_VPN_KEY` |
| `gateway` | [A gateway for routers](server.md#a-router-with-plain-wireguard) | `GATEWAY_KEY`, `GATEWAY_BIND` (`0.0.0.0:51820`) |

### Your own PostgreSQL

Remove `bundled-db` from `COMPOSE_PROFILES` and set:

| Variable | What for |
|---|---|
| `MIGRATE_DATABASE_URL` | The owner of the database, applies migrations |
| `PUBLIC_DATABASE_URL` | The role `sitka_public` |
| `ADMIN_DATABASE_URL` | The role `sitka_admin` |
| `MANAGE_DB_ROLES` | `false` if you created the two roles by hand, see [Database](architecture.md#database) |

An address looks like `postgres://sitka_public:PASSWORD@db.example.com/sitka?sslmode=verify-full`.

## Kubernetes

The parameters of the Helm chart are in
[values.yaml](../deploy/helm/sitka/values.yaml), the main ones are explained in [Kubernetes](kubernetes.md).

## A node in a container

The image is `ghcr.io/peretyaka/sitka-node`. It needs `/dev/net/tun`, the capability `NET_ADMIN` and
a volume at `/var/lib/sitka`, which keeps its key.

| Variable | What for |
|---|---|
| `SITKA_SERVER` | The address of the server |
| `SITKA_KEY` | A key from **Server keys** |
| `SITKA_SHARE` | What to share, separated by commas or spaces: subnets, sites or the word `internet` |

```sh
docker run -d --name office-node --hostname office --device /dev/net/tun \
  --cap-drop ALL --cap-add NET_ADMIN -v office-node:/var/lib/sitka \
  -e SITKA_SERVER=https://vpn.example.com -e SITKA_KEY=ske_... \
  -e SITKA_SHARE=192.168.10.0/24 ghcr.io/peretyaka/sitka-node
```

## Commands of the server

Run them as `docker compose run --rm -T --no-deps migrate node dist/src/cli.js COMMAND`, from `deploy/compose`.

| Command | What it does |
|---|---|
| `create-admin EMAIL [ORGANIZATION]` | Creates a platform administrator and, if needed, an organization, `default` unless named. Reads the password from the input. With `--sso-only` there is no password, see [Administrators](server.md#administrators) |
| `reset-mfa EMAIL` | Lets an administrator who lost the authenticator app set it up again |
| `migrate` | Applies database migrations. Runs by itself at every start |

## Ports

| Port | Where | Who connects |
|---|---|---|
| 80/tcp, 443/tcp | server | Everybody: the website, the API and the relay over the web |
| 3478/udp, 3478/tcp | server | Everybody: STUN and the relay |
| 51820/udp | gateway | Routers with plain WireGuard |
| 8421/tcp | server, only 127.0.0.1 | Administrators through SSH |

Devices need no open ports.
