// SPDX-License-Identifier: MIT
// The README screenshots, taken from a locally served site build:
//
//   SITE_URL=http://localhost:8080/ ./scripts/build-site.sh
//   python3 -m http.server -d _site 8080 &
//   SITE=http://localhost:8080 node scripts/screenshots.cjs
//
// It needs Playwright with Chromium; point NODE_PATH at a node_modules
// folder that has it if it is not installed here.
'use strict';

const { chromium } = require('playwright');
const fs = require('node:fs');
const path = require('node:path');

const site = (process.env.SITE || 'http://localhost:8080').replace(/\/$/, '');
const out = path.join(__dirname, '..', 'assets', 'screenshots');
fs.mkdirSync(out, { recursive: true });

const LIST = `name,email,plan
Anna,anna.kovac@gmail.com,pro
Test,test@mailinator.com,free
Bad,john..doe@gmail.com,free
Gone,someone@nonexistent-domain-zz9k2.com,free
Yop,x@yopmail.com,free
Debian,postmaster@debian.org,pro
Lottery,lottery.winner@yahoo.com,free
Jane,jane@proton.me,pro`;

(async () => {
  const browser = await chromium.launch();
  const shot = async (name, theme, run, clip) => {
    const ctx = await browser.newContext({ viewport: { width: 1280, height: 860 }, deviceScaleFactor: 2, colorScheme: theme });
    const page = await ctx.newPage();
    await run(page);
    await page.mouse.move(0, 0);
    await page.waitForTimeout(400);
    const area = clip && (await clip(page));
    await page.screenshot({ path: path.join(out, `${name}.png`), clip: area, fullPage: Boolean(area) });
    console.log(`saved assets/screenshots/${name}.png`);
    await ctx.close();
  };
  const check = (email) => async (page) => {
    await page.goto(`${site}/`);
    await page.waitForSelector('#check-btn:not([disabled])', { timeout: 60000 });
    await page.fill('#email', email);
    await page.click('#check-btn');
    await page.waitForFunction((e) => document.querySelector('.result:not([hidden]) .addr')?.textContent === e && document.querySelector('#check-btn').textContent === 'Check', email, { timeout: 30000 });
  };
  // the hero with its result, without the header
  const hero = async (page) => {
    const r = await page.$eval('.hero', (el) => { const b = el.getBoundingClientRect(); return { y: b.top + scrollY, h: b.height }; });
    return { x: 0, y: r.y, width: 1280, height: Math.min(r.h, 760) };
  };

  await shot('demo-light', 'light', check('john.smith@gmail.com'), hero);
  await shot('demo-dark', 'dark', check('test@mailinator.com'), hero);
  await shot('bulk', 'light', async (page) => {
    await page.goto(`${site}/bulk/`);
    await page.waitForFunction(() => document.querySelector('#bulk-start').textContent === 'Check the list', null, { timeout: 60000 });
    await page.fill('#bulk-text', LIST);
    await page.dispatchEvent('#bulk-text', 'input');
    await page.click('#bulk-start');
    await page.waitForFunction(() => document.querySelector('#bulk-status').textContent === 'Done', null, { timeout: 120000 });
  }, async (page) => {
    const top = await page.$eval('.bulk', (el) => el.getBoundingClientRect().top + scrollY);
    const bottom = await page.$eval('.bulk-table', (el) => el.getBoundingClientRect().bottom + scrollY);
    return { x: 0, y: top + 24, width: 1280, height: bottom - top + 8 };
  });
  await shot('features', 'light', async (page) => {
    await page.goto(`${site}/`);
    // the sticky header would sit on top of the cards in a page-long picture
    await page.addStyleTag({ content: '.top { display: none !important; }' });
  }, async (page) => {
    const r = await page.$eval('#features .b-cards', (el) => { const b = el.getBoundingClientRect(); return { y: b.top + scrollY, h: b.height }; });
    return { x: 0, y: r.y - 24, width: 1280, height: r.h + 48 };
  });
  await browser.close();
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
