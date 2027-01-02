---
description: "Alert rules in Beacon: their fields, the built-in rules for machines, Prometheus rule files and how evaluation behaves."
pageClass: rf-page
---

# Alert rules

An alert rule is a PromQL expression that Beacon evaluates over the metrics it keeps. Each series the expression returns is an alert, which goes through the same [grouping, silences, inhibit rules and notification rules](alert-handling.md) as a monitor's alert, and can start a [self-healing rule](webhooks.md#callback).

The routes are under [Alert rules](api.md#alert-rules) in the REST API. Reading needs `status:read` or `config:write`, changing needs `config:write`. An agent uses the same routes through `search_api` and `call_api`.

## Fields {#fields}

| Field | Default | Values | What it does |
| --- | --- | --- | --- |
| `id` | From the name | Lower-case letters, digits, dots, underscores and dashes, at most 100 | The alerts' label `rule` |
| `name` | | One line, at most 100 characters | The alerts' label `alertname`. Two rules of one name are one alert at two thresholds |
| `enabled` | `true` | | `false` switches the rule off, and its alerts resolve |
| `expr` | | PromQL or MetricsQL, at most 8,000 bytes | The expression with its comparison, such as `node_load1 > 4` |
| `for` | `0s` | `0s`–`30d` | How long a series must be returned before its alert fires |
| `keep_firing_for` | `0s` | `0s`–`30d` | How long an alert keeps firing after its series is gone |
| `interval` | `15s` | `5s`–`1h` | The evaluation interval |
| `severity` | `warning` | `critical`, `warning`, `info` | |
| `labels` | | At most 30, values may be templates | Added to the series' own labels. `alertname`, `severity`, `rule`, `sender` and `no_data` are Beacon's |
| `summary` | The name | A template, at most 2,000 bytes | The alert's title |
| `description` | | A template, at most 2,000 bytes | Shown under the title |
| `machines`, `groups` | All series | Machine names, and machine groups by ID or name, at most 500 together | Only the series whose `host` is one of these machines are evaluated. A group counts with the groups under it |
| `effective.days` | Every day | `0` (Sunday) to `6` | The effective time. Outside it the rule is not evaluated and its alerts resolve |
| `effective.from`, `effective.to` | The whole day | `HH:MM` | A `to` before `from` runs past midnight and belongs to the day it starts on |
| `effective.timezone` | `UTC` | An IANA name | |
| `no_data.severity` | The rule's | `critical`, `warning`, `info` | The no-data alert: a metric the expression names has no series |
| `no_data.after` | `5m` | The interval to `30d` | How long the series must be missing |
| `notify_at_once` | `false` | | The alert is notified without [the group wait](alert-handling.md#grouping) |
| `builtin` | | `host` | Set by Beacon on a [built-in rule](#builtin) |

Durations are written as in Prometheus: `30s`, `5m`, `1h30m`, `1d`.

A rule with a no-data alert must name every metric it reads. When the rule names machines or groups, each of those machines has its own no-data alert, with the label `no_data="true"`.

### Labels of an alert {#labels}

| Label | Value |
| --- | --- |
| `alertname` | The rule's `name` |
| `severity` | The rule's `severity` |
| `rule` | The rule's `id` |
| `machine` | The series' `host`, for a series a machine's collector wrote |
| The series' own | Every label of the series except the metric's name |
| The rule's `labels` | Over the series' own |

The annotations are `summary`, `description`, `expr`, `value` and `for`. Labels and annotations come from the series, so they are text from outside Beacon and are listed under `untrusted`.

### Templates {#templates}

`summary`, `description` and the values of `labels` are templates in the notation of Prometheus rule files.

::: v-pre

| In a template | Gives |
| --- | --- |
| `{{ $labels.host }}`, `{{ .Labels.host }}` | A label of the series |
| `{{ $value }}`, `{{ .Value }}` | The value of the expression |
| `{{ $value \| humanize }}` | With one of `humanize`, `humanize1024`, `humanizeDuration`, `humanizePercentage`, `humanizeTimestamp`, `toUpper`, `toLower` |
| `{{ printf "%.1f" $value }}` | `printf` with one verb |

:::

A template reads the labels and the value of its own series only. A rule with anything else in a template, such as `query` or `range`, is refused when it is saved.

## States {#states}

`GET /alert-rules/{id}` answers the rule with `status`: its health and its alerts (`instances`).

| Health | Meaning |
| --- | --- |
| `ok` | The last evaluation succeeded |
| `error` | The rule cannot be evaluated. `error` says why and `failing_since` since when |
| `outside` | Outside its effective time |
| `off` | Switched off |
| `waiting` | Not evaluated yet |

| State of an alert | Meaning |
| --- | --- |
| `pending` | The series is returned, and `for` has not passed. Nobody is notified |
| `firing` | The series was returned for the whole of `for`. The alert is in the [alert list](api.md#alerts) |

A pending alert whose series is missing from one evaluation starts `for` anew when the series comes back. A firing alert resolves at the first evaluation without its series, or after `keep_firing_for`. Changing a rule's name, expression, severity, labels, machines or groups resolves its alerts, and they start anew.

`POST /alert-rules/test` and `POST /alert-rules/{id}/test` evaluate a rule once and answer the series it returns now, at most 200, each with the alert it would be. Nothing is kept and nobody is notified.

## Evaluation {#evaluation}

The leading instance evaluates each rule on its own interval, with the samples VictoriaMetrics has at that moment. Pending and firing alerts are kept in the database, so a restart or a standby that takes over continues from them.

| When | What happens |
| --- | --- |
| VictoriaMetrics cannot be reached, or refuses the expression | Nothing fires and nothing resolves. Firing alerts stay firing. The rule's health is `error` until an evaluation succeeds |
| A rule is saved while VictoriaMetrics cannot be reached | The rule is kept, and the answer carries a warning |
| VictoriaMetrics refuses the expression of a rule being saved | `alert_rule.expression` (422), and nothing is kept |
| Beacon was stopped, or evaluation failed for more than a minute and three intervals | The time nobody evaluated does not count towards `for` |

## Built-in rules {#builtin}

These 22 rules are in force on every installation, for the machines that have a [collector](collector.md). They read the collector's [metrics](metrics.md#collector), so a machine without a collector raises none of them. All are evaluated every 15 seconds.

| Alert<br>Rule ID | Expression | For | Severity |
| --- | --- | --- | --- |
| `HostHighCpuUsage`<br>`host-high-cpu-usage` | `sum without (mode) (avg without (cpu) (rate(node_cpu_seconds_total{mode!~"idle\|iowait"}[2m]))) * 100 > 90` | `5m` | `warning` |
| `HostCpuLoadSaturation`<br>`host-cpu-load-saturation` | `node_load1 / count without (cpu, mode) (node_cpu_seconds_total{mode="idle"}) > 2` | `10m` | `warning` |
| `HostOutOfMemory`<br>`host-out-of-memory` | `node_memory_MemAvailable_bytes / node_memory_MemTotal_bytes < 0.10` | `2m` | `warning` |
| `HostOutOfMemory`<br>`host-out-of-memory-critical` | `node_memory_MemAvailable_bytes / node_memory_MemTotal_bytes < 0.05` | `2m` | `critical` |
| `HostSwapIsFillingUp`<br>`host-swap-filling-up` | `((1 - (node_memory_SwapFree_bytes / node_memory_SwapTotal_bytes)) * 100 > 80) and node_memory_SwapTotal_bytes > 0` | `2m` | `warning` |
| `HostOutOfDiskSpace`<br>`host-out-of-disk-space` | `(node_filesystem_avail_bytes{fstype!~"^(fuse.*\|tmpfs\|cifs\|nfs)"} / node_filesystem_size_bytes < 0.10) and on (host, device, mountpoint) node_filesystem_readonly == 0` | `2m` | `warning` |
| `HostOutOfDiskSpace`<br>`host-out-of-disk-space-critical` | `(node_filesystem_avail_bytes{fstype!~"^(fuse.*\|tmpfs\|cifs\|nfs)"} / node_filesystem_size_bytes < 0.05) and on (host, device, mountpoint) node_filesystem_readonly == 0` | `2m` | `critical` |
| `HostDiskMayFillIn24Hours`<br>`host-disk-may-fill-in-24-hours` | `predict_linear(node_filesystem_avail_bytes{fstype!~"^(fuse.*\|tmpfs\|cifs\|nfs)"}[3h], 86400) <= 0 and node_filesystem_avail_bytes > 0 and on (host, device, mountpoint) node_filesystem_readonly == 0` | `2m` | `warning` |
| `HostOutOfInodes`<br>`host-out-of-inodes` | `(node_filesystem_files_free / node_filesystem_files < 0.10 and on (host, device, mountpoint) node_filesystem_readonly == 0) and node_filesystem_files > 0` | `2m` | `warning` |
| `HostFilesystemDeviceError`<br>`host-filesystem-device-error` | `node_filesystem_device_error{fstype!~"^(fuse.*\|tmpfs\|cifs\|nfs)"} == 1` | `2m` | `critical` |
| `HostFilesystemReadOnly`<br>`host-filesystem-read-only` | `node_filesystem_readonly{fstype!~"^(fuse.*\|tmpfs\|cifs\|nfs\|squashfs\|iso9660\|erofs\|romfs\|cramfs)"} == 1` | `2m` | `warning` |
| `HostFileDescriptorsLimit`<br>`host-file-descriptors-limit` | `node_filefd_allocated * 100 / node_filefd_maximum > 90` | `2m` | `critical` |
| `HostOomKillDetected`<br>`host-oom-kill-detected` | `increase(node_vmstat_oom_kill[30m]) > 0` | `0s` | `warning` |
| `HostUnusualDiskIo`<br>`host-unusual-disk-io` | `rate(node_disk_io_time_seconds_total[5m]) > 0.8` | `5m` | `warning` |
| `HostNetworkReceiveErrors`<br>`host-network-receive-errors` | `(rate(node_network_receive_errs_total[2m]) / rate(node_network_receive_packets_total[2m]) > 0.01) and rate(node_network_receive_packets_total[2m]) > 0` | `2m` | `warning` |
| `HostNetworkTransmitErrors`<br>`host-network-transmit-errors` | `(rate(node_network_transmit_errs_total[2m]) / rate(node_network_transmit_packets_total[2m]) > 0.01) and rate(node_network_transmit_packets_total[2m]) > 0` | `2m` | `warning` |
| `HostConntrackLimit`<br>`host-conntrack-limit` | `(node_nf_conntrack_entries / node_nf_conntrack_entries_limit > 0.8) and node_nf_conntrack_entries_limit > 0` | `5m` | `warning` |
| `HostClockSkew`<br>`host-clock-skew` | `(node_timex_offset_seconds > 0.05 and deriv(node_timex_offset_seconds[5m]) >= 0) or (node_timex_offset_seconds < -0.05 and deriv(node_timex_offset_seconds[5m]) <= 0)` | `10m` | `warning` |
| `HostClockNotSynchronising`<br>`host-clock-not-synchronising` | `min_over_time(node_timex_sync_status[5m]) == 0` | `10m` | `warning` |
| `HostProcessNotRunning`<br>`host-process-not-running` | `namedprocess_namegroup_num_procs == 0` | `30s` | `critical` |
| `HostSystemdServiceCrashed`<br>`host-systemd-service-crashed` | `node_systemd_unit_state{state="failed"} == 1` | `0s` | `warning` |
| `HostRebooted`<br>`host-rebooted` | `(time() - node_boot_time_seconds) < 180` | `0s` | `info` |

| About | Detail |
| --- | --- |
| Two thresholds | `HostOutOfMemory` and `HostOutOfDiskSpace` are two rules each. While the critical one fires, [the default inhibit rule](alert-handling.md#inhibit-rules) mutes the warning of the same machine |
| Notified at once | `HostOomKillDetected` and `HostProcessNotRunning` have `notify_at_once` |
| `HostProcessNotRunning` | Fires for the processes named in the [collection configuration](collector.md#collection) |
| `HostSystemdServiceCrashed` | Needs the collector plugin `systemd`, which is off by default |
| Changing one | `PUT` or `PATCH` keeps the changed rule under the same ID, and `changed` marks it in the list |
| Switching one off | `PATCH` with `{"enabled": false}` |
| Going back | `DELETE` removes the change, and the rule is as shipped again. A rule as shipped cannot be removed (`alert_rule.builtin`) |

## Rule files {#files}

`POST /alert-rules/import` takes the text of a Prometheus rule file in `file`, and `GET /alert-rules/export` answers one.

```yaml
groups:
  - name: host
    interval: 30s
    rules:
      - alert: DiskFull
        expr: node_filesystem_avail_bytes / node_filesystem_size_bytes < 0.1
        for: 10m
        labels: {severity: warning}
        annotations: {summary: "{{ $labels.host }} has less than 10% of disk left"}
```

| In the file | Becomes |
| --- | --- |
| `alert` | `name`, and the `id` from it. A name that occurs twice gets the severity after it |
| The group's `interval` | `interval` |
| `expr`, `for`, `keep_firing_for` | The same fields |
| The label `severity` | `severity`. Another value than the three becomes `warning`, with a warning in the answer |
| Other labels | `labels` |
| The annotations `summary` and `description` | The same fields. `description` is also taken from `message` |
| Other annotations, other settings of a group | Left out, and listed in `warnings` |
| A recording rule (`record`) | The whole file is refused (`alert_rule.file`), naming the rule |

An import is one change. A rule whose ID exists is replaced. `dry_run` answers the rules and the warnings and keeps nothing. A file holds at most 1,000 rules.

The export has every rule that is switched on, built-in ones included, in one group for each interval. A rule file has no place for `machines`, `groups`, `effective`, `no_data` and `notify_at_once`, so the export names them in comments at the top.

Rules that people added or changed are also in `monitors/alert_rules.yaml` of [`beacon config export`](catalogue.md).

## History {#history}

Every change of a rule is a version of the configuration. `GET /alert-rules/{id}/history` lists a rule's versions, and `POST /alert-rules/{id}/history/{version}/revert` undoes one as a new change.
