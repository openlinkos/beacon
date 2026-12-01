# CertificateExpiring: a certificate is about to expire

## What it means

A certificate the probe locations see for an HTTPS or TLS monitor runs out within the monitor's `cert_expiry_days` (14 in the reference monitors). Beacon judges it from the earliest expiry any location reported in the last two hours, so that the certificate of one CDN node, or of one address in a rotation, is seen too. Automatic renewal has not happened: Let's Encrypt renews 30 days ahead, so 14 days left means it has failed more than once.

- **Warning:** within the monitor's `cert_expiry_days`. If the other locations see a later date, check what that location is served: a CDN node, or a resolver answering differently.
- **Critical:** within 7 days.

## What to check

1. Whatever issues the certificate: Caddy's or Traefik's log, `certbot certificates`, cert-manager's `Certificate` and `Order` objects, the CDN's certificate page.
2. Common causes: the ACME challenge blocked (port 80 closed, a DNS record moved, a CAA record), an account rate limit, a certificate bought by hand that nobody renewed.
3. Which certificate the probes actually see: `openssl s_client -connect <host>:443 -servername <host> </dev/null 2>/dev/null | openssl x509 -noout -dates`. A CDN in front may serve its own.

## How to fix

Renew it (or let the issuer retry once the cause is gone), then make sure the renewed certificate is what is served: a reload of the proxy, a restarted pod.

## How to verify

The next check sees the new expiry (`probe_now` has every location check at once); the alert resolves.

To silence: the card's buttons; `silence_alert` over MCP; or `beacon silence create -matchers 'alertname=CertificateExpiring,service=<monitor id>' -duration 24h -comment '…'`.
