#!/usr/bin/env bash
# End-to-end test: one device in two networks with the same address range.
set -euo pipefail
cd "$(dirname "$0")"
. ./lib.sh

step "sign in and connect"
sitka bob login http://sitka.test >"$SIGNIN" & signin=$! # in a browser
code() { grep -o 'code=[A-Z-]*' "$SIGNIN"; }
retry code
on alice wget -qO- http://sitka.test/ | has '<script' || die "the sign-in page is not served"
on alice wget -qO- --header 'content-type: application/json' --post-data "{\"email\":\"bob@example.com\",\"password\":\"$PASS\"}" \
  "http://sitka.test/v1/device/$(code | cut -d= -f2)/approve" >/dev/null
wait $signin; sitka bob accounts | has bob@example.com || die "browser sign-in failed"
login carol carol@example.com
login alice alice@home.example; login alice alice@work.example
sitka bob up office; sitka carol up office
if sitka alice up office 2>/dev/null; then die "an ambiguous name was accepted"; fi
sitka alice up first/office; sitka alice up second/office

step "both networks at once, bob and carol both own 10.7.0.1"
on bob ip -4 addr show sitka0 | has 'inet 10.7.0.1/32' || die "bob's address"
on carol ip -4 addr show sitka0 | has 'inet 10.7.0.1/32' || die "carol's address"
retry on alice ping -c1 -W1 10.7.0.1
retry on alice ping -c1 -W1 198.19.0.1
for n in bob carol; do
  on $n sh -c "mkdir -p /www && hostname > /www/name && dd if=/dev/urandom of=/www/big bs=1M count=50 2>/dev/null && httpd -h /www"
done
[ "$(on alice wget -qO- http://10.7.0.1/name)" = bob ] || die "10.7.0.1 is not bob"
[ "$(on alice wget -qO- http://198.19.0.1/name)" = carol ] || die "198.19.0.1 is not carol"
on alice httpd -h /etc
on carol wget -qO- http://10.7.0.2/hostname | has -x alice || die "carol cannot open a connection to alice"

if [ -n "${TAILSCALE:-}" ]; then
  step "Tailscale on the same device"
  tailnet() { on alice ping -c1 -W1 "$(dc exec -T tailscale-peer tailscale ip -4)"; }
  retry tailnet
  grep -q 'netfilter running in nftables' <<<"$(dc logs tailscale-alice)" || die "Tailscale does not guard its addresses"
fi

step "bob is reached directly through NAT, carol through the relay"
status=$(sitka alice status); echo "$status"
grep -q 'bob@example.com *connected directly to 172.31.250' <<<"$status" || die "bob is not direct"
grep -q 'carol@example.com *connected through relay' <<<"$status" || die "carol is not relayed"

step "large transfers in parallel"
for pair in bob:10.7.0.1 carol:198.19.0.1; do
  (
    want=$(on "${pair%:*}" sha256sum /www/big | cut -d' ' -f1)
    got=$(on alice sh -c "wget -qO- http://${pair#*:}/big | sha256sum" | cut -d' ' -f1)
    echo "50 MB from ${pair%:*} done at ${SECONDS}s"
    [ "$want" = "$got" ] || die "data from ${pair%:*} is corrupted"
  ) & pids+=($!)
done
for p in "${pids[@]}"; do wait "$p"; done
on alice ping -c2 -W1 -s 3000 198.19.0.1 >/dev/null || die "fragmented packets"

step "carol's network lets only the web through"
on router-c iptables -I FORWARD -p tcp --dport 3478 -j DROP
if on alice ping -c1 -W1 198.19.0.1 >/dev/null; then die "the relay's port is still open"; fi
retry on alice ping -c1 -W1 198.19.0.1
sitka alice status | grep 'carol@example.com *connected through relay' || die "carol is not relayed through the web"

