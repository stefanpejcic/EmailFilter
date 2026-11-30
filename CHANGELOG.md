Starting with 2.0.0, release notes are on the [GitHub releases page](https://github.com/stefanpejcic/EmailFilter/releases).

## 2.0.0
- Rewritten in Go: one static binary in a distroless image, with no Python runtime or database.
- The API and the `/filter-email` response stay compatible; the response adds `catch_all`.
- Whitelist, blacklist and score changes apply immediately, without a restart.
- `EMAILFILTER_API_KEY`, per-IP rate limiting and protection against connecting to internal addresses.
- Domain age from RDAP, with WHOIS as a fallback; an unknown age no longer counts as a new domain.
- SMTP check tries the MX hosts in priority order, detects catch-all servers and does not count a block of our own IP as a missing mailbox.
- Disposable, blacklist and whitelist entries also match subdomains.
- A disposable address now costs 60 points instead of 25 or 30, so it is rejected even when its mailbox exists.
- Built-in Postfix policy service for Postfix and Proxmox Mail Gateway.
- Reputation is stored in `data/reputation.json` instead of SQLite. New endpoints `GET` and `DELETE /reputation/{domain}`.
- List files changed on disk (for example by `git pull`) are reloaded within a minute.
- The Python version is kept on the `python` branch.


## 26.12.2025
- added `/` to dynamically show all available endpoints and `/help/<endpoint>` to show detailed usage.

## 10.12.2025
- 'mx_records' is now passed back in the results.
- added caching for MX records and WHOIS.

## 09.12.2025
- 'domain_age_in_days' is now passed back in the results.

## 03.12.2025
- Added 'gibberish' check if local part of email address contains five or more consecutive consonants.

