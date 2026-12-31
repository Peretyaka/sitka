# Quick start

This page goes from nothing to two computers in one private network. You need a Linux server with Docker Compose, a
domain that leads to it, and two computers. To look around without a server, run the [demo](#only-look-around).

## 1. Start the server

```sh
git clone https://github.com/Peretyaka/sitka.git
cd sitka/deploy/compose
cp .env.example .env
```

Fill in `.env`. Create every password and secret with `openssl rand -hex 24`:

```sh
PUBLIC_DB_PASSWORD=...
ADMIN_DB_PASSWORD=...
DB_PASSWORD=...
INTERNAL_SECRET=...
SECRETS_KEY=...            # keep a copy in a safe place

SITKA_ADDRESS=vpn.example.com
PUBLIC_URL=https://vpn.example.com
HTTP_BIND=0.0.0.0:80
HTTPS_BIND=0.0.0.0:443
RELAY_BIND=0.0.0.0:3478
```

Open the ports 80/tcp, 443/tcp, 3478/udp and 3478/tcp, then start it and create the first administrator:

```sh
docker compose up -d --build
printf '%s\n' 'PASSWORD' | docker compose run --rm -T --no-deps migrate \
  node dist/src/cli.js create-admin you@example.com
```

The password must have at least 10 characters. Images are built on the server.

## 2. Create a network

The admin panel is not open to the internet. Reach it through SSH:

```sh
ssh -L 8421:localhost:8421 server
```

Open `http://localhost:8421`, sign in and set up two-factor codes. Then:

1. In **Networks**, create `office` with the addresses `10.7.0.0/24`. For this first try choose **Full** access inside; with
   **By rules** nobody reaches anything until you [add rules](admin.md#rules).
2. In the same place, under **People**, add yourself. Administrators do not get access by themselves.
3. In **Members**, add other people, and give them access to the network too, directly or through a group.

## 3. Connect two computers

Install the app for [Linux](client.md#the-linux-app), [Windows](client.md#the-windows-app) or
[Android](client.md#the-android-app). In the app choose **Add account**, enter `https://vpn.example.com`, confirm the
code in the browser and turn on `office`. The same in the command line:

```sh
sitka login https://vpn.example.com
sitka up office
sitka status
```

Do it on both computers. `sitka status` shows the address and the name of the other one:

```sh
ping 10.7.0.2
ping laptop-bob.office
```

## 4. Add more

- One more account, also on another server: `sitka login https://vpn.client.example`. The first one stays connected.
- [A server without a person](client.md#servers), [an office subnet](server.md#a-subnet-behind-a-device),
  [a router with plain WireGuard](server.md#a-router-with-plain-wireguard),
  [a site through a server](server.md#a-site-through-a-server).
- [Sign-in through Google, Authentik, Keycloak and others](sso.md).

## Only look around

The demo runs a server with data and several devices in containers and does not change the network of your computer.
You need Docker, Node 22+ and pnpm:

```sh
git clone https://github.com/Peretyaka/sitka.git && cd sitka
pnpm install
make demo          # prints addresses and accounts
make desktop       # builds the Linux app
make demo-app
make demo-stop     # when you are done
```
