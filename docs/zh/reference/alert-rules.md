---
sourceHash: sha256-ebb1e332
description: "Beacon 的告警规则：字段、内置的机器规则、Prometheus 规则文件，以及规则的计算方式。"
pageClass: rf-page
---

# 告警规则

告警规则是一条 PromQL 表达式，由 Beacon 在自己保存的指标上计算。表达式返回的每条序列是一条告警，与监控项的告警一样经过[分组、静默、抑制规则和通知规则](alert-handling.md)，也能触发[自愈规则](webhooks.md#callback)。

接口在 REST API 的[告警规则](api.md#alert-rules)下。读取需要 `status:read` 或 `config:write`，修改需要 `config:write`。Agent 通过 `search_api` 和 `call_api` 使用同一组接口。

## 字段 {#fields}

| 字段 | 默认值 | 取值 | 作用 |
| --- | --- | --- | --- |
| `id` | 由名称生成 | 小写字母、数字、点、下划线和短横线，最长 100 个字符 | 告警的 `rule` 标签 |
| `name` | | 一行，最长 100 个字符 | 告警的 `alertname` 标签。同名的两条规则是同一告警的两档阈值 |
| `enabled` | `true` | | `false` 为停用，规则的告警随之恢复 |
| `expr` | | PromQL 或 MetricsQL，最长 8,000 字节 | 带比较条件的表达式，例如 `node_load1 > 4` |
| `for` | `0s` | `0s`–`30d` | 持续时长：序列连续返回这么久才触发告警 |
| `keep_firing_for` | `0s` | `0s`–`30d` | 序列消失后，告警继续触发的时间 |
| `interval` | `15s` | `5s`–`1h` | 执行频率 |
| `severity` | `warning` | `critical`、`warning`、`info` | |
| `labels` | | 最多 30 个，值可以是模板 | 加在序列自带的标签上。`alertname`、`severity`、`rule`、`sender` 和 `no_data` 由 Beacon 设置 |
| `summary` | 规则名称 | 模板，最长 2,000 字节 | 告警的标题 |
| `description` | | 模板，最长 2,000 字节 | 显示在标题下方 |
| `machines`、`groups` | 全部序列 | 机器名称，机器组的 ID 或名称，合计最多 500 个 | 只计算 `host` 属于这些机器的序列。机器组包含它的下级组 |
| `effective.days` | 每天 | `0`（周日）到 `6` | 生效时间。生效时间之外不计算规则，已有的告警恢复 |
| `effective.from`、`effective.to` | 全天 | `HH:MM` | `to` 早于 `from` 表示跨过午夜，算在开始的那一天 |
| `effective.timezone` | `UTC` | IANA 时区名 | |
| `no_data.severity` | 规则的级别 | `critical`、`warning`、`info` | 无数据告警：表达式用到的指标没有任何序列 |
| `no_data.after` | `5m` | 执行频率到 `30d` | 序列缺失多久后告警 |
| `notify_at_once` | `false` | | 立即通知：告警不经过[分组等待](alert-handling.md#grouping) |
| `builtin` | | `host` | [内置规则](#builtin)的标记，由 Beacon 设置 |

时长的写法与 Prometheus 相同：`30s`、`5m`、`1h30m`、`1d`。

设置了无数据告警的规则，表达式必须写出用到的每个指标名。规则指定了机器或机器组时，每台机器各有一条无数据告警，带标签 `no_data="true"`。

### 告警的标签 {#labels}

| 标签 | 值 |
| --- | --- |
| `alertname` | 规则的 `name` |
| `severity` | 规则的 `severity` |
| `rule` | 规则的 `id` |
| `machine` | 序列的 `host`，仅限机器采集器上报的序列 |
| 序列自带的标签 | 除指标名以外的全部标签 |
| 规则的 `labels` | 覆盖序列自带的同名标签 |

注解有 `summary`、`description`、`expr`、`value` 和 `for`。标签和注解来自序列，属于外部文本，列在 `untrusted` 下。

### 模板 {#templates}

`summary`、`description` 和 `labels` 的值是模板，写法与 Prometheus 规则文件相同。

::: v-pre

| 模板写法 | 结果 |
| --- | --- |
| `{{ $labels.host }}`、`{{ .Labels.host }}` | 序列的一个标签 |
| `{{ $value }}`、`{{ .Value }}` | 表达式的值 |
| `{{ $value \| humanize }}` | 可用的函数：`humanize`、`humanize1024`、`humanizeDuration`、`humanizePercentage`、`humanizeTimestamp`、`toUpper`、`toLower` |
| `{{ printf "%.1f" $value }}` | `printf`，只支持一个格式符 |

:::

模板只能读取所在序列的标签和值。模板里有其他内容（例如 `query` 或 `range`）的规则，保存时会被拒绝。

## 状态 {#states}

`GET /alert-rules/{id}` 返回规则和它的 `status`：规则的运行状态和当前的告警（`instances`）。

| 运行状态 | 含义 |
| --- | --- |
| `ok` | 最近一次计算成功 |
| `error` | 规则无法计算。`error` 是原因，`failing_since` 是开始时间 |
| `outside` | 不在生效时间内 |
| `off` | 已停用 |
| `waiting` | 尚未计算 |

| 告警的状态 | 含义 |
| --- | --- |
| `pending` | 序列已返回，持续时长未满，不通知任何人 |
| `firing` | 序列在整个持续时长内都有返回。告警出现在[告警列表](api.md#alerts)里 |

`pending` 的告警只要有一次计算没有返回它的序列，序列再次出现时持续时长重新计算。`firing` 的告警在第一次没有返回序列的计算时恢复，设置了 `keep_firing_for` 则在这段时间之后恢复。修改规则的名称、表达式、级别、标签、机器或机器组，现有告警会恢复并重新开始。

`POST /alert-rules/test` 和 `POST /alert-rules/{id}/test` 立即计算一次规则，返回当前命中的序列（最多 200 条）和每条序列对应的告警。不保存任何内容，也不发通知。

## 计算 {#evaluation}

规则由主实例按各自的执行频率计算，使用 VictoriaMetrics 当时已有的样本。`pending` 和 `firing` 的告警保存在数据库里，重启或备用实例接管后从原有状态继续。

| 情况 | 结果 |
| --- | --- |
| VictoriaMetrics 无法访问，或拒绝表达式 | 不触发新告警，也不恢复已有告警，已触发的保持触发。规则的运行状态是 `error`，直到计算成功 |
| 保存规则时 VictoriaMetrics 无法访问 | 规则照常保存，响应里带一条警告 |
| 保存规则时 VictoriaMetrics 拒绝表达式 | 返回 `alert_rule.expression`（422），不保存 |
| Beacon 停止运行，或计算失败超过一分钟且超过三个执行周期 | 没有计算的这段时间不计入持续时长 |

## 内置规则 {#builtin}

以下 22 条规则在每个安装里默认生效，适用于装有[采集器](collector.md)的机器。规则读取采集器上报的[指标](metrics.md#collector)，没有采集器的机器不会触发。执行频率都是 15 秒。

| 告警<br>规则 ID | 表达式 | 持续时长 | 级别 |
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

| 事项 | 说明 |
| --- | --- |
| 两档阈值 | `HostOutOfMemory` 和 `HostOutOfDiskSpace` 各有两条规则。`critical` 触发期间，[默认的抑制规则](alert-handling.md#inhibit-rules)会抑制同一台机器的 `warning` |
| 立即通知 | `HostOomKillDetected` 和 `HostProcessNotRunning` 设置了 `notify_at_once` |
| `HostProcessNotRunning` | 针对[采集配置](collector.md#collection)里指定的进程 |
| `HostSystemdServiceCrashed` | 需要采集插件 `systemd`，默认关闭 |
| 修改 | 用 `PUT` 或 `PATCH`。修改后的规则沿用原来的 ID，在列表里标为 `changed` |
| 停用 | `PATCH`，内容为 `{"enabled": false}` |
| 恢复默认 | `DELETE` 去掉修改，规则恢复为内置的内容。未修改的内置规则不能删除（`alert_rule.builtin`） |

## 规则文件 {#files}

`POST /alert-rules/import` 在 `file` 里接收 Prometheus 规则文件的文本，`GET /alert-rules/export` 返回规则文件。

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

| 文件里的内容 | 导入后 |
| --- | --- |
| `alert` | `name`，并据此生成 `id`。文件里重名的规则，`id` 后面加上级别 |
| 分组的 `interval` | `interval` |
| `expr`、`for`、`keep_firing_for` | 同名字段 |
| 标签 `severity` | `severity`。三个级别之外的值改为 `warning`，并在响应里给出警告 |
| 其他标签 | `labels` |
| 注解 `summary` 和 `description` | 同名字段。`description` 也可以取自 `message` |
| 其他注解和分组的其他设置 | 不导入，列在 `warnings` 里 |
| 记录规则（`record`） | 整个文件被拒绝（`alert_rule.file`），并指出是哪条规则 |

一次导入是一次变更。ID 已存在的规则会被替换。加上 `dry_run` 只返回规则和警告，不保存。一个文件最多 1,000 条规则。

导出包含所有启用的规则，内置规则也在内，每种执行频率一个分组。规则文件无法表示 `machines`、`groups`、`effective`、`no_data` 和 `notify_at_once`，导出时写在文件开头的注释里。

新增和修改过的规则也在 [`beacon config export`](catalogue.md) 的 `monitors/alert_rules.yaml` 里。

## 变更历史 {#history}

规则的每次修改都是配置的一个版本。`GET /alert-rules/{id}/history` 列出一条规则的各个版本，`POST /alert-rules/{id}/history/{version}/revert` 撤销其中一次修改，撤销本身也是一次新的变更。
