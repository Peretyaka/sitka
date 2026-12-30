#!/usr/bin/env bash
# Builds the installer on Windows with Git Bash, Go, Node, pnpm and Rust. VERSION=1.2.3 sets the version.
# With TAURI_SIGNING_PRIVATE_KEY it also signs the installer for updates. TAURI_CONFIG_FILE adds settings.
set -euo pipefail
cd "$(dirname "$0")/../.."
SUM=07c256185d6ee3652e09fa55c0b673e2624b565e02c4b9091c79ca7d2f24ef51
mkdir -p bin .cache/wintun
curl -sSfL --retry 3 -o .cache/wintun/wintun.zip https://www.wintun.net/builds/wintun-0.14.1.zip
sha256sum -c <<<"$SUM  .cache/wintun/wintun.zip"
"$SYSTEMROOT/System32/tar.exe" -xf .cache/wintun/wintun.zip -C .cache/wintun # part of Windows, reads zip
cp .cache/wintun/wintun/bin/amd64/wintun.dll bin/
cp .cache/wintun/wintun/LICENSE.txt bin/wintun-license.txt
(cd core && CGO_ENABLED=0 go build -trimpath -o ../bin/ ./cmd/...)
[ "${1:-}" != tools ] || exit 0
args=()
[ -z "${VERSION:-}" ] || args+=(--config "{\"version\":\"$VERSION\"}")
[ -z "${TAURI_SIGNING_PRIVATE_KEY:-}" ] || args+=(--config '{"bundle":{"createUpdaterArtifacts":true}}')
[ -z "${TAURI_CONFIG_FILE:-}" ] || args+=(--config "$TAURI_CONFIG_FILE")
cd apps/desktop && pnpm tauri build "${args[@]}"
