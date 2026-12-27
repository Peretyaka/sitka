#!/usr/bin/env bash
# Builds the Go core for the app: app/libs/core.aar. Needs Go and the Android NDK.
set -euo pipefail
cd "$(dirname "$0")/../../../core"
BIN=$(mktemp -d); trap 'rm -rf "$BIN"' EXIT
GOBIN=$BIN go install golang.org/x/mobile/cmd/gomobile golang.org/x/mobile/cmd/gobind
mkdir -p ../apps/mobile/android/app/libs
# checklinkname: a library reads the list of interfaces in a way that Go forbids by default.
PATH="$BIN:$PATH" gomobile bind -target android/arm64,android/amd64 -androidapi 26 -javapkg org.sitka.core \
  -trimpath -ldflags '-s -w -checklinkname=0' -o ../apps/mobile/android/app/libs/core.aar ./mobile
