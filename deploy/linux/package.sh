#!/usr/bin/env bash
# Makes deb and rpm packages in .cache/packages from binaries that are built already:
#   sitka          the daemon and the CLI, enough for a server
#   sitka-desktop  the app
# usage: package.sh ARCH NAME...   ARCH is amd64 or arm64. VERSION=1.2.3 sets the version,
# GPG_KEY names a file with the private key that signs rpm packages, OUT another directory.
set -euo pipefail
cd "$(dirname "$0")/../.."
arch=$1; shift
VERSION=${VERSION:-$(sed -n 's/^  "version": "\(.*\)",$/\1/p' apps/desktop/src-tauri/tauri.conf.json)}
OUT=${OUT:-.cache/packages}
mkdir -p "$OUT"
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
[ -z "${GPG_KEY:-}" ] || install -m 600 "$GPG_KEY" "$work/key"

for name in "$@"; do
  {
    cat <<YAML
name: $name
arch: $arch
version: $VERSION
section: net
maintainer: Sitka <https://usesitka.com>
homepage: https://usesitka.com
license: MIT
YAML
    [ -z "${GPG_KEY:-}" ] || echo 'rpm: {signature: {key_file: /work/key}}'
    case $name in
      sitka) cat <<YAML ;;
description: WireGuard networks with several accounts at once - the service and the command line
contents:
  - {src: bin/sitka, dst: /usr/bin/sitka, file_info: {mode: 0755}}
  - {src: bin/sitkad, dst: /usr/bin/sitkad, file_info: {mode: 0755}}
  - {src: deploy/linux/sitkad.service, dst: /usr/lib/systemd/system/sitkad.service, file_info: {mode: 0644}}
  - {src: LICENSE, dst: /usr/share/doc/sitka/copyright, file_info: {mode: 0644}}
scripts: {postinstall: deploy/linux/postinst.sh, preremove: deploy/linux/prerm.sh}
YAML
      sitka-desktop) cat <<YAML ;;
description: WireGuard networks with several accounts at once - the app
contents:
  - {src: .cache/desktop/release/sitka-desktop, dst: /usr/bin/sitka-desktop, file_info: {mode: 0755}}
  - {src: deploy/linux/sitka.desktop, dst: /usr/share/applications/sitka-desktop.desktop, file_info: {mode: 0644}}
  - {src: apps/desktop/src-tauri/icons/32x32.png, dst: /usr/share/icons/hicolor/32x32/apps/sitka-desktop.png, file_info: {mode: 0644}}
  - {src: apps/desktop/src-tauri/icons/128x128.png, dst: /usr/share/icons/hicolor/128x128/apps/sitka-desktop.png, file_info: {mode: 0644}}
  - {src: apps/desktop/src-tauri/icons/128x128@2x.png, dst: /usr/share/icons/hicolor/256x256@2/apps/sitka-desktop.png, file_info: {mode: 0644}}
  - {src: LICENSE, dst: /usr/share/doc/sitka-desktop/copyright, file_info: {mode: 0644}}
overrides:
  deb: {depends: ["sitka (= $VERSION)", libwebkit2gtk-4.1-0, libgtk-3-0, libayatana-appindicator3-1], recommends: [libnss3-tools]}
  rpm:
    depends: ["sitka = $VERSION", "libwebkit2gtk-4.1.so.0()(64bit)", "libgtk-3.so.0()(64bit)", "libayatana-appindicator3.so.1()(64bit)"]
    recommends: [nss-tools] # certutil, for certificates in browsers
YAML
      *) echo "unknown package $name" >&2; exit 2 ;;
    esac
  } >"$work/$name.yaml"
  for format in deb rpm; do
    docker run --rm -u "$(id -u):$(id -g)" -v "$PWD:/src" -v "$work:/work:ro" -v "$(realpath "$OUT"):/dist" -w /src goreleaser/nfpm:v2.49.2 \
      package -f "/work/$name.yaml" -p "$format" -t /dist/
  done
done
