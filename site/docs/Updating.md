# Updating

<!-- description: Update EmailFilter to a new release, pin image versions, and move from the Python version 1.x to the Go version 2.x. -->

```sh
git pull
docker compose pull
docker compose up -d
```

Images are published to `ghcr.io/stefanpejcic/emailfilter` for `linux/amd64` and `linux/arm64`, signed with cosign, with an SBOM and build provenance. The tag `stable` follows the latest release; pin an exact version such as `2.0.0` in production. `GET /healthz` reports the running version.

## Moving from the Python version

Version 2.0 is a rewrite in Go. The endpoints and the `/filter-email` response are the same, so existing integrations keep working. The Python version stays on the [`python` branch](https://github.com/stefanpejcic/EmailFilter/tree/python).

What changed:

- The image is `ghcr.io/stefanpejcic/emailfilter`; `git pull` brings the new `docker-compose.yml`.
- An unknown domain age is no longer counted as a new domain: `domain_age_in_days` is `null` and `new_domain` is `false`.
- `smtp_valid` is `false` for catch-all servers, and the response has a new `catch_all` field.
- Score changes apply immediately instead of after a restart.
- Reputation moves from `reputation.db` (SQLite) to `data/reputation.json`. To keep it, export it before updating:

  ```sh
  sqlite3 -json reputation.db \
    "SELECT domain, total_checks AS checks, user_marked_spam AS spam FROM domain_reputation" \
    | jq 'map({key: .domain, value: {checks, spam}}) | from_entries' > data/reputation.json
  ```
