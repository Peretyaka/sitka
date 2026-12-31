#!/usr/bin/env bash
# The desktop app from its package, on a system with systemd, used through its window.
set -euo pipefail
cd "$(dirname "$0")"
export COMPOSE_FILE=compose.yaml:desktop.yaml
dc() { docker compose "$@"; }
JAR=$(mktemp) SHOTS=${SHOTS:-}
finish() {
  code=$?
  rm -f "$JAR"
  [ $code = 0 ] || { dc logs --tail 15 desktop; shot failure; on desktop journalctl -u sitkad --no-pager -n 15; on desktop tail -5 /tmp/driver.log; } || true
  [ -n "${KEEP:-}" ] || dc down -v -t 2 >/dev/null 2>&1 || true
  exit $code
}
trap finish EXIT
step() { echo "== [${SECONDS}s] $*"; }
die() { echo "FAIL: $*" >&2; exit 1; }
# Reads everything: grep -q stops early, and with pipefail the command before it then fails.
has() { local all; all=$(cat); grep -q "$@" <<<"$all"; }
retry() { for _ in $(seq 40); do "$@" >/dev/null 2>&1 && return; sleep 1; done; die "timed out: $*"; }
on() { local node=$1; shift; dc exec -T "$node" "$@"; }
sitka() { local node=$1; shift; on "$node" /sitka/sitka "$@"; }
ui() { on desktop node /ui.mjs "$@" || die "ui $*"; }
shot() { # SHOTS=directory keeps pictures of the window
  [ -z "$SHOTS" ] || on desktop sh -c 'DISPLAY=:9 import -window root png:-' > "$SHOTS/$1.png"
}
PASS=correct-horse ADMIN=http://127.0.0.1:18421
api() { curl -fsS -X "$1" "$ADMIN/v1$2" -b "$JAR" -c "$JAR" -H 'content-type: application/json' ${3:+-d "$3"}; }

step "start"
dc up -d desktop bob carol site proxy coordinator api-public api-internal api-admin 2>/dev/null
retry curl -fsS "$ADMIN/healthz"
printf '%s\n' "$PASS" | dc run -T --rm --no-deps migrate node dist/src/cli.js create-admin root@example.com first >/dev/null 2>&1
api POST /login "{\"email\":\"root@example.com\",\"password\":\"$PASS\"}" >/dev/null
SECRET=$(api POST /mfa/setup | jq -r .secret)
api POST /mfa/verify "{\"code\":\"$(python3 totp.py "$SECRET")\"}" >/dev/null
ORG1=$(api GET /me | jq -r '.organizations[0].id')
ORG2=$(api POST /platform/organizations '{"name":"second"}' | jq -r .id)
network() { api POST "/organizations/$1/networks" "{\"name\":\"$2\",\"cidr\":\"10.7.0.0/24\",\"open\":true}" | jq -r .id; }
NET1=$(network "$ORG1" office) NET2=$(network "$ORG2" lab)
grant() {
  local id; id=$(api POST "/organizations/$1/members" "{\"email\":\"$3\",\"password\":\"$PASS\"}" | jq -r .id)
  api PUT "/organizations/$1/network-users/$2/$id" >/dev/null
}
grant "$ORG1" "$NET1" bob@example.com; grant "$ORG1" "$NET1" alice@home.example
grant "$ORG2" "$NET2" carol@example.com; grant "$ORG2" "$NET2" alice@work.example
for user in bob carol; do
  printf '%s\n' "$PASS" | sitka $user login http://sitka.test $user@example.com >/dev/null
  sitka $user up "$([ $user = bob ] && echo office || echo lab)" >/dev/null
done

step "install the package"
retry on desktop systemctl is-system-running --wait || true
on desktop ip route replace default via 172.31.251.2
on desktop sh -c 'mkdir -p /etc/systemd/system/sitkad.service.d && printf "[Service]\nExecStart=\nExecStart=sitkad -insecure-http\n" > /etc/systemd/system/sitkad.service.d/test.conf'
on desktop sh -c 'dpkg -i /bundle/*.deb' >/dev/null
retry on desktop systemctl is-active sitkad
[ "$(on desktop stat -c '%A %G' /run/sitka/sitkad.sock)" = "srw-rw---- sitka" ] || die "the socket: $(on desktop stat -c '%A %G' /run/sitka/sitkad.sock)"
login() { # a new session, as after logging in
  on desktop sh -c 'pkill -u tester; sleep .5; rm -f /tmp/.X9-lock; true'
  dc exec -Td -u tester desktop bash -lc 'export DISPLAY=:9; Xvfb :9 -screen 0 1000x720x24 & sleep 1; openbox & exec dbus-run-session tauri-driver > /tmp/driver.log 2>&1'
  retry on desktop curl -fs http://127.0.0.1:4444/status
  ui start
}

step "a user outside the group is told what to do"
login
ui see 'Permission needed'; shot denied
on desktop usermod -aG sitka tester
login
ui see 'Welcome to Sitka'

