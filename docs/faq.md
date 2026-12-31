# Questions and answers

## What is Sitka?

Open-source software for private networks over WireGuard. You run the server; computers, phones, servers and routers
connect to each other directly. One device can use networks of several accounts and several servers at the same time.

## Is it a VPN service?

No. There are no servers to rent and nothing to subscribe to. You, or your company, run the server and control the data.

## How is it different from Tailscale?

| | Sitka | Tailscale |
|---|---|---|
| Accounts on one device | several connected at once | one active at a time, with switching |
| Networks with the same addresses | both work, one is shown under other addresses | not needed: all devices share `100.64.0.0/10` |
| Server that manages keys | yours | run by Tailscale; the independent project Headscale is an alternative |
| Access rules | separate networks | a policy file |
| Routers with plain WireGuard | yes, through a gateway | they need a Tailscale client or a subnet router |
| Apple devices | not yet | yes |
| Maturity | early, no independent audit | in wide use |

If you need one network, Apple devices or a mature product today, choose Tailscale.

## How is it different from plain WireGuard?

WireGuard encrypts traffic between devices whose keys you exchange by hand. Sitka uses WireGuard and adds sign-in, exchange
of keys, a way through NAT, names, access for groups and apps.

## Can it be used in production?

It works, but it is at an early stage: there are no clients for Apple devices, no published app for Android, and
nobody has audited the code independently. Do not rely on it alone to protect something important.

## What does it cost?

Nothing. The license is [MIT](https://github.com/Peretyaka/sitka/blob/main/LICENSE), without a paid edition or limits
on users and devices.

## What can the server see?

Emails, names and addresses of devices, public keys, and who is online. It cannot see traffic: private keys stay on
devices, and the relay passes only encrypted packets. But devices trust the server to tell them which keys belong to a
network, so a compromised server could add a device of its own. See [Security](../SECURITY.md).

## What happens if the server is down?

Connected devices keep talking to each other directly. New connections, changes of access and the relay wait until it
is back.

## Which systems are supported?

The server: Docker Compose or Kubernetes. Clients: Linux and Windows (app and command line), Android 8 and later (app).
macOS and iOS are planned. Anything with plain WireGuard connects through a gateway.

## Does it support IPv6?

Inside networks only IPv4. IPv6 inside networks is planned.

## Can only one site go through the VPN?

Yes, see [A site through a server](server.md#a-site-through-a-server): the domain opens through a chosen device,
everything else goes directly.

## Can a server restrict ports?

Yes, with [rules](admin.md#rules) in the panel. The firewall of the device works as well.

## How can an AI assistant read this documentation?

`https://usesitka.com/llms.txt` lists all pages, `https://usesitka.com/llms-full.txt` has the full text in one file. Every
page is also available as Markdown: add `.md` to its address, for example `https://usesitka.com/docs/cli.md`.
