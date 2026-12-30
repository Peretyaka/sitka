#!/usr/bin/env bash
# Makes signed apt and dnf repositories from packages.
# usage: repo.sh PACKAGES OUTPUT URL   GPG_KEY names a file with the private key.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$2"
docker run --rm -i -v "$(realpath "$1"):/in:ro" -v "$(realpath "$2"):/out" -v "$(realpath "$GPG_KEY"):/key:ro" \
  -v "$here/repo-index.html:/index.html:ro" -e URL="$3" -e OWNER="$(id -u):$(id -g)" debian:13 bash -euo pipefail <<'INSIDE'
export DEBIAN_FRONTEND=noninteractive GNUPGHOME=$(mktemp -d)
apt-get update -qq && apt-get install -yqq --no-install-recommends apt-utils createrepo-c gnupg >/dev/null 2>&1
gpg -q --batch --import /key
trap 'chown -R "$OWNER" /out' EXIT
cd /out
gpg --armor --export >key.asc
sed "s|@URL@|$URL|g" /index.html >index.html

mkdir -p apt/pool && cp /in/*.deb apt/pool/
cd apt
for arch in amd64 arm64; do
  dir=dists/stable/main/binary-$arch; mkdir -p "$dir"
  apt-ftparchive --arch "$arch" packages pool >"$dir/Packages"
  gzip -9kn "$dir/Packages"
done
(cd dists/stable && apt-ftparchive -o APT::FTPArchive::Release::Origin=Sitka -o APT::FTPArchive::Release::Label=Sitka \
  -o APT::FTPArchive::Release::Suite=stable -o APT::FTPArchive::Release::Codename=stable \
  -o APT::FTPArchive::Release::Components=main -o APT::FTPArchive::Release::Architectures='amd64 arm64' \
  release . >/tmp/Release && mv /tmp/Release Release
  gpg --batch -q --clearsign -o InRelease Release && gpg --batch -q --armor --detach-sign -o Release.gpg Release)
cd ..
cat >sitka.sources <<EOF
Types: deb
URIs: $URL/apt
Suites: stable
Components: main
Signed-By: /etc/apt/keyrings/sitka.asc
EOF

for arch in x86_64 aarch64; do
  mkdir -p "rpm/$arch" && cp /in/*."$arch".rpm "rpm/$arch/"
  createrepo_c -q "rpm/$arch"
  gpg --batch -q --armor --detach-sign "rpm/$arch/repodata/repomd.xml"
done
cat >sitka.repo <<EOF
[sitka]
name=Sitka
baseurl=$URL/rpm/\$basearch
enabled=1
gpgcheck=1
repo_gpgcheck=1
gpgkey=$URL/key.asc
EOF
INSIDE
