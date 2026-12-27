#!/usr/bin/env bash
# Builds the installer on Windows with Git Bash, Go, Node, pnpm and Rust.
set -euo pipefail
cd "$(dirname "$0")/../.."
SUM=07c256185d6ee3652e09fa55c0b673e2624b565e02c4b9091c79ca7d2f24ef51
mkdir -p bin .cache/wintun
curl -sSfL --retry 3 -o .cache/wintun/wintun.zip https://www.wintun.net/builds/wintun-0.14.1.zip
sha256sum -c <<<"$SUM  .cache/wintun/wintun.zip"
unzip -qoj .cache/wintun/wintun.zip wintun/bin/amd64/wintun.dll wintun/LICENSE.txt -d .cache/wintun
cp .cache/wintun/wintun.dll bin/
cp .cache/wintun/LICENSE.txt bin/wintun-license.txt
(cd core && CGO_ENABLED=0 go build -trimpath -o ../bin/ ./cmd/...)
[ "${1:-}" = tools ] || (cd apps/desktop && pnpm tauri build)
