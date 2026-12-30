// The main page. Both languages share the markup and differ only in texts.
import { REPO } from './pages.mjs';

const page = (t) => `<main id="main" class="landing">
<section class="hero">
<div><h1>${t.h1}</h1><p>${t.lead}</p>
<p class="actions"><a class="button primary" href="/docs/quickstart/">${t.start}</a><a class="button" href="${REPO}">${t.code}</a></p>
<p class="note">${t.note}</p></div>
<img src="/app.png" width="1720" height="1240" alt="${t.appAlt}">
</section>
<section class="facts"><h2>${t.factsTitle}</h2><dl>${t.facts.map(([a, b]) => `<div><dt>${a}</dt><dd>${b}</dd></div>`).join('')}</dl></section>
<section class="split">
<div><h2>${t.pathTitle}</h2><p>${t.path}</p><p>${t.trust}</p><p><a href="/docs/architecture/">${t.pathMore}</a></p></div>
<pre tabindex="0" aria-label="sitka status"><code>$ sitka up office
Acme/office is up, address 10.7.0.4
$ sitka status
Acme/office  10.7.0.4  olena@acme.example  https://vpn.acme.example
  10.7.0.2  git         connected directly to 203.0.113.5:41641
  10.7.0.3  laptop-bob  connected through relay
Home/lab  198.19.0.2  olena@home.example  https://home.example
  (10.7.0.0/24 is shown as 198.19.0.0/24
   because of an address conflict)</code></pre>
</section>
<section class="split flip">
<img src="/admin.png" width="1650" height="1050" loading="lazy" alt="${t.adminAlt}">
<div><h2>${t.adminTitle}</h2><p>${t.admin}</p><p><a href="/docs/admin/">${t.adminMore}</a></p></div>
</section>
<section class="split">
<div><h2>${t.runTitle}</h2><p>${t.run}</p><p><a href="/docs/quickstart/">${t.runMore}</a></p></div>
<pre tabindex="0"><code>git clone ${REPO}.git
cd sitka/deploy/compose
cp .env.example .env    # ${t.fill}
docker compose up -d --build</code></pre>
</section>
<section><h2>${t.stateTitle}</h2><p>${t.state}</p>
<div class="table" tabindex="0"><table><thead><tr>${t.systems.map(([a]) => `<th>${a}</th>`).join('')}</tr></thead><tbody><tr>${t.systems.map(([, b]) => `<td>${b}</td>`).join('')}</tr></tbody></table></div></section>
<section class="ai"><h2>${t.aiTitle}</h2><p>${t.ai}</p>
<ul><li><a href="/llms.txt">/llms.txt</a> ${t.aiIndex}</li><li><a href="/llms-full.txt">/llms-full.txt</a> ${t.aiFull}</li><li><a href="/docs/cli.md">/docs/cli.md</a> ${t.aiPage}</li></ul></section>
</main>`;

const en = {
  h1: 'All your private networks at once',
  lead: 'Sitka connects your devices over WireGuard, with a server you run yourself. Stay signed in to your company, a client and your home, and use all their networks together.',
  start: 'Get started', code: 'Source code', note: 'Free and open source. Early stage, not audited yet.',
  appAlt: 'The Sitka app: three networks of two accounts are connected at the same time',
  factsTitle: 'What it does',
  facts: [
    ['Several accounts, several servers', 'Other mesh VPNs make you switch. In Sitka every network you turn on stays connected.'],
    ['Networks with the same addresses', 'If two networks both use 10.7.0.0/24, one is shown under other addresses, and both work.'],
    ['One site through another device', 'Open a site that lets in only the address of the office, while everything else goes directly.'],
    ['Your sign-in', 'Password, Authentik, Keycloak, Google, GitLab, Entra ID, GitHub or any OpenID Connect provider.'],
    ['Routers too', 'A router with plain WireGuard joins through a gateway, without installing anything on it.'],
    ['Names, subnets, the internet', 'Reach git.office by name, an office subnet through one server, or the whole internet through a chosen device.'],
  ],
  pathTitle: 'Traffic goes straight between devices',
  path: 'Devices find a direct path through NAT. If there is none, the server passes the encrypted packets on, over port 443 if nothing else is open, and Sitka keeps looking for a direct path.',
  trust: 'Private keys stay on the devices, so the server cannot read the traffic. It does tell devices which keys belong to a network, so run it somewhere you trust.',
  pathMore: 'How it works inside',
  adminTitle: 'Access is a network, not a list of rules',
  admin: 'Create a network, add people or groups, done. For different access make different networks: people keep them all connected anyway. The panel is never open to the internet and can live inside the VPN itself.',
  adminMore: 'About the admin panel', adminAlt: 'The admin panel with two networks, a group and a person who have access',
  runTitle: 'Your server, your data', run: 'Docker Compose or Helm, with the bundled PostgreSQL or your own. Caddy gets the certificate by itself.',
  runMore: 'The whole way, step by step', fill: 'fill in passwords and the domain',
  stateTitle: 'What is ready', state: 'Sitka works, but it is young: nobody has audited the code independently. Do not rely on it alone to protect something important.',
  systems: [['Server', 'Docker, Kubernetes'], ['Linux', '<a href="/docs/client/#the-linux-app">apt and dnf</a>'], ['Windows', '<a href="https://github.com/Peretyaka/sitka/releases/latest/download/Sitka-setup.exe">download</a>'], ['Android', 'app'], ['macOS, iOS', 'planned']],
  aiTitle: 'For AI assistants', ai: 'The whole documentation is available as plain Markdown, and crawlers and agents are welcome.',
  aiIndex: 'a list of all pages', aiFull: 'everything in one file', aiPage: 'any page, with .md at the end of its address',
};

