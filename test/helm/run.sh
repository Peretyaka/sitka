#!/usr/bin/env bash
# Installs the chart into a throwaway cluster and connects devices through it.
set -euo pipefail
cd "$(dirname "$0")"
TAG=${TAG:-dev} CHART=../../deploy/helm/sitka
dc() { docker compose "$@"; }
TMP=$(mktemp -d) forward=
export KUBECONFIG=$TMP/kubeconfig
finish() {
  code=$?
  [ $code = 0 ] || { kubectl get pods,svc,job -A; kubectl logs -l app.kubernetes.io/name=sitka --all-containers --prefix --tail=8; } || true
  [ -z "$forward" ] || kill "$forward" 2>/dev/null || true
  [ -n "${KEEP:-}" ] && { echo "KUBECONFIG=$KUBECONFIG"; exit $code; } # KEEP=1 leaves the cluster for debugging
  dc down -v -t 1 >/dev/null 2>&1 || true
  rm -r "$TMP"
  exit $code
}
trap finish EXIT
step() { echo "== [${SECONDS}s] $*"; }
die() { echo "FAIL: $*" >&2; exit 1; }
# Reads everything: grep -q stops early, and with pipefail the command before it then fails.
has() { local all; all=$(cat); grep -q "$@" <<<"$all"; }
retry() { for _ in $(seq 60); do "$@" >/dev/null 2>&1 && return; sleep 1; done; die "timed out: $*"; }
on() { local node=$1; shift; dc exec -T "$node" "$@"; }
sitka() { local node=$1; shift; on "$node" /sitka/sitka "$@"; }
PASS=correct-horse ADMIN=http://127.0.0.1:18422
api() { curl -fsS -X "$1" "$ADMIN/v1$2" -b "$TMP/jar" -c "$TMP/jar" -H 'content-type: application/json' ${3:+-d "$3"}; }
panel() { # a pod may have been replaced
  [ -z "$forward" ] || kill "$forward" 2>/dev/null || true
  kubectl port-forward svc/sitka-api-admin 18422:3000 >/dev/null 2>&1 & forward=$!
  retry curl -fsS $ADMIN/healthz
}

step "cluster"
export CERTS=$TMP/certs
mkdir "$CERTS" && (
  cd "$CERTS"
  openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj /CN=test-ca -keyout ca.key -out ca.crt
  openssl req -newkey rsa:2048 -nodes -subj /CN=db.test -keyout tls.key -out tls.csr
  openssl x509 -req -in tls.csr -CA ca.crt -CAkey ca.key -days 2 -extfile <(echo subjectAltName=DNS:db.test) -out tls.crt
) 2>/dev/null
dc up -d 2>/dev/null
retry on k3s kubectl get --raw /readyz
on k3s cat /etc/rancher/k3s/k3s.yaml | sed 's/:6443/:16443/' > "$KUBECONFIG"
docker save sitka-{api,coordinator,node}:"$TAG" postgres:18-alpine busybox:1.37 | dc exec -T k3s ctr -n k8s.io images import - >/dev/null
# The public name for pods.
kubectl apply -f - >/dev/null <<'YAML'
apiVersion: v1
kind: ConfigMap
metadata: {name: coredns-custom, namespace: kube-system}
data:
  test.server: |
    test:53 {
      hosts {
        172.31.250.10 sitka.test
        172.31.250.20 db.test
      }
    }
YAML
kubectl -n kube-system rollout restart deploy/coredns >/dev/null
retry kubectl -n kube-system rollout status deploy/traefik --timeout=1s

step "install"
cat > "$TMP/values.yaml" <<YAML
publicUrl: http://sitka.test
image: {registry: docker.io/library, tag: $TAG, pullPolicy: Never}
ingress: {enabled: true}
YAML
install() { helm upgrade --install sitka "$CHART" -f "$TMP/values.yaml" --wait --timeout 3m "$@" >/dev/null; }
install
printf '%s\n' "$PASS" | kubectl exec -i deploy/sitka-api-admin -c api -- node dist/src/cli.js create-admin root@example.com first
panel
api POST /login "{\"email\":\"root@example.com\",\"password\":\"$PASS\"}" >/dev/null
SECRET=$(api POST /mfa/setup | jq -r .secret)
api POST /mfa/verify "{\"code\":\"$(python3 ../e2e/totp.py "$SECRET")\"}" >/dev/null
O="/organizations/$(api GET /me | jq -r '.organizations[0].id')"
net() { api POST "$O/networks" "{\"name\":\"$1\",\"cidr\":\"$2\",\"open\":true}" | jq -r .id; }
NET=$(net office 10.7.0.0/24) MGMT=$(net management 10.255.0.0/24)
for user in bob carol alice; do
  id=$(api POST "$O/members" "{\"email\":\"$user@example.com\",\"password\":\"$PASS\"}" | jq -r .id)
  api PUT "$O/network-users/$NET/$id" >/dev/null
