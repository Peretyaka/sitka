#!/usr/bin/env bash
# Installs Sitka on this Windows computer and connects it to a second device through
# a real server. It changes the system, so run it only on a machine for tests, like
# the ones of GitHub Actions. Needs an administrator, PostgreSQL, Caddy, jq and Python.
set -euo pipefail
cd "$(dirname "$0")/../.."
# Both networks offer the same subnet: this computer itself, as a second device sees it.
step() { echo "== [${SECONDS}s] $*"; }
die() { echo "FAIL: $*" >&2; exit 1; }
has() { local all; all=$(cat); grep -q "$@" <<<"$all"; }
retry() { for _ in $(seq 40); do "$@" >/dev/null 2>&1 && return; sleep 1; done; die "timed out: $*"; }
# Git Bash turns arguments that look like paths into Windows paths.
sys() { MSYS2_ARG_CONV_EXCL='*' "$@"; }
LOGS=$(mktemp -d) JAR=$(mktemp)
APP="/c/Program Files/Sitka"
finish() {
  code=$?
  if [ $code != 0 ]; then
    tail -n 30 "$LOGS"/* "/c/ProgramData/Sitka/sitkad.log" || true
    sys sc qc sitkad || true
  fi
  kill $(jobs -p) 2>/dev/null || true
  exit $code
}
trap finish EXIT

step "server"
SERVER=http://sitka.test:8088
echo "127.0.0.1 sitka.test coordinator api-public api-internal" >> /c/Windows/System32/drivers/etc/hosts
psql -v ON_ERROR_STOP=1 -q -U postgres -h 127.0.0.1 -c 'CREATE DATABASE sitka'
export INTERNAL_SECRET=test SECRETS_KEY=only-for-this-test-not-a-real-secret
db() { echo "postgres://$1@127.0.0.1/sitka"; }
api_run() { (cd apps/api && exec node "$@"); }
OWNER=$(db "postgres:$PGPASSWORD")
DATABASE_URL=$OWNER PUBLIC_DB_PASSWORD=public ADMIN_DB_PASSWORD=admin api_run dist/src/cli.js migrate
echo correct-horse | DATABASE_URL=$OWNER api_run dist/src/cli.js create-admin root@example.com acme
DATABASE_URL=$(db sitka_public:public) BASE_URL=$SERVER PROXIES=1 PORT=3000 api_run dist/src/main-public.js >"$LOGS/public" 2>&1 &
DATABASE_URL=$(db sitka_admin:admin) BASE_URL=http://127.0.0.1:3001 PORT=3001 api_run dist/src/main-admin.js >"$LOGS/admin" 2>&1 &
DATABASE_URL=$(db sitka_public:public) PORT=3002 api_run dist/src/main-internal.js >"$LOGS/internal" 2>&1 &
HOST=$(python -c 'import socket; s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.connect(("192.0.2.1", 9)); print(s.getsockname()[0])' | tr -d '\r')
API_URL=http://127.0.0.1:3002 RELAY_HOST=$HOST bin/sitka-coordinator.exe >"$LOGS/coordinator" 2>&1 &
SITKA_ADDRESS=:8088 caddy run --config deploy/compose/Caddyfile --adapter caddyfile >"$LOGS/caddy" 2>&1 &
retry curl -fsS "$SERVER/healthz"
retry curl -fsS http://127.0.0.1:3001/healthz
api() { curl -fsS -X "$1" "http://127.0.0.1:3001/v1$2" -b "$JAR" -c "$JAR" -H 'content-type: application/json' ${3:+-d "$3"}; }
field() { jq -r "$1" | tr -d '\r'; }
api POST /login '{"email":"root@example.com","password":"correct-horse"}' >/dev/null
SECRET=$(api POST /mfa/setup | field .secret)
api POST /mfa/verify "{\"code\":\"$(python test/e2e/totp.py "$SECRET" | tr -d '\r')\"}" >/dev/null
ORG=$(api GET /me | field '.organizations[0].id')
network() { api POST "/organizations/$ORG/networks" "{\"name\":\"$1\",\"cidr\":\"$2\"}" | field .id; }
key() { api POST "/organizations/$ORG/keys" "{\"name\":\"$1-$RANDOM\",\"network_id\":\"$2\"}" | field .key; }
OFFICE=$(network office 10.77.0.0/24) LAB=$(network lab 10.78.0.0/24)
node_id() { api GET "/organizations/$ORG/nodes" | jq -er ".[] | select(.name == \"$1\") | .id" | tr -d '\r'; }
offer() { retry node_id "$1"; api POST "/organizations/$ORG/routes" "{\"cidr\":\"$HOST/32\",\"node_id\":\"$(node_id "$1")\"}" >/dev/null; }

step "install"
sys "$(ls .cache/desktop/release/bundle/nsis/*-setup.exe)" /S
retry test -f "$APP/uninstall.exe"
running() { sys sc query sitkad | has RUNNING; }
retry running
sys sc qc sitkad | has '"C:\\Program Files\\Sitka\\sitkad.exe"' || die "the path of the service is not in quotes"
"$APP/sitka.exe" accounts || die "the service does not answer"

step "state is closed to ordinary users"
ACL=$(sys icacls 'C:\ProgramData\Sitka'); echo "$ACL"
if grep -qE 'BUILTIN\\Users|Everyone|Authenticated Users' <<<"$ACL"; then die "others can read the keys"; fi

step "connect to a second device"
sys sc stop sitkad >/dev/null
stopped() { sys sc query sitkad | has STOPPED; }
retry stopped
sys sc config sitkad binPath= '"C:\Program Files\Sitka\sitkad.exe" -insecure-http -debug' >/dev/null
sys sc start sitkad >/dev/null
retry "$APP/sitka.exe" accounts
KEYS="$(key windows "$OFFICE") $(key windows "$LAB") $(key peer "$OFFICE") $(key peer "$LAB")"
(offer peer-office; offer peer-lab) &
(cd core && SITKA_TEST_SERVER=$SERVER SITKA_TEST_KEYS=$KEYS SITKA_TEST_HOST=$HOST \
  go test -count=1 -timeout 5m -v -run TestInstalledService ./internal/daemon)
"$APP/sitka.exe" status

step "the app finds the service"
"$APP/sitka-desktop.exe" & app=$!
sleep 15
mkdir -p .cache/windows
powershell -NoProfile -Command '
  Add-Type -AssemblyName System.Windows.Forms, System.Drawing
  $s = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds
  $b = New-Object System.Drawing.Bitmap $s.Width, $s.Height
  [System.Drawing.Graphics]::FromImage($b).CopyFromScreen(0, 0, 0, 0, $b.Size)
  $b.Save("$PWD\.cache\windows\app.png")' || echo "no picture of the screen"
kill -0 $app || die "the app has closed"
kill $app

step "the network returns after a restart of the service"
sys sc stop sitkad >/dev/null; retry stopped
if sys ipconfig | has 10.77.0.2; then die "the address is left"; fi
sys sc start sitkad >/dev/null
address() { sys ipconfig | has 10.77.0.2; }
retry address

step "upgrade and uninstall"
sys "$(ls .cache/desktop/release/bundle/nsis/*-setup.exe)" /S
retry running
retry "$APP/sitka.exe" accounts
"$APP/sitka.exe" accounts | has acme || die "the upgrade lost the account"
sys "$APP/uninstall.exe" /S
gone() { ! sys sc query sitkad && ! test -f "$APP/sitkad.exe"; }
retry gone
step "PASS"