step "subnets behind bob and behind a router with plain WireGuard"
KEYS=$(api POST "/organizations/$ORG1/keys" "{\"name\":\"gate\",\"network_id\":\"$NET1\"}")
KEY=$(jq -r .key <<<"$KEYS") dc --profile gate up -d --no-deps gate 2>/dev/null
node_id() { api GET "/organizations/$ORG1/nodes" | jq -er ".[] | select(.name == \"$1\") | .id"; }
retry node_id gate
api PUT "/organizations/$ORG1/nodes/$(node_id gate)/gateway" '{"endpoint":"172.31.250.12:51820"}' >/dev/null
CONF=$(api POST "/organizations/$ORG1/wireguard-devices" "{\"name\":\"mikrotik\",\"gateway_id\":\"$(node_id gate)\"}" | jq -r .config)
on mikrotik sh -c 'mkdir -p /etc/wireguard && cat > /etc/wireguard/wg0.conf && wg-quick up wg0 2>/dev/null' <<<"$CONF"
route() { api POST "/organizations/$ORG1/routes" "{\"cidr\":\"$1\",\"node_id\":\"$(node_id "$2")\"}" >/dev/null; }
route 192.168.88.0/24 mikrotik; route 172.31.252.0/24 bob
MIK=$(api GET "/organizations/$ORG1/nodes" | jq -r '.[] | select(.name == "mikrotik") | .ip')
retry on alice ping -c1 -W1 "$MIK"
[ "$(on alice wget -T 5 -qO- http://192.168.88.1/name)" = mikrotik ] || die "the router's subnet"
on mikrotik ping -c1 -W2 10.7.0.2 >/dev/null || die "the router cannot reach alice"
if on alice wget -T 2 -qO- http://172.31.252.50/name 2>/dev/null; then die "a subnet is open without its owner's consent"; fi
sitka bob status | has 'shares' && die "bob shares without consent"
sitka bob share first/office 172.31.252.0/24
retry on alice wget -T 2 -qO- http://172.31.252.50/name
[ "$(on alice wget -qO- http://172.31.252.50/name)" = printer ] || die "the shared subnet"
on alice ping -c1 -W2 172.31.252.50 >/dev/null || die "ping into the shared subnet"
sitka alice status | grep through

step "names"
record() { api POST "/organizations/$1/dns-records" "{\"network_id\":\"$2\",\"name\":\"$3\",\"ip\":\"$4\"}" >/dev/null; }
record "$ORG1" "$NET1" printer 172.31.252.50
record "$ORG1" "$NET1" git 10.7.0.1; record "$ORG2" "$NET2" git 10.7.0.1
resolve() { on "$1" nslookup -type=a "$2" 198.19.127.53 2>&1 | awk '/^Name:/ {f = 1} f && /^Address/ {print $NF}'; }
named() { [ "$(resolve "$1" "$2")" = "$3" ]; }
refused() { grep -q "$2" <<<"$(on alice nslookup -type=a "$1" 198.19.127.53 2>&1)"; }
api GET "/organizations/$ORG1/nodes" | jq -e 'any(.name == "bob" and .dns_name == "bob-bob")' >/dev/null || die "names in the panel"
retry named alice git.office.second.sitka 198.19.0.1
retry named alice git.office.first.sitka 10.7.0.1
while read -r node name want; do
  named "$node" "$name" "$want" || die "$name on $node is $(resolve "$node" "$name"), not $want"
done <<END
alice mikrotik.office $MIK
alice bob-bob.office 10.7.0.1
alice carol-carol.office 198.19.0.1
alice printer.office 172.31.252.50
alice printer.office.sitka 172.31.252.50
bob printer.office 172.31.252.50
carol git.office 10.7.0.1
END
refused git.office SERVFAIL || die "a name with two meanings was answered"
refused none.office NXDOMAIN || die "an unknown name"
refused example.com REFUSED || die "a name of the internet was answered"
sitka alice status | has 'names end with .office, but' || die "status does not tell that names are not in use"
login laptop alice@home.example; sitka laptop up office
lookup() { on laptop getent -s resolve ahostsv4 "$1" | awk 'NR == 1 {print $1}'; } # as programs do
looked_up() { [ "$(lookup "$1")" = "$2" ]; }
retry looked_up printer.office 172.31.252.50
looked_up mikrotik.office.sitka "$MIK" || die "names in programs"
on laptop resolvectl domain sitka0; on laptop resolvectl default-route sitka0 | has no || die "all queries go to the VPN"
sitka laptop status | has 'names end with .office$' || die "status of names"
sitka laptop down office
on laptop resolvectl domain sitka0 | has office && die "domains are left after disconnecting"
sitka laptop up office >/dev/null
retry looked_up bob-bob.office 10.7.0.1 # the first network again
ZONE=$(api POST "/organizations/$ORG1/dns-zones" "{\"network_id\":\"$NET1\",\"domain\":\"internal.example.com\"}" | jq -r .id)
api POST "/organizations/$ORG1/dns-records" "{\"network_id\":\"$NET1\",\"zone_id\":\"$ZONE\",\"name\":\"crm\",\"ip\":\"10.7.0.1\"}" >/dev/null
has_names() { sitka laptop status | has 'has names in internal.example.com: sitka use .*office internal.example.com'; }
retry has_names
if looked_up crm.internal.example.com 10.7.0.1; then die "a real domain is answered without consent"; fi
sitka laptop use office internal.example.com
retry looked_up crm.internal.example.com 10.7.0.1
on laptop resolvectl domain sitka0 | has '~crm.internal.example.com' || die "the system does not ask about the name"
if on laptop resolvectl domain sitka0 | has '~internal.example.com'; then die "the system asks about the whole domain"; fi
sitka laptop unuse office internal.example.com
if looked_up crm.internal.example.com 10.7.0.1; then die "the name is left"; fi
api DELETE "/organizations/$ORG1/dns-zones/$ZONE" >/dev/null
sitka laptop down office
api PATCH "/organizations/$ORG1/networks/$NET1" '{"isolated":true}' >/dev/null
hidden() { ! sitka alice status | has bob@example.com && ! on alice ping -c1 -W1 10.7.0.1; }
retry hidden
on alice ping -c1 -W2 "$MIK" >/dev/null || die "isolation cut a router"
api PATCH "/organizations/$ORG1/networks/$NET1" '{"isolated":false}' >/dev/null
retry on alice wget -T 2 -qO- http://172.31.252.50/name

