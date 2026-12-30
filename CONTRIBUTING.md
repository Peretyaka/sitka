# Contributing

You need Docker, Node 22+ and pnpm. Go and Rust run in containers.

```sh
pnpm install
make -j3 test         # API, Go and Rust
make proto            # after changes in proto/
make e2e              # real tunnels between containers behind NAT
make e2e-servers      # one device on two independent servers
make e2e-desktop      # the app from its package, in Debian with systemd
make packages         # packages from signed repositories; needs make desktop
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
| `apps/site` | The website, built from `docs/`: `pnpm --filter @sitka/site build`. New pages go into `apps/site/pages.mjs` |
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

## Releases

`git tag v1.2.3 && git push origin v1.2.3` builds the clients and creates a **draft** release on GitHub. Check the files,
then publish it. The `.aab` file is for Google Play.

Android needs a permanent key, otherwise an update does not install over the previous version. Create it once and
keep a copy outside GitHub: a lost key cannot be replaced.

```sh
keytool -genkeypair -keystore sitka.keystore -alias sitka -keyalg RSA -keysize 4096 -validity 10000
base64 -w0 sitka.keystore | gh secret set ANDROID_KEYSTORE
gh secret set ANDROID_KEYSTORE_PASSWORD
```

The Windows installer is not signed yet.
