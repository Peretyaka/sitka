# Troubleshooting

Start with `sitka status`: it names problems and says what to run. Logs of the daemon are in
`journalctl -u sitkad` on Linux and in `C:\ProgramData\Sitka\sitkad.log` on Windows. Logs of the server:
`docker compose logs coordinator api-public`.

## The client does not start

| Message | What to do |
|---|---|
| `sitkad is not running` | `sudo systemctl enable --now sitkad`; on Windows start the service `sitkad` |
| `no permission to control sitkad` | `sudo usermod -aG sitka $USER`, then log out and back in. Or use `sudo` |
| `create interface (root is required)` | Start `sitkad` as root. In a container add `/dev/net/tun` and `NET_ADMIN` |
| `server must use https` | The server needs a certificate, see [A real domain](server.md#a-real-domain) |

## I cannot sign in

- **Wrong email or password**, though it is right: the account may have no password and only
  [sign-in services](sso.md). An administrator can set one in **Users**.
- **Too many attempts**: wait 15 minutes or sign in through a service.
- **Lost authenticator app** of an administrator: [`reset-mfa`](server.md#administrators).

## There are no networks after signing in

Access is given separately, also to administrators. In the panel open **Networks** and add the person or their group.

## Devices do not see each other

1. `sitka status` on both: the network must be connected there, and the other device must not be `offline`.
2. If the network has **People see only servers and routers**, devices of people cannot connect to each other.
3. In a network with access **By rules** only devices from [rules](admin.md#rules) are shown, and only what they allow passes. If
   ping does not work but a service does, no rule allows ping.
4. If the state is right but a service does not answer, check the firewall of that device. Windows treats networks of
   Sitka as public and closes most ports.
5. If the state stays `connecting`, the relay is out of reach. Open 3478 udp and tcp on the server and check `RELAY_BIND`.
   Behind a CDN set `RELAY_HOST`.

## "This version of Sitka does not know" access rules

The network lets only what rules allow pass, and the device would not apply them. Update Sitka on it.

## Everything goes through the relay

It works, but slower. Usual reasons: UDP is closed on one side, both sides are behind strict NAT, or the server does not
see real addresses of clients. The last happens when a load balancer or a proxy replaces them on port 3478.

## Error 505, or devices stay offline behind my proxy

The proxy in front of the server must pass HTTP/2 to `/sitka.v1.CoordinatorService/`, without buffering or a time limit. The
bundled Caddy does it. For Kubernetes see [the notes about controllers](kubernetes.md).

## Names do not work

- On Linux names need systemd-resolved; `sitka status` says if it is missing.
- Try the name with `.sitka`: `git.office.sitka`. The short one does not work if the network is called like a real top-level
  domain, such as `dev`.
- If two connected networks are called `office` and both have `git`, `git.office` leads nowhere. Disconnect one of them,
  or use the address.
- Browsers with their own encrypted DNS and "Private DNS" of Android with a chosen provider do not ask Sitka.

## A subnet or a site does not open

Two sides have to agree: the panel, in **Routes**, and `sitka share` on the device. A site also has to be turned on with
`sitka use`. `sitka status` on the sharing device shows what is missing.

- A site that does not open while its server is offline is intended: Sitka does not go directly in silence.
- A site with a private address works only if the device shares that subnet too.
- If a site opens only in part, it loads something from other domains: add them too.

## The internet is gone

If the device chosen with `sitka exit` is offline, internet traffic is blocked on purpose. Run `sitka exit off`.
`strict reverse path filtering would cut this device off` is solved by `sysctl net.ipv4.conf.all.rp_filter=2`.

## Together with Tailscale

They work side by side on Linux. On Android only one VPN can be active.

## Still broken

[Open an issue](https://github.com/Peretyaka/sitka/issues) with the output of `sitka status`, the system and the
commit. Remove addresses and emails that should not be public. Vulnerabilities go [another way](../SECURITY.md).
