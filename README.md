<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/logo-dark.svg">
    <img src="docs/images/logo-light.svg" alt="Sitka" height="84">
  </picture>
</p>

<p align="center">
  Self-hosted WireGuard networks with <b>several accounts and several networks at the same time</b>.
</p>

<p align="center">
  <a href="https://github.com/Peretyaka/sitka/actions/workflows/ci.yml"><img src="https://github.com/Peretyaka/sitka/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-f59a00" alt="MIT license"></a>
  · <a href="https://usesitka.com">usesitka.com</a> · <a href="https://usesitka.com/docs/">Documentation</a> · <a href="README.uk.md">Українською</a>
</p>

![The app: networks of two accounts connected at once](docs/images/app.png)

Most mesh VPNs make you switch: one account, one network at a time. WireGuard itself has no such
limit, and neither does Sitka. Stay signed in to your company, a client and your home server,
and use all their networks together, even if they have the same addresses.

> [!WARNING]
> Sitka is at an early stage. There are no clients for Apple devices, no published images or packages
> yet, and nobody has audited the code independently. Try it, but do not rely on it alone to protect
> something important.

## What it does

- **Several accounts at once**, from different servers, like workspaces in Slack.
- **Overlapping networks.** If two networks use the same range, one of them is shown under
  other addresses, and both work.
- **Direct connections** through NAT. If they are impossible, encrypted traffic goes through a relay,
  over port 443 if nothing else is open, and moves to a direct path when one appears.
- **Sign-in** with a password or SSO: Authentik, Keycloak, Google, GitLab, Entra ID, any other OpenID
  Connect provider, and GitHub. Two-factor codes are mandatory for administrators.
- **Users, groups and networks** in an admin panel, which can be hidden behind the VPN itself.
- **Subnets, names, single sites or all internet access** through chosen devices.
- **Routers with plain WireGuard**, where Sitka cannot be installed.
- **Docker Compose or Helm**, with the bundled PostgreSQL or your own.

| | Server | Linux | Windows | Android | macOS, iOS |
|---|---|---|---|---|---|
| Status | works | app and CLI | app and CLI | app | planned |

![The admin panel](docs/images/admin.png)

## Try it

You need Docker, Node 22+ and pnpm. The demo runs a server with data and several devices in
containers and does not change the network of your computer:

```sh
pnpm install
make demo          # prints addresses and accounts
make desktop       # builds the Linux app
make demo-app
```

## Run a server

```sh
cd deploy/compose
cp .env.example .env            # fill in the passwords, INTERNAL_SECRET and SECRETS_KEY
docker compose up -d --build
printf '%s\n' 'PASSWORD' | docker compose run --rm -T --no-deps migrate \
  node dist/src/cli.js create-admin you@example.com
```

The admin panel is at `http://localhost:8421`, the public address is `http://localhost:8420`.
For a real domain, ports and everything else see [Running a server](docs/server.md) or
[Kubernetes](docs/kubernetes.md).

## Connect a computer

```sh
# Fedora
sudo curl -fsSLo /etc/yum.repos.d/sitka.repo https://pkg.usesitka.com/sitka.repo
sudo dnf install sitka-desktop

# Debian, Ubuntu
sudo curl -fsSLo /etc/apt/keyrings/sitka.asc https://pkg.usesitka.com/key.asc
sudo curl -fsSLo /etc/apt/sources.list.d/sitka.sources https://pkg.usesitka.com/sitka.sources
sudo apt update && sudo apt install sitka-desktop

sudo usermod -aG sitka $USER    # then log out and back in
```

Windows: [Sitka-setup.exe](https://github.com/Peretyaka/sitka/releases/latest/download/Sitka-setup.exe).

Open Sitka and enter the address of your server, or use the CLI:

```sh
sitka login https://vpn.example.com     # opens a browser; repeat for other accounts
sitka networks                          # networks of all accounts
sitka up office                         # other networks stay connected
sitka status
```

More in [Using the client](docs/client.md).

## How it is protected

- Traffic between devices is encrypted by WireGuard from end to end. The relay sees only encrypted packets.
- Private keys are created on the device and never leave it. The only exception is a key pair that the
  admin panel can create for a router; it is shown once and not stored.
- A gateway to a subnet, to the internet or for routers decrypts the traffic that it passes on.
- You trust your server: it tells devices whose public keys belong to a network.

How the parts work together: [Architecture](docs/architecture.md). Found a vulnerability? See
[SECURITY.md](SECURITY.md).

## Contributing

Bug reports and pull requests are welcome, see [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE). WireGuard is a registered trademark of Jason A. Donenfeld. Sitka is an independent
project and is not affiliated with WireGuard or Tailscale.
