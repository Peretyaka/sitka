# Concepts

| Term | Meaning |
|---|---|
| **Server** | Your installation of Sitka. It knows people, networks and public keys, and helps devices find each other. It is not a hub: traffic goes between devices |
| **Account** | A person on one server. An app or a daemon holds any number of accounts, also of different servers |
| **Organization** | A company or a team on a server. One server can have several, and they do not see each other |
| **Member** | A person in an organization, with the role `owner`, `admin` or `member` |
| **Group** | Several members who get access to the same networks |
| **Network** | A private IPv4 range, such as `10.7.0.0/24`, and the devices in it. Nothing gets into it from outside |
| **Rule** | Who may open connections to what inside a network, on which protocol and ports |
| **Device**, or node | A computer, phone, server or router in one network, with its own address and WireGuard key |
| **Server key** | A secret that adds a server to one network without a person |
| **Route** | A subnet next to a device that people in the network can reach |
| **Site** | A domain that opens through a chosen device, while other traffic goes as usual |
| **Exit** | A device through which another device sends all its internet traffic |
| **Gateway** | A server with Sitka to which routers with plain WireGuard connect |
| **Relay** | Passes encrypted packets on when two devices cannot connect directly. A part of the server |

## Several networks at once

Every connected network has its own WireGuard keys and tunnels. Networks of one device do not mix: a packet that came
from one network never leaves to another.

If two networks use the same range, both still work. The client shows one of them under other addresses, for example
`10.7.0.0/24` as `198.19.0.0/24`, and replaces them on the way. `sitka status` and the app show the addresses to use.
Names such as `git.office` always lead to the right address, so prefer names.

## Who can reach what

Nobody outside a network can reach anything in it. Inside, each network works in one of two ways:

- **By rules**, the default for new networks. Only what a [rule](admin.md#rules) allows can pass, such as "group developers
  reaches the server git on TCP 22 and 443". Without rules nobody reaches anything.
- **Full**: everybody in the network reaches every device in it, on all ports.

Networks are still the simplest way to keep things apart: a server can be in several of them, and a person can keep them
all connected.

- **People see only servers and routers** is a switch of a network. With it, devices of people cannot connect to each other.
- The firewall of a device works as well. A connection needs both.

## What goes through the VPN

Only traffic to the ranges of connected networks and to their routes. Everything else goes directly, unless a person
turns on a site or an exit. An administrator cannot turn these on for somebody.

## Two agreements for sharing

To open a subnet, a site or the internet through a device, both sides have to agree: the administrator in the panel, in
**Routes**, and the owner of the device with `sitka share`. So an administrator cannot open somebody's home network, and
a person cannot add a route to the network of a company. A router with plain WireGuard needs only the panel.
