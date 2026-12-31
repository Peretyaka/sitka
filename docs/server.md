# Running a server

Quick start: see the [README](../README.md#run-a-server). This page covers Docker Compose; for a cluster
see [Kubernetes](kubernetes.md).

## A real domain

Set `SITKA_ADDRESS`, `PUBLIC_URL` and the port addresses in `.env`. Caddy gets the certificate by itself.
Open these ports:

| Port | What for |
|---|---|
| 80/tcp, 443/tcp | The website, the API and the relay for networks where only the web is open |
| 3478/udp and tcp | STUN and the relay. Without it, all traffic goes through 443 |
| 51820/udp | Only for routers with plain WireGuard |

Do not open the port of the admin panel. From another computer use
`ssh -L 8421:localhost:8421 server` and open `http://localhost:8421`.

## Administrators

At the first sign-in an administrator sets up two-factor codes. If the authenticator app is lost:

```sh
docker compose run --rm --no-deps migrate node dist/src/cli.js reset-mfa you@example.com
```

An administrator who will sign in only through a [sign-in service](sso.md) needs no password:

```sh
docker compose run --rm --no-deps migrate node dist/src/cli.js create-admin --sso-only you@example.com ORGANIZATION
```

The very first administrator needs one, because somebody has to add the service in the panel.

Authentik, Keycloak, Google, GitHub and other sign-in services are added in the panel, in
**Sign-in services**.

## Backups

Back up the PostgreSQL database and, separately, `SECRETS_KEY` from `.env`. The key encrypts the secrets
of sign-in services and of two-factor codes. Without it you would have to enter the former again and run
`reset-mfa` for every administrator. Everything else in the database stays usable.

## The admin panel over the VPN

1. Create a network in the panel, for example `management` with the addresses `10.255.0.0/24`, and give
   yourself access.
2. Create a key for this network in **Server keys**.
3. In `.env` put the key into `ADMIN_VPN_KEY`, add `admin-vpn` to `COMPOSE_PROFILES` and run
   `docker compose up -d --build`.
4. In **Rules** let yourself reach the server `sitka-admin` on TCP 80. A new network is closed, also for this.
5. Connect to the network. The panel opens at the address of the node `sitka-admin` (see **Devices**), for
   example `http://10.255.0.1`. For SSO to work there, add this address to `ADMIN_URL`.

The container `admin-vpn` connects to `PUBLIC_URL`, like any other device. If its log says `cannot connect with the
enrollment key ... i/o timeout`, the firewall of the server probably accepts 443 only on the external interface. Accept
443/tcp, 3478/tcp and 3478/udp from the network of Docker too: `docker network inspect sitka_default` shows its subnet.

The port `localhost:8421` stays as an emergency entrance through SSH.

## A subnet behind a device

To open a network such as an office with `192.168.10.0/24`:

1. On a server in that office: `sitka share NETWORK 192.168.10.0/24` (`SITKA_SHARE` in a container).
2. In the panel, in **Routes**, add this subnet through this server.

Clients get the route by themselves. Nothing has to be set up on the devices in the office: to them,
connections come from the server itself.

## A router with plain WireGuard

1. Create a key for the network in **Server keys**, put it into `GATEWAY_KEY`, add `gateway` to
   `COMPOSE_PROFILES` and run `docker compose up -d --build`. Open 51820/udp.
2. In **Routers**, make `sitka-gateway` a gateway with the address `vpn.example.com:51820`.
3. Add the router there and copy the configuration that is shown to the router.
4. To open the network behind the router, add it in **Routes** through this router.

The configuration on the router does not update itself: add new routes to `AllowedIPs` by hand.

## A site through a server

Some sites let in only the address of an office. To open such a site through a server there, while everything else
goes as before:

1. In the panel, in **Routes**, add the site, such as `crm.example.com`, through this server. That includes everything
   below the domain.
2. On the server: `sitka share NETWORK crm.example.com` (`SITKA_SHARE` in a container). A server that shares the
   internet needs nothing more. If the site is in a private subnet next to the server, share this subnet too.
3. On each device: turn the site on in the app, or `sitka use NETWORK crm.example.com`.

HTTPS works with the usual certificate, and the server does not see what is inside. It sees which sites people open.
If it is not connected, the site does not open. A site often loads parts from other domains; add them too if they
also check the address.

## Internet access through a server

1. In the panel, in **Routes**, allow **Internet access** for the server.
2. On the server: `sitka share NETWORK internet` (`SITKA_SHARE=internet` in a container).
3. On your device: `sitka exit NETWORK SERVER`. To turn it off: `sitka exit off`.

If the server disappears, the internet is blocked until `sitka exit off`. Do not turn on `sitka exit` on a
machine that you reach over the internet at its public address: that access would break.

## Names instead of addresses

Devices have names at once, shown in **Devices**: the server `git` in the network `office` is `git.office`,
the laptop of the user bob is `laptop-bob.office`. Other names, for example for devices behind a
route, are added in **DNS**. If a short name does not work, try the full one: `git.office.ORGANIZATION.sitka`.
