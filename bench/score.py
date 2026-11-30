#!/usr/bin/env python3
# SPDX-License-Identifier: MIT
# Scores recorded answers against addresses.txt: python3 score.py TOOL answers.jsonl
import json, os, sys

labels = {}
for line in open(os.path.join(os.path.dirname(os.path.abspath(__file__)), 'addresses.txt')):
    if line.strip() and not line.startswith('#'):
        email, want, cat = line.split()
        labels[email] = (want, cat)

def verdict(tool, a):
    """accept, reject or error for one recorded answer"""
    b, st = a.get('body'), a.get('status')
    if tool in ('emailfilter', 'emailfilter-v1'):
        if st == 422: return 'reject'
        if st != 200 or not isinstance(b, dict): return 'error'
        return 'accept' if b.get('verdict') == 'accepted' else 'reject'
    if tool == 'reacher':
        if st != 200 or not isinstance(b, dict): return 'error'
        return 'accept' if b.get('is_reachable') in ('safe', 'risky', 'unknown') and not b.get('misc', {}).get('is_disposable') else 'reject'
    if tool == 'truemail':
        if st != 200 or not isinstance(b, dict): return 'error'
        return 'accept' if b.get('success') else 'reject'
    if tool == 'aftership':
        raw = a.get('raw') or ''
        # the API server answers bad syntax with plain text and a missing domain with HTTP 500
        if 'syntax is invalid' in raw or 'does not exist' in raw: return 'reject'
        if st != 200 or not isinstance(b, dict): return 'error'
        ok = b.get('syntax', {}).get('valid') and b.get('has_mx_records') and not b.get('disposable') and b.get('reachable') != 'no'
        return 'accept' if ok else 'reject'
    raise SystemExit('unknown tool ' + tool)

tool, path = sys.argv[1], sys.argv[2]
rows = [json.loads(l) for l in open(path)]
by_cat, wrong, ms = {}, [], []
for a in rows:
    want, cat = labels[a['email']]
    got = verdict(tool, a)
    ms.append(a['ms'])
    c = by_cat.setdefault(cat, [0, 0])
    c[1] += 1
    if got == want:
        c[0] += 1
    else:
        wrong.append((a['email'], want, got, a['ms']))
right = sum(c[0] for c in by_cat.values())
print(json.dumps({'tool': tool, 'correct': right, 'total': len(rows), 'by_category': {k: f'{v[0]}/{v[1]}' for k, v in by_cat.items()}, 'wrong': wrong, 'median_ms': sorted(ms)[len(ms)//2]}, indent=1))
