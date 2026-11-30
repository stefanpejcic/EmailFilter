// SPDX-License-Identifier: MIT
// Bulk check: reads a pasted list or a CSV/TXT file, checks every address
// with EmailFilter compiled to WebAssembly, and offers the clean list for
// download. Nothing leaves the page but domain lookups.
'use strict';

(() => {
  const base = document.documentElement.dataset.base || '/';
  const $ = (s) => document.querySelector(s);
  const MAX = 1000;
  const PARALLEL = 6;
  const text = $('#bulk-text');
  const fileInput = $('#bulk-file');
  const drop = $('#bulk-drop');
  const start = $('#bulk-start');
  const count = $('#bulk-count');
  const rowsEl = $('#bulk-rows');
  const errorEl = $('#bulk-error');
  let ef = null;
  let results = [];
  let filter = 'all';
  let running = false;

  // addresses anywhere in the text: one per line, or the cells of a CSV
  const EMAIL = /[^\s,;"'<>()[\]]+@[^\s,;"'<>()[\]]+/g;
  function parse(src) {
    const seen = new Set();
    const out = [];
    for (const m of src.match(EMAIL) || []) {
      const e = m.replace(/^mailto:/i, '').replace(/[.]+$/, '');
      const key = e.toLowerCase();
      if (!seen.has(key)) {
        seen.add(key);
        out.push(e);
      }
    }
    return out;
  }

  function refreshCount() {
    const n = parse(text.value).length;
    count.textContent = n === 0 ? 'No addresses yet' : n > MAX ? `${n.toLocaleString('en')} addresses: the first ${MAX.toLocaleString('en')} will be checked` : `${n.toLocaleString('en')} address${n === 1 ? '' : 'es'}`;
    start.disabled = !ef || n === 0;
  }

  async function readFile(file) {
    if (!file) return;
    if (file.size > 20 * 1024 * 1024) {
      showError('That file is larger than 20 MB.');
      return;
    }
    text.value = await file.text();
    refreshCount();
  }

  function showError(msg) {
    errorEl.textContent = msg;
    errorEl.hidden = !msg;
  }

  async function load() {
    const go = new Go();
    const wasm = `${base}emailfilter.wasm`;
    let instance;
    try {
      ({ instance } = await WebAssembly.instantiateStreaming(fetch(wasm), go.importObject));
    } catch {
      ({ instance } = await WebAssembly.instantiate(await (await fetch(wasm)).arrayBuffer(), go.importObject));
    }
    go.run(instance);
    const names = { disposable: 'disposable_domains.txt', blacklist: 'blacklisted_domains.txt', whitelist: 'whitelisted_domains.txt', spam_keywords: 'spam_keywords.txt' };
    const [rdap, ...lists] = await Promise.all([
      fetch(`${base}rdap-dns.json`).then((r) => (r.ok ? r.json() : { services: [] })),
      ...Object.values(names).map((f) => fetch(`${base}lists/${f}`).then((r) => r.text())),
    ]);
    ef = globalThis.emailfilter;
    await ef.init({ lists: Object.fromEntries(Object.keys(names).map((n, i) => [n, lists[i]])), rdap });
    start.textContent = 'Check the list';
    refreshCount();
  }

  // the main reason for a verdict, in a few words
  function reason(r) {
    if (r.invalid) return r.invalid;
    if (r.blacklisted) return 'Blacklisted domain';
    if (r.disposable) return 'Disposable email domain';
    if (!r.mx_exists && !(r.skipped || []).includes('mx')) return 'No mail servers';
    const bad = [];
    if (r.new_domain) bad.push(`a new domain (${r.domain_age_in_days} days old)`);
    if (r.gibberish) bad.push('a gibberish name');
    if (r.spam_keywords) bad.push('a spam word in the name');
    if (r.reputation_penalty) bad.push('spam reports');
    const list = bad.join(' and ');
    if (r.verdict === 'accepted') {
      if (list) return `Accepted despite ${list}`;
      return r.domain_age_in_days != null ? `Has mail servers, domain ${Math.max(1, Math.floor(r.domain_age_in_days / 365))}+ years old` : 'Has mail servers';
    }
    return list ? list.replace(/^an? /, '').replace(/^./, (c) => c.toUpperCase()) : 'Score below 60';
  }

  function category(r) {
    if (r.invalid) return 'invalid';
    if (r.disposable) return 'disposable';
    if (!r.mx_exists && !(r.skipped || []).includes('mx')) return 'nomail';
    return '';
  }

  function matches(r) {
    if (filter === 'all') return true;
    if (filter === 'accepted' || filter === 'rejected') return r.verdict === filter;
    return category(r) === filter;
  }

  function cell(tag, content, cls) {
    const el = document.createElement(tag);
    if (cls) el.className = cls;
    el.textContent = content;
    return el;
  }

  function render() {
    const shown = results.filter(matches);
    const frag = document.createDocumentFragment();
    for (const r of shown.slice(0, 500)) {
      const tr = document.createElement('tr');
      tr.append(cell('td', r.email, 'addr'));
      const v = document.createElement('td');
      v.append(cell('span', r.invalid ? 'invalid' : r.verdict, `pill ${r.verdict === 'accepted' ? 'ok' : 'bad'}`));
      tr.append(v, cell('td', r.invalid ? '–' : String(r.score), 'num'), cell('td', r.why, 'why'));
      frag.append(tr);
    }
    rowsEl.replaceChildren(frag);
    const more = shown.length > 500 ? `, showing the first 500 (download for all)` : '';
    $('#bulk-showing').textContent = `${shown.length.toLocaleString('en')} ${filter === 'all' ? 'addresses' : filter === 'nomail' ? 'without mail servers' : filter}${more}`;
    for (const b of document.querySelectorAll('.sum')) b.setAttribute('aria-pressed', String(b.dataset.filter === filter));
  }

  function updateCounts() {
    const c = { all: results.length, accepted: 0, rejected: 0, disposable: 0, nomail: 0, invalid: 0 };
    for (const r of results) {
      c[r.verdict === 'accepted' ? 'accepted' : 'rejected']++;
      const k = category(r);
      if (k) c[k]++;
    }
    for (const [k, v] of Object.entries(c)) $(`[data-count="${k}"]`).textContent = v.toLocaleString('en');
  }

  async function run() {
    if (!ef || running) return;
    const list = parse(text.value).slice(0, MAX);
    if (!list.length) return;
    running = true;
    showError('');
    results = [];
    filter = 'all';
    $('#bulk-input').hidden = true;
    $('#bulk-run').hidden = false;
    for (const b of document.querySelectorAll('[data-download]')) b.disabled = true;
    $('#bulk-status').textContent = 'Checking…';
    let done = 0;
    let next = 0;
    let lastPaint = 0;
    const progress = () => {
      const pct = Math.round((done / list.length) * 100);
      $('#bulk-pct').textContent = `${done.toLocaleString('en')} of ${list.length.toLocaleString('en')} · ${pct}%`;
      $('#bulk-bar').style.width = `${pct}%`;
      const now = performance.now();
      if (now - lastPaint > 250 || done === list.length) {
        lastPaint = now;
        updateCounts();
        render();
      }
    };
    const worker = async () => {
      while (next < list.length) {
        const email = list[next++];
        let r;
        try {
          r = await ef.check(email);
        } catch (err) {
          r = { email, verdict: 'rejected', score: 0, invalid: String(err.message || err).replace(/^invalid email address: /, 'Invalid: ') };
        }
        r.input = email;
        r.why = reason(r);
        results.push(r);
        done++;
        progress();
      }
    };
    progress();
    await Promise.all(Array.from({ length: Math.min(PARALLEL, list.length) }, worker));
    // keep the input order in the table and the files
    const order = new Map(list.map((e, i) => [e, i]));
    results.sort((a, b) => order.get(a.input) - order.get(b.input));
    $('#bulk-status').textContent = 'Done';
    updateCounts();
    render();
    for (const b of document.querySelectorAll('[data-download]')) b.disabled = false;
    running = false;
  }

  function csvCell(v) {
    const s = String(v ?? '');
    return /[",\n]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s;
  }

  function download(kind) {
    let rows;
    let name;
    if (kind === 'all') {
      rows = [['email', 'verdict', 'score', 'reason'], ...results.map((r) => [r.email, r.invalid ? 'invalid' : r.verdict, r.invalid ? '' : r.score, r.why])];
      name = 'emailfilter-results.csv';
    } else {
      rows = [['email'], ...results.filter((r) => r.verdict === kind).map((r) => [r.email])];
      name = `emailfilter-${kind}.csv`;
    }
    const blob = new Blob([rows.map((r) => r.map(csvCell).join(',')).join('\n') + '\n'], { type: 'text/csv' });
    const a = Object.assign(document.createElement('a'), { href: URL.createObjectURL(blob), download: name });
    a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 1000);
  }

  text.addEventListener('input', refreshCount);
  fileInput.addEventListener('change', () => readFile(fileInput.files[0]));
  for (const ev of ['dragenter', 'dragover']) drop.addEventListener(ev, (e) => { e.preventDefault(); drop.classList.add('over'); });
  for (const ev of ['dragleave', 'drop']) drop.addEventListener(ev, () => drop.classList.remove('over'));
  drop.addEventListener('drop', (e) => {
    e.preventDefault();
    readFile(e.dataTransfer.files[0]);
  });
  start.addEventListener('click', run);
  $('#bulk-again').addEventListener('click', () => {
    if (running) return;
    $('#bulk-run').hidden = true;
    $('#bulk-input').hidden = false;
    text.focus();
  });
  for (const b of document.querySelectorAll('.sum')) b.addEventListener('click', () => { filter = b.dataset.filter; render(); });
  for (const b of document.querySelectorAll('[data-download]')) b.addEventListener('click', () => download(b.dataset.download));

  load().catch((err) => {
    start.textContent = 'Unavailable';
    showError(`The checker could not start in this browser: ${err.message || err}`);
  });
})();
