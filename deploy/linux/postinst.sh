#!/bin/sh
# Members of the group control the daemon without root.
getent group sitka >/dev/null || groupadd -r sitka
if [ -d /run/systemd/system ]; then
  systemctl daemon-reload
  systemctl enable sitkad.service
  systemctl restart sitkad.service # the new version, if this is an upgrade
fi
exit 0