step "access by rules"
rule() { api POST "/organizations/$ORG1/rules" "{\"network_id\":\"$NET1\",\"from\":$1,\"to\":$2${3:-}}" | jq -r .id; }
unrule() { api DELETE "/organizations/$ORG1/rules/$1" >/dev/null; }
to() { echo "{\"kind\":\"node\",\"id\":\"$1\"}"; }
web() { on "$1" wget -T 2 -qO- "http://$2/name"; }
AS_ALICE="{\"kind\":\"user\",\"id\":\"$ALICE\"}"
api PATCH "/organizations/$ORG1/networks/$NET1" '{"open":false}' >/dev/null
alone() { sitka alice status | has 'no rule gives access' && ! on alice ping -c1 -W1 10.7.0.1; }
retry alone
WEB=$(rule "$AS_ALICE" "$(to "$(node_id bob)")" ',"protocol":"tcp","ports":"80"')
retry web alice 10.7.0.1
if on alice ping -c1 -W1 10.7.0.1 >/dev/null; then die "a rule for a port lets a ping pass"; fi
if on bob ping -c1 -W1 "$(sitka bob status | awk '/alice@home/ {print $1}')" >/dev/null; then die "bob reaches alice without a rule"; fi
if on alice ping -c1 -W1 "$MIK" >/dev/null; then die "the gateway lets a packet to a router pass"; fi
ROUTER=$(rule "$AS_ALICE" "$(to "$(node_id mikrotik)")" ',"protocol":"icmp"')
retry on alice ping -c1 -W1 "$MIK"
if web alice 172.31.252.50 2>/dev/null; then die "a rule for a router opens its subnet"; fi
unrule "$WEB"
refused_again() { ! web alice 10.7.0.1; }
retry refused_again
unrule "$ROUTER"
api PATCH "/organizations/$ORG1/networks/$NET1" '{"open":true}' >/dev/null
retry on alice ping -c1 -W1 10.7.0.1
retry on alice wget -T 2 -qO- http://172.31.252.50/name

