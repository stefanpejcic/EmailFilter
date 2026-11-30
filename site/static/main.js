// SPDX-License-Identifier: MIT
// Shared by every page: the theme switch, the mobile menu, the docs search
// and the "is it on this list?" box of the domain list pages.
'use strict';

const root = document.documentElement;
const base = root.dataset.base || '/';

// theme: system, light or dark, kept in this browser only
{
  const buttons = document.querySelectorAll('.themes button');
  const setTheme = (value) => {
    root.dataset.theme = value;
    try {
      if (value === 'system') localStorage.removeItem('emailfilter_theme');
      else localStorage.setItem('emailfilter_theme', value);
    } catch {
      // private windows may refuse storage; the choice then lasts for this page
    }
    for (const b of buttons) b.setAttribute('aria-checked', String(b.dataset.value === value));
  };
  for (const b of buttons) b.addEventListener('click', () => setTheme(b.dataset.value));
  setTheme(root.dataset.theme || 'system');
}

// small screens fold the navigation into a menu
{
  const btn = document.querySelector('.menu-btn');
  const nav = document.getElementById('nav');
  if (btn && nav) {
    btn.addEventListener('click', () => {
      const open = nav.classList.toggle('open');
      btn.setAttribute('aria-expanded', String(open));
    });
  }
}

// copy buttons next to code: data-copy names the id of the <pre> to copy
for (const btn of document.querySelectorAll('[data-copy]')) {
  btn.addEventListener('click', async () => {
    const pre = document.getElementById(btn.dataset.copy);
    if (!pre) return;
    try {
      await navigator.clipboard.writeText(pre.textContent.trim());
      btn.textContent = 'Copied';
    } catch {
      btn.textContent = 'Press Ctrl+C';
      getSelection().selectAllChildren(pre);
    }
    setTimeout(() => { btn.textContent = 'Copy'; }, 1600);
  });
}

// docs search: loads docs/search.json the first time someone types
for (const box of document.querySelectorAll('[data-docs-search]')) {
  const input = box.querySelector('input');
  const results = box.querySelector('.docs-results');
  let index = null;
  const load = async () => {
    if (!index) index = fetch(`${base}docs/search.json`).then((r) => r.json());
    return index;
  };
  const show = async () => {
    const q = input.value.trim().toLowerCase();
    if (q.length < 2) {
      results.hidden = true;
      return;
    }
    const words = q.split(/\s+/);
    const hits = [];
    for (const page of await load()) {
      const hay = `${page.title} ${page.headings.map((h) => h.text).join(' ')} ${page.text}`.toLowerCase();
      if (!words.every((w) => hay.includes(w))) continue;
      const heading = page.headings.find((h) => words.every((w) => h.text.toLowerCase().includes(w)));
      const score = (page.title.toLowerCase().includes(q) ? 4 : 0) + (heading ? 2 : 0);
      hits.push({ page, heading, score });
    }
    hits.sort((a, b) => b.score - a.score);
    results.replaceChildren(
      ...(hits.length
        ? hits.slice(0, 8).map(({ page, heading }) => {
            const a = document.createElement('a');
            a.href = page.url + (heading ? `#${heading.id}` : '');
            a.textContent = heading ? heading.text : page.title;
            if (heading) {
              const small = document.createElement('small');
              small.textContent = page.title;
              a.append(small);
            }
            return a;
          })
        : [Object.assign(document.createElement('p'), { textContent: 'Nothing found.' })]),
    );
    results.hidden = false;
  };
  input.addEventListener('input', show);
  input.addEventListener('focus', load, { once: true });
  input.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') results.hidden = true;
    if (e.key === 'Enter') results.querySelector('a')?.click();
  });
  document.addEventListener('click', (e) => {
    if (!box.contains(e.target)) results.hidden = true;
  });
}

// domain list pages: is a domain, or one of its parents, on this list?
for (const form of document.querySelectorAll('[data-domain-search]')) {
  const input = form.querySelector('input');
  const answer = form.parentElement.querySelector('.domain-answer');
  let set = null;
  const load = () => {
    if (!set) set = fetch(form.dataset.list.replace(/^\//, base)).then((r) => r.text()).then((t) => new Set(t.split('\n').map((l) => l.trim().toLowerCase()).filter(Boolean)));
    return set;
  };
  input.addEventListener('focus', load, { once: true });
  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    let d = input.value.trim().toLowerCase().replace(/^.*@/, '').replace(/\.$/, '');
    if (!d) return;
    const list = await load();
    let hit = null;
    for (let x = d; x.includes('.'); x = x.slice(x.indexOf('.') + 1)) {
      if (list.has(x)) {
        hit = x;
        break;
      }
    }
    const name = document.querySelector('.tabs [aria-current="page"]')?.textContent.toLowerCase() || 'this';
    answer.className = `domain-answer ${hit ? 'yes' : 'no'}`;
    answer.replaceChildren(
      hit
        ? `${d} is on the ${name} list${hit !== d ? ` (as ${hit})` : ''}. `
        : `${d} is not on the ${name} list. `,
      Object.assign(document.createElement('a'), { href: `${base}domain/?name=${encodeURIComponent(d)}`, textContent: 'See its details' }),
    );
    answer.hidden = false;
  });
}
