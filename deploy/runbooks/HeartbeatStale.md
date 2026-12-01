# HeartbeatStale, HeartbeatMissing: a scheduled job did not report

## What it means

These alerts came from the rule engine before monitors. Heartbeats are now push monitors: a job that misses more intervals than its monitor's `retries` fires `ServiceDown` with the reason `no_push`, and [ServiceDown](ServiceDown.md) is its runbook. An alert of either name still open after an upgrade comes from a rule of your own that reads `beacon_heartbeat_last_success_timestamp_seconds`; remove it, since Beacon judges the push monitor itself.

## What to check

1. On the machine that runs the job: its own log (cron's mail, `systemctl status <timer>`, `journalctl`), and whether it ran at all.
2. If the job succeeded but nothing arrived: does it report to its push monitor (`/api/v1/push/<token>` on the gateway, `docs/guide/heartbeats.md`), or end with `beacon-heartbeat <name>` on a machine with the probe agent? A sample written through the agent's textfile directory counts only when the push monitor's `machine` names that machine (the location's id, or the host's name); otherwise the gateway drops it and counts it in `beacon_gateway_samples_dropped_total{reason="heartbeat"}`.
3. For a pushed report: whether the monitor's push token was issued anew (the old one stops working), and the gateway's log for a 401.

## How to fix

Run the job again, fix what broke it, or fix the reporting. A job that no longer exists: delete its push monitor.

## How to verify

The push monitor's page shows the report and the monitor is up; the alert resolves.

To silence: the card's buttons; `silence_alert` over MCP; or `beacon silence create -matchers 'alertname=ServiceDown,service=<monitor id>' -duration 24h -comment '…'`.