const uk = {
  h1: 'Усі ваші приватні мережі одночасно',
  lead: 'Sitka з’єднує ваші пристрої через WireGuard, а сервер належить вам. Лишайтеся в акаунтах компанії, клієнта й дому та користуйтеся всіма їхніми мережами разом.',
  start: 'Почати', code: 'Код проєкту', note: 'Безкоштовно, з відкритим кодом. Ранній етап, незалежного аудиту ще не було.',
  appAlt: 'Застосунок Sitka: три мережі двох акаунтів під’єднані одночасно',
  factsTitle: 'Що вміє',
  facts: [
    ['Кілька акаунтів і серверів', 'Інші mesh-VPN змушують перемикатися. У Sitka кожна ввімкнена мережа лишається на зв’язку.'],
    ['Мережі з однаковими адресами', 'Якщо дві мережі мають 10.7.0.0/24, одна показується під іншими адресами, і працюють обидві.'],
    ['Один сайт через інший пристрій', 'Відкривайте сайт, який пускає лише з адреси офісу, а решта трафіку піде напряму.'],
    ['Ваш спосіб входу', 'Пароль, Authentik, Keycloak, Google, GitLab, Entra ID, GitHub чи будь-який провайдер OpenID Connect.'],
    ['Роутери теж', 'Роутер зі звичайним WireGuard під’єднується через шлюз, ставити на нього нічого не треба.'],
    ['Імена, підмережі, інтернет', 'Відкривайте git.office за іменем, підмережу офісу через один сервер або весь інтернет через вибраний пристрій.'],
  ],
  pathTitle: 'Трафік іде прямо між пристроями',
  path: 'Пристрої знаходять прямий шлях крізь NAT. Якщо його немає, сервер передає зашифровані пакети, за потреби через порт 443, а Sitka далі шукає прямий шлях.',
  trust: 'Приватні ключі не залишають пристроїв, тому сервер не може прочитати трафік. Але саме він повідомляє, чиї ключі належать мережі, тож тримайте його там, де довіряєте.',
  pathMore: 'Як це влаштовано (англійською)',
  adminTitle: 'Доступ – це мережа, а не список правил',
  admin: 'Створіть мережу, додайте людей або групи, і готово. Для різного доступу робіть різні мережі: вони однаково під’єднані разом. Адмінка ніколи не відкрита в інтернет і може жити всередині самого VPN.',
  adminMore: 'Про адмінку (англійською)', adminAlt: 'Адмінка з двома мережами, групою та людиною, які мають доступ',
  runTitle: 'Ваш сервер, ваші дані', run: 'Docker Compose або Helm, із вбудованою чи власною PostgreSQL. Сертифікат Caddy отримує сам.',
  runMore: 'Весь шлях крок за кроком (англійською)', fill: 'заповніть паролі й домен',
  stateTitle: 'Що готово', state: 'Sitka працює, але вона молода, і незалежного аудиту ще не було. Не покладайтеся лише на неї там, де йдеться про щось важливе.',
  systems: [['Сервер', 'Docker, Kubernetes'], ['Linux', '<a href="/docs/client/#the-linux-app">apt і dnf</a>'], ['Windows', '<a href="https://github.com/Peretyaka/sitka/releases/latest/download/Sitka-setup.exe">завантажити</a>'], ['Android', 'застосунок'], ['macOS, iOS', 'заплановано']],
  aiTitle: 'Для AI-асистентів', ai: 'Уся документація доступна як звичайний Markdown англійською, а роботи й агенти тут бажані.',
  aiIndex: 'список усіх сторінок', aiFull: 'усе в одному файлі', aiPage: 'будь-яка сторінка, якщо додати .md до її адреси',
};

export const LANDINGS = {
  en: {
    lang: 'en', path: '/', title: 'Sitka – self-hosted WireGuard networks, several at once', main: page(en),
    description: 'Sitka is an open-source, self-hosted mesh VPN over WireGuard. One device can use networks of several accounts and several servers at the same time.',
    nav: {
      home: '/', docs: 'Documentation', skip: 'To the content', other: '/uk/', otherLang: 'uk', otherName: 'Українською', otherShort: 'Укр', security: 'Security',
      footer: 'WireGuard is a registered trademark of Jason A. Donenfeld. Sitka is an independent project and is not affiliated with WireGuard or Tailscale.',
    },
  },
  uk: {
    lang: 'uk', path: '/uk/', title: 'Sitka – ваші мережі WireGuard, кілька одночасно', main: page(uk),
    description: 'Sitka – mesh-VPN поверх WireGuard із відкритим кодом і власним сервером. Один пристрій працює в мережах кількох акаунтів і серверів одночасно.',
    nav: {
      home: '/uk/', docs: 'Документація', skip: 'До змісту', other: '/', otherLang: 'en', otherName: 'In English', otherShort: 'Eng', security: 'Безпека',
      footer: 'WireGuard – зареєстрована торгова марка Jason A. Donenfeld. Sitka – незалежний проєкт, не пов’язаний із WireGuard чи Tailscale.',
    },
  },
};
