<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/logo-dark.svg">
    <img src="docs/images/logo-light.svg" alt="Sitka" height="84">
  </picture>
</p>

<p align="center">
  Мережі WireGuard на власному сервері з <b>кількома акаунтами й кількома мережами одночасно</b>.
</p>

<p align="center"><a href="README.md">In English</a></p>

![Застосунок: одночасно під'єднано мережі двох акаунтів](docs/images/app.png)

Більшість таких VPN змушують перемикатися: один акаунт, одна мережа. Сам WireGuard такого обмеження не
має, і Sitka теж. Можна лишатися в акаунтах компанії, клієнта й домашнього сервера та користуватися
всіма їхніми мережами разом, навіть якщо в них однакові адреси.

> [!WARNING]
> Sitka на ранньому етапі. Клієнтів для пристроїв Apple та опублікованого застосунку для Android ще немає,
> незалежного аудиту коду не було. Пробуйте, але не покладайтеся лише на неї там, де йдеться про щось важливе.

## Що вміє

- **Кілька акаунтів одночасно**, зокрема з різних серверів, як робочі простори у Slack.
- **Мережі з однаковими адресами.** Одна з них показується під іншими адресами, і працюють обидві.
- **Прямі з'єднання** через NAT. Якщо вони неможливі, зашифрований трафік іде через relay, за потреби
  через порт 443, і переходить на прямий шлях, коли той з'являється.
- **Вхід** паролем або через SSO: Authentik, Keycloak, Google, GitLab, Entra ID, інші провайдери OpenID Connect
  та GitHub. Для адмінів двофакторні коди обов'язкові.
- **Користувачі, групи й мережі** в адмінці, яку можна сховати за цей самий VPN.
- **Підмережі, імена, окремі сайти або весь інтернет** через вибрані пристрої.
- **Роутери зі звичайним WireGuard**, куди Sitka не встановити.
- **Docker Compose або Helm**, із вбудованою чи власною PostgreSQL.

| | Сервер | Linux | Windows | Android | macOS, iOS |
|---|---|---|---|---|---|
| Стан | працює | застосунок і CLI | застосунок і CLI | застосунок | заплановано |

![Адмінка](docs/images/admin.png)

## Спробувати

Потрібні Docker, Node 22+ і pnpm. Стенд піднімає сервер із даними та кілька пристроїв у контейнерах і не
змінює мережу комп'ютера:

```sh
pnpm install
make demo          # покаже адреси й акаунти
make desktop       # збере застосунок для Linux
make demo-app
```

## Запустити сервер

```sh
cd deploy/compose
cp .env.example .env            # заповніть паролі, INTERNAL_SECRET і SECRETS_KEY
docker compose up -d --build
printf '%s\n' 'ПАРОЛЬ' | docker compose run --rm -T --no-deps migrate \
  node dist/src/cli.js create-admin you@example.com
```

Адмінка: `http://localhost:8421`, публічна адреса: `http://localhost:8420`. Про справжній домен, порти та
решту – [Running a server](docs/server.md) і [Kubernetes](docs/kubernetes.md) (англійською).

## Під'єднати комп'ютер

```sh
# Fedora
sudo curl -fsSLo /etc/yum.repos.d/sitka.repo https://pkg.usesitka.com/sitka.repo
sudo dnf install sitka-desktop

# Debian, Ubuntu
sudo curl -fsSLo /etc/apt/keyrings/sitka.asc https://pkg.usesitka.com/key.asc
sudo curl -fsSLo /etc/apt/sources.list.d/sitka.sources https://pkg.usesitka.com/sitka.sources
sudo apt update && sudo apt install sitka-desktop

sudo usermod -aG sitka $USER    # вийдіть із системи та зайдіть знову
```

Windows: [Sitka-setup.exe](https://github.com/Peretyaka/sitka/releases/latest/download/Sitka-setup.exe).

Відкрийте Sitka й введіть адресу сервера або скористайтеся командним рядком:

```sh
sitka login https://vpn.example.com     # відкриє браузер; повторіть для інших акаунтів
sitka networks                          # мережі всіх акаунтів
sitka up office                         # інші мережі лишаються під'єднаними
sitka status
```

Докладніше: [Using the client](docs/client.md) (англійською).

## Як це захищено

- Трафік між пристроями наскрізно шифрує WireGuard. Relay бачить лише зашифровані пакети.
- Приватні ключі створюються на пристрої й не залишають його. Виняток – пара ключів, яку адмінка може
  створити для роутера: її показують один раз і не зберігають.
- Шлюз до підмережі, до інтернету чи для роутерів розшифровує трафік, який передає далі.
- Своєму серверу ви довіряєте: він повідомляє пристроям, чиї публічні ключі належать до мережі.

Як влаштовано: [Architecture](docs/architecture.md). Про вразливості: [SECURITY.md](SECURITY.md).
Як долучитися: [CONTRIBUTING.md](CONTRIBUTING.md).

## Ліцензія

[MIT](LICENSE). WireGuard – зареєстрована торговельна марка Jason A. Donenfeld. Sitka – незалежний проєкт, не
пов'язаний із WireGuard чи Tailscale.
