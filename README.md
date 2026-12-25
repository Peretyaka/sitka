# Sitka

Self-hosted керування мережами WireGuard з кількома акаунтами й мережами одночасно.
Рішення та план: [docs/architecture.md](docs/architecture.md).

> Ранній етап: клієнт є лише для Linux.

## Запуск сервера

```sh
cd deploy/compose
cp .env.example .env            # заповніть паролі та INTERNAL_SECRET
docker compose up -d --build
printf '%s\n' 'ПАРОЛЬ' | docker compose run --rm -T --no-deps migrate \
  node dist/src/cli.js create-admin you@example.com
```

Адмінка: `http://localhost:8421`, публічна адреса: `http://localhost:8420`. Під час першого
входу адмін налаштовує двофакторний вхід. Якщо застосунок з кодами втрачено:
`docker compose run --rm --no-deps migrate node dist/src/cli.js reset-mfa you@example.com`.

Google, GitHub та інші сервіси входу додаються в адмінці, розділ Sign-in services.

Для справжнього домену задайте `SITKA_ADDRESS`, `PUBLIC_URL` і адреси портів у `.env`. Назовні потрібні
80/tcp, 443/tcp і 3478/udp+tcp (STUN та relay). Порт адмінки не відкривайте:
з іншої машини заходьте через `ssh -L 8421:localhost:8421 сервер`.

## Клієнт для Linux

```sh
make cli
sudo bin/sitkad                                  # демон: акаунти, ключі, тунелі
sudo bin/sitka login https://vpn.example.com     # вхід у браузері; повторіть для інших акаунтів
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
make proto      # після змін у proto/
make e2e        # справжні тунелі між контейнерами за NAT
```
