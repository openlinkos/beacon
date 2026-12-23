# Metrics

Probe results and host metrics are kept in VictoriaMetrics ([Sources](sources.md)). The monitors' alerts come from Beacon itself; the others are the vmalert rules in `deploy/rules/`. Each alert names its runbook in `deploy/runbooks/`.

Write your own rules the same way: vmalert's format, posted to the gateway as to Alertmanager. Give them the labels `severity` and `service`, and the annotation `summary`.

## Where each metric comes from

- **The probes push** their results and each location's host metrics to the gateway, which labels them by the catalogue ([Sources](sources.md#probes)).
- **The centre exports** its own state on `/metrics`, on port 17001, for direct connections only. VictoriaMetrics scrapes it every minute, beside vmalert and VictoriaMetrics itself, as `deploy/metrics/scrape.yml` sets out.
- **The probe agent reports** about itself with every push, its queue and push errors included.
- **The centre writes** one series itself, every minute: `beacon_monitor_up{job="beacon", monitor, service}`, 1 while a push monitor or group is up and 0 while it is down. No probe reports these monitors, so status pages read their history here ([Status pages](../guide/status-pages.md#what-the-page-says-and-why)).

`job` says which of these a sample is. The scrape sets it to the scrape job's name (`beacon`, `vmalert`, `victoriametrics`). The gateway sets it on whatever a machine writes to the kind of the machine's token: `probe`, `host` or `heartbeat`. The reference rules select by it.

## The centre's own metrics

On `/metrics` (job `beacon` in the reference scrape configuration):

| Metric | Labels | What it is |
| --- | --- | --- |
| `beacon_build_info` | `version`, `go` | The running build |
| `beacon_start_time_seconds` | | When the service started |
| `beacon_bridge_ready` | | 1 when alerts can reach people now |
| `beacon_alert_groups_firing` | `severity` | Alert groups firing, by severity |
| `beacon_alerts_firing` | | Firing alerts the router holds |
| `beacon_notifications_total` | `channel`, `result` | Notifications sent, by channel and result |
| `beacon_feishu_api_calls` | | Feishu app API calls this month, against the budget |
| `beacon_gateway_requests_total` | `route`, `code` | Requests to the metrics gateway by route and status |
| `beacon_gateway_changes_limited_total` | | Change events refused because the token posted more than 60 in a minute |
| `beacon_gateway_alerts_limited_total` | `token` | Alert posts refused because the `alerts:send` token posted more than 120 times in a minute |
| `beacon_gateway_alerts_capped_total` | `token` | Alerts dropped from an `alerts:send` post beyond the first 200 |
| `beacon_router_alerts_capped_total` | `sender`, `reason` | New firing alerts from an `alerts:send` token dropped because it held 500 firing alerts (`alerts`) or 50 groups (`groups`) |
| `beacon_gateway_alerts_dropped_total` | `token` | Alerts dropped from an `alerts:send` token because only the rule engine sends the Watchdog and alerts of severity `none` |
| `beacon_gateway_samples_dropped_total` | `subject`, `reason` | Samples from a probe or a host the gateway dropped: not in the plain text format (`syntax`), naming the metric with `__name__` (`name_label`), giving a label twice (`labels`), with more than 64 labels (`too_many_labels`), a heartbeat of a push monitor that does not name that machine (`heartbeat`), or a name the rule engine keeps for itself (`reserved`) |
| `beacon_probe_now_requests_open` | | Probe-on-demand requests waiting for locations to answer |
| `beacon_probe_now_requests_total` | | Probe-on-demand requests made |
| `beacon_probe_now_answers_total` | `location` | Answers from locations to a probe-on-demand request |
| `beacon_probe_now_missing_total` | `location` | Locations that did not answer one in time |
| `beacon_monitor_status` | `monitor`, `type`, `state` | 1 for the state Beacon judged each monitor to be in (`up`, `down`, `degraded`, `pending`, `maintenance`, `paused`, `unknown`), 0 for the others: `beacon_monitor_status{state="down"} == 1` lists what is down |
| `beacon_monitor_response_seconds` | `monitor`, `type` | The response time of each monitor's latest passing check |
| `beacon_monitor_uptime_ratio` | `monitor`, `type`, `window` | Each monitor's share of time up over `24h`, `7d`, `30d` and `1y`, as Beacon counted its checks, each for the time since the one before it, at most an interval |
| `beacon_monitor_cert_expiry_timestamp_seconds` | `monitor`, `type` | When the certificate a monitor's checks saw expires |
| `beacon_monitor_domain_expiry_timestamp_seconds` | `monitor`, `type` | When the domain a monitor's checks looked up expires |
| `beacon_expected_location` | `location`, `region`, `network` | 1 for every location that should report now; `ProbeLocationDown` compares it with what reports |
| `beacon_resource_expiry_timestamp_seconds` | `resource`, `kind` | When a server, domain, certificate or token expires, from the catalogue |
| `beacon_rotation_resolve_success` | `rotation` | Whether a CDN cluster's DNS name resolved |
| `beacon_rotation_members` | `rotation` | How many addresses a CDN cluster's DNS name resolved to |
| `beacon_location_in_rotation` | `location`, `rotation`, `role` | Whether a location's CDN node is among its cluster's DNS answers |
| `beacon_rotation_unknown_address` | `rotation`, `address` | An answer that belongs to no location in the catalogue |
| `beacon_token_expiry_timestamp_seconds` | `token`, `subject` | When an API or gateway token expires |
| `beacon_gateway_last_write_timestamp_seconds` | `subject` | When a probe location or a host last wrote through the gateway |
| `beacon_ssh_machines` | | Machines the SSH channel reaches |
| `beacon_ssh_connector_machines` | | Machines added as connectors, connected or not |
| `beacon_ssh_connectors` | | Connector machines connected now |
| `beacon_ssh_open` | | Agent connections and tool calls open on the SSH channel |
| `beacon_ssh_paused` | | 1 while access to machines is paused |
| `beacon_ssh_sessions_total` | `kind`, `via` | Sessions on machines, by kind and by how they came |
| `beacon_ssh_connections_refused_total` | `reason` | Connections to the SSH channel closed before their handshake: `blocked` (too many failed handshakes from the address) or `busy` (too many handshakes at once) |
| `beacon_audit_write_failures_total` | | Audit entries that could not be written after the change they record; any increase calls for a look at storage |
| `go_goroutines`, `go_memstats_heap_inuse_bytes`, `go_memstats_sys_bytes`, `process_resident_memory_bytes` | | The process |

## The probes' results

The probes use the Blackbox Exporter's metric names: `probe_success`, `probe_duration_seconds`, `probe_http_status_code`, `probe_ssl_earliest_cert_expiry`. There are two additions: `probe_failure_info{reason}` for why a check failed, and `beacon_probe_attempts` for how many tries it took. Some types have metrics of their own:

- gRPC: `probe_grpc_status_code` and `probe_grpc_healthcheck_response{serving_status}`;
- Docker: `probe_docker_container_state{state}`;
- SNMP: `probe_snmp_value`, when the value is a number;
- game servers: `probe_game_players` and `probe_game_max_players`;
- Tailscale ping: `probe_tailscale_latency_seconds` and `probe_tailscale_direct` (1 direct, 0 relayed through DERP);
- domains (`rdap`): `probe_domain_expiry_timestamp_seconds`;
- DNS: `probe_dns_answer_rrs`, the number of answers.

The gateway labels every result with `location`, `region`, `network` and `host` from the catalogue, and `job="probe"`. The monitor's labels (`service` and `monitor`, both its id, `severity`, `failure_domain`, `module` and its own `labels`) reach the rules and the cards.

The host metrics are `node_*`, read from `/proc`, such as `node_cpu_seconds_total`, `node_memory_*_bytes`, `node_disk_*_total`, `node_network_*_total` and `node_time_seconds`. A probe location's host metrics carry `job="probe"`, a host's `job="host"`. A heartbeat is one sample: `beacon_heartbeat_last_success_timestamp_seconds{heartbeat}`, with `job="heartbeat"` when its own token pushed it, or the job of the probe or host whose textfile directory it was written to.

## The probe agent about itself

The probe agent sends these with every push, so they are per location:

- `beacon_probe_build_info`
- `beacon_probe_targets`
- `beacon_probe_queue_batches` and `beacon_probe_queue_bytes`: what waits on disk for the gateway
- `beacon_probe_push_errors_total`
- `beacon_probe_last_push_timestamp_seconds`

## The alert rules

Beacon judges whether a monitor is down itself, from the results the probes push, and raises `ServiceDown`, `ServiceDegraded`, `MainlandPathDegraded`, `CertificateExpiring` and `DomainExpiring` with each monitor's own retries, interval, pause and maintenance ([When a monitor is down](../guide/monitoring.md#evaluation)). The reference rules below raise the rest.

Each rule selects its input by `job`: probe results from `job="probe"`, the catalogue's metrics and the gateway's own counts from `job="beacon"`, and a probe's queue from `job=~"probe|host"`. They need the centre scraped under the job names of `deploy/metrics/scrape.yml`, and vmalert without an external `job` label.

### Service availability

`deploy/rules/probes.yml`, over `probe_success{job="probe"}`. It checks that the probe locations report.

| Alert | Severity | For | When |
| --- | --- | --- | --- |
| `ProbeLocationDown` | `warning` | 5m | A location has sent nothing for 10 minutes (`beacon_expected_location` against `probe_success` and `beacon_probe_targets`) |

### Things that run out

`deploy/rules/expiry.yml`, over the catalogue's exports. Certificates and domains that monitors read warn through Beacon, with each monitor's `cert_expiry_days`.

| Alert | Severity | For | When |
| --- | --- | --- | --- |
| `ResourceExpiring` | `warning`, then `critical` | — | A resource in the catalogue expires within 30 days; critical within 7 |

### DNS rotations

`deploy/rules/cdn.yml`, over `beacon_location_in_rotation` and the other rotation metrics, for CDN nodes that name an address and a rotation.

| Alert | Severity | For | When |
| --- | --- | --- | --- |
| `CDNNodeOutOfRotation` | `warning` | 15m | A primary node is up but its cluster's DNS does not answer with it, so it gets no traffic |
| `CDNStandbyInRotation` | `info` | 5m | A standby node is serving: a primary failed or was taken out |
| `CDNRotationUnknownAddress` | `warning` | 30m | The rotation answers with an address that belongs to no location in the catalogue |
| `CDNRotationResolveFailing` | `warning` | 10m | The rotation's DNS name does not resolve from the centre |

### The monitoring itself

`deploy/rules/meta.yml`, over the scrape of the centre, vmalert and VictoriaMetrics (`deploy/metrics/scrape.yml`).

The Watchdog always fires. While Beacon receives it and can deliver alerts, Beacon pings healthchecks.io every minute. When the whole machine stops, the pings stop, and healthchecks.io raises the alarm.

| Alert | Severity | For | When |
| --- | --- | --- | --- |
| `Watchdog` | `none` (never shown) | — | Always firing while the pipeline works; Beacon counts it towards its readiness |
| `VMAlertRuleErrors` | `warning` | 5m | vmalert fails to evaluate a rule group; alerts in it may not fire |
| `VictoriaMetricsDiskLow` | `warning` | 10m | Below 5 GB free on the data volume; below its minimum VictoriaMetrics stops accepting data |
| `GatewayErrors` | `warning` | 10m | The gateway answered a route with server errors for 10 minutes, usually VictoriaMetrics refusing writes |
| `ProbeQueueBacklog` | `warning` | 15m | A location's agent has over 8 MB queued on disk; at 64 MB it drops the oldest batches |
