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

Authentik, Keycloak, Google, GitHub та інші сервіси входу додаються в адмінці, розділ Sign-in services.

Для справжнього домену задайте `SITKA_ADDRESS`, `PUBLIC_URL` і адреси портів у `.env`. Назовні потрібні
80/tcp, 443/tcp і 3478/udp+tcp (STUN та relay). Порт адмінки не відкривайте:
з іншої машини заходьте через `ssh -L 8421:localhost:8421 сервер`.

### Адмінка через VPN

1. В адмінці створіть мережу, наприклад `management` з адресами `10.255.0.0/24`, і дайте собі доступ.
2. У розділі Server keys створіть ключ для цієї мережі.
3. У `.env` впишіть ключ в `ADMIN_VPN_KEY`, додайте `admin-vpn` до `COMPOSE_PROFILES` і
   виконайте `docker compose up -d --build`.
4. Підключіться до мережі: адмінка відкриється за адресою вузла `sitka-admin` (розділ Devices),
   наприклад `http://10.255.0.1`. Щоб там працював SSO, додайте цю адресу до `ADMIN_URL`.

Порт `localhost:8421` лишається аварійним входом через SSH.

### Підмережа за сервером

Щоб відкрити мережу, наприклад, офісну `192.168.10.0/24`:

1. На сервері в цій мережі: `sitka share МЕРЕЖА 192.168.10.0/24` (у контейнері – `SITKA_SHARE`).
2. В адмінці, розділ Routes, додайте цю підмережу через цей сервер.

Клієнти отримають маршрут самі. На пристроях в офісі нічого налаштовувати не треба: для них
з'єднання йдуть від самого сервера.

### Роутер зі звичайним WireGuard

1. Створіть ключ (Server keys) для потрібної мережі, впишіть його в `GATEWAY_KEY`, додайте
   `gateway` до `COMPOSE_PROFILES` і виконайте `docker compose up -d --build`. Відкрийте 51820/udp.
2. У розділі Routers зробіть `sitka-gateway` шлюзом з адресою `vpn.example.com:51820`.
3. Там же додайте роутер і перенесіть на нього показану конфігурацію.
4. Щоб відкрити мережу за роутером, додайте її в Routes через цей роутер.

### Вихід в інтернет через сервер

1. В адмінці, розділ Routes, дозвольте серверу Internet access.
2. На сервері: `sitka share МЕРЕЖА internet` (у контейнері – `SITKA_SHARE=internet`).
3. На своєму пристрої: `sitka exit МЕРЕЖА СЕРВЕР`, а щоб вимкнути – `sitka exit off`.

Якщо сервер зникне, інтернет буде заблоковано до `sitka exit off`. Не вмикайте `sitka exit` на
машині, до якої заходите через інтернет за її публічною адресою: цей доступ перерветься.

### Імена замість адрес

Пристрої мають імена одразу, їх видно в розділі Devices: сервер `git` у мережі `office` – це `git.office`,
ноутбук користувача bob – `laptop-bob.office`. Інші імена, наприклад для пристроїв за маршрутом,
додаються в розділі DNS. Якщо коротке ім'я не працює, спробуйте повне: `git.office.ОРГАНІЗАЦІЯ.sitka`.
На Linux для імен потрібен systemd-resolved; `sitka status` підкаже, якщо його немає.

## Клієнт для Linux

```sh
make cli
sudo bin/sitkad                                  # демон: акаунти, ключі, тунелі
sudo bin/sitka login https://vpn.example.com     # вхід у браузері; повторіть для інших акаунтів
sudo bin/sitka networks                          # мережі всіх акаунтів
sudo bin/sitka up office                         # інші мережі лишаються підключеними
sudo bin/sitka status
```

Сервер без людини підключається ключем з адмінки: `sitka enroll https://vpn.example.com`, потім
`sitka up МЕРЕЖА`. У контейнері – змінні `SITKA_SERVER` і `SITKA_KEY`.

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
