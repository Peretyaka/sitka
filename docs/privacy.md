# Privacy policy of the Sitka apps

> **Draft.** Before publishing: the name, address and contact of the publisher, the date, and a review by a lawyer.

Sitka is a program for connecting devices into private networks. It works with a server that you, your company
or somebody else you trust runs. The publisher of the apps does not run that server and offers no VPN service.

## What the publisher receives

Nothing from the apps. They contain no ads, analytics or crash reports and connect only to the servers you add,
to other devices in your networks, and to the name servers of your system. The store you install an app
from collects data under its own policy.

## What stays on the device

Addresses of servers, your email, the session and private keys, the chosen networks and settings. Signing out
deletes the session and keys of that account; removing the Android app deletes everything.

## What your server receives

- your email and, if you type one, your password when you sign in;
- the name of the device and its public keys;
- network addresses of the device, needed to connect devices directly;
- when the device is online;
- a log of sign-ins and connections with their time and network address, for 90 days unless the server is set up otherwise.

Whoever runs the server is responsible for this data and decides how long to keep it. Ask them to see or
delete it. You can remove your devices yourself on the page `/account/` of the server.

## Traffic

Traffic between devices is encrypted with WireGuard from one device to the other. If they cannot connect
directly, the server passes the encrypted traffic on and cannot read it. Only traffic to your networks goes
through the VPN. If you choose a device for internet access, your internet traffic goes through that device,
which can see it as an internet provider would. The same is true for devices that lead to a subnet or to a site.

Members of a network see the names, owners and addresses of its devices and whether they are online.

## Permissions on Android

- **VPN** creates the tunnels described above. The app asks for your consent first.
- **Internet, network state and foreground service** keep the tunnels connected.
