#!/usr/bin/env bash
# Starts the demo; the first start also fills it with data.
set -euo pipefail
cd "$(dirname "$0")"
STATE=../../.cache/demo
mkdir -p $STATE/run
touch $STATE/env
dc() { docker compose --env-file $STATE/env "$@"; }
PASS=correct-horse ADMIN=http://localhost:8421 JAR=$STATE/cookies
die() { echo "FAIL: $*" >&2; exit 1; }
retry() { for _ in $(seq 40); do "$@" >/dev/null 2>&1 && return; sleep 1; done; die "timed out: $*"; }
api() { curl -fsS -X "$1" "$ADMIN/v1$2" -b $JAR -c $JAR -H 'content-type: application/json' ${3:+-d "$3"}; }
new() { api POST "$@" | jq -r .id; }

if [ ! -f $STATE/totp ]; then
  dc up -d proxy coordinator api-public api-internal api-admin
  retry curl -fsS $ADMIN/healthz
  printf '%s\n' $PASS | dc run -T --rm --no-deps migrate node dist/src/cli.js create-admin admin@example.com Acme >/dev/null
  api POST /login "{\"email\":\"admin@example.com\",\"password\":\"$PASS\"}" >/dev/null
  SECRET=$(api POST /mfa/setup | jq -r .secret)
  api POST /mfa/verify "{\"code\":\"$(python3 ../e2e/totp.py "$SECRET")\"}" >/dev/null

  A=/organizations/$(api GET /me | jq -r '.organizations[0].id')
  H=/organizations/$(new /platform/organizations '{"name":"Home"}')
  OFFICE=$(new "$A/networks" '{"name":"office","cidr":"10.7.0.0/24","open":true}')
  PROD=$(new "$A/networks" '{"name":"production","cidr":"10.20.0.0/24","open":true}')
  LAB=$(new "$H/networks" '{"name":"lab","cidr":"10.7.0.0/24","open":true}') # the same addresses on purpose
  user() { new "$1/members" "{\"email\":\"$2\",\"password\":\"$PASS\"}"; }
  OLENA=$(user "$A" olena@acme.example)
  BOB=$(user "$A" bob@acme.example)
  HOME_USER=$(user "$H" olena@home.example)
  DEVS=$(new "$A/groups" '{"name":"developers"}')
  api PUT "$A/group-members/$DEVS/$OLENA" >/dev/null
  api PUT "$A/group-members/$DEVS/$BOB" >/dev/null
  api PUT "$A/network-groups/$OFFICE/$DEVS" >/dev/null
  api PUT "$A/network-users/$PROD/$OLENA" >/dev/null
  api PUT "$H/network-users/$LAB/$HOME_USER" >/dev/null
  key() { api POST "$1/keys" "{\"name\":\"$2\",\"network_id\":\"$3\"}" | jq -r .key; }
  printf 'GIT_KEY=%s\nDATABASE_KEY=%s\nNAS_KEY=%s\n' \
    "$(key "$A" git "$OFFICE")" "$(key "$A" database "$PROD")" "$(key "$H" nas "$LAB")" >$STATE/env
  dc up -d
  node() { api GET "$A/nodes" | jq -er ".[] | select(.name == \"$1\") | .id"; }
  retry node git
  GIT=$(node git)
  api PUT "$A/nodes/$GIT/exit" '{"exit":true}' >/dev/null
  api POST "$A/routes" "{\"cidr\":\"192.168.50.0/24\",\"node_id\":\"$GIT\"}" >/dev/null
  api POST "$A/dns-records" "{\"network_id\":\"$OFFICE\",\"name\":\"printer\",\"ip\":\"192.168.50.20\"}" >/dev/null
  api PUT "$A/nodes/$GIT/gateway" '{"endpoint":"vpn.example.com:51820"}' >/dev/null
  api POST "$A/wireguard-devices" "{\"name\":\"mikrotik\",\"gateway_id\":\"$GIT\"}" >/dev/null
  retry dc exec -T bob /sitka accounts
  printf '%s\n' $PASS | dc exec -T bob /sitka login http://sitka.localhost:8420 bob@acme.example
  dc exec -T bob /sitka up office
  echo "$SECRET" >$STATE/totp
else
  dc up -d
fi
retry test -S $STATE/run/sitkad.sock
cat <<END

Admin panel:  $ADMIN
              admin@example.com / $PASS, code: make demo-code
App:          make demo-app
              server http://sitka.localhost:8420
              olena@acme.example / $PASS   networks office and production
              olena@home.example / $PASS   network lab, the same addresses as office
Stop:         make demo-stop (the data stays)
END
