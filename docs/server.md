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
of sign-in services and of two-factor codes, and the keys of certificate authorities. Without it you would have to enter the former again, run
`reset-mfa` for every administrator, and turn HTTPS for names in `.sitka` off and on in each organization. Everything else in the database stays usable.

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

### With HTTPS

The VPN encrypts traffic between devices, so plain HTTP is safe on a computer with the Sitka app. If you connect through
a router with plain WireGuard, the part between your computer and the router stays unencrypted, and browsers show "Not secure"
in any case.

The shortest way is a name in `.sitka`: turn on [HTTPS for names in .sitka](#https-for-names-in-sitka), let yourself reach
`sitka-admin` on TCP 443 in **Rules**, and put `https://sitka-admin.management.sitka` first in `ADMIN_URL`, where `management` is
the name of the network. Every administrator has to trust the certificate on their device.

If devices must not get another certificate, you need a domain of your own. The panel does not have to be open to the internet: the
certificate authority checks a DNS record instead. This example is for a domain at Cloudflare; Caddy has
[modules for other DNS services](https://caddyserver.com/docs/modules/) too.

1. In the DNS of the domain add `panel.example.com` with the address of the node `sitka-admin`, for example `10.255.0.1`. At
   Cloudflare choose **DNS only**.
2. Create a Cloudflare token with the permission **Zone / DNS / Edit** for this one zone, and add it to `.env` as
   `CLOUDFLARE_API_TOKEN=...`
3. Next to `compose.yaml` create `panel.Dockerfile`:

   ```dockerfile
   FROM caddy:2-builder AS build
   RUN xcaddy build --with github.com/caddy-dns/cloudflare
   FROM caddy:2-alpine
   COPY --from=build /usr/bin/caddy /usr/bin/caddy
   ```

   `panel.Caddyfile`, with your name and address:

   ```caddyfile
   {
   	auto_https disable_redirects
   }

   panel.example.com {
   	bind 10.255.0.1
   	tls {
   		dns cloudflare {env.CLOUDFLARE_API_TOKEN}
   		resolvers 1.1.1.1
   	}
   	reverse_proxy api-admin:3000
   }
   ```

   and `compose.override.yaml`, which Compose reads by itself:

   ```yaml
   services:
     panel-https:
       build: {context: ., dockerfile: panel.Dockerfile}
       restart: unless-stopped
       network_mode: service:admin-vpn
       depends_on: [admin-vpn]
       environment:
         CLOUDFLARE_API_TOKEN: ${CLOUDFLARE_API_TOKEN}
       volumes:
         - ./panel.Caddyfile:/etc/caddy/Caddyfile:ro
         - panel-https:/data
   volumes:
     panel-https:
   ```

4. Put the address first in `ADMIN_URL`: `https://panel.example.com,http://localhost:8421`. The cookie of the session is then
   sent only over HTTPS. For SSO allow the new redirect address at the service.
5. Run `docker compose up -d --build`. In **Rules** let yourself reach `sitka-admin` on TCP 443, and delete the rule for port 80.

With a certificate from files instead, write `tls /certs/panel.pem /certs/panel.key` in place of the block `tls` and mount the
files. If the name does not open, but the address does, your router may drop private addresses from DNS answers
("DNS rebinding protection"): allow this domain there. Names of certificates are public, so
`panel.example.com` can be seen in the lists of issued certificates; the panel itself cannot be reached from outside.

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

## Names in your own domain

To open an internal service as `crm.internal.example.com` without publishing the name in public DNS:

1. In the panel, in **DNS**, add the domain `internal.example.com` under **Own domains** and choose the network.
2. Add names in it with addresses of the network or of its routes. `*` stands for all names that are not in the list,
   and `@` for the domain itself.
3. On each device turn the domain on in the app, or `sitka use NETWORK internal.example.com`. Nobody can do this for a person:
   whoever answers for a real domain could lead people to other sites.

Only the names in the list change. The rest of the domain works as usual, also while the network is connected.

For HTTPS get a certificate for `*.internal.example.com` with a DNS challenge, as for [the panel](#with-https), and give it to
the web server of the services. Public lists of issued certificates then show only `*.internal.example.com`.

## HTTPS for names in .sitka

Public certificate authorities give no certificates for names such as `git.office.sitka`. An organization can have an authority of
its own. It can vouch only for names that end with `.sitka`: browsers refuse its certificates for any other site.

1. In the panel, in **DNS**, choose **Turn on HTTPS**.
2. Publish the site on its server. One of two ways:
   - Sitka does HTTPS: start the daemon with `-https 443=localhost:3000`, where `localhost:3000` is the address of the service.
     It gets certificates and renews them by itself. For the service from a package run `sudo systemctl edit sitkad` and add:

     ```ini
     [Service]
     ExecStart=
     ExecStart=sitkad -https 443=localhost:3000
     ```

     In a container add the option to its command, in the Helm chart it is `https` of a node.

   - Your web server does HTTPS: `sudo sitka certificate NETWORK /etc/nginx/certs` writes `sitka.crt` and `sitka.key` there. Run it
     every day, for example from cron, and reload the web server after it. A certificate lasts 30 days, and the files change
     when 20 of them are left.
3. On each device turn on **Trust sites** in the app, in the details of a network, or run `sitka trust NETWORK`. The steps for
   phones and other devices are at `https://vpn.example.com/account/`.

The certificate of a server has all names that lead to it, short ones and full ones, and names of addresses in the subnets
that go through it in **Routes**. Names without `.sitka`, such as `git.office`, open only over HTTP.

Things to know:

- On Linux, Chrome, Chromium and Firefox have their own lists of certificates. Sitka changes them with `certutil`, from the package
  `libnss3-tools` on Debian and Ubuntu or `nss-tools` on Fedora. For other users of the same computer run `sitka trust` as them.
- Signing out, `sitka untrust` or turning HTTPS off in the panel takes the certificate away from the system. Browsers on
  Linux follow the next time the app or the command `sitka` runs.
- A person in networks of several organizations can trust each of them separately. All of them may vouch for any name in `.sitka`,
  also for one of another organization. Trust only organizations that you believe.
- A server that was removed keeps its last certificate for up to 30 days, but names do not lead to it any more.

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
