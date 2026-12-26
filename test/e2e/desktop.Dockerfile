# A Linux desktop: systemd, an ordinary user and a driver that controls the window.
FROM debian:trixie-slim
RUN apt-get update && apt-get install -y --no-install-recommends systemd systemd-sysv dbus-user-session libpam-systemd systemd-resolved libnss-resolve \
    iproute2 iputils-ping curl nodejs xvfb openbox imagemagick webkit2gtk-driver libwebkit2gtk-4.1-0 libayatana-appindicator3-1 libgtk-3-0 \
    libglib2.0-bin fonts-dejavu-core adwaita-icon-theme && rm -rf /var/lib/apt/lists/* \
 && useradd -m -s /bin/bash tester \
 && systemctl mask systemd-udevd systemd-modules-load systemd-sysctl systemd-networkd getty.target console-getty systemd-logind \
 && printf '#!/bin/sh\necho "$1" >> /tmp/opened\n' > /usr/local/bin/xdg-open && chmod +x /usr/local/bin/xdg-open
COPY --from=sitka-desktop-dev /usr/local/bin/tauri-driver /usr/local/bin/
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
