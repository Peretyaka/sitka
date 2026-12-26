# Середовище для збирання й перевірки застосунку. Старіший Debian, щоб пакети
# працювали і в старіших дистрибутивах.
FROM rust:1-bookworm
RUN curl -fsSL https://deb.nodesource.com/setup_22.x | bash - \
 && apt-get install -y --no-install-recommends nodejs libwebkit2gtk-4.1-dev libayatana-appindicator3-dev librsvg2-dev \
    libxdo-dev xdg-utils rpm file \
    webkit2gtk-driver xvfb xauth dbus dbus-x11 openbox imagemagick iproute2 adwaita-icon-theme fonts-dejavu-core \
 && rm -rf /var/lib/apt/lists/* \
 && npm install -g pnpm@10.32.1 && rustup component add clippy rustfmt \
 && cargo install tauri-driver --locked --root /usr/local
