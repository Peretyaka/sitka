# The server with two organizations for run.sh and test/android/run.sh. Both have a
# network with the same range: bob is in the first one, carol in the second, and alice
# has an account in each. NODES limits which containers start.
[ -z "${TAILSCALE:-}" ] || export COMPOSE_FILE=compose.yaml:tailscale.yaml # TAILSCALE=1 runs it next to Sitka on alice
dc() { docker compose "$@"; }
finish() {
  code=$?
  rm -f "$JAR" "$SIGNIN"
  [ $code = 0 ] || dc logs --tail 20 alice bob carol laptop coordinator api-internal proxy || true
  [ -z "${KEEP:-}" ] || exit $code # KEEP=1 leaves the containers for debugging
  dc --profile admin-vpn --profile gate down -v -t 2 >/dev/null 2>&1 || true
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

JAR=$(mktemp) SIGNIN=$(mktemp)
PASS=correct-horse
ADMIN=http://127.0.0.1:18421
api() { curl -fsS -X "$1" "$ADMIN/v1$2" -b "$JAR" -c "$JAR" -H 'content-type: application/json' ${3:+-d "$3"}; }

step "start"
dc up -d ${NODES:-} 2>/dev/null
retry curl -fsS "$ADMIN/healthz"
retry on bob wget -qO- http://sitka.test/healthz
printf '%s\n' "$PASS" | dc run -T --rm --no-deps migrate node dist/src/cli.js create-admin root@example.com first >/dev/null 2>&1
api POST /login "{\"email\":\"root@example.com\",\"password\":\"$PASS\"}" >/dev/null
SECRET=$(api POST /mfa/setup | jq -r .secret)
api POST /mfa/verify "{\"code\":\"$(python3 totp.py "$SECRET")\"}" >/dev/null
ORG1=$(api GET /me | jq -r '.organizations[0].id')
ORG2=$(api POST /platform/organizations '{"name":"second"}' | jq -r .id)
grant() { # org network email -> user id
  local id; id=$(api POST "/organizations/$1/members" "{\"email\":\"$3\",\"password\":\"$PASS\"}" | jq -r .id)
  api PUT "/organizations/$1/network-users/$2/$id" >/dev/null; echo "$id"
}
NET1=$(api POST "/organizations/$ORG1/networks" '{"name":"office","cidr":"10.7.0.0/24","open":true}' | jq -r .id)
NET2=$(api POST "/organizations/$ORG2/networks" '{"name":"office","cidr":"10.7.0.0/24","open":true}' | jq -r .id)
BOB=$(grant "$ORG1" "$NET1" bob@example.com)
grant "$ORG2" "$NET2" carol@example.com >/dev/null
ALICE=$(grant "$ORG1" "$NET1" alice@home.example)
grant "$ORG2" "$NET2" alice@work.example >/dev/null
login() { printf '%s\n' "$PASS" | sitka "$1" login http://sitka.test "$2"; }
