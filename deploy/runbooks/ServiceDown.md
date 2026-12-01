# ServiceDown: the monitor is down

## What it means

Beacon judged a monitor down. A location fails it after more failed checks in a row than the monitor's `retries`; the monitor is down when at least two locations, and at least half of those reporting it, fail it (the one location, when only one reports). A push monitor is down when its job has missed more intervals than its `retries`, or reported `down` that many times in a row (reason `no_push`). The severity is the monitor's own (`severity`). The quorum filters out failures at a single location; `ServiceDegraded` covers fewer.

## What to check

1. The card (or `get_alert` for an agent, `GET /api/v1/alerts/{id}` for anyone) lists each location's result and why it failed: DNS, connect, timeout, TLS, status code, keyword, JSON query. The reason narrows it: a wrong status code is the service, a timeout from everywhere is the network or the origin, TLS is the certificate or the proxy. The monitor's page has its recent checks and response times.
2. Every location failing: the origin or whatever sits in front of it. Alerts in the same `failure_domain` fire together when one origin takes several services down; the evidence lists them.
3. Only some locations failing, but half or more: one network path or one CDN node. Compare the regions on the card.
4. A push monitor: the job's machine (the evidence names it when the monitor's `machine` is set): did the job run, did it fail, can it still reach the gateway?
5. A change just before: the evidence lists change events (deployments, Flux) and sessions around the alert's start.

## How to fix

Whatever the reason points at, on the machine: an agent reaches it through the SSH channel (`run_command`, or its own `ssh`); a person the same way. A planned outage should have been covered by maintenance (`schedule_maintenance`, or the console's Maintenance page); silence it now if it is one.

## How to verify

`probe_now` (or the incident's check in the console) has every location check the monitor at once; the monitor is up again on the first success and the alert resolves. Otherwise the next check tells.

To silence: the card's buttons; `silence_alert` over MCP; or `beacon silence create -matchers 'alertname=ServiceDown,service=<monitor id>' -duration 2h -comment '…'` on the monitoring host. Pausing the monitor also resolves its alert.
