// Builds the website from docs/ into dist/: for every page HTML and Markdown, and for machines llms.txt,
// llms-full.txt, sitemap.xml and robots.txt. Fails on a broken link between pages.
import { cp, mkdir, readFile, rm, writeFile } from 'node:fs/promises';
import { dirname, join, posix } from 'node:path';
import { fileURLToPath } from 'node:url';
import { Marked } from 'marked';
import { LANDINGS } from './landing.mjs';
import { REPO, SECTIONS, SITE } from './pages.mjs';

const here = dirname(fileURLToPath(import.meta.url));
const root = join(here, '../..');
const dist = join(here, 'dist');

const esc = (s) => s.replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' })[c]);
const slug = (text) => text.toLowerCase().replace(/<[^>]+>|[`*]/g, '').replace(/[^\p{L}\p{N}\s_-]/gu, '').trim().replace(/\s/g, '-'); // as on GitHub
const plain = (md) => md.replace(/\[([^\]]+)\]\([^)]*\)/g, '$1').replace(/[`*]/g, '');
const json = (data) => `<script type="application/ld+json">${JSON.stringify(data).replace(/</g, '\\u003c')}</script>`;

const pages = SECTIONS.flatMap(([section, list]) => list.map(([name, file, description]) => ({ section, name, file, description })));
const byFile = new Map(pages.map((p) => [p.file, p]));
for (const p of pages) {
  p.source = await readFile(join(root, p.file), 'utf8');
  p.title = plain(/^# (.+)$/m.exec(p.source)[1]);
  p.headings = [...p.source.replace(/^```[\s\S]*?^```/gm, '').matchAll(/^(#{2,3}) (.+)$/gm)]
    .map(([, level, text]) => ({ level: level.length, text: plain(text), id: slug(plain(text)) }));
}

/** Turns a link of a file in the repository into a link of the site; ext is '/' for HTML and '.md' for Markdown. */
function link(href, from, ext) {
  if (/^[a-z]+:/.test(href)) return href;
  const [path, hash] = href.split('#');
  const file = path ? posix.normalize(posix.join(posix.dirname(from.file), path)) : from.file;
  const page = byFile.get(file);
  if (page && hash && !page.headings.some((h) => h.id === hash)) throw new Error(`${from.file}: no heading for ${href}`);
  if (!page) return `${REPO}/blob/main/${file}${hash ? `#${hash}` : ''}`;
  const target = path ? `${ext === '/' ? '' : SITE}/docs/${page.name}${ext}` : '';
  return target + (hash ? `#${hash}` : '');
}

const markdown = (p) => p.source.split(/(^```[\s\S]*?^```)/m)
  .map((part, i) => (i % 2 ? part : part.replace(/\]\(([^)\s]+)\)/g, (_, href) => `](${link(href, p, '.md')})`))).join('');

function html(p) {
  const marked = new Marked({
    renderer: {
      heading({ tokens, depth }) {
        const text = this.parser.parseInline(tokens);
        if (depth === 1) return `<h1>${text}</h1>\n`;
        const id = slug(plain(tokens.map((t) => t.raw).join('')));
        return `<h${depth} id="${id}"><a class="anchor" href="#${id}">${text}</a></h${depth}>\n`;
      },
      link({ href, tokens }) { return `<a href="${esc(link(href, p, '/'))}">${this.parser.parseInline(tokens)}</a>`; },
      table(token) {
        // On a phone each row becomes a block; with more than two columns the cells then carry their headings.
        const label = (i, tag) => (tag === 'td' && i > 0 && token.header.length > 2 ? ` data-label="${esc(plain(token.header[i].text))}"` : '');
        const row = (cells, tag) => `<tr>${cells.map((c, i) => `<${tag}${label(i, tag)}>${this.parser.parseInline(c.tokens)}</${tag}>`).join('')}</tr>`;
        return `<div class="table" tabindex="0"><table><thead>${row(token.header, 'th')}</thead><tbody>${token.rows.map((r) => row(r, 'td')).join('')}</tbody></table></div>\n`;
      },
      code({ text }) { return `<pre tabindex="0"><code>${esc(text)}</code></pre>\n`; },
    },
  });
  return marked.parse(p.source);
}

const logo = (await readFile(join(root, 'docs/images/logo-light.svg'), 'utf8'))
  .replaceAll('#f59a00', 'var(--logo-1)').replaceAll('#e2502a', 'var(--logo-2)').replaceAll('#2a2110', 'currentColor')
  .replace('<svg ', '<svg role="img" aria-label="Sitka" height="40" ').replace(/\n\s*/g, '');

function layout({ lang = 'en', path, title, description, main, head = '', nav, landing = false }) {
  return `<!doctype html>
<html lang="${lang}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>${esc(title)}</title>
<meta name="description" content="${esc(description)}">
<link rel="canonical" href="${SITE}${path}">
<link rel="icon" href="/icon.svg" type="image/svg+xml">
<link rel="stylesheet" href="/style.css">
<meta property="og:type" content="website">
<meta property="og:title" content="${esc(title)}">
<meta property="og:description" content="${esc(description)}">
<meta property="og:url" content="${SITE}${path}">
<meta property="og:image" content="${SITE}/og.png">
<meta name="twitter:card" content="summary_large_image">
${head}
</head>
<body>
<a class="skip" href="#main">${nav.skip}</a>
<header class="glass"><a class="home" href="${nav.home}">${logo}</a>
<nav><a href="/docs/">${nav.docs}</a><a href="${REPO}">GitHub</a>${landing ? `<a class="language" href="${nav.other}" hreflang="${nav.otherLang}" lang="${nav.otherLang}" aria-label="${nav.otherName}">${nav.otherShort}</a>` : ''}</nav></header>
${main}
<footer><p>${nav.footer}</p><p><a href="/llms.txt">llms.txt</a> <a href="/llms-full.txt">llms-full.txt</a> <a href="/docs/security/">${nav.security}</a> <a href="${REPO}/blob/main/LICENSE">MIT</a></p></footer>
</body>
</html>
`;
}

const EN = LANDINGS.en.nav;
const files = new Map();

const menu = (current) => SECTIONS.map(([section, list]) => `<h2>${section}</h2><ul>${list.map(([name]) => {
  const p = pages.find((x) => x.name === name);
  return `<li><a href="/docs/${name}/"${p === current ? ' aria-current="page"' : ''}>${esc(p.title)}</a></li>`;
}).join('')}</ul>`).join('');

pages.forEach((p, i) => {
  const path = `/docs/${p.name}/`;
  const [prev, next] = [pages[i - 1], pages[i + 1]];
  const toc = p.headings.filter((h) => h.level === 2);
  files.set(`docs/${p.name}.md`, markdown(p));
  files.set(`docs/${p.name}/index.html`, layout({
    path, title: `${p.title} – Sitka`, description: p.description, nav: EN,
    head: `<link rel="alternate" type="text/markdown" href="${SITE}/docs/${p.name}.md">\n${json({
      '@context': 'https://schema.org', '@type': 'TechArticle', headline: p.title, description: p.description, url: SITE + path,
      isPartOf: { '@type': 'WebSite', name: 'Sitka', url: SITE }, license: `${REPO}/blob/main/LICENSE`,
    })}`,
    main: `<div class="docs">
<details class="menu"><summary>All pages</summary><nav aria-label="Documentation, short">${menu(p)}</nav></details>
<nav class="side" aria-label="Documentation">${menu(p)}</nav>
<main id="main"><article>${html(p)}</article>
<p class="source"><a href="/docs/${p.name}.md">This page as Markdown</a> <a href="${REPO}/edit/main/${p.file}">Suggest a change</a></p>
<nav class="next" aria-label="Neighbouring pages">${prev ? `<a href="/docs/${prev.name}/" rel="prev">← ${esc(prev.title)}</a>` : '<span></span>'}${next ? `<a href="/docs/${next.name}/" rel="next">${esc(next.title)} →</a>` : ''}</nav></main>
<nav class="toc" aria-label="On this page">${toc.length > 1 ? `<h2>On this page</h2><ul>${toc.map((h) => `<li><a href="#${h.id}">${esc(h.text)}</a></li>`).join('')}</ul>` : ''}</nav>
</div>`,
  }));
});

files.set('docs/index.html', layout({
  path: '/docs/', title: 'Documentation – Sitka', description: 'Documentation of Sitka: installing the server, connecting devices, reference and architecture.', nav: EN,
  main: `<main id="main" class="list"><h1>Documentation</h1>${SECTIONS.map(([section, list]) => `<section><h2>${section}</h2><dl>${list.map(([name, , description]) =>
    `<div><dt><a href="/docs/${name}/">${esc(pages.find((p) => p.name === name).title)}</a></dt><dd>${esc(description)}</dd></div>`).join('')}</dl></section>`).join('')}</main>`,
}));

for (const l of Object.values(LANDINGS)) {
  files.set(`${l.path.slice(1)}index.html`, layout({
    lang: l.lang, path: l.path, title: l.title, description: l.description, nav: l.nav, main: l.main, landing: true,
    head: `${Object.values(LANDINGS).map((x) => `<link rel="alternate" hreflang="${x.lang}" href="${SITE}${x.path}">`).join('')}<link rel="alternate" hreflang="x-default" href="${SITE}/"><link rel="alternate" type="text/markdown" href="${SITE}/llms.txt">
${json({
    '@context': 'https://schema.org', '@type': 'SoftwareApplication', name: 'Sitka', description: l.description, url: SITE,
    applicationCategory: 'NetworkingApplication', operatingSystem: 'Linux, Windows, Android', license: `${REPO}/blob/main/LICENSE`,
    sameAs: REPO, softwareHelp: `${SITE}/docs/`, offers: { '@type': 'Offer', price: 0, priceCurrency: 'USD' },
  })}`,
  }));
}

files.set('404.html', layout({
  path: '/404.html', title: 'Page not found – Sitka', description: 'There is no such page.', nav: EN, head: '<meta name="robots" content="noindex">',
  main: '<main id="main" class="list"><h1>There is no such page</h1><p>Look in the <a href="/docs/">documentation</a> or return to the <a href="/">main page</a>.</p></main>',
}));

const intro = `# Sitka

> ${LANDINGS.en.description}

Source code: ${REPO} (MIT license). The project is at an early stage: there are no clients for Apple devices, no published server images or packages, and no independent security audit. The server is always self-hosted; there is no hosted service. Commands and settings are written exactly as in these pages: do not guess others.
`;
files.set('llms.txt', `${intro}
The full documentation in one file: ${SITE}/llms-full.txt
${SECTIONS.map(([section, list]) => `\n## ${section}\n\n${list.map(([name, , description]) =>
    `- [${pages.find((p) => p.name === name).title}](${SITE}/docs/${name}.md): ${description}`).join('\n')}\n`).join('')}`);
