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
| **Rules** | Say who reaches what inside a network, see [Rules](#rules) |
| **Devices** | See all devices with their addresses and names, remove one |
| **Server keys** | Create a key that adds servers to one network. It is shown once |
| **Routes** | Open subnets, sites and the internet through devices |
| **Routers** | Make a server a gateway, add devices with plain WireGuard |
| **DNS** | Add names for addresses of a network and of its routes, also [in your own domain](server.md#names-in-your-own-domain), and turn on [HTTPS for names in .sitka](server.md#https-for-names-in-sitka) |
| **API keys** | Let scripts manage the organization, see [API](api.md) |
| **Connections** | Who signed in and connected to networks, from which device and address |
| **Log** | Who changed what in the organization |

## Sections of the platform

| Section | What to do there |
|---|---|
| **Organizations** | Create an organization |
| **Users** | Set a password, reset two-factor codes, sign a person out everywhere, disable an account |
| **Sign-in services** | Add Google, Authentik and others, see [Single sign-on](sso.md) |
| **Groups of services** | Let groups at a sign-in service decide about members, admins and groups, see [Groups of the service](sso.md#groups-of-the-service) |
| **Sign-ins** | All sign-ins to the server, refused ones too |
| **Platform log** | Who changed what in the platform |

## Rules

A new network is closed: only what its rules allow can pass. In **Rules** choose the network and say who may open
connections to what:

- **Who**: everyone in the network, a group, a person, a server or a router. A router stands also for the subnets behind it.
- **Reaches**: everything, one device, one subnet of **Routes**, or sites and the internet through a device. A rule for a device
  does not open the subnets behind it.
- **Protocol and ports**: any, TCP or UDP with ports such as `443, 8000-8100`, or ping.

A rule works in one direction, and answers need no rule. Rules only add: there are none that forbid. A rule does not give
access to the network itself, that is in **Networks**. People see only devices with which some rule connects them.
A rule goes away together with the group, person, device or route in it, also when a device is removed and added again.

**Access** at the top of the section switches a network between rules and full access. Networks made before rules existed have
full access. To close one, add its rules first, then choose **By rules**. Connections that are open at that moment have to be
opened again, and devices with a version of Sitka that does not know rules are disconnected until they are updated.

The device that receives a connection checks the rules, and for plain WireGuard devices their gateway does. So rules protect a
device from others, but not from the person who controls that very device.

## Connections

**Connections** of an organization has connections of devices to its networks and sign-ins of its members. **Sign-ins** of the
platform has all sign-ins, also with addresses that have no account. A device connects again after every loss of the
network, so one day may have many entries. A refused device tries again by itself and is recorded once an hour.
Attempts over the limit of wrong passwords are not recorded.

Entries are kept for 90 days, see [the settings](configuration.md#the-log-of-connections). The containers `api-public` and
`api-internal` also print each one as a line of JSON, which a log collector can pick up:

```json
{"at":"2026-12-31T10:00:00.000Z","event":"connect","ok":true,"reason":null,"user_id":"…","who":"bob@example.com","device":"laptop","organization_id":"…","network":"office","address":"198.51.100.9"}
```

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
