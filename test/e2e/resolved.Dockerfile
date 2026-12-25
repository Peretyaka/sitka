FROM debian:trixie-slim
RUN apt-get update && apt-get install -y --no-install-recommends dbus systemd-resolved libnss-resolve iproute2 && rm -rf /var/lib/apt/lists/*