step "two accounts, networks with the same addresses"
approve() { # what the user does in the browser
  local url; url=$(on desktop tail -1 /tmp/opened)
  on bob wget -qO- --header 'content-type: application/json' --post-data "{\"email\":\"$1\",\"password\":\"$PASS\"}" \
    "http://sitka.test/v1/device/$(grep -o 'code=[A-Z-]*' <<<"$url" | cut -d= -f2)/approve" >/dev/null
}
ui type Server http://sitka.test; ui click 'Sign in with a browser'
ui see 'Continue in the browser'; shot browser
ui see "$(on desktop tail -1 /tmp/opened | grep -o 'code=[A-Z-]*' | cut -d= -f2)"
approve alice@home.example
ui see office
ui click 'Connect to first / office'
ui see '1 of 1 devices'
ui click 'Add account'; ui type Server http://sitka.test; ui click 'Sign in with a browser'
ui see 'Continue in the browser'
approve alice@work.example
ui see lab
ui click 'Connect to second / lab'
ui see '198.19.0.'
retry on desktop ping -c1 -W1 10.7.0.1
retry on desktop ping -c1 -W1 198.19.0.1
ui click alice@home.example; ui gone lab
ui click '1 of 1 devices'; ui see bob@example.com; ui see direct; shot network

step "internet through bob, and sharing"
seen() { on desktop curl -m 3 -fsS http://203.0.113.10/cgi-bin/ip | grep -oE '[0-9]+(\.[0-9]+){3}'; }
wan() { on "$1" ip -4 -o addr show | grep -o '172\.31\.250\.[0-9]*' | head -1; }
through() { [ "$(seen)" = "$1" ]; }
A=$(wan router-a) B=$(wan router-b)
through "$A" || die "the website sees $(seen)"
api PUT "/organizations/$ORG1/nodes/$(api GET "/organizations/$ORG1/nodes" | jq -r '.[] | select(.name == "bob") | .id')/exit" '{"exit":true}' >/dev/null
sitka bob share office internet
ui choose 'Internet access' 'Through bob'
ui see 'Internet traffic goes through bob'
retry through "$B"
ui choose 'Internet access' Directly
ui gone 'Internet traffic goes through bob'
through "$A" || die "still through bob"
api POST "/organizations/$ORG1/domains" "{\"domain\":\"crm.example.com\",\"node_id\":\"$(api GET "/organizations/$ORG1/nodes" | jq -r '.[] | select(.name == "bob") | .id')\"}" >/dev/null
site() { on desktop curl -m 5 -fsS http://crm.example.com/cgi-bin/ip | has "$B"; }
ui see crm.example.com
if site 2>/dev/null; then die "a site goes through bob without the user's consent"; fi
ui click 'crm.example.com through bob'
retry site # bob shares the whole internet, so this site as well
through "$A" || die "other sites go through bob"
ui on 'crm.example.com through bob' # the window learns it a moment later; an early click would turn it on again
shot sites
ui click 'crm.example.com through bob'
closed() { ! site; }
retry closed
ui click 'Share from this device'; ui type 'Subnet or site' 192.168.10.0/24; ui click Share
ui see 'waits for the administrator'; shot sharing
ui click Stop; ui gone 'waits for the administrator'
ui type 'Subnet or site' 8.8.8.0/24; ui click Share; ui see 'is not a private IPv4 subnet'

step "the service stops and comes back"
on desktop systemctl stop sitkad
ui see 'The Sitka service is not running'
on desktop systemctl start sitkad
ui see '1 of 1 devices'
retry on desktop ping -c1 -W1 198.19.0.1

step "the tray"
tray() { # calls the menu as a desktop panel does
  dc exec -T -u tester desktop bash -c '
    export DBUS_SESSION_BUS_ADDRESS=$(tr "\0" "\n" < /proc/$(pgrep -u tester -x sitka-desktop)/environ | sed -n "s/^DBUS_SESSION_BUS_ADDRESS=//p")
    for name in $(gdbus call --session -d org.freedesktop.DBus -o / -m org.freedesktop.DBus.ListNames | grep -o ":[0-9.]*"); do
      for menu in $(gdbus introspect --session -r -p -d $name -o /org/ayatana 2>/dev/null | grep -o "/org/ayatana/NotificationItem/[^ ]*/Menu" | sort -u); do
        gdbus call --session -d $name -o $menu -m com.canonical.dbusmenu."$0" "$@"
      done
    done' "$@"
}
layout() { tray GetLayout -- 0 -1 '[]'; }
retry eval 'layout | has "second / lab (alice@work.example)"'
item=$(layout | grep -oE "\([0-9]+, \{[^}]*first / office[^}]*" | grep -oE '^\([0-9]+' | tr -d '(')
tray Event "$item" clicked '<0>' 0 >/dev/null
off() { ! on desktop ip route | has '^10.7.0.0/24'; }
retry off
on desktop ping -c1 -W1 198.19.0.1 >/dev/null || die "the tray disconnected another network"

step "signing out, closing, upgrading, removing"
ui click 'Sign out'; ui see 'Disconnect its networks'; shot sign-out; ui click 'Sign out'
ui gone alice@home.example
ui stop
on desktop ping -c1 -W1 198.19.0.1 >/dev/null || die "networks went down with the window"
on desktop sh -c 'dpkg -i /bundle/*.deb' >/dev/null 2>&1
retry on desktop ping -c1 -W1 198.19.0.1
on desktop dpkg -r sitka-desktop sitka >/dev/null 2>&1
if on desktop systemctl is-active sitkad >/dev/null; then die "the service outlived the package"; fi
echo "PASS in ${SECONDS}s"
