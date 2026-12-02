// SPDX-License-Identifier: MIT
// Browser demo: loads EmailFilter compiled to WebAssembly and shows a check
// the way the API scores it. Everything runs in this tab.
'use strict';

(() => {
  const $ = (sel) => document.querySelector(sel);
  const form = $('#check-form');
  const input = $('#email');
  const button = $('#check-btn');
  const result = $('#result');
  const loadError = $('#load-error');
  let ef = null;
  let lastEmail = '';
  let busy = false;

  const LISTS = {
    disposable: 'lists/disposable_domains.txt',
    blacklist: 'lists/blacklisted_domains.txt',
    whitelist: 'lists/whitelisted_domains.txt',
    spam_keywords: 'lists/spam_keywords.txt',
  };

  // el('li', {class: 'x'}, 'text', child) builds elements without innerHTML,
  // as addresses and MX hosts come from outside.
  function el(tag, attrs, ...children) {
    const node = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs || {})) {
      if (k === 'class') node.className = v;
      else if (k.startsWith('on')) node.addEventListener(k.slice(2), v);
      else node.setAttribute(k, v);
    }
    for (const c of children.flat()) {
      if (c != null && c !== false) node.append(c instanceof Node ? c : String(c));
    }
    return node;
  }

  async function text(url) {
    const r = await fetch(url);
    if (!r.ok) throw new Error(`${url}: HTTP ${r.status}`);
    return r.text();
  }

  async function load() {
    const go = new Go();
    const wasm = fetch('emailfilter.wasm');
    const instance = WebAssembly.instantiateStreaming
      ? (await WebAssembly.instantiateStreaming(wasm, go.importObject).catch(async () =>
          WebAssembly.instantiate(await (await fetch('emailfilter.wasm')).arrayBuffer(), go.importObject))).instance
      : (await WebAssembly.instantiate(await (await wasm).arrayBuffer(), go.importObject)).instance;
    go.run(instance);

    const names = Object.keys(LISTS);
    const [rdap, ...lists] = await Promise.all([
      fetch('rdap-dns.json').then((r) => (r.ok ? r.json() : { services: [] })),
      ...names.map((n) => text(LISTS[n])),
    ]);
    ef = globalThis.emailfilter;
    const info = await ef.init({ lists: Object.fromEntries(names.map((n, i) => [n, lists[i]])), rdap });
    for (const node of document.querySelectorAll('[data-count]')) {
      node.textContent = info.disposable_domains.toLocaleString('en');
    }
    button.disabled = false;
    button.textContent = 'Check';
    renderWeights();
    renderLists();
    if (input.value.trim()) check(input.value);
  }

  function plural(n, word) {
    return `${n.toLocaleString('en')} ${word}${n === 1 ? '' : 's'}`;
  }

  function age(days) {
    if (days == null) return null;
    if (days < 60) return plural(days, 'day');
    if (days < 730) return plural(Math.floor(days / 30), 'month');
    return plural(Math.floor(days / 365), 'year');
  }

  // rows explains the result line by line with the points each check added.
  function rows(r, w) {
    const tld = r.domain.slice(r.domain.lastIndexOf('.') + 1);
    const pts = (on, key) => (on ? w[key] : 0);
    const skipped = new Set(r.skipped || []);
    const notNeeded = 'Not needed: the address is rejected whatever this check says';
    return [
      { state: 'good', name: 'Valid syntax', detail: r.email, points: null },
      r.disposable
        ? { state: 'bad', name: 'Disposable email domain', detail: `${r.domain} is a throwaway email provider`, points: w.disposable }
        : { state: 'good', name: 'Not a disposable domain', detail: 'Not on the list of disposable email providers', points: 0 },
      r.whitelisted && { state: 'good', name: 'Whitelisted', detail: 'You whitelisted this domain', points: w.whitelisted },
      r.blacklisted && { state: 'bad', name: 'Blacklisted', detail: 'You blacklisted this domain', points: w.blacklisted },
      skipped.has('mx')
        ? { state: 'off', name: 'Mail servers not checked', detail: notNeeded, points: null }
        : r.mx_exists
        ? { state: 'good', name: 'Has mail servers', detail: r.mx_records.slice(0, 3).join(', ') + (r.mx_records.length > 3 ? ` and ${r.mx_records.length - 3} more` : ''), points: w.mx_exists }
        : { state: 'bad', name: 'No mail servers', detail: 'The domain cannot receive email (no MX records)', points: 0 },
      { state: 'off', name: 'Mailbox exists (SMTP)', detail: 'Needs a server: browsers cannot open SMTP connections. Self-host for this check.', points: null },
      skipped.has('domain_age')
        ? { state: 'off', name: 'Domain age not checked', detail: notNeeded, points: null }
        : r.domain_age_in_days == null
        ? { state: 'off', name: 'Domain age unknown', detail: `The .${tld} registry has no RDAP the browser can reach; a server also asks WHOIS`, points: 0 }
        : r.new_domain
          ? { state: 'bad', name: 'Newly registered domain', detail: `Registered ${age(r.domain_age_in_days)} ago`, points: w.new_domain }
          : { state: 'good', name: 'Established domain', detail: `Registered ${age(r.domain_age_in_days)} ago`, points: 0 },
      { state: r.gibberish ? 'bad' : 'good', name: r.gibberish ? 'Looks like gibberish' : 'Not gibberish', detail: r.gibberish ? 'Five or more consonants in a row' : 'The name before the @ looks human', points: pts(r.gibberish, 'gibberish') },
      { state: r.spam_keywords ? 'bad' : 'good', name: r.spam_keywords ? 'Spam keyword' : 'No spam keywords', detail: r.spam_keywords ? 'The name before the @ contains a word from the spam list' : 'No words from the spam list', points: pts(r.spam_keywords, 'spam_keywords') },
      r.reputation_penalty
        ? { state: 'bad', name: 'Reported as spam', detail: 'Spam reports in this tab lowered the domain\'s reputation', points: r.reputation_penalty }
        : { state: 'good', name: 'No spam reports', detail: 'Reputation is clean', points: 0 },
    ].filter(Boolean);
  }

  function pointsCell(p) {
    if (p == null) return el('span', { class: 'points' }, '');
    if (p === 0) return el('span', { class: 'points' }, '0');
    return el('span', { class: `points ${p > 0 ? 'plus' : 'minus'}` }, p > 0 ? `+${p}` : `−${-p}`);
  }

  async function render(r) {
    const w = await ef.scores();
    const marks = { good: '✓', bad: '✕', off: '–' };
    const json = el('pre', { class: 'result-json', hidden: '' }, el('code', {}, JSON.stringify(r, null, 2)));
    const list = el('ul', { class: 'checks' }, rows(r, w).map((row) =>
      el('li', {},
        el('span', { class: `mark ${row.state}`, 'aria-hidden': 'true' }, marks[row.state]),
        el('div', {}, el('div', { class: 'check-name' }, row.name), el('div', { class: 'check-detail' }, row.detail)),
        pointsCell(row.points))));
    const score = el('div', { class: 'score', role: 'img', 'aria-label': `Score ${r.score} of 100` }, el('span', {}, r.score));
    score.style.setProperty('--p', r.score);
    score.style.setProperty('--c', r.verdict === 'accepted' ? 'var(--ok)' : 'var(--bad)');

    result.replaceChildren(
      el('div', { class: 'result-head' },
        score,
        el('div', { class: 'result-title' },
          el('div', { class: 'addr' }, r.email),
          el('span', { class: `verdict ${r.verdict}` }, r.verdict),
          el('div', { class: 'check-detail' }, `Base score ${w.base}, accepted from 60`))),
      list,
      json,
      el('div', { class: 'result-foot' },
        el('button', { type: 'button', class: 'btn btn-ghost btn-small', onclick: (e) => {
          // the API response takes the place of the list of checks, under the score,
          // at the same height, so the buttons below stay where they are
          if (json.hidden) json.style.blockSize = `${list.offsetHeight}px`;
          json.hidden = !json.hidden;
          list.hidden = !json.hidden;
          e.currentTarget.textContent = json.hidden ? 'Show API response' : 'Hide API response';
        } }, 'Show API response'),
        el('button', { type: 'button', class: 'btn btn-ghost btn-small', onclick: async () => {
          await ef.reportSpam(r.email);
          check(r.email);
        } }, 'Report as spam')));
    result.hidden = false;
  }

  async function check(email) {
    if (!ef || busy) return;
    email = email.trim();
    if (!email) return;
    busy = true;
    button.disabled = true;
    button.textContent = 'Checking…';
    try {
      const r = await ef.check(email);
      lastEmail = email;
      await render(r);
    } catch (err) {
      result.replaceChildren(el('div', { class: 'result-head' },
        el('div', { class: 'score', role: 'img', 'aria-label': 'Score 0 of 100', style: '--p:0' }, el('span', {}, '0')),
        el('div', { class: 'result-title' },
          el('div', { class: 'addr' }, email),
          el('span', { class: 'verdict rejected' }, 'invalid'),
          el('div', { class: 'check-detail' }, String(err.message || err).replace(/^invalid email address: /, 'Not a valid address: ')))));
      result.hidden = false;
    } finally {
      busy = false;
      button.disabled = false;
      button.textContent = 'Check';
    }
  }

  async function renderWeights() {
    const w = await ef.scores();
    const box = $('#weights');
    box.replaceChildren(...Object.keys(w).flatMap((k) => [
      el('label', { for: `w-${k}` }, k),
      el('input', { id: `w-${k}`, name: k, type: 'number', step: '1', value: String(w[k]) }),
    ]));
  }

  $('#weights').addEventListener('change', async (e) => {
    const n = Number.parseInt(e.target.value, 10);
    if (Number.isNaN(n)) return;
    await ef.setScores({ ...(await ef.scores()), [e.target.name]: n });
    if (lastEmail) check(lastEmail);
  });

  $('#weights-reset').addEventListener('click', async () => {
    await ef.resetScores();
    await renderWeights();
    if (lastEmail) check(lastEmail);
  });

  async function renderLists() {
    const items = [];
    for (const name of ['whitelist', 'blacklist']) {
      for (const d of await ef.list(name)) {
        items.push(el('li', {},
          el('span', {}, el('span', { class: `tag ${name}` }, name), d),
          el('button', { type: 'button', class: 'link-btn', onclick: async () => {
            await ef.remove(name, d);
            await renderLists();
            if (lastEmail) check(lastEmail);
          } }, 'Remove')));
      }
    }
    $('#list-items').replaceChildren(...items);
  }

  $('#list-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    const field = $('#list-domain');
    const name = e.submitter ? e.submitter.value : 'blacklist';
    try {
      await ef.add(name, field.value);
      field.value = '';
      await renderLists();
      if (lastEmail) check(lastEmail);
    } catch (err) {
      field.setCustomValidity(String(err.message || err));
      field.reportValidity();
      field.addEventListener('input', () => field.setCustomValidity(''), { once: true });
    }
  });

  form.addEventListener('submit', (e) => {
    e.preventDefault();
    check(input.value);
  });

  for (const chip of document.querySelectorAll('.chip')) {
    chip.addEventListener('click', () => {
      input.value = chip.dataset.email;
      check(chip.dataset.email);
    });
  }

  load().catch((err) => {
    button.textContent = 'Unavailable';
    loadError.textContent = `The demo could not start in this browser: ${err.message || err}`;
    loadError.hidden = false;
  });
})();
