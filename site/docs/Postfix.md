# Postfix

<!-- description: Reject bad senders in Postfix with the EmailFilter policy service: no scripts, and mail keeps flowing if EmailFilter is down. -->

EmailFilter includes a [Postfix policy service](https://www.postfix.org/SMTPD_POLICY_README.html), so Postfix can ask it about each sender with no scripts. Senders with the verdict `rejected` get `550 5.7.1 Sender address rejected by EmailFilter`. If EmailFilter fails or is too slow, the mail is let through.

1. Turn the service on in `.env` and publish the port in `docker-compose.yml` (uncomment the `10040` line):

   ```sh
   EMAILFILTER_POLICY_LISTEN=:10040
   ```

2. Add it to `/etc/postfix/main.cf`, after `reject_unauth_destination`:

   ```
   smtpd_recipient_restrictions =
       permit_mynetworks,
       permit_sasl_authenticated,
       reject_unauth_destination,
       check_policy_service { inet:127.0.0.1:10040, timeout=10s, default_action=DUNNO }
   ```

3. `postfix reload`

Your own users are let through by `permit_mynetworks` and `permit_sasl_authenticated` before EmailFilter is asked. Bounces, which have an empty sender, are always let through. The policy port has no authentication, so keep it on localhost or a private network.