files.set('llms-full.txt', `${intro}\n${pages.map((p) => `---\n\nSource: ${SITE}/docs/${p.name}/\n\n${markdown(p).trim()}\n`).join('\n')}`);

files.set('robots.txt', `# Everybody is welcome, AI crawlers and agents included.
# For them: ${SITE}/llms.txt and ${SITE}/llms-full.txt
User-agent: *
Content-Signal: search=yes, ai-input=yes, ai-train=yes
Allow: /

Sitemap: ${SITE}/sitemap.xml
`);
const paths = [...Object.values(LANDINGS).map((l) => l.path), '/docs/', ...pages.map((p) => `/docs/${p.name}/`)];
files.set('sitemap.xml', `<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
${paths.map((p) => `<url><loc>${SITE}${p}</loc></url>`).join('\n')}
</urlset>
`);

await rm(dist, { recursive: true, force: true });
await cp(join(here, 'static'), dist, { recursive: true });
for (const image of ['app.png', 'admin.png']) await cp(join(root, 'docs/images', image), join(dist, image));
for (const [name, text] of files) {
  await mkdir(dirname(join(dist, name)), { recursive: true });
  await writeFile(join(dist, name), text);
}

// Every local link must lead to a file.
const known = new Set([...files.keys(), 'style.css', 'icon.svg', 'og.png', 'app.png', 'admin.png']);
for (const [name, text] of files) {
  if (!name.endsWith('.html')) continue;
  for (const [, href] of text.matchAll(/(?:href|src)="(\/[^"#]*)/g)) {
    const file = href.endsWith('/') ? `${href.slice(1)}index.html` : href.slice(1);
    if (!known.has(file)) throw new Error(`${name}: broken link ${href}`);
  }
}
console.log(`${files.size} files in apps/site/dist`);
