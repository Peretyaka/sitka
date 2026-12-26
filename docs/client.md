# Using the client

## The Linux app

Building it takes only Docker, Node and pnpm. The package contains the app, the daemon with a systemd
service and the CLI:

```sh
pnpm install && make desktop
sudo dnf install ./.cache/desktop/release/bundle/rpm/*.rpm   # or apt install, from the deb directory
sudo usermod -aG sitka $USER                                 # then log out and back in
```

Members of the group `sitka` control all accounts on this computer. A closed window goes to the tray (GNOME
needs the AppIndicator extension for the icon; starting the app again also shows the window). Networks work
without the window too.

Names such as `git.office` need systemd-resolved. `sitka status` tells you if it is missing.

## The command line

```sh
make cli
sudo bin/sitkad                                  # the daemon: accounts, keys, tunnels
sudo bin/sitka login https://vpn.example.com     # sign in with a browser; repeat for other accounts
sudo bin/sitka networks                          # networks of all accounts
sudo bin/sitka up office                         # other networks stay connected
sudo bin/sitka status
```

To work without `sudo`, create the group `sitka` before you start the daemon and add yourself to it. An
example of a systemd service: [`deploy/linux/sitkad.service`](../deploy/linux/sitkad.service).

## Servers

A server without a person connects with a key from **Server keys** in the admin panel:
`sitka enroll https://vpn.example.com`, then `sitka up NETWORK`. In a container, set `SITKA_SERVER` and
`SITKA_KEY`.

## Your account

At `https://vpn.example.com/account/` you can see your devices, sign out on any of them and change your
password. A new password disconnects all your devices until you sign in on them again.
