#!/usr/bin/env bash
# Builds an older version for run.sh, which updates it to the current one. It trusts a key
# made here and looks for updates on this computer: .cache/windows-old
set -euo pipefail
cd "$(dirname "$0")/../.."
OLD=$PWD/.cache/windows-old
mkdir -p "$OLD"
(cd apps/desktop && pnpm tauri signer generate --ci -f -p '' -w "$OLD/key" >/dev/null)
cat >"$OLD/config.json" <<JSON
{"plugins": {"updater": {"endpoints": ["http://127.0.0.1:8099/latest.json"], "pubkey": "$(tr -d '\r\n' <"$OLD/key.pub")", "dangerousInsecureTransportProtocol": true}}}
JSON
VERSION=0.0.1 TAURI_CONFIG_FILE="$OLD/config.json" deploy/windows/build.sh
mv .cache/desktop/release/bundle/nsis/Sitka_0.0.1_x64-setup.exe "$OLD/setup.exe"
