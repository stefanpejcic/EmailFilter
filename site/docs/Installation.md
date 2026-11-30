# Installation

<!-- description: Install EmailFilter with Docker Compose in a few minutes, set an API key and check your first email address. -->

You need Docker with Docker Compose.

```sh
git clone https://github.com/stefanpejcic/EmailFilter emailfilter
cd emailfilter
docker compose up -d
```

EmailFilter is now on `http://localhost:8000`, reachable from this machine only. Check an address:

```sh
curl -X POST http://localhost:8000/filter-email \
  -H "Content-Type: application/json" \
  -d '{"email": "test@mailinator.com"}'
```

Settings are in [`.env`](https://github.com/stefanpejcic/EmailFilter/blob/main/.env). Before you make EmailFilter reachable from other machines, set an API key:

```sh
echo "EMAILFILTER_API_KEY=$(openssl rand -hex 32)" >> .env
docker compose up -d
```

Every request except `/healthz` then needs the key in an `X-API-Key` header (or `Authorization: Bearer`).

The container runs as user and group `1000` so it can write to `./lists`, `./config` and `./data`. If those folders belong to another user, set `EMAILFILTER_UID` and `EMAILFILTER_GID` in `.env`.

Outgoing connections the checks need: port 53 for DNS, port 25 for the SMTP check, port 443 for RDAP and port 43 for WHOIS.

## Next steps

- [Configuration](Configuration): every setting.
- [API reference](API): what you can ask.
- [Postfix](Postfix) or [Exim](Exim): check senders in your mail server.
