---
sourceHash: sha256-f97ccca3
description: "Beacon 和拨测节点的指标，以及自带的告警规则。"
pageClass: rf-page rf-names-page
---

<script setup>
import "../../.vitepress/reference/ref.css"
</script>

# 指标

指标保存在 VictoriaMetrics。可以通过 Beacon [查询](#queries)，直接在那里查询，也可以用带 `metrics:read` 的令牌在[机器上报地址](api.md#the-gateway)查询。

## 查询 {#queries}

| 方式 | 说明 |
| --- | --- |
| REST | `GET /api/v1/metrics/query`、`/query_range`、`/series`、`/labels` 和 `/label/{name}/values`，即 Prometheus API，参数和响应格式不变。支持 PromQL 和 MetricsQL |
| MCP | `query_metrics`，参数 `query`；查询一段时间时加 `start`、`end` 和 `step`。最多返回 200 条序列、2,000 个点和 48 KB，截断时会说明 |

两种方式都需要 `metrics:read` 或 `status:read`。[接口](api.md#metric-queries)在 REST API 里。

| 调用方 | 能读取 |
| --- | --- |
| 可以访问全部机器 | 所有机器的序列 |
| 可以访问部分机器 | 这些机器的序列，按 `host` 标签区分 |
| 有 `status:read` | 另可读取不属于任何机器的序列：Beacon 自身的指标和监控项的检测结果 |
| 既没有机器，也没有 `status:read` | 空结果 |

范围限制由 VictoriaMetrics 加在查询的每个选择器上，换一种写法也读不到其他机器的序列。

查询当前时刻附近的数据，结果最多滞后 30 秒，因为 VictoriaMetrics 要等样本到齐。告警规则计算时使用当时已有的样本。

| 错误 | 状态码 | 含义 |
| --- | --- | --- |
| `metrics.bad_query` | 422 | VictoriaMetrics 拒绝这条查询，原因在 `error` 里 |
| `metrics.too_large` | 422 | 结果超过 32 MiB |
| `metrics.unavailable` | 502、503、504 | VictoriaMetrics 没有配置、无法访问或响应过慢 |

## Beacon {#beacon}

17001 端口的 `GET /metrics`，只响应直接连接。标签 `job` 是 `beacon`。

| 指标 | 标签 | 含义 |
| --- | --- | --- |
| `beacon_build_info` | `version`、`go` | 运行中的版本 |
| `beacon_start_time_seconds` |  | 启动时间 |
| `beacon_bridge_ready` |  | 告警能送达时为 1 |
| `beacon_alert_groups_firing` | `severity` | 未恢复的告警数，与控制台一致 |
| `beacon_alerts_firing` |  | 分组前未恢复的告警数 |
| `beacon_notifications_total` | `channel`、`result` | 已发送的通知，`result` 为 `ok` 或 `error`。通知渠道记为 `channel:` 加渠道 ID，由旧版设置转成的渠道记为 `notification_webhook` 或 `slack`。其余为 `feishu`、`feishu-patch`（更新卡片）、`feishu-buzz`、`feishu-bot`、`pushover`、`pushover-cancel`、`bark` 和 `agent`（告警回调） |
| `beacon_feishu_api_calls` |  | 本月调用飞书应用的次数 |
| `beacon_monitor_status` | `monitor`、`type`、`state` | 监控项所处的状态为 1，其余为 0：`up`、`down`、`degraded`、`pending`、`maintenance`、`paused`、`unknown` |
| `beacon_monitor_response_seconds` | `monitor`、`type` | 最近一次成功检测的响应时间 |
| `beacon_monitor_uptime_ratio` | `monitor`、`type`、`window` | `24h`、`7d`、`30d` 和 `1y` 的可用率，0 到 1 |
| `beacon_monitor_cert_expiry_timestamp_seconds` | `monitor`、`type` | 证书到期时间 |
| `beacon_monitor_domain_expiry_timestamp_seconds` | `monitor`、`type` | 域名到期时间 |
| `beacon_monitor_up` | `monitor`、`service` | 推送监控项和分组是否正常，1 或 0。每分钟写入 VictoriaMetrics，不在 `/metrics` 里 |
| `beacon_expected_location` | `location`、`region`、`network` | 应当上报的拨测节点为 1 |
| `beacon_probe_now_requests_open` |  | 等待结果的立即检测 |
| `beacon_probe_now_requests_total` |  | 立即检测的次数 |
| `beacon_probe_now_answers_total` | `location` | 对立即检测的回应 |
| `beacon_probe_now_missing_total` | `location` | 超时未回应的次数 |
| `beacon_resource_expiry_timestamp_seconds` | `resource`、`kind` | [资源](catalogue.md#resources)到期时间 |
| `beacon_rotation_resolve_success` | `rotation` | DNS 轮询能解析时为 1 |
| `beacon_rotation_members` | `rotation` | 解析出的地址数 |
| `beacon_location_in_rotation` | `location`、`rotation`、`role` | 拨测节点的地址在这个轮询里时为 1 |
| `beacon_rotation_unknown_address` | `rotation`、`address` | 轮询里不属于任何拨测节点的地址 |
| `beacon_token_expiry_timestamp_seconds` | `token`、`subject` | 令牌到期时间，长期有效的令牌没有 |
| `beacon_ssh_machines` |  | 机器数 |
| `beacon_ssh_connector_machines` |  | 主动连接 Beacon（NAT 后）的机器数 |
| `beacon_ssh_connectors` |  | 其中已连接的数量 |
| `beacon_ssh_open` |  | 打开的 SSH 连接和工具调用 |
| `beacon_ssh_paused` |  | 访问暂停时为 1 |
| `beacon_ssh_sessions_total` | `kind`、`via` | 会话数 |
| `beacon_ssh_connections_refused_total` | `reason` | 被拒绝的 SSH 连接：`blocked`（多次登录失败）、`busy`（同时进行的登录太多） |
| `beacon_audit_write_failures_total` |  | 未能写入的操作日志 |
| `beacon_security_events_dropped_total` | `why` | 未存入的机器[安全事件](security-events.md#budget)：机器超出限额时为事件类型，另有 `invalid`、`old` |
| `beacon_security_events_duplicates_total` |  | 带有已存入事件的 `id`、再次发来的安全事件，只存入一次 |
| `beacon_gateway_requests_total` | `route`、`code` | [机器上报地址](api.md#the-gateway)收到的请求 |
| `beacon_gateway_last_write_timestamp_seconds` | `subject` | 拨测节点或主机最近上报的时间 |
| `beacon_gateway_samples_dropped_total` | `subject`、`reason` | 丢弃的样本：`syntax`、`name_label`（用 `__name__` 命名）、`labels`（标签重复）、`too_many_labels`（超过 64 个）、`heartbeat`（属于其他机器）、`reserved`（规则引擎的名称） |
| `beacon_gateway_changes_limited_total` |  | 每分钟超过 60 个而被拒绝的变更事件 |
| `beacon_gateway_alerts_limited_total` | `token` | 每分钟超过 120 次而被拒绝的告警提交 |
| `beacon_gateway_alerts_capped_total` | `token` | 一次超过 200 条而丢弃的告警 |
| `beacon_gateway_alerts_dropped_total` | `token` | 只有规则引擎能发、别的令牌发来就丢弃的告警：`Watchdog` 和级别 `none` |
| `beacon_router_alerts_capped_total` | `sender`、`reason` | 同一令牌超过 500 条（`alerts`）或 50 组（`groups`）而丢弃的告警 |
| `go_goroutines` |  | Goroutine 数 |
| `go_memstats_heap_inuse_bytes` |  | 使用中的堆内存 |
| `go_memstats_sys_bytes` |  | 向系统申请的内存 |
| `process_resident_memory_bytes` |  | 常驻内存 |

## 检测结果 {#probes}

这些指标都带有标签 `job="probe"`、`location`、`region`、`network` 和 `host`。检测结果还带有 `monitor`、`service`、`severity`、`failure_domain`、`module` 和监控项自己的标签。

| 指标 | 标签 | 含义 |
| --- | --- | --- |
| `probe_success` |  | 检测成功时为 1 |
| `probe_duration_seconds` |  | 检测耗时 |
| `probe_failure_info` | `reason` | [失败原因](monitors.md#reasons) |
| `beacon_probe_attempts` |  | 尝试的次数 |
| `probe_http_status_code` |  | HTTP 状态码 |
| `probe_ssl_earliest_cert_expiry` |  | 证书到期时间 |
| `probe_domain_expiry_timestamp_seconds` |  | 域名到期时间 |
| `probe_dns_answer_rrs` |  | DNS：应答中的记录数 |
| `probe_grpc_status_code` |  | gRPC：状态码 |
| `probe_grpc_healthcheck_response` | `serving_status` | gRPC：健康检查的回应 |
| `probe_docker_container_state` | `state` | Docker：容器状态 |
| `probe_snmp_value` |  | SNMP：数值型的返回值 |
| `probe_game_players` |  | 游戏服务器：在线人数 |
| `probe_game_max_players` |  | 游戏服务器：人数上限 |
| `probe_tailscale_latency_seconds` |  | Tailscale：往返时间 |
| `probe_tailscale_direct` |  | Tailscale：直连为 1，中继为 0 |
| `beacon_heartbeat_last_success_timestamp_seconds` | `heartbeat` | 任务最近一次上报的时间 |
| `node_*` |  | 主机：CPU、负载、内存、磁盘、文件系统、网络和时钟 |

用 `beacon enroll host` 登记的主机带有 `job="host"` 和 `host`。任务用自己的令牌上报时，`job` 是 `heartbeat`。

## 拨测程序 {#probe-agent}

| 指标 | 标签 | 含义 |
| --- | --- | --- |
| `beacon_probe_build_info` | `version` | 拨测程序的版本 |
| `beacon_probe_targets` |  | 检测的目标数 |
| `beacon_probe_queue_batches` |  | 等待上报的批次 |
| `beacon_probe_queue_bytes` |  | 等待上报的大小 |
| `beacon_probe_push_errors_total` |  | 上报失败的次数 |
| `beacon_probe_last_push_timestamp_seconds` |  | 最近一次上报的时间 |
| `beacon_probe_collection_interval_seconds` |  | 生效的采集频率，Beacon 下发采集配置后才有 |
| `beacon_probe_security_collecting` | `kind`、`source` | 正在采集这类安全事件为 1，无法采集为 0。`source` 是采集方式 |
| `beacon_probe_events_dropped_total` |  | 因产生过快而丢弃的安全事件数 |

## 采集器 {#collector}

机器上的 beacon-probe，由 [Beacon 安装](collector.md)。[采集配置](collector.md#collection)由 Beacon 下发：采集频率、采集插件和安全事件。每条序列都带有 `host`（机器名称）和 `job="host"`。指标名与 node_exporter 和 process-exporter 相同，为它们编写的规则和仪表盘可以直接使用。没有采集配置时，采集器每分钟上报前七个插件的主机指标。

| 采集插件 | 指标 |
| --- | --- |
| `cpu` | `node_cpu_seconds_total`、`node_cpu_online`、`node_load1`、`node_load5`、`node_load15` |
| `memory` | `node_memory_*_bytes`，`/proc/meminfo` 的 20 个字段 |
| `filesystem` | `node_filesystem_size_bytes`、`_free_bytes`、`_avail_bytes`、`_files`、`_files_free`、`_readonly`、`_device_error` |
| `disk` | `node_disk_*`，只含整块磁盘 |
| `network` | `node_network_*_total`，不含 `lo` 和 `veth*` |
| `pressure` | `node_pressure_*_seconds_total` |
| `time` | `node_time_seconds`、`node_boot_time_seconds`、`node_timex_sync_status`、`node_timex_offset_seconds` |
| `filefd` | `node_filefd_allocated`、`node_filefd_maximum` |
| `vmstat` | `node_vmstat_oom_kill`、`_pgmajfault`、`_pgfault`、`_pswpin`、`_pswpout`、`_pgpgin`、`_pgpgout` |
| `netstat` | `node_netstat_Tcp_*`、`node_netstat_Udp_*`、`node_netstat_TcpExt_*`，共 15 个字段 |
| `sockstat` | `node_sockstat_sockets_used`、`node_sockstat_TCP_*`、`node_sockstat_UDP_inuse` |
| `conntrack` | `node_nf_conntrack_entries`、`node_nf_conntrack_entries_limit` |
| `stat` | `node_procs_running`、`node_procs_blocked`、`node_context_switches_total`、`node_forks_total`、`node_intr_total` |
| `processes` | `node_processes_state`、`_pids`、`_threads`，以及带 `groupname` 的 `namedprocess_namegroup_*` |
| `systemd` | 按 `state` 统计的 `node_systemd_units`，每个失败的单元一条 `state="failed"` 的 `node_systemd_unit_state`。默认关闭 |

采集配置里指定的每个进程在 `namedprocess_namegroup_*` 中各有一组，最多 50 组，进程未运行时也有。另有 15 组按程序名划分：本周期占用 CPU 最多或内存最多的程序。每台机器的指标最多包含 64 个网卡、64 块磁盘、64 个文件系统和 50 个失败的单元。

### 安全事件 {#security-collection}

| 类型 | 来源 | 备用方式 | 备用方式会漏掉 |
| --- | --- | --- | --- |
| `logins` | journal 文件 | 认证日志 `/var/log/auth.log` 或 `/var/log/secure` | 无。两者都没有时不采集登录 |
| `processes` | 内核的 proc connector | 每个采集周期读取一次 `/proc` | 在一个周期内启动并结束的进程，以及替换了运行中进程的程序 |
| `ports` | 每个采集周期读取一次 `/proc/net` | | 在一个周期内打开又关闭的端口。出站端口范围内的 UDP 端口不计入 |
| `files` | inotify，另外每 5 分钟重新读取全部文件 | 每分钟重新读取全部文件 | 两次读取之间改动后又改回的内容 |

命令行最多发送 512 字节。被监控的文件只发送 SHA-256、权限和属主。最多监控 2,000 个文件，每秒最多发送 50 个进程启动事件。

采集器以自己的账号运行，带[三项能力](collector.md#capabilities)。

## 告警 {#alert-rules}

下表中来源为 Beacon 的告警由 Beacon 自己判断。[告警规则](alert-rules.md)也由 Beacon 计算，[内置规则](alert-rules.md#builtin)另有一张表。来源为 `cdn.yml` 和 `meta.yml` 的告警需要安装 [vmalert](deployment.md#vmalert)，由它执行 `deploy/rules/` 里的规则。

| 告警 | 级别 | 来源 | 条件 |
| --- | --- | --- | --- |
| `ServiceDown` | 监控项的级别 | Beacon | 监控项不可用 |
| `ServiceDegraded` | `warning` | Beacon | 至少两个、但不到一半的拨测节点失败，持续 5 分钟 |
| `MainlandPathDegraded` | `warning` | Beacon | 中国大陆的拨测节点全部失败而其他节点正常，持续 5 分钟 |
| `CertificateExpiring` | `warning`、`critical` | Beacon | 证书在监控项设定的天数内到期（`warning`），或 7 天内到期（`critical`） |
| `DomainExpiring` | `warning`、`critical` | Beacon | 域名同上 |
| `ProbeLocationDown` | `warning` | Beacon | 拨测节点 15 分钟没有上报 |
| `ResourceExpiring` | `warning`、`critical` | Beacon | 资源在 30 天内到期（`warning`），或 7 天内到期（`critical`） |
| `MachineDown` | `warning` | Beacon | 机器失联：[采集器](collector.md#state)连续三个采集周期、且至少 60 秒没有上报 |
| `OwnerRoleGiven` | `warning` | Beacon | 有成员或 Agent 被授予**所有者**角色 |
| `SignInFailures` | `warning` | Beacon | 同一地址或同一账号登录连续失败 |
| `SecretReadsUnusual` | `warning` | Beacon | 某个 Agent 大量读取密码 |
| `SecretReflected` | `warning` | Beacon | 在请求里使用密钥时，服务在响应中返回了密钥 |
| `UnexpectedLogin` | `critical` | Beacon | 登录机器的来源既不是 Beacon 也不是可信来源，或者该地址此前多次登录失败，见[安全事件](security-events.md#alerts) |
| `LoginBruteForce` | `info` | Beacon | 一台机器上，同一个地址 5 分钟内登录失败 10 次 |
| `SuspiciousProcess` | `critical` | Beacon | 进程从临时目录或已删除的可执行文件运行，或服务进程启动了 Shell |
| `ListeningPortOpened` | `warning` | Beacon | 机器上出现新的监听端口 |
| `WatchedFileChanged` | `warning`、`critical` | Beacon | 受监控的文件有变更；决定登录和 root 权限的文件为 `critical` |
| `CDNNodeOutOfRotation` | `warning` | `cdn.yml` | 节点正常，但不在 DNS 轮询里 |
| `CDNStandbyInRotation` | `info` | `cdn.yml` | 备用节点在轮询里 |
| `CDNRotationUnknownAddress` | `warning` | `cdn.yml` | 轮询里有不属于任何拨测节点的地址 |
| `CDNRotationResolveFailing` | `warning` | `cdn.yml` | 轮询无法解析 |
| `Watchdog` | `none` | `meta.yml` | 始终触发，不会显示。能收到它就说明规则引擎在工作 |
| `VMAlertRuleErrors` | `warning` | `meta.yml` | vmalert 无法计算规则 |
| `VictoriaMetricsDiskLow` | `warning` | `meta.yml` | VictoriaMetrics 的磁盘剩余不足 5 GB |
| `GatewayErrors` | `warning` | `meta.yml` | 机器上报地址返回服务器错误，持续 10 分钟 |
| `ProbeQueueBacklog` | `warning` | `meta.yml` | 拨测节点等待上报的数据超过 8 MB |

### 自定义规则 {#own-rules}

自己的规则请在 Beacon 里写成[告警规则](alert-rules.md)，也可以[导入规则文件](alert-rules.md#files)。本节以下内容针对由 vmalert 执行的规则。

这类规则要有标签 `severity`（`critical`、`warning` 或 `info`）和 `service`，以及注解 `summary`。`description` 也会显示。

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

让 vmalert 把告警发给 Beacon。令牌用 `beacon config rules-token` 查看。

```bash
vmalert '-rule=/etc/vmalert/rules/*.yml' -datasource.url=http://victoriametrics:8428 \
  -notifier.url=http://beacon:17006 -notifier.bearerTokenFile=/etc/vmalert/rules-token
```

### 安全告警 {#security-alerts}

触发条件是固定的。每一项都可以在**监控 › 通知规则**里关闭，也可以用设置中 `alerting` 部分的 `own_alerts_off` 关闭。关闭期间发生的事，重新开启后不会补发告警。

| 告警 | 触发 | 结束 |
| --- | --- | --- |
| `OwnerRoleGiven` | 授予这个角色时，立即收回也会触发。第一个所有者、升级前已有的所有者，以及所有者授予自己的 Agent 时除外 | 24 小时后，或角色被收回时，但至少持续 1 小时 |
| `SignInFailures` | 10 分钟内输错密码、验证码或通行密钥验证失败共 10 次。每个地址和每个账号分别计数，IPv6 地址按 /64 计算，被拒绝的 SSH 密钥不计入 | 最后一次达到这个次数的 30 分钟后 |
| `SecretReadsUnusual` | 同一个 Agent 10 分钟内读取或[关联](vault.md#links) 10 个不同条目，或导出密码库。`beacon vault run` 交给程序的密钥也计入。用在请求里，以及机器上的命令和文件里的不计入，成员的读取也不计入 | 最后一次达到这个数量的 30 分钟后 |
| `SecretReflected` | 每次[使用密钥的请求](vault.md#use-request)在响应中含有密钥时。这个响应不会返回，条目对无权查看它的人锁定，直到有人[恢复使用](vault.md#use-request) | 1 小时后 |

告警页面和飞书卡片上有相关成员或 Agent 的链接，API 里是 `about`。`SignInFailures` 只说明涉及多少个地址和账号，具体是哪些，只有可以查看登录日志的人（`audit:read` 或 `accounts:write`）能看到。

所有者可以提前结束这类告警：在告警页面的 **⋯** 菜单里点**结束告警**，或使用 `raise_alert` 并传入 `resolved`。再次发生时才会重新触发。

### 手动发出的告警 {#raised-alerts}

成员和 Agent 也可以发出告警，使用 MCP 工具 `raise_alert` 或 `POST /api/v1/alerts`，需要 `alerts:write` 或 `alerts:raise`。

- 所有通知和页面都会标明**发出者**。Beacon 自己使用的告警名称，以及 `monitor`、`service`、`location`、`instance`、`job` 等说明监控项告警对象的标签，都不能使用。
- 同一成员、Agent 或令牌每小时最多发出 30 条，超过后返回 `alerts.rate_limited`。重复发出仍在持续的告警不计入。
- 只有开启了**外部发来的告警也执行**的自愈规则才会因此执行，三种类型都一样。用 `alerts:send` 令牌发来的告警也是如此。
