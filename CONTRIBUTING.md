# Contributing

You need Docker, Node 22+ and pnpm. Go and Rust run in containers.

```sh
pnpm install
make -j3 test         # API, Go and Rust
make proto            # after changes in proto/
make e2e              # real tunnels between containers behind NAT
make e2e-servers      # one device on two independent servers
make e2e-desktop      # the app from its package, in Debian with systemd
make helm             # the chart in a throwaway Kubernetes (k3s in Docker)
```

Run `make e2e`, `make e2e-desktop` and `make helm` one at a time: they use the same addresses. If Tailscale runs
on your computer, `TAILSCALE=1 make e2e` also checks that both work together. `make helm` loads the kernel
module `br_netfilter`, as any Kubernetes does, and it stays until a reboot or `sudo rmmod br_netfilter`.

`test/windows/run.sh` and `test/android/run.sh` check the installed Windows service and the app in an Android
emulator. They run on GitHub: the first one changes the system, the second one needs the Android SDK.

| Directory | What is there |
|---|---|
| `apps/api` | NestJS: users, access, sign-in. The only place that decides about access |
| `apps/web-auth`, `apps/web-admin` | Next.js static pages: sign-in and account, admin panel |
| `apps/desktop` | Tauri app over the local API of the daemon |
| `apps/mobile` | React Native app for Android, with the Go core inside |
| `apps/ui` | Colours, logo and components shared by all interfaces |
| `core` | Go: `coordinator`, the daemon `sitkad` and the CLI `sitka` |
| `proto` | The protocol between them |
| `deploy` | Docker Compose, Helm, a systemd service, the build for Windows |

The reasons behind the design are in [docs/architecture.md](docs/architecture.md).

## Pull requests

- For a large change, open an issue first.
- Add a test that fails without your change.
- Keep a pull request to one subject. CI must pass.
- By contributing you agree that your work is published under the [MIT license](LICENSE).

Do not report vulnerabilities in issues, see [SECURITY.md](SECURITY.md).
