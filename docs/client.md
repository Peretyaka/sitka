# Using the client

## The Linux app

Add the repository once, then Sitka is updated together with the system. There are packages for x86-64 and ARM64.

Debian 12, Ubuntu 22.04 and later:

```sh
sudo curl -fsSLo /etc/apt/keyrings/sitka.asc https://pkg.usesitka.com/key.asc
sudo curl -fsSLo /etc/apt/sources.list.d/sitka.sources https://pkg.usesitka.com/sitka.sources
sudo apt update && sudo apt install sitka-desktop
```

Fedora:

```sh
sudo curl -fsSLo /etc/yum.repos.d/sitka.repo https://pkg.usesitka.com/sitka.repo
sudo dnf install sitka-desktop
```

Then join the group `sitka`, log out and back in:

```sh
sudo usermod -aG sitka $USER
```

`sitka-desktop` is the app, and it brings `sitka`: the daemon with a systemd service and the CLI. On a server without a
screen install only `sitka`. An update restarts the daemon, so networks disconnect for a moment.

Members of the group `sitka` control all accounts on this computer. A closed window goes to the tray (GNOME
needs the AppIndicator extension for the icon; starting the app again also shows the window). Networks work
without the window too.

Names such as `git.office` need systemd-resolved. `sitka status` tells you if it is missing.

## The Windows app

Windows 10 or 11 on x86-64: download [Sitka-setup.exe](https://github.com/Peretyaka/sitka/releases/latest/download/Sitka-setup.exe).
It has no publisher's certificate yet, so Windows warns about an unknown publisher: choose **More info**, then
**Run anyway**. The checksums are in `SHA256SUMS` of the [release](https://github.com/Peretyaka/sitka/releases/latest).

The app looks for a new version by itself and shows the button **Update**. It installs only files that are signed with the
key of the project. Networks disconnect for a few seconds during the update.

The installer adds the app, the service `sitkad` and the CLI, `C:\Program Files\Sitka\sitka.exe`.

- Everyone who is signed in at the computer controls all its accounts, as with Wi-Fi.
- Accounts, keys and `sitkad.log` are in `C:\ProgramData\Sitka`, closed to ordinary users. They stay there after
  uninstalling.
- Windows Firewall decides what other devices may open on this computer. Windows treats the networks as public.
- Internet access through another device does not work on Windows yet.

## The Android app

Android 8 or later. There is no published app yet. Every run of the checks on GitHub builds a file: open the latest one
under [Actions](https://github.com/Peretyaka/sitka/actions/workflows/ci.yml) and download the artifact `sitka-android`. Every build is signed with a new temporary key, so Android refuses to install it over
another one: remove the old app first and sign in again. To build it yourself you need Go, a JDK, Node, pnpm and
the Android SDK with the NDK:

```sh
pnpm install && apps/mobile/android/core.sh
cd apps/mobile/android && ./gradlew assembleRelease
```

- Android asks once whether Sitka may create a VPN. It allows only one VPN at a time, so Sitka and, for example,
  Tailscale do not work together on a phone.
- Networks work without the window; a notification shows that they are connected.
- With "Private DNS" set to a particular provider, Android does not ask Sitka about names of networks.
- A phone uses subnets, sites and internet access of other devices, but does not offer its own.

## The command line

```sh
sitka login https://vpn.example.com     # sign in with a browser; repeat for other accounts
sitka networks                          # networks of all accounts
sitka up office                         # other networks stay connected
sitka status
```

If networks of several servers have the same name, use `server/organization/name`, for example
`sitka up vpn.example.com/acme/office`. A name of a device that means different devices in two networks is
not answered at all.

## Building from source

With Docker, Node and pnpm, `pnpm install && make desktop` makes the Linux packages in `.cache/packages`, and `make cli`
only `bin/sitkad` and `bin/sitka`. For the Windows installer use Git Bash with Go, Node, pnpm and Rust:
`pnpm install && deploy/windows/build.sh`.

If you run the daemon without the package, create the group `sitka` before you start it and add yourself to it. An
example of a systemd service: [`deploy/linux/sitkad.service`](../deploy/linux/sitkad.service).

## Servers

Install the package `sitka`. A server without a person connects with a key from **Server keys** in the admin panel:
`sitka enroll https://vpn.example.com`, then `sitka up NETWORK`. In a container, set `SITKA_SERVER` and
`SITKA_KEY`.

## Your account

At `https://vpn.example.com/account/` you can see your devices, sign out on any of them and change your
password. A new password disconnects all your devices until you sign in on them again.
