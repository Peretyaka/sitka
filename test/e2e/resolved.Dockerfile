FROM debian:trixie-slim
RUN apt-get update && apt-get install -y --no-install-recommends dbus systemd-resolved libnss-resolve iproute2 ca-certificates curl && rm -rf /var/lib/apt/lists/*