step "sites through bob and carol"
seen() { on "$1" wget -T 3 -qO- http://203.0.113.10/cgi-bin/ip | grep -oE '[0-9]+(\.[0-9]+){3}'; } # the address that a website sees
wan() { on "$1" ip -4 -o addr show | grep -o '172\.31\.250\.[0-9]*' | head -1; }
through() { [ "$(seen alice)" = "$1" ]; }
A=$(wan router-a) B=$(wan router-b)
through "$A" || die "the website sees $(seen alice), not $A"
C=$(wan router-c)
site() { api POST "/organizations/$1/domains" "{\"node_id\":\"$2\",\"domain\":\"$3\"}" >/dev/null; }
CAROL=$(api GET "/organizations/$ORG2/nodes" | jq -r '.[] | select(.name == "carol") | .id')
site "$ORG1" "$(node_id bob)" crm.example.com; site "$ORG1" "$(node_id bob)" wiki.example.com; site "$ORG2" "$CAROL" example.com
if site "$ORG1" "$(node_id mikrotik)" example.org 2>/dev/null; then die "a router leads to sites"; fi
offers() { sitka alice status | has "crm.example.com can open through bob"; }
retry offers
refused crm.example.com REFUSED || die "a site goes through bob without the user's consent"
sitka alice use first/office all; sitka alice use second/office example.com
# bob has not agreed. nslookup does not show SERVFAIL that comes late, but there must be no address.
closed_site() { ! refused crm.example.com REFUSED && [ -z "$(resolve alice crm.example.com)" ]; }
retry closed_site
sitka bob share first/office crm.example.com; sitka bob share first/office wiki.example.com; sitka carol share office example.com
at() { [ "$(on alice wget -T 3 -qO- "http://$(resolve alice "$1")/cgi-bin/ip" | grep -oE '[0-9]+(\.[0-9]+){3}')" = "$2" ]; }
retry at crm.example.com "$B"
retry at shop.example.com "$C"
resolve alice shop.example.com | has '^198\.19\.[0-9]\.' || die "the second range was not moved"
[ "$(on alice wget -T 5 -qO- "http://$(resolve alice wiki.example.com)/name")" = printer ] || die "a site in the shared subnet"
on alice ping -c1 -W2 "$(resolve alice crm.example.com)" >/dev/null || die "ping of a site"
through "$A" || die "other traffic goes through bob"
sitka alice status | grep 'crm.example.com opens through bob' || die "status of sites"
sitka bob status | has 'this device leads to crm.example.com' || die "status of the device that leads to sites"
if sitka alice use first/office example.org 2>/dev/null; then die "a site that nobody offers"; fi
sitka laptop up office; sitka laptop use office crm.example.com
in_programs() { lookup crm.example.com | has '^198\.19\.'; }
retry in_programs
[ "$(on laptop bash -c 'exec 3<>/dev/tcp/crm.example.com/80; printf "GET /cgi-bin/ip HTTP/1.0\r\n\r\n" >&3; cat <&3' | grep -oE '172(\.[0-9]+){3}')" = "$B" ] || die "a site in programs"
sitka laptop unuse office all
on laptop resolvectl domain sitka0 | has crm.example.com && die "the site is left"
sitka laptop down office
dc restart -t 3 alice 2>/dev/null
retry at crm.example.com "$B"
sitka alice unuse first/office all; sitka alice unuse second/office all
refused crm.example.com REFUSED || die "the site does not open directly again"

step "internet through bob"
if sitka alice exit first/office bob 2>/dev/null; then die "an exit without the administrator's permission"; fi
api PUT "/organizations/$ORG1/nodes/$(node_id bob)/exit" '{"exit":true}' >/dev/null
offered() { sitka alice status | has 'internet access is possible through bob'; }
retry offered
sitka alice exit first/office bob
if seen alice 2>/dev/null; then die "bob gives internet access without consent"; fi
sitka bob share first/office internet
retry through "$B"
sitka alice status | grep 'internet traffic goes through bob' || die "status of the exit"
on alice ping -c1 -W2 203.0.113.10 >/dev/null || die "ping through the exit"
on alice ping -c1 -W1 198.19.0.1 >/dev/null || die "the exit broke the other network"
named alice printer.sitka-e2e_lan-b 172.31.252.50 || die "names are not looked up at the exit"
if on alice wget -T 2 -qO- http://sitka.test/healthz 2>/dev/null; then die "a private address outside the networks is reachable"; fi
sitka alice networks | has second/office || die "sitka cannot reach its own server"
on alice ip -6 rule | has 20852 || die "IPv6 is not blocked"
api PUT "/organizations/$ORG1/nodes/$(node_id bob)/exit" '{"exit":false}' >/dev/null
blocked() { sitka alice status | has 'internet traffic is blocked' && ! seen alice; }
retry blocked
api PUT "/organizations/$ORG1/nodes/$(node_id bob)/exit" '{"exit":true}' >/dev/null
retry through "$B"
dc restart -t 3 alice 2>/dev/null
retry through "$B"
sitka alice exit off
through "$A" || die "internet traffic does not go directly again"
if on alice ip rule | has 20852; then die "rules are left"; fi

step "restart keeps networks and addresses"
dc restart -t 3 alice 2>/dev/null
retry on alice ping -c1 -W1 198.19.0.1; echo "carol after ${SECONDS}s"
retry on alice ping -c1 -W1 10.7.0.1; echo "bob after ${SECONDS}s"
[ "$(on alice wget -qO- http://198.19.0.1/name)" = carol ] || die "addresses changed after a restart"

step "server outage does not break tunnels"
dc stop -t 1 api-public api-internal coordinator proxy 2>/dev/null; sleep 7
on alice ping -c1 -W1 10.7.0.1 >/dev/null || die "tunnel stopped with the server"
dc start api-public api-internal coordinator proxy 2>/dev/null
retry on alice wget -qO- http://sitka.test/healthz
retry on alice ping -c1 -W1 198.19.0.1 # the relay is back
echo "relay is back at ${SECONDS}s"
synced() { ! sitka alice status | has problem; }
retry synced

step "carol's network opens UDP, and the relay is not needed any more"
on router-c iptables -D FORWARD -p udp -j DROP
direct() { sitka alice status | grep 'carol@example.com *connected directly' && sitka carol status | grep 'alice@work.example *connected directly'; }
retry direct
on alice ping -c1 -W1 198.19.0.1 >/dev/null || die "the direct path does not work"
[ "$(on alice wget -qO- http://198.19.0.1/big | sha256sum)" = "$(on carol sha256sum /www/big | cut -d' ' -f1)  -" ] || die "data over the direct path"

step "revoked access cuts one network only"
api DELETE "/organizations/$ORG1/network-users/$NET1/$BOB" >/dev/null
gone() { ! on alice ping -c1 -W1 10.7.0.1; }
start=$(date +%s%N); retry gone; echo "cut after about $((($(date +%s%N) - start) / 1000000)) ms"
no_iface() { ! on bob ip route | has sitka0; }
retry no_iface
on alice ping -c1 -W1 198.19.0.1 >/dev/null || die "the other network was affected"

step "the admin panel is reachable through its own network"
MGMT=$(api POST "/organizations/$ORG1/networks" '{"name":"management","cidr":"10.255.0.0/24","open":true}' | jq -r .id)
api PUT "/organizations/$ORG1/network-users/$MGMT/$ALICE" >/dev/null
KEYS=$(api POST "/organizations/$ORG1/keys" "{\"name\":\"admin\",\"network_id\":\"$MGMT\"}")
KEY=$(jq -r .key <<<"$KEYS") dc --profile admin-vpn up -d --no-deps admin-vpn 2>/dev/null
node_up() { api GET "/organizations/$ORG1/nodes" | jq -e 'any(.key == "admin")'; }
retry node_up
sitka alice up first/management
retry on alice wget -qO- http://10.255.0.1/healthz
on alice wget -qO- http://10.255.0.1/ | has 'Sitka admin' || die "the admin panel is not served"
GATE=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$(dc --profile admin-vpn ps -q admin-vpn)")
if on router-a wget -T 3 -qO- "http://$GATE/healthz" 2>/dev/null; then die "the panel is reachable outside the VPN"; fi

step "HTTPS for names in .sitka"
sitka laptop up office >/dev/null; sitka laptop up management >/dev/null
https() { on laptop curl -sS -m 5 "https://sitka-admin.management$1.sitka/" 2>&1 || true; }
if sitka laptop trust management 2>/dev/null; then die "there is nothing to trust yet"; fi
api POST "/organizations/$ORG1/authority" >/dev/null
served() { https "" | has 'SSL certificate problem: unable to get local issuer'; } # the node has got its certificate
retry served
sitka laptop trust management
https "" | has 'Sitka admin' || die "the panel over HTTPS: $(https "")"
https .first | has 'Sitka admin' || die "the full name over HTTPS: $(https .first)"
sitka laptop trust | has first || die "the list of trusted organizations"
on laptop mkdir -p /certs
sitka laptop certificate office /certs | has '^saved: .*office.first.sitka' || die "a certificate for a web server"
sitka laptop certificate office /certs | has '^unchanged: ' || die "the certificate changes every time"
sitka laptop untrust office
served || die "the certificate is still trusted"
sitka laptop trust office
sitka laptop logout http://sitka.test alice@home.example
[ -z "$(on laptop ls /usr/local/share/ca-certificates)" ] || die "the certificate is left after signing out"

step "the panel closes with its key"
api DELETE "/organizations/$ORG1/keys/$(jq -r .id <<<"$KEYS")" >/dev/null
closed() { ! on alice wget -T 1 -qO- http://10.255.0.1/healthz; }
retry closed

step "down and logout"
start=$SECONDS
sitka alice down second/office
[ $((SECONDS - start)) -lt 5 ] || die "disconnecting is slow"
if on alice ip route | has 198.19.0; then die "route is still there"; fi
sitka alice logout http://sitka.test alice@work.example
sitka alice accounts | has work.example && die "account is still there"
api GET "/organizations/$ORG2/nodes" | jq -e 'all(.user != "alice@work.example")' >/dev/null || die "logout left the node behind"

step "a removed device stays out"
id=$(api GET "/organizations/$ORG2/nodes" | jq -r '.[] | select(.name == "carol") | .id')
api DELETE "/organizations/$ORG2/nodes/$id" >/dev/null
removed() { sitka carol status | has 'removed by an administrator'; }
retry removed
api GET "/organizations/$ORG2/nodes" | jq -e 'length == 0' >/dev/null || die "the device came back"
echo "PASS in ${SECONDS}s"
