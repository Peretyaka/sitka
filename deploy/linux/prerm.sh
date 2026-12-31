#!/bin/sh
# Not on upgrades: dpkg passes "upgrade", rpm the number of versions left.
case "$1" in
  remove | 0)
    [ ! -d /run/systemd/system ] || systemctl disable --now sitkad.service
    sitkad -distrust || true # certificates of organizations
    ;;
esac
exit 0