done
api PUT "$O/network-users/$MGMT/$id" >/dev/null # alice

step "devices connect through the ingress"
for user in bob carol alice; do
  printf '%s\n' "$PASS" | sitka $user login http://sitka.test $user@example.com
  sitka $user up office
done
retry on alice ping -c1 -W1 10.7.0.1
retry on alice ping -c1 -W1 10.7.0.2
status=$(sitka alice status); echo "$status"
grep -q 'bob@example.com *connected directly to 172.31.250' <<<"$status" || die "the relay service hides addresses of clients"
grep -q 'carol@example.com *connected through relay' <<<"$status" || die "carol is not relayed"

step "upgrade with devices inside the cluster"
newkey() { api POST "$O/keys" "{\"name\":\"$1\",\"network_id\":\"$2\"}" | jq -r .key; }
kubectl create secret generic cluster-key --from-literal=key="$(newkey cluster "$NET")" >/dev/null
cat >> "$TMP/values.yaml" <<YAML
nodes:
  admin: {key: "$(newkey admin "$MGMT")", forwardAdmin: true, extraArgs: [-insecure-http]}
  cluster: {keySecret: {name: cluster-key, key: key}, share: [10.43.0.0/16], extraArgs: [-insecure-http]}
YAML
before=$(kubectl get secret sitka -o jsonpath='{.data}')
install
[ "$before" = "$(kubectl get secret sitka -o jsonpath='{.data}')" ] || die "an upgrade changed the passwords"
on alice ping -c1 -W1 10.7.0.1 >/dev/null || die "an upgrade broke a tunnel"
panel
node_id() { api GET "$O/nodes" | jq -er ".[] | select(.name == \"$1\") | .id"; }
retry node_id sitka-cluster
api POST "$O/routes" "{\"cidr\":\"10.43.0.0/16\",\"node_id\":\"$(node_id sitka-cluster)\"}" >/dev/null
retry on alice wget -T 2 -qO- "http://$(kubectl get svc sitka-api-public -o jsonpath='{.spec.clusterIP}'):3000/healthz"
sitka alice up management
retry on alice wget -T 2 -qO- http://10.255.0.1/healthz
on alice wget -qO- http://10.255.0.1/ | has 'Sitka admin' || die "the admin panel over VPN"

step "other pods reach only the public part"
kubectl create namespace other >/dev/null
kubectl -n other run probe --image=busybox:1.37 --image-pull-policy=Never --restart=Never -- sleep 600 >/dev/null
kubectl -n other wait --for=condition=ready pod/probe --timeout=60s >/dev/null
reach() { kubectl -n other exec probe -- nc -z -w 3 "sitka-$1.default.svc.cluster.local" "$2" >/dev/null 2>&1; }
retry reach api-public 3000
for closed in "api-internal 3000" "api-admin 3000" "db 5432"; do
  # shellcheck disable=SC2086
  if reach $closed; then die "$closed is open to the whole cluster"; fi
done
if on router-a wget -T 3 -qO- http://sitka.test/v1/organizations 2>/dev/null; then die "the admin API is public"; fi

step "own database with TLS, and reinstalling with the bundled one"
(
  kubectl create namespace ext
  kubectl -n ext create secret generic db-ca --from-file="$CERTS/ca.crt"
  kubectl -n ext create secret generic passwords --from-literal=db-password=external --from-literal=public-db-password=pub \
    --from-literal=admin-db-password=adm --from-literal=internal-secret=internal \
    --from-literal=secrets-key=0123456789abcdef0123456789abcdef
  cat > "$TMP/ext.yaml" <<YAML
publicUrl: https://ext.test
image: {registry: docker.io/library, tag: $TAG, pullPolicy: Never}
secrets: {existingSecret: passwords}
relay: {service: {type: ClusterIP}}
database: {bundled: false, external: {host: db.test, name: vpn, owner: owner, caSecret: db-ca}}
YAML
  helm install vpn "$CHART" -n ext -f "$TMP/ext.yaml" --wait --timeout 3m
) >"$TMP/ext.log" 2>&1 & ext=$!
helm uninstall sitka --wait >/dev/null
install
retry on alice ping -c1 -W1 10.7.0.1 # accounts, devices and keys are still there
retry on alice wget -T 2 -qO- http://10.255.0.1/healthz
wait $ext || { cat "$TMP/ext.log"; kubectl -n ext logs -l app.kubernetes.io/name=sitka --all-containers --prefix --tail=5; die "own database"; }
[ "$(on db psql -U owner vpn -Atc "SELECT count(*) > 0 FROM pg_stat_ssl s JOIN pg_stat_activity USING (pid) WHERE usename = 'sitka_public' AND s.ssl")" = t ] || die "connections are not encrypted"
echo "PASS in ${SECONDS}s"
