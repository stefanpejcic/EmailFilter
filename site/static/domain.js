// SPDX-License-Identifier: MIT
// The domain page: whether a domain is disposable or a free provider, and
// its DNS records, looked up in the browser. /domain/?name=example.com
'use strict';

(() => {
  const base = document.documentElement.dataset.base || '/';
  const form = document.getElementById('domain-form');
  const input = document.getElementById('domain-name');
  const out = document.getElementById('domain-result');
  const lists = {};

  const loadList = (name) => {
    lists[name] ??= fetch(`${base}lists/${name}_domains.txt`)
      .then((r) => r.text())
      .then((t) => new Set(t.split('\n').map((l) => l.trim().toLowerCase()).filter(Boolean)));
    return lists[name];
  };

  const onList = (set, d) => {
    for (let x = d; x.includes('.'); x = x.slice(x.indexOf('.') + 1)) if (set.has(x)) return x;
    return null;
  };

  async function dns(name, type) {
    try {
      const r = await fetch(`https://cloudflare-dns.com/dns-query?name=${encodeURIComponent(name)}&type=${type}`, { headers: { Accept: 'application/dns-json' } });
      const j = await r.json();
      const code = { A: 1, NS: 2, MX: 15, AAAA: 28 }[type];
      return (j.Answer || []).filter((a) => a.type === code).map((a) => a.data.replace(/\.$/, ''));
    } catch {
      return null;
    }
  }

  const el = (tag, text, cls) => Object.assign(document.createElement(tag), cls ? { className: cls } : {}, text != null ? { textContent: text } : {});

  async function check(raw) {
    const d = raw.trim().toLowerCase().replace(/^.*@/, '').replace(/\.$/, '');
    if (!/^([a-z0-9-]+\.)+[a-z0-9-]+$/.test(d) && !/[^\x00-\x7f]/.test(d)) {
      out.replaceChildren(el('p', `"${raw}" is not a domain name.`, 'verdict-line'));
      out.hidden = false;
      return;
    }
    history.replaceState(null, '', `?name=${encodeURIComponent(d)}`);
    document.title = `${d}: disposable or not? · EmailFilter`;
    document.getElementById('domain-title').textContent = d;
    out.replaceChildren(el('p', `Looking up ${d}…`, 'verdict-line'));
    out.hidden = false;

    const [disposable, generic, mx, a, ns] = await Promise.all([
      loadList('disposable'), loadList('generic'), dns(d, 'MX'), dns(d, 'A'), dns(d, 'NS'),
    ]);
    const dHit = onList(disposable, d);
    const gHit = onList(generic, d);
    let verdict;
    let lede;
    if (dHit) {
      verdict = `${d} is a disposable email domain`;
      lede = 'A temporary or throwaway email service. EmailFilter rejects addresses on it.';
    } else if (gHit) {
      verdict = `${d} is a generic email domain`;
      lede = 'A large free email provider. Addresses on it are long-lived personal mailboxes.';
    } else {
      verdict = `${d} is not on the disposable or generic lists`;
      lede = 'Probably a company or personal domain. EmailFilter still checks its mail servers, mailbox and age.';
    }
    document.getElementById('domain-lede').textContent = lede;
    const line = el('p', verdict, `verdict-line ${dHit ? 'bad' : ''}`);
    const dl = document.createElement('dl');
    const row = (k, v) => dl.append(el('dt', k), el('dd', v));
    if (dHit && dHit !== d) row('Listed as', dHit);
    row('Mail servers', mx === null ? 'lookup failed' : mx.length ? mx.map((m) => m.replace(/^\d+ /, '')).join(', ') : 'none: this domain cannot receive email');
    row('Addresses', a === null ? 'lookup failed' : a.join(', ') || 'none');
    row('Name servers', ns === null ? 'lookup failed' : ns.join(', ') || 'none');
    const more = el('p', null, 'muted small');
    more.style.padding = '0 1.4rem 1.25rem';
    more.append('Check a whole address with the ', Object.assign(el('a', 'live demo'), { href: `${base}#demo` }), '.');
    out.replaceChildren(line, dl, more);
  }

  form.addEventListener('submit', (e) => {
    e.preventDefault();
    check(input.value);
  });
  const name = new URLSearchParams(location.search).get('name');
  if (name) {
    input.value = name;
    check(name);
  }
})();
