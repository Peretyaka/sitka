# The admin panel

The panel is at `http://localhost:8421` of the server, reached [through SSH](quickstart.md#2-create-a-network) or
[over the VPN](server.md#the-admin-panel-over-the-vpn). It always asks for a second factor.

## Who may do what

| | member | admin | owner | platform administrator |
|---|---|---|---|---|
| Use networks they have access to | yes | yes | yes | yes |
| Open the panel of the organization | no | yes | yes | only as its admin or owner |
| Manage networks, groups, devices, keys, routes, names | no | yes | yes | |
| Add and remove members | no | yes | yes | |
| Appoint admins and owners | no | no | yes | |
| Create organizations, manage all users and sign-in services | no | no | no | yes |

No role gives access to a network by itself. The command `create-admin` creates a platform administrator who also owns
an organization.

## Sections of an organization

| Section | What to do there |
|---|---|
| **Members** | Add a person by email. Without a password they can sign in only through a [sign-in service](sso.md) |
| **Groups** | Put members together, to give them the same networks |
| **Networks** | Create a network with a name and an IPv4 range from /8 to /30, give access to groups and people, isolate people from each other |
| **Devices** | See all devices with their addresses and names, remove one |
| **Server keys** | Create a key that adds servers to one network. It is shown once |
| **Routes** | Open subnets, sites and the internet through devices |
| **Routers** | Make a server a gateway, add devices with plain WireGuard |
| **DNS** | Add names for addresses of a network and of its routes |
| **Log** | Who changed what in the organization |

## Sections of the platform

| Section | What to do there |
|---|---|
| **Organizations** | Create an organization |
| **Users** | Set a password, reset two-factor codes, sign a person out everywhere, disable an account |
| **Sign-in services** | Add Google, Authentik and others, see [Single sign-on](sso.md) |
| **Groups of services** | Let groups at a sign-in service decide about members, admins and groups, see [Groups of the service](sso.md#groups-of-the-service) |
| **Platform log** | Who changed what in the platform |

## Common tasks

**Someone leaves the company.** Remove them in **Members**: their devices lose the networks of the organization at once.
**Users**, **Disable** closes the account in all organizations of the server.

**A laptop is lost.** Remove its devices in **Devices**: they cannot come back with the same key. Then sign the person out
everywhere in **Users**. People can also do it themselves at `https://vpn.example.com/account/`.

**A server key leaked.** Delete it in **Server keys**. All servers connected with it are disconnected; create a new key and
add them again.

**Which range to choose.** Any private range that people rarely have at home, such as `10.7.0.0/24`. Avoid
`192.168.0.0/24` and `192.168.1.0/24`. A conflict does not break anything, but addresses look different on the device.
A `/24` has room for 254 devices, and the range cannot be changed later.
