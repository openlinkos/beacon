# Push monitors and expiring resources

By the end of this page, a scheduled job of yours (a backup, a cleanup) must report in often enough, or an alert fires. Things that expire (a domain, a rented machine) warn you before they lapse.

Neither is probed. A job reports in to a push monitor, and Beacon watches the dates of what expires. This page follows [Monitor a service](monitoring.md), which covers monitors and how Beacon judges them.

**You need:**

- Beacon running.
- A job to watch.
- A credential with `config:write`: the console, or a token.

## Make a push monitor

1. **Add a monitor of type `push`.** Its `interval` is how often the job must report, from 20 seconds to 31 days. Its `retries` is how many intervals it may miss before it is down:

   ```bash
   curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
     https://status.example.com/api/v1/monitors \
     -d '{"id": "nas-backup", "type": "push", "interval": 93600, "severity": "warning", "description": "Nightly backup of the NAS"}'
   ```

   The answer holds `push_token.secret`, shown once, and `push_path`. Keep the secret where the job runs. `POST /api/v1/monitors/nas-backup/push-token` issues a new one; the old one then stops working.

2. **Make the job report.** End it with a request to the gateway, with the token in the path:

   ```bash
   restic backup … && curl -fsS "https://metrics.example.com/api/v1/push/$PUSH_TOKEN?status=up&msg=OK"
   ```

   `status` is `up` (the default) or `down`, `msg` a line of text the monitor's page shows, and `ping` a duration in milliseconds. `POST /api/v1/push` takes the token as a bearer instead, for a job that keeps it out of URLs. A job that fails can report `status=down`: after its retries, the monitor is down at once, without waiting for the interval.

3. **Name its machine**, when the job runs on one the [SSH channel](machines.md) reaches. Set the monitor's `machine` to the enrolled machine:

   ```bash
   curl -X PATCH -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
     "https://status.example.com/api/v1/monitors/nas-backup?note=names+the+machine" \
     -d '{"machine": {"name": "nas-1"}}'
   ```

   This turns a late job into something an agent can act on. The [evidence](on-call.md#the-evidence) of its alert then names the machine. It lists the sessions and changes on it, including those just before the alert: the session that stopped the job's timer, say.

When the job misses its interval, the monitor is pending. When it has missed more intervals than its `retries`, it is down with the reason `no_push`, and `ServiceDown` fires. The next report brings it back up.

Each interval missed adds a beat to its heartbeat bar, pending and then down, as Uptime Kuma's do, so that its uptime counts the time the job was silent. While Beacon itself is stopped, no job can report to it: that time counts as one interval missed, not as many.

## Heartbeats from before monitors {#heartbeats}

Heartbeats in the catalogue became push monitors on the first start of this release, with the heartbeat's name as the monitor's id, its `max_age` as the interval, and its severity, description and machine. What sent them keeps working:

- A heartbeat's token (`beacon enroll heartbeat nas-backup`) reports to the push monitor of that name, with the push routes or by importing the sample as before:

  ```bash
  curl -fsS -H "Authorization: Bearer $TOKEN" --data-binary \
    "beacon_heartbeat_last_success_timestamp_seconds{heartbeat=\"nas-backup\"} $(date +%s)" \
    https://metrics.example.com/api/v1/import/prometheus
  ```

- On a machine with the probe agent, the `beacon-heartbeat` script the reference deployment installs writes the sample into the directory the agent reads (`restic backup … && beacon-heartbeat nas-backup`). It counts only when the push monitor's `machine` names the agent's machine: the probe's location, or the host's name. The gateway drops a sample a probe or a host sends for another machine, or for none.

## Watch things that expire

Keep names, kinds and dates only, and no prices. `ResourceExpiring` warns 30 days before the date, and is critical 7 days before:

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  https://status.example.com/api/v1/config/resources/example.com \
  -d '{"kind": "domain", "expires": "2027-01-15", "note": "renews automatically"}'
```

`kind` is `vps`, `domain`, `cert`, `token` or `service`.

A `vps` named like a probe location also bounds that location. Past the date, the location is no longer expected to report, and its token can no longer write. A new date brings it back.

Renew the resource, or let it lapse on purpose. Then put the new date in, so the alert ends.

A domain or a certificate can also be read rather than written down: an `rdap` monitor reads a domain's expiry, and an HTTPS or TLS monitor its certificate's. With `cert_expiry_days` set, `DomainExpiring` or `CertificateExpiring` warns that many days before ([When a monitor is down](monitoring.md#evaluation)).

## Check it

After the job runs once, open the push monitor's page. It is **Up**, with the job's message and when it last reported. Or ask the API:

```bash
curl -H "Authorization: Bearer $TOKEN" "https://status.example.com/api/v1/monitors/nas-backup/heartbeats?limit=1"
```

You will see one check with `ok: true` and the message.

To see the alert side work without waiting a night:

1. **Add a push monitor with `interval: 60`** next to a job that runs every minute.
2. **Stop the job.** The monitor is pending after a minute and down after its retries, and `ServiceDown` fires with the machine in its evidence.

When it does not work:

- **A push monitor never reports.** The job does not reach the gateway, or uses an old token. A push with the wrong token is refused with `auth.invalid`.
- **A heartbeat from the probe agent never reports.** The push monitor names no machine, or another one. Set `machine` to the agent's location or host; `beacon_gateway_samples_dropped_total{reason="heartbeat"}` on the centre counts what was dropped.
- **A change is refused with `config.invalid`.** It is usually a machine the channel does not have: [A change is refused with config.conflict or config.invalid](../self-hosting/troubleshooting.md#a-change-is-refused-with-configconflict-or-configinvalid).
- **An alert never arrives at all.** See [An alert never arrives](../self-hosting/troubleshooting.md#an-alert-never-arrives).

## Next

- [Put an agent on call](on-call.md): a late job wakes an agent that already knows which machine to check.
- [Monitor a service](monitoring.md): monitors checked from where your users are.
