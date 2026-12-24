# Sitka

Self-hosted керування мережами WireGuard з кількома акаунтами й мережами одночасно.
Рішення та план: [docs/architecture.md](docs/architecture.md).

> Ранній етап: є сервер і CLI, VPN-тунелю ще немає.

## Запуск сервера

```sh
cd deploy/compose
cp .env.example .env            # заповніть паролі
docker compose up -d --build
printf '%s\n' 'ПАРОЛЬ' | docker compose run --rm -T --no-deps migrate \
  node dist/src/cli.js create-admin you@example.com
```

Публічний API: `localhost:8420`, адмінський: `localhost:8421`.

## CLI

```sh
make cli
bin/sitka login http://localhost:8420 you@example.com   # повторіть для інших акаунтів
bin/sitka networks                                      # мережі всіх акаунтів
```

## Розробка

Потрібні Node 22+, pnpm і Docker; Go працює в контейнері.

```sh
pnpm install
make -j2 test
```
