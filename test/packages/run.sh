#!/usr/bin/env bash
# Installs the packages from signed repositories the way the documentation says, upgrades
# them, and checks that changed files are refused. Needs the binaries: make desktop
set -euo pipefail
cd "$(dirname "$0")/../.."
die() { echo "FAIL: $*" >&2; exit 1; }
arch=$([ "$(uname -m)" = aarch64 ] && echo arm64 || echo amd64)
T=$(mktemp -d); NET=sitka-packages-$$
trap 'docker rm -f $NET >/dev/null 2>&1; docker network rm $NET >/dev/null 2>&1; rm -rf "$T"' EXIT
export GPG_KEY=$T/key GNUPGHOME=$T/gnupg
mkdir -m 700 "$GNUPGHOME"
gpg -q --batch --passphrase '' --quick-gen-key 'only for this test' rsa3072 sign never 2>/dev/null
gpg -q --batch --armor --export-secret-keys >"$GPG_KEY"
gpgconf --kill all

for v in 0.0.8 0.0.9; do VERSION=$v OUT=$T/in deploy/linux/package.sh "$arch" sitka sitka-desktop >/dev/null; done
# Both architectures have to be there; for a repository it does not matter what is inside.
other=$([ "$arch" = arm64 ] && echo amd64 || echo arm64)
VERSION=0.0.9 OUT=$T/in deploy/linux/package.sh "$other" sitka >/dev/null
deploy/linux/repo.sh "$T/in" "$T/out" http://repo
chmod -R a+rX "$T/out" && chmod 755 "$T"
docker network create $NET >/dev/null
docker run -d --name $NET --network $NET --network-alias repo -v "$T/out:/usr/share/nginx/html:ro" nginx:alpine >/dev/null

cat >"$T/deb.sh" <<'S'
set -euo pipefail; export DEBIAN_FRONTEND=noninteractive
apt-get update -qq; apt-get install -yqq --no-install-recommends curl ca-certificates >/dev/null 2>&1
curl -fsSLo /etc/apt/keyrings/sitka.asc http://repo/key.asc
curl -fsSLo /etc/apt/sources.list.d/sitka.sources http://repo/sitka.sources
apt-get update -qq
apt-get install -yqq --no-install-recommends sitka=0.0.8 sitka-desktop=0.0.8 >/dev/null 2>&1
apt-get upgrade -yqq >/dev/null 2>&1
[ "$(dpkg-query -W -f '${Version} ' sitka sitka-desktop)" = "0.0.9 0.0.9 " ]
S
cat >"$T/rpm.sh" <<'S'
set -euo pipefail
curl -fsSLo /etc/yum.repos.d/sitka.repo http://repo/sitka.repo
dnf install -yq --setopt=install_weak_deps=False sitka-0.0.8 sitka-desktop-0.0.8 >/tmp/log 2>&1 || { cat /tmp/log; exit 1; }
dnf upgrade -yq sitka sitka-desktop >/tmp/log 2>&1 || { cat /tmp/log; exit 1; }
[ "$(rpm -q --qf '%{VERSION} ' sitka sitka-desktop)" = "0.0.9 0.0.9 " ]
S
cat >"$T/end.sh" <<'S'
ldd /usr/bin/sitka-desktop | grep 'not found' && exit 1
[ -x /usr/bin/sitkad ] && getent group sitka >/dev/null && [ -f /usr/lib/systemd/system/sitkad.service ]
sitka 2>&1 | grep -q 'sitka login'
S
inside() { docker run --rm --network $NET -v "$T:/t:ro" "$1" bash -c "bash /t/$2 && bash /t/end.sh" && echo "ok $1"; }
pids=()
inside debian:13 deb.sh & pids+=($!)
inside ubuntu:24.04 deb.sh & pids+=($!)
inside fedora:43 rpm.sh & pids+=($!)
for p in "${pids[@]}"; do wait "$p" || die "installing"; done

sed 's/^Suite: .*/Suite: other/' "$T/out/apt/dists/stable/InRelease" >"$T/changed" && cat "$T/changed" >"$T/out/apt/dists/stable/InRelease"
sed -i 's/sitka/SITKA/' "$T/out/rpm/$(uname -m)/repodata/repomd.xml"; echo ' ' >>"$T/out/rpm/$(uname -m)/repodata/repomd.xml"
refuses() { if docker run --rm --network $NET -v "$T:/t:ro" "$1" bash /t/"$2" >/dev/null 2>&1; then die "$1 accepted a changed repository"; fi; echo "ok $1 refuses changes"; }
pids=()
refuses debian:13 deb.sh & pids+=($!)
refuses fedora:43 rpm.sh & pids+=($!)
for p in "${pids[@]}"; do wait "$p" || exit 1; done
echo "PASS in ${SECONDS}s"
