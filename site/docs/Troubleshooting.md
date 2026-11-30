# Troubleshooting

<!-- description: Fix common EmailFilter problems: SMTP check always false, unknown domain age, connection errors, 401 responses and file permissions. -->

- **`smtp_valid` is always `false`.** Most cloud and home networks block outgoing port 25. Test with `telnet gmail-smtp-in.l.google.com 25`. If it is blocked, set `EMAILFILTER_SMTP_CHECK=false` and the score relies on the other checks. Large providers also refuse checks from servers without reverse DNS, so set `EMAILFILTER_SMTP_HELO` to a name that matches it.
- **`domain_age_in_days` is always `null`.** Outgoing ports 443 (RDAP) and 43 (WHOIS) must be open. Some registries publish no creation date at all.
- **`curl: (52) Empty reply from server` or connection refused.** Check `docker logs emailfilter`; a wrong setting is reported there by name.
- **401 Unauthorized.** `EMAILFILTER_API_KEY` is set; send it in the `X-API-Key` header.
- **Every request counts against one IP behind a reverse proxy.** Set `EMAILFILTER_TRUST_PROXY` to the proxy's address.
- **`permission denied` saving a list.** The folders must belong to `EMAILFILTER_UID`:`EMAILFILTER_GID` (default 1000).
