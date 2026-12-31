# Command line reference

`sitka` controls the daemon `sitkad`, which keeps accounts, keys and tunnels. On Linux and Windows they come with the
app; how to install them: [Using the client](client.md).

## Accounts

| Command | What it does |
|---|---|
| `sitka login SERVER` | Sign in with a browser on any device. Repeat to add more accounts |
| `sitka login SERVER EMAIL` | Sign in with a password, asked for or read from the input |
| `sitka enroll SERVER` | Add this computer with a server key, asked for or read from the input |
| `sitka accounts` | List accounts |
| `sitka logout SERVER EMAIL` | Sign out of one account; the others stay |

## Networks

| Command | What it does |
|---|---|
| `sitka networks` | List networks of all accounts |
| `sitka up NETWORK [EMAIL]` | Connect. Other networks stay connected, and the choice survives a restart |
| `sitka down NETWORK [EMAIL]` | Disconnect |
| `sitka status` | Connected networks, addresses, devices, routes, sites and problems |

`NETWORK` is a name, `organization/name`, `server/organization/name` or an id. If a name is not unique, use a longer form.
`EMAIL` is needed only if two accounts have access to the same network.

## Use what a network offers

| Command | What it does |
|---|---|
| `sitka use NETWORK SITE` | Open a site through the device that the network offers, or use the names that the network has in a real domain. `all` turns on everything it offers |
| `sitka unuse NETWORK SITE` | Open it directly again. `all` turns off all |
| `sitka exit NETWORK DEVICE` | Send all internet traffic through a device. Not on Windows yet |
| `sitka exit off` | Send it directly again |

Routes to subnets need no command: they work as soon as the network is connected.

## Offer something to a network

| Command | What it does |
|---|---|
| `sitka share NETWORK 192.168.10.0/24` | Allow the network to use a private subnet next to this device |
| `sitka share NETWORK crm.example.com` | Allow it to open a site through this device |
| `sitka share NETWORK internet` | Allow it to use the internet through this device, sites included |
| `sitka unshare NETWORK WHAT` | Stop it |

An administrator also has to add it in the panel, in **Routes**. Until then `sitka status` says that it is allowed here
but not added.

## What status shows

| Text | Meaning |
|---|---|
| `connected directly to 203.0.113.5:41641` | The best case: traffic goes straight to the device |
| `connected through relay` | A direct path was not found, encrypted traffic goes through the server. Sitka keeps looking for a direct one |
| `connecting` | The device is online, the path is being built |
| `offline` | The device is not connected to the server |
| `behind NAME` | A router with plain WireGuard, reached through a gateway |
| `is shown as ... because of an address conflict` | Two networks have the same range. Use the addresses that are shown, or names |

## The daemon

| Option of `sitkad` | Default | What for |
|---|---|---|
| `-socket` | `/run/sitka/sitkad.sock`, a named pipe on Windows | Where it listens for commands |
| `-state` | `/var/lib/sitka`, on Windows `C:\ProgramData\Sitka` | Accounts and keys |
| `-forward PORT=HOST:PORT` | | Publish a TCP service to the networks at the address of this device. May be repeated |
| `-debug` | off | Log details of connections |
| `-insecure-http` | off | Allow servers without TLS, for tests only |

The command `sitka` finds another socket through the variable `SITKA_SOCKET`. The daemon connects by itself with
`SITKA_SERVER`, `SITKA_KEY` and `SITKA_SHARE`, see [A node in a container](configuration.md#a-node-in-a-container).

The local API of the daemon is not stable and has no documentation: for scripts on a device use the command line. To manage the
server from scripts there is an [HTTP API](api.md).
