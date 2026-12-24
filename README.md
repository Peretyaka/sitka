# Sitka

Self-hosted керування мережами WireGuard з кількома акаунтами й мережами одночасно.
Рішення та план: [docs/architecture.md](docs/architecture.md).

> Ранній етап: тунелі працюють на Linux, якщо пристрої бачать один одного без NAT.

## Запуск сервера

```sh
cd deploy/compose
cp .env.example .env            # заповніть паролі
docker compose up -d --build
printf '%s\n' 'ПАРОЛЬ' | docker compose run --rm -T --no-deps migrate \
  node dist/src/cli.js create-admin you@example.com
```

Публічний API: `localhost:8420`, адмінський: `localhost:8421`.

## Клієнт для Linux

```sh
make cli
sudo bin/sitkad                                  # демон: акаунти, ключі, тунелі
sudo bin/sitka login https://vpn.example.com you@example.com   # повторіть для інших акаунтів
sudo bin/sitka networks                          # мережі всіх акаунтів
sudo bin/sitka up office                         # інші мережі лишаються підключеними
sudo bin/sitka status
```

Щоб працювати без `sudo`, створіть групу `sitka` до запуску демона й додайте себе до неї.
Члени групи керують усіма акаунтами демона. Приклад служби systemd: `deploy/linux/sitkad.service`.

## Розробка

Потрібні Node 22+, pnpm і Docker; Go працює в контейнері.

```sh
pnpm install
make -j2 test
make e2e        # справжні тунелі між контейнерами
```
