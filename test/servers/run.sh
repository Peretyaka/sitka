#!/usr/bin/env bash
# One device on two independent servers at once. Everything that can be the same is the
# same on both: the email, the organization, the network, its range and a name in it.
set -euo pipefail
cd "$(dirname "$0")"
nodes() { docker compose -f nodes.yaml "$@"; }
server() { local n=$1; shift; N=$n docker compose -p "sitka-server$n" -f server.yaml "$@"; }
TMP=$(mktemp -d)
finish() {
  code=$?
  [ $code = 0 ] || { nodes logs --tail 20 || true; for n in 1 2; do server $n logs --tail 20 coordinator api-internal proxy || true; done; }
  rm -rf "$TMP"
  [ -z "${KEEP:-}" ] || exit $code # KEEP=1 leaves the containers for debugging
  for n in 1 2; do server $n down -v -t 2 >/dev/null 2>&1 & done; wait
  nodes down -v -t 2 >/dev/null 2>&1 || true
  exit $code
}
trap finish EXIT
step() { echo "== [${SECONDS}s] $*"; }
die() { echo "FAIL: $*" >&2; exit 1; }
has() { local all; all=$(cat); grep -q "$@" <<<"$all"; }
retry() { for _ in $(seq 40); do "$@" >/dev/null 2>&1 && return; sleep 1; done; die "timed out: $*"; }
on() { local node=$1; shift; nodes exec -T "$node" "$@"; }
sitka() { local node=$1; shift; on "$node" /sitka/sitka "$@"; }
PASS=correct-horse
api() { curl -fsS -X "$2" "http://127.0.0.1:1843$1/v1$3" -b "$TMP/$1" -c "$TMP/$1" -H 'content-type: application/json' ${4:+-d "$4"}; }
ping1() { on alice ping -c1 -W1 "$1"; }
page() { on alice wget -T 3 -qO- "http://$1/name"; }

step "two servers"
nodes up -d 2>/dev/null
prepare() { # server email of the second member
  server "$1" up -d 2>/dev/null
  retry curl -fsS "http://127.0.0.1:1843$1/healthz"
  printf '%s\n' "$PASS" | server "$1" run -T --rm --no-deps migrate node dist/src/cli.js create-admin root@example.com acme >/dev/null 2>&1
  api "$1" POST /login "{\"email\":\"root@example.com\",\"password\":\"$PASS\"}" >/dev/null
  local secret org net id email
  secret=$(api "$1" POST /mfa/setup | jq -r .secret)
  api "$1" POST /mfa/verify "{\"code\":\"$(python3 ../e2e/totp.py "$secret")\"}" >/dev/null
  org=$(api "$1" GET /me | jq -r '.organizations[0].id')
  net=$(api "$1" POST "/organizations/$org/networks" '{"name":"office","cidr":"10.7.0.0/24","open":true}' | jq -r .id)
  for email in "$2" alice@example.com; do
    id=$(api "$1" POST "/organizations/$org/members" "{\"email\":\"$email\",\"password\":\"$PASS\"}" | jq -r .id)
    api "$1" PUT "/organizations/$org/network-users/$net/$id" >/dev/null
  done
  api "$1" POST "/organizations/$org/dns-records" "{\"network_id\":\"$net\",\"name\":\"git\",\"ip\":\"10.7.0.1\"}" >/dev/null
}
prepare 1 bob@example.com & one=$!
prepare 2 carol@example.com & two=$!
wait $one; wait $two
login() { printf '%s\n' "$PASS" | sitka "$1" login "http://server$2.test" "$3"; }
retry on carol wget -qO- http://server2.test/healthz

step "the same email on both"
login bob 1 bob@example.com; login carol 2 carol@example.com
login alice 1 alice@example.com; login alice 2 alice@example.com
[ "$(sitka alice accounts | grep -c alice@example.com)" = 2 ] || die "two accounts"
sitka bob up office; sitka carol up office
for name in office acme/office; do
  if sitka alice up $name alice@example.com 2>/dev/null; then die "an ambiguous name was accepted: $name"; fi
done
sitka alice up server1.test/acme/office; sitka alice up server2.test/acme/office

step "both networks at once"
for n in bob carol; do on $n sh -c 'mkdir -p /www && hostname > /www/name && httpd -h /www'; done
retry ping1 10.7.0.1; retry ping1 198.19.0.1
[ "$(page 10.7.0.1)" = bob ] || die "10.7.0.1 is not bob"
[ "$(page 198.19.0.1)" = carol ] || die "198.19.0.1 is not carol"
direct() { sitka alice status | has 'bob@example.com *connected directly'; }
retry direct
sitka alice status
sitka alice status | has 'carol@example.com *connected through relay' || die "carol is not relayed"
resolve() { on alice nslookup -type=a "$1" 198.19.127.53 2>&1 || true; }
resolve bob-bob.office | has 'Address: 10.7.0.1$' || die "the name of bob"
resolve carol-carol.office | has 'Address: 198.19.0.1$' || die "the name of carol"
resolve git.office | has SERVFAIL || die "a name with two meanings was answered"
if sitka alice down office 2>/dev/null; then die "an ambiguous name was disconnected"; fi

step "the second server is down"
rest="api-public api-internal coordinator proxy" # the database keeps its data in memory
server 2 stop -t 1 $rest 2>/dev/null
[ "$(page 10.7.0.1)" = bob ] || die "the first network was affected"
if sitka alice networks >"$TMP/list" 2>&1; then die "the outage is not reported"; fi
has 'acme/office .*http://server1.test' <"$TMP/list" || die "networks of the first server are hidden"
start=$SECONDS
sitka alice down server1.test/acme/office; sitka alice up server1.test/acme/office
[ $((SECONDS - start)) -lt 3 ] || die "the server that is down holds up the other one"
retry ping1 10.7.0.1
nodes restart -t 3 alice 2>/dev/null
retry ping1 10.7.0.1; echo "bob after a restart at ${SECONDS}s"
server 2 start $rest 2>/dev/null
retry ping1 198.19.0.1; echo "carol is back at ${SECONDS}s"
[ "$(page 198.19.0.1)" = carol ] || die "addresses changed"

step "signing out of one server leaves the other"
sitka alice logout http://server1.test alice@example.com
if ping1 10.7.0.1 >/dev/null 2>&1; then die "the first network is still there"; fi
[ "$(page 198.19.0.1)" = carol ] || die "the second network was affected"
sitka alice accounts | has 'http://server2.test *alice@example.com' || die "the wrong account is gone"
echo "PASS in ${SECONDS}s"
