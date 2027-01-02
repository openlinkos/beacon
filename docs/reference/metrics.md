---
description: "The metrics of Beacon and its probe locations, and the alert rules that come with it."
pageClass: rf-page rf-names-page
---

<script setup>
import "../.vitepress/reference/ref.css"
</script>

# Metrics

VictoriaMetrics keeps them. [Query them](#queries) through Beacon, there, or with a `metrics:read` token at the [address for machines](api.md#the-gateway).

## Queries {#queries}

| Way | What it is |
| --- | --- |
| REST | `GET /api/v1/metrics/query`, `/query_range`, `/series`, `/labels` and `/label/{name}/values`: the Prometheus API with its own parameters and answers. PromQL and MetricsQL |
| MCP | `query_metrics` with `query`, and `start`, `end` and `step` for a range. It answers at most 200 series, 2,000 points and 48 KB, and says when it cut |

Both need `metrics:read` or `status:read`. [The routes](api.md#metric-queries) are in the REST API.

| Caller | Reads |
| --- | --- |
| With access to every machine | Every machine's series |
| With access to some machines | Those machines' series, by the label `host` |
| With `status:read` | Also what belongs to no machine: Beacon's own metrics and the check results of the monitors |
| With neither a machine nor `status:read` | An empty result |

VictoriaMetrics applies the narrowing to every selector of a query, so no way of writing the query reads another machine's series.

An answer near now is up to 30 seconds behind, because VictoriaMetrics waits that long for samples to arrive. Alert rules are evaluated with the samples it has at that moment.

| Error | Status | Meaning |
| --- | --- | --- |
| `metrics.bad_query` | 422 | VictoriaMetrics refuses the query. `error` has its words |
| `metrics.too_large` | 422 | The answer is over 32 MiB |
| `metrics.unavailable` | 502, 503, 504 | VictoriaMetrics is not set up, not reached or too slow |

## Beacon {#beacon}

`GET /metrics` on port 17001, for direct connections only. The label `job` is `beacon`.

| Metric | Labels | Meaning |
| --- | --- | --- |
| `beacon_build_info` | `version`, `go` | The version that runs |
| `beacon_start_time_seconds` |  | When it started |
| `beacon_bridge_ready` |  | 1 while alerts can reach people |
| `beacon_alert_groups_firing` | `severity` | Alerts firing, as the console counts them |
| `beacon_alerts_firing` |  | Alerts firing, before grouping |
| `beacon_notifications_total` | `channel`, `result` | Notifications sent, with the result `ok` or `error`. A notification channel counts as `channel:` and its ID, or as `notification_webhook` or `slack` when it was made from that setting of an earlier version. The others are `feishu`, `feishu-patch` (a card updated), `feishu-buzz`, `feishu-bot`, `pushover`, `pushover-cancel`, `bark` and `agent` (an alert callback) |
| `beacon_feishu_api_calls` |  | Calls to the Feishu app this month |
| `beacon_monitor_status` | `monitor`, `type`, `state` | 1 for the state a monitor is in, 0 for the others: `up`, `down`, `degraded`, `pending`, `maintenance`, `paused`, `unknown` |
| `beacon_monitor_response_seconds` | `monitor`, `type` | Response time of the last check that passed |
| `beacon_monitor_uptime_ratio` | `monitor`, `type`, `window` | Uptime over `24h`, `7d`, `30d` and `1y`, from 0 to 1 |
| `beacon_monitor_cert_expiry_timestamp_seconds` | `monitor`, `type` | When the certificate expires |
| `beacon_monitor_domain_expiry_timestamp_seconds` | `monitor`, `type` | When the domain expires |
| `beacon_monitor_up` | `monitor`, `service` | 1 or 0 for push monitors and groups. Written to VictoriaMetrics every minute, not on `/metrics` |
| `beacon_expected_location` | `location`, `region`, `network` | 1 for each location that should report |
| `beacon_probe_now_requests_open` |  | Checks asked for now that still wait |
| `beacon_probe_now_requests_total` |  | Checks asked for now |
| `beacon_probe_now_answers_total` | `location` | Answers to them |
| `beacon_probe_now_missing_total` | `location` | Answers that did not come in time |
| `beacon_resource_expiry_timestamp_seconds` | `resource`, `kind` | When a [resource](catalogue.md#resources) expires |
| `beacon_rotation_resolve_success` | `rotation` | 1 when a DNS rotation resolves |
| `beacon_rotation_members` | `rotation` | Addresses it answers with |
| `beacon_location_in_rotation` | `location`, `rotation`, `role` | 1 when a location's address is among them |
| `beacon_rotation_unknown_address` | `rotation`, `address` | An address among them that no location has |
| `beacon_token_expiry_timestamp_seconds` | `token`, `subject` | When a token expires. A token without an end has none |
| `beacon_ssh_machines` |  | Machines |
| `beacon_ssh_connector_machines` |  | Machines that connect to Beacon themselves (behind NAT) |
| `beacon_ssh_connectors` |  | Those connected now |
| `beacon_ssh_open` |  | SSH connections and tool calls open |
| `beacon_ssh_paused` |  | 1 while access is paused |
| `beacon_ssh_sessions_total` | `kind`, `via` | Sessions |
| `beacon_ssh_connections_refused_total` | `reason` | SSH connections refused: `blocked` after failed sign-ins, `busy` |
| `beacon_audit_write_failures_total` |  | Audit log entries that could not be written |
| `beacon_security_events_dropped_total` | `why` | [Security events](security-events.md#budget) of machines that were not stored: the event's kind when the machine was over its budget, `invalid`, `old` |
| `beacon_security_events_duplicates_total` |  | Security events sent again with the `id` of one before, and stored once |
| `beacon_gateway_requests_total` | `route`, `code` | Requests to the [address for machines](api.md#the-gateway) |
| `beacon_gateway_last_write_timestamp_seconds` | `subject` | When a probe location or host last sent something |
| `beacon_gateway_samples_dropped_total` | `subject`, `reason` | Samples dropped: `syntax`, `name_label` (named with `__name__`), `labels` (one given twice), `too_many_labels` (over 64), `heartbeat` (another machine's), `reserved` (the rule engine's names) |
| `beacon_gateway_changes_limited_total` |  | Change events refused, over 60 a minute |
| `beacon_gateway_alerts_limited_total` | `token` | Posts of alerts refused, over 120 a minute |
| `beacon_gateway_alerts_capped_total` | `token` | Alerts dropped, over 200 in a post |
| `beacon_gateway_alerts_dropped_total` | `token` | Alerts dropped because only the rule engine is allowed to send them: `Watchdog` and the severity `none` |
| `beacon_router_alerts_capped_total` | `sender`, `reason` | Alerts of one token dropped, over 500 (`alerts`) or 50 groups (`groups`) |
| `go_goroutines` |  | Goroutines |
| `go_memstats_heap_inuse_bytes` |  | Heap in use |
| `go_memstats_sys_bytes` |  | Memory from the system |
| `process_resident_memory_bytes` |  | Resident memory |

## Check results {#probes}

Each has the labels `job="probe"`, `location`, `region`, `network` and `host`. Checks also have `monitor`, `service`, `severity`, `failure_domain`, `module` and the monitor's own labels.

| Metric | Labels | Meaning |
| --- | --- | --- |
| `probe_success` |  | 1 when the check passed |
| `probe_duration_seconds` |  | How long it took |
| `probe_failure_info` | `reason` | [Why it failed](monitors.md#reasons) |
| `beacon_probe_attempts` |  | How many tries it took |
| `probe_http_status_code` |  | HTTP status |
| `probe_ssl_earliest_cert_expiry` |  | When the certificate expires |
| `probe_domain_expiry_timestamp_seconds` |  | When the domain expires |
| `probe_dns_answer_rrs` |  | DNS: records in the answer |
| `probe_grpc_status_code` |  | gRPC: the status |
| `probe_grpc_healthcheck_response` | `serving_status` | gRPC: the health answer |
| `probe_docker_container_state` | `state` | Docker: the container's state |
| `probe_snmp_value` |  | SNMP: the value, when it is a number |
| `probe_game_players` |  | Game server: players |
| `probe_game_max_players` |  | Game server: places |
| `probe_tailscale_latency_seconds` |  | Tailscale: round trip |
| `probe_tailscale_direct` |  | Tailscale: 1 for a direct path, 0 for a relayed one |
| `beacon_heartbeat_last_success_timestamp_seconds` | `heartbeat` | When a job last reported |
| `node_*` |  | The host: CPU, load, memory, disks, file systems, network and clock |

A host enrolled with `beacon enroll host` has `job="host"` and `host`. A job that reports with its own token has `job="heartbeat"`.

## The probe {#probe-agent}

| Metric | Labels | Meaning |
| --- | --- | --- |
| `beacon_probe_build_info` | `version` | The version of beacon-probe |
| `beacon_probe_targets` |  | What the location checks |
| `beacon_probe_queue_batches` |  | Results waiting to be sent |
| `beacon_probe_queue_bytes` |  | Their size |
| `beacon_probe_push_errors_total` |  | Failed attempts to send |
| `beacon_probe_last_push_timestamp_seconds` |  | When it last sent |
| `beacon_probe_collection_interval_seconds` |  | The collection interval in force, once Beacon has set one |
| `beacon_probe_security_collecting` | `kind`, `source` | 1 while the collector collects security events of this kind, 0 while it cannot. `source` says how |
| `beacon_probe_events_dropped_total` |  | Security events dropped because they came faster than they are sent |

## The collector {#collector}

beacon-probe on a machine, which [Beacon installs](collector.md). Beacon sends it the [collection configuration](collector.md#collection): the collection interval, the collector plugins and the security events. Every series carries the machine's name as `host` and `job="host"`. The names are those of node_exporter and process-exporter, so rules and dashboards written for them apply. Without a configuration the collector sends the host metrics of the first seven plugins once a minute.

| Collector plugin | Metrics |
| --- | --- |
| `cpu` | `node_cpu_seconds_total`, `node_cpu_online`, `node_load1`, `node_load5`, `node_load15` |
| `memory` | `node_memory_*_bytes`, 20 fields of `/proc/meminfo` |
| `filesystem` | `node_filesystem_size_bytes`, `_free_bytes`, `_avail_bytes`, `_files`, `_files_free`, `_readonly`, `_device_error` |
| `disk` | `node_disk_*`, whole disks only |
| `network` | `node_network_*_total`, without `lo` and `veth*` |
| `pressure` | `node_pressure_*_seconds_total` |
| `time` | `node_time_seconds`, `node_boot_time_seconds`, `node_timex_sync_status`, `node_timex_offset_seconds` |
| `filefd` | `node_filefd_allocated`, `node_filefd_maximum` |
| `vmstat` | `node_vmstat_oom_kill`, `_pgmajfault`, `_pgfault`, `_pswpin`, `_pswpout`, `_pgpgin`, `_pgpgout` |
| `netstat` | `node_netstat_Tcp_*`, `node_netstat_Udp_*`, `node_netstat_TcpExt_*`, 15 fields |
| `sockstat` | `node_sockstat_sockets_used`, `node_sockstat_TCP_*`, `node_sockstat_UDP_inuse` |
| `conntrack` | `node_nf_conntrack_entries`, `node_nf_conntrack_entries_limit` |
| `stat` | `node_procs_running`, `node_procs_blocked`, `node_context_switches_total`, `node_forks_total`, `node_intr_total` |
| `processes` | `node_processes_state`, `_pids`, `_threads`, and `namedprocess_namegroup_*` with `groupname` |
| `systemd` | `node_systemd_units` by `state`, and `node_systemd_unit_state` with `state="failed"` for each failed unit. Off by default |

`namedprocess_namegroup_*` has a group for each process the configuration names, 50 at most, whether or not it runs. It also has 15 groups by program name: the ones that used the most CPU in the cycle or hold the most memory. A machine has at most 64 network devices, 64 disks, 64 file systems and 50 failed units in its metrics.

### Security events {#security-collection}

| Kind | Read from | Otherwise | What the other way misses |
| --- | --- | --- | --- |
| `logins` | The journal's files | The auth log, `/var/log/auth.log` or `/var/log/secure` | Nothing. Without both, logins are not collected |
| `processes` | The kernel's proc connector | `/proc`, once a collection cycle | A process that starts and ends within one cycle, and a program that replaces a running one |
| `ports` | `/proc/net`, once a collection cycle | | A port opened and closed within one cycle. UDP ports in the range for outgoing traffic are left out |
| `files` | inotify, and every file again each 5 minutes | Every file again each minute | A change made and undone between two readings |

A command line is sent up to 512 bytes. Of a watched file only the SHA-256, the mode and the owner are sent. At most 2,000 files are watched, and 50 process starts a second are sent.

The collector runs as its own account with [three capabilities](collector.md#capabilities).

## Alerts {#alert-rules}

Beacon judges the alerts below whose source is Beacon, and evaluates the [alert rules](alert-rules.md), which have a table of their own for the [built-in rules](alert-rules.md#builtin). The alerts from `cdn.yml` and `meta.yml` need [vmalert](deployment.md#vmalert), which evaluates the rules in `deploy/rules/`.

| Alert | Severity | From | When |
| --- | --- | --- | --- |
| `ServiceDown` | The monitor's | Beacon | A monitor is down |
| `ServiceDegraded` | `warning` | Beacon | At least two locations fail, but fewer than half, for 5 minutes |
| `MainlandPathDegraded` | `warning` | Beacon | All locations in mainland China fail and the others succeed, for 5 minutes |
| `CertificateExpiring` | `warning`, `critical` | Beacon | A certificate expires within the monitor's days (`warning`) or within 7 days (`critical`) |
| `DomainExpiring` | `warning`, `critical` | Beacon | The same for a domain |
| `ProbeLocationDown` | `warning` | Beacon | A location sent nothing for 15 minutes |
| `ResourceExpiring` | `warning`, `critical` | Beacon | A resource expires within 30 days (`warning`) or within 7 days (`critical`) |
| `MachineDown` | `warning` | Beacon | A machine's [collector](collector.md#state) sent nothing for three collection intervals, and at least 60 seconds |
| `OwnerRoleGiven` | `warning` | Beacon | A person or an agent was given the role **Owner** |
| `SignInFailures` | `warning` | Beacon | Sign-ins fail repeatedly from one address or on one account |
| `SecretReadsUnusual` | `warning` | Beacon | An agent reads many secrets |
| `SecretReflected` | `warning` | Beacon | A service gave a secret back to whoever used it in a request |
| `UnexpectedLogin` | `critical` | Beacon | A login to a machine came from an address that is neither Beacon's nor trusted, or followed failed logins from its address: [security events](security-events.md#alerts) |
| `LoginBruteForce` | `info` | Beacon | 10 logins from one address failed on a machine within 5 minutes |
| `SuspiciousProcess` | `critical` | Beacon | A process runs from a temporary directory or a deleted executable, or a server started a shell |
| `ListeningPortOpened` | `warning` | Beacon | A machine listens on a port that is new to it |
| `WatchedFileChanged` | `warning`, `critical` | Beacon | A watched file changed; `critical` for the files that say who signs in and who is root |
| `CDNNodeOutOfRotation` | `warning` | `cdn.yml` | A node works, but its DNS rotation leaves it out |
| `CDNStandbyInRotation` | `info` | `cdn.yml` | A standby node is in the rotation |
| `CDNRotationUnknownAddress` | `warning` | `cdn.yml` | The rotation has an address of no location |
| `CDNRotationResolveFailing` | `warning` | `cdn.yml` | The rotation does not resolve |
| `Watchdog` | `none` | `meta.yml` | Always fires, and is not shown. While it arrives, the rule engine works |
| `VMAlertRuleErrors` | `warning` | `meta.yml` | vmalert cannot evaluate a rule |
| `VictoriaMetricsDiskLow` | `warning` | `meta.yml` | VictoriaMetrics has less than 5 GB of disk left |
| `GatewayErrors` | `warning` | `meta.yml` | The address for machines answers with server errors for 10 minutes |
| `ProbeQueueBacklog` | `warning` | `meta.yml` | A probe location has over 8 MB of results waiting to be sent |

### Custom rules {#own-rules}

Write a rule of your own as an [alert rule](alert-rules.md) in Beacon, which also [imports rule files](alert-rules.md#files). The rest of this section is for rules that vmalert evaluates.

Such a rule needs the labels `severity` (`critical`, `warning` or `info`) and `service`, and the annotation `summary`. `description` is shown too.

```yaml
groups:
  - name: disk
    rules:
      - alert: DiskFull
        expr: node_filesystem_avail_bytes / node_filesystem_size_bytes < 0.1
        for: 10m
        labels: {severity: warning, service: storage}
        annotations: {summary: "{{ $labels.host }} has less than 10% of disk left"}
```

Point vmalert at Beacon. `beacon config rules-token` prints the token.

```bash
vmalert '-rule=/etc/vmalert/rules/*.yml' -datasource.url=http://victoriametrics:8428 \
  -notifier.url=http://beacon:17006 -notifier.bearerTokenFile=/etc/vmalert/rules-token
```

### Security alerts {#security-alerts}

The limits are fixed. Each alert can be turned off under **Monitoring › Notification rules**, or with `own_alerts_off` in the section `alerting` of the settings. What happens while one is off is not told of later.

| Alert | Fires | Ends |
| --- | --- | --- |
| `OwnerRoleGiven` | When the role is given, even if it is taken back at once. Not for the first owner, for those who had the role before the upgrade, nor when an owner gives it to an agent of their own | After 24 hours, or when the role is taken back, at the earliest an hour after it was given |
| `SignInFailures` | At 10 wrong passwords, codes or passkeys within 10 minutes. Each address and each account is counted by itself, and an IPv6 address by its /64. SSH keys that are refused do not count | 30 minutes after there were last as many |
| `SecretReadsUnusual` | When one agent reads or [links](vault.md#links) 10 different items within 10 minutes, or exports any. A secret that `beacon vault run` gives to a program counts too. Use in a request, a command or a file on a machine does not, nor do people's reads | 30 minutes after there were last as many |
| `SecretReflected` | Each time the answer to a [request with a secret](vault.md#use-request) holds the secret. The answer is withheld, and the item is locked for whoever may not read it until someone [resumes its use](vault.md#use-request) | After an hour |

The alert's page and its Feishu card link to the person or agent it is about, `about` in the API. `SignInFailures` says only how many addresses and accounts are concerned: which ones is shown to whoever may read the sign-in log (`audit:read` or `accounts:write`).

An owner can end such an alert sooner with **End alert** in the **⋯** menu of its page, or with `raise_alert` and `resolved`. It fires again only when it happens anew.

### Raised alerts {#raised-alerts}

People and agents raise alerts too, with `raise_alert` in MCP or `POST /api/v1/alerts`. This needs `alerts:write` or `alerts:raise`.

- Every notification and page says **Raised by** and the name. Nothing that only Beacon says can be set: neither the names of its own alerts nor the labels `monitor`, `service`, `location`, `instance`, `job` and the others that say what a monitor's alert is about.
- One person, agent or token raises at most 30 alerts an hour, and further ones answer `alerts.rate_limited`. Raising an alert again that still stands does not count.
- A raised alert starts a self-healing rule only where **Also run for external alerts** is on, whatever the rule's kind. The same goes for an alert sent with an `alerts:send` token.
