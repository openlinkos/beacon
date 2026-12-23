# Push monitors

A job reports in to a push monitor, and an alert fires when it is late. Beacon also warns before the resources you list expire.

**You need:**

- A console account or a token with `config:write`; to name the job's machine, `machines:write` and access to that machine as well.

## Make a push monitor

1. **Add a monitor of type `push`.** Its `interval` is how often the job must report, from 20 seconds to 31 days. Its `retries` is how many intervals it may miss before it is down: 0, unless you change it.

   In the console, open **Monitoring › Monitors**, choose **Add monitor** and the type **Push**, and save. A dialog then shows the **Push address** once: `/api/v1/push/` and the token, on the gateway (port 17006). For a new address, choose **New push token** in the monitor's **…** menu; the old one stops working at once.

   Through the API:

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

   `status` is `up` (the default) or `down`, `msg` a line of text the monitor's page shows (up to 200 bytes), and `ping` a duration in milliseconds. `POST /api/v1/push` takes the token as a bearer instead, for a job that keeps it out of URLs. A job that fails can report `status=down`: once it has reported `down` more times in a row than its `retries`, the monitor is down, without waiting for the interval.

3. **Name its machine**, when the job runs on one enrolled in the [bastion](machines.md): choose it as **Machine** in the monitor's form, or set `machine` through the API:

   ```bash
   curl -X PATCH -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
     "https://status.example.com/api/v1/monitors/nas-backup?note=names+the+machine" \
     -d '{"machine": {"name": "nas-1"}}'
   ```

   When the job is late, the [evidence](on-call.md#the-evidence) of its alert names the machine. It lists the sessions and changes on it, including those just before the alert.

When the job misses its interval, the monitor is pending. When it has missed more intervals than its `retries`, it is down with the reason `no_push`, and `ServiceDown` fires. The next report brings it back up.

While Beacon itself is stopped, no job can report to it. If it was stopped for longer than the job may miss, the monitor is down until the next report; the heartbeat bar and the uptime count the stop as one interval.

## Heartbeats from before monitors {#heartbeats}

Heartbeats in the catalogue become push monitors on the first start after the upgrade, with the heartbeat's name as the monitor's id, its `max_age` as the interval, and its severity, description and machine. What sent them keeps working:

- A heartbeat's token (`beacon enroll heartbeat nas-backup`) reports to the push monitor of that name, with the push routes or by importing the sample as before:

  ```bash
  curl -fsS -H "Authorization: Bearer $TOKEN" --data-binary \
    "beacon_heartbeat_last_success_timestamp_seconds{heartbeat=\"nas-backup\"} $(date +%s)" \
    https://metrics.example.com/api/v1/import/prometheus
  ```

- On a machine with the probe agent, the `beacon-heartbeat` script the reference deployment installs writes the sample into the directory the agent reads (`restic backup … && beacon-heartbeat nas-backup`). It counts only when the push monitor's `machine` names the agent's machine: the probe's location, or the host's name. The gateway drops the others.

## Watch things that expire

Keep names, kinds and dates only, and no prices. `ResourceExpiring` warns 30 days before the date, and is critical 7 days before:

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  https://status.example.com/api/v1/config/resources/example.com \
  -d '{"kind": "domain", "expires": "2027-01-15", "note": "renews automatically"}'
```

`kind` is `vps`, `domain`, `cert`, `token` or `service`.

A `vps` named like a probe location also bounds that location. Past the date, the location is no longer expected to report, and its token can no longer write: **Monitoring › Probe locations** shows **Machine expired**. A new date brings it back.

Renew the resource and enter the new date, or remove it if you let it go: choose **Change date** on the alert's page or, for a probe location's machine, in the location's form, or send the `PUT` again (`DELETE` removes it). The alert then ends within minutes. Changing the date needs `config:write`.

A domain or a certificate can also be read rather than written down: an `rdap` monitor reads a domain's expiry, and an HTTPS or TLS monitor its certificate's. `DomainExpiring` warns 30 days before and `CertificateExpiring` 14, or as the monitor's form says under **Alerts** (`cert_expiry_days`, [When a monitor is down](monitoring.md#evaluation)).

## Check it

After the job runs once, open the push monitor's page and check that it is **Up**. Or ask the API:

```bash
curl -H "Authorization: Bearer $TOKEN" "https://status.example.com/api/v1/monitors/nas-backup/heartbeats?limit=1"
```

You will see one check with `ok: true`.

To test the alert:

1. **Add a push monitor with `interval: 60`** next to a job that runs every minute.
2. **Stop the job.** The monitor is pending after a minute and down after its retries, and `ServiceDown` fires.

When it does not work:

- **A push monitor never reports.** The job does not reach the gateway, or uses an old token. A push with the wrong token is refused with `auth.invalid`.
- **A heartbeat from the probe agent never reports.** The push monitor names no machine, or another one. Set `machine` to the agent's location or host; `beacon_gateway_samples_dropped_total{reason="heartbeat"}` on the centre counts what was dropped.
- **A change is refused with `config.invalid`.** It is usually a machine that is not enrolled: [A change is refused with config.conflict or config.invalid](../self-hosting/troubleshooting.md#a-change-is-refused-with-configconflict-or-configinvalid).
- **An alert never arrives at all.** See [An alert never arrives](../self-hosting/troubleshooting.md#an-alert-never-arrives).

## Next

- [Let an agent handle alerts](on-call.md)
- [Monitor a service](monitoring.md)
