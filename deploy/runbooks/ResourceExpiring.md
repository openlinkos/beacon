# ResourceExpiring, DomainExpiring: something runs out

## What it means

A resource in the catalogue (`catalog/resources.yaml`: a machine, a domain, a token, a service paid by the year) expires within 30 days (warning) or 7 days (critical). A `vps` named like a probe location also bounds that location: past the date, the location is no longer expected to report and its token stops writing.

`DomainExpiring` is the same for a domain an `rdap` monitor reads: its registration ends within the monitor's `cert_expiry_days` (warning) or 7 days (critical). Renew it at the registrar; the monitor's next check reads the new date and the alert resolves.

## What to check

1. Is it meant to go on? Then renew it where it lives (the provider, the registrar, the issuer).
2. Is it meant to lapse? Then plan what depends on it: a probe location on that machine, services on that domain.

## How to fix

Renew, then put the new date in the catalogue, so the alert ends: **Change date** on the alert's page (or, for a probe location's machine, in the location's form under **Monitoring › Probe locations**), or edit `resources.yaml` and `beacon config import`, or `PUT /api/v1/config/resources/<name>` with the new `expires`. Letting it lapse: remove the resource (and, for a machine, its location) from the catalogue once it is gone.

## How to verify

`beacon_resource_expiry_timestamp_seconds{resource="<name>"}` shows the new date; the alert resolves within minutes.

To silence: `beacon silence create -matchers 'alertname=ResourceExpiring,resource=<name>' -duration 24h -comment '…'`.
