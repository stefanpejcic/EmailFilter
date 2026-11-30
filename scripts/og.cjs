// SPDX-License-Identifier: MIT
// Draws the 1200x630 social previews into site/og: og.png for the home
// page and one per page, with its own title, read from a fresh site build.
// Run it again after adding or renaming pages, and commit the images.
//
//   ./scripts/build-site.sh /tmp/site && node scripts/og.cjs /tmp/site
//
// It needs Playwright with Chromium; point NODE_PATH at a node_modules
// folder that has it if it is not installed here.
'use strict';

const { chromium } = require('playwright');
const { execFileSync } = require('node:child_process');
const fs = require('node:fs');
const path = require('node:path');

const repo = path.join(__dirname, '..');
const built = path.resolve(process.argv[2] || path.join(repo, '_site'));
const out = path.join(repo, 'site', 'og');
if (!fs.existsSync(path.join(built, 'index.html'))) {
  console.error(`no built site in ${built}; run ./scripts/build-site.sh first`);
  process.exit(2);
}
fs.mkdirSync(out, { recursive: true });

const data = (file, type) => `data:${type};base64,${fs.readFileSync(path.join(repo, file)).toString('base64')}`;
const font = data('scripts/og-assets/inter-latin-wght-normal.woff2', 'font/woff2');
const logo = data('site/static/favicon.svg', 'image/svg+xml');
const esc = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;');
const unesc = (s) => s.replace(/&amp;/g, '&').replace(/&quot;/g, '"').replace(/&#39;/g, "'").replace(/&#34;/g, '"').replace(/&lt;/g, '<').replace(/&gt;/g, '>');
let version = '';
try {
  version = execFileSync('git', ['describe', '--tags', '--abbrev=0', '--match', 'v*'], { cwd: repo, encoding: 'utf8' }).trim();
} catch {
  // no tags yet
}

const base = `
@font-face { font-family: Inter; font-weight: 100 900; src: url(${font}) format('woff2'); }
* { box-sizing: border-box; margin: 0; }
body { width: 1200px; height: 630px; overflow: hidden; position: relative; font-family: Inter, sans-serif; color: #16201c; -webkit-font-smoothing: antialiased;
  background: #fff radial-gradient(circle at 92% 110%, #e3f3ed 0, transparent 46%); }
.band { position: absolute; inset: 0 0 auto; height: 8px; background: linear-gradient(135deg, #00add8 0 20%, #34d399 20% 40%, #a78bfa 40% 60%, #f97316 60% 80%, #facc15 80% 100%); }
.brand { display: flex; align-items: center; gap: 14px; font-size: 30px; font-weight: 600; letter-spacing: -0.02em; }
.brand img { width: 52px; height: 52px; }
.brand span { color: #8a9692; font-weight: 500; }
.pill { padding: 9px 18px; border-radius: 999px; font-size: 19px; font-weight: 500; background: #eef2f0; }
.pill.dark { background: #0b6e55; color: #fff; }`;

// every page but the home page, which has the main image
const pages = [];
(function walk(dir) {
  for (const f of fs.readdirSync(dir)) {
    const p = path.join(dir, f);
    if (fs.statSync(p).isDirectory()) walk(p);
    else if (f === 'index.html') pages.push(p);
  }
})(built);
const todo = [];
for (const f of pages) {
  const url = '/' + path.relative(built, f).split(path.sep).join('/').replace(/index\.html$/, '');
  // the pages of a domain list share the list's image
  if (url === '/' || /\/page\/\d+\/$/.test(url)) continue;
  const html = fs.readFileSync(f, 'utf8');
  const title = unesc(/<title>(.*?) · EmailFilter<\/title>/.exec(html)?.[1] ?? '');
  if (!title) continue;
  // a version number would be out of date after the next release
  const description = unesc(/<meta name="description" content="([^"]*)"/.exec(html)?.[1] ?? '').replace(/ \d+\.\d+\.\d+/g, '');
  const name = url.replace(/^\/|\/$/g, '').replace(/\//g, '-');
  const section = url.startsWith('/docs/') ? 'Documentation' : url.startsWith('/alternatives/') ? 'Compare' : '';
  todo.push({ name, title, description, section });
}

(async () => {
  const browser = await chromium.launch();
  const page = await browser.newPage({ viewport: { width: 1200, height: 630 } });
  const shoot = async (html, file) => {
    await page.setContent(`<!doctype html><html><head><meta charset="utf-8"><style>${base}</style></head><body>${html}</body></html>`, { waitUntil: 'load' });
    await page.evaluate(() => document.fonts.ready);
    await page.screenshot({ path: path.join(out, file) });
    console.log(`saved site/og/${file}`);
  };

  // the home page: the promise on the left, a result on the right
  await shoot(`<style>
.copy { position: absolute; left: 72px; top: 72px; width: 560px; }
h1 { margin-top: 46px; font-size: 60px; line-height: 1.03; font-weight: 650; letter-spacing: -0.04em; }
p { margin-top: 24px; font-size: 24px; line-height: 1.45; color: #5b6863; }
.pills { position: absolute; left: 72px; bottom: 64px; display: flex; gap: 10px; }
.card { position: absolute; left: 690px; width: 440px; padding: 22px 24px; border-radius: 18px; background: #fff; border: 1px solid #dbe2df; box-shadow: 0 24px 60px rgb(0 0 0 / .12); }
.c1 { top: 96px; transform: rotate(3deg); }
.c2 { top: 300px; left: 660px; transform: rotate(-2deg); }
.head { display: flex; align-items: center; gap: 18px; }
.ring { width: 70px; height: 70px; border-radius: 50%; display: grid; place-items: center; font-size: 26px; font-weight: 700; border: 7px solid; flex: none; }
.bad { color: #b42318; border-color: #b42318; }
.ok { color: #0b6e55; border-color: #0b6e55; }
.addr { font-size: 23px; font-weight: 600; }
.tag { display: inline-block; margin-top: 6px; padding: 3px 12px; border-radius: 999px; font-size: 15px; font-weight: 700; letter-spacing: .05em; }
.tag.bad { background: #fdecea; } .tag.ok { background: #e3f3ed; }
.rows { margin-top: 16px; display: grid; gap: 8px; font-size: 18px; color: #5b6863; }
.rows b { color: #16201c; font-weight: 600; }
</style>
<div class="band"></div>
<div class="copy">
  <div class="brand"><img src="${logo}">EmailFilter</div>
  <h1>Is this email address real?</h1>
  <p>Self-hosted, open-source email validation API. Disposable, fake and dead addresses out, in one 5&nbsp;MB container.</p>
</div>
<div class="pills"><span class="pill dark">Free and open source</span><span class="pill">Try it in your browser</span>${version ? `<span class="pill">${version}</span>` : ''}</div>
<div class="card c1"><div class="head"><div class="ring bad">0</div><div><div class="addr">test@mailinator.com</div><span class="tag bad">REJECTED</span></div></div>
  <div class="rows"><span>✕ <b>Disposable email domain</b></span><span>– Mail servers not needed</span></div></div>
<div class="card c2"><div class="head"><div class="ring ok">90</div><div><div class="addr">anna@gmail.com</div><span class="tag ok">ACCEPTED</span></div></div>
  <div class="rows"><span>✓ <b>Has mail servers</b></span><span>✓ <b>Mailbox exists</b>, domain 31 years old</span></div></div>`, 'og.png');

  for (const p of todo) {
    const long = p.title.length > 26;
    await shoot(`<style>
.brand { position: absolute; left: 72px; top: 72px; }
.site { position: absolute; right: 72px; top: 80px; }
h1 { position: absolute; left: 72px; right: 72px; top: 210px; font-size: ${long ? 64 : 80}px; line-height: 1.04; font-weight: 650; letter-spacing: -0.04em; }
p { position: absolute; left: 72px; right: 160px; top: ${long ? 380 : 330}px; font-size: 29px; line-height: 1.42; color: #5b6863;
  display: -webkit-box; -webkit-line-clamp: 3; -webkit-box-orient: vertical; overflow: hidden; }
</style>
<div class="band"></div>
<div class="brand"><img src="${logo}">EmailFilter${p.section ? ` <span>· ${p.section}</span>` : ''}</div>
<div class="site pill dark">Self-hosted email validation</div>
<h1>${esc(p.title)}</h1>
<p>${esc(p.description)}</p>`, `${p.name}.png`);
  }
  await browser.close();
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
