---
sourceHash: sha256-7d74ec82
---

# 指标 {#metrics-and-alert-rules}

检测结果和主机指标保存在 VictoriaMetrics 里（[数据来源](sources.md)）。监控项的告警由 Beacon 发出；其他告警来自 `deploy/rules/` 里的 vmalert 规则，处理手册在 `deploy/runbooks/`。

自己写的规则也用 vmalert 的格式，发到网关。要带标签 `severity` 和 `service`，以及注解 `summary`。

## 指标来源 {#where-each-metric-comes-from}

- **拨测节点**把检测结果和主机指标推送到网关，网关按目录加上标签（[数据来源](sources.md#probes)）。
- **中心**在 17001 端口的 `/metrics` 提供自己的状态，只应答直接连接。VictoriaMetrics 按 `deploy/metrics/scrape.yml` 每分钟抓取一次中心、vmalert 和它自己的指标。
- **拨测程序**每次推送时带上自己的指标，包括队列和推送错误。
- **中心**还每分钟写入 `beacon_monitor_up{job="beacon", monitor, service}`：推送监控或分组正常时为 1，故障时为 0。状态页用它显示这类监控项的历史（[状态页](../guide/status-pages.md#what-the-page-says-and-why)）。

`job` 表示样本的来源。抓取的样本使用抓取任务名（`beacon`、`vmalert`、`victoriametrics`）；机器经网关写入的样本，由网关设为令牌的种类：`probe`、`host` 或 `heartbeat`。参考规则按 `job` 选取样本。

## 中心指标 {#the-centres-own-metrics}

在 `/metrics` 上，参考抓取配置里的 job 是 `beacon`：

| 指标 | 标签 | 含义 |
| --- | --- | --- |
| `beacon_build_info` | `version`、`go` | 正在运行的版本 |
| `beacon_start_time_seconds` | | 服务启动的时间 |
| `beacon_bridge_ready` | | 当前告警能否通知到人，1 表示能 |
| `beacon_alert_groups_firing` | `severity` | 各级别正在触发的告警组数 |
| `beacon_alerts_firing` | | 正在触发的告警数 |
| `beacon_notifications_total` | `channel`、`result` | 已发送的通知数，按渠道和结果 |
| `beacon_feishu_api_calls` | | 本月已用的飞书应用 API 调用次数 |
| `beacon_gateway_requests_total` | `route`、`code` | 网关收到的请求数，按路径和状态码 |
| `beacon_gateway_changes_limited_total` | | 令牌每分钟发送超过 60 个而被拒绝的变更事件数 |
| `beacon_gateway_alerts_limited_total` | `token` | `alerts:send` 令牌每分钟发送超过 120 次而被拒绝的请求数 |
| `beacon_gateway_alerts_capped_total` | `token` | `alerts:send` 令牌一次发送超过 200 条时，被丢弃的告警数 |
| `beacon_router_alerts_capped_total` | `sender`、`reason` | `alerts:send` 令牌已有 500 条正在触发的告警（`alerts`）或 50 个告警组（`groups`）时，被丢弃的新告警数 |
| `beacon_gateway_alerts_dropped_total` | `token` | `alerts:send` 令牌发来的 Watchdog 和级别为 `none` 的告警，只有规则引擎能发送，因此被丢弃的数量 |
| `beacon_gateway_samples_dropped_total` | `subject`、`reason` | 网关丢弃的拨测节点或主机样本数，按原因：不是普通文本格式（`syntax`）、用 `__name__` 写指标名（`name_label`）、标签重复（`labels`）、标签超过 64 个（`too_many_labels`）、没有指定这台机器的推送监控的心跳（`heartbeat`）、规则引擎保留的指标名（`reserved`） |
| `beacon_probe_now_requests_open` | | 正在等待拨测节点应答的按需检测请求数 |
| `beacon_probe_now_requests_total` | | 按需检测请求数 |
| `beacon_probe_now_answers_total` | `location` | 拨测节点应答按需检测请求的次数 |
| `beacon_probe_now_missing_total` | `location` | 拨测节点没有按时应答的次数 |
| `beacon_monitor_status` | `monitor`、`type`、`state` | 监控项的当前状态为 1，其他状态为 0（`up`、`down`、`degraded`、`pending`、`maintenance`、`paused`、`unknown`）。例如用 `beacon_monitor_status{state="down"} == 1` 列出故障的监控项 |
| `beacon_monitor_response_seconds` | `monitor`、`type` | 监控项最近一次成功检测的响应时间 |
| `beacon_monitor_uptime_ratio` | `monitor`、`type`、`window` | 监控项在 `24h`、`7d`、`30d`、`1y` 内的可用率。每次检测代表从上一次检测以来的时间，最多一个间隔 |
| `beacon_monitor_cert_expiry_timestamp_seconds` | `monitor`、`type` | 监控项检测到的证书到期时间 |
| `beacon_monitor_domain_expiry_timestamp_seconds` | `monitor`、`type` | 监控项查到的域名到期时间 |
| `beacon_expected_location` | `location`、`region`、`network` | 当前应该上报的拨测节点，值为 1；`ProbeLocationDown` 用它和实际上报的拨测节点对比 |
| `beacon_resource_expiry_timestamp_seconds` | `resource`、`kind` | 目录里的服务器、域名、证书或令牌的到期时间 |
| `beacon_rotation_resolve_success` | `rotation` | CDN 集群的 DNS 名称是否解析成功 |
| `beacon_rotation_members` | `rotation` | CDN 集群的 DNS 名称解析出的地址数 |
| `beacon_location_in_rotation` | `location`、`rotation`、`role` | 拨测节点所在的 CDN 节点是否在集群的 DNS 应答里 |
| `beacon_rotation_unknown_address` | `rotation`、`address` | DNS 应答里不属于目录中任何拨测节点的地址 |
| `beacon_token_expiry_timestamp_seconds` | `token`、`subject` | API 或网关令牌的到期时间 |
| `beacon_gateway_last_write_timestamp_seconds` | `subject` | 拨测节点或主机最近一次通过网关写入的时间 |
| `beacon_ssh_machines` | | SSH 服务能连接的机器数 |
| `beacon_ssh_connector_machines` | | 通过连接程序接入的机器数，不论是否在线 |
| `beacon_ssh_connectors` | | 连接程序当前在线的机器数 |
| `beacon_ssh_open` | | SSH 服务上 Agent 打开的连接和工具调用数 |
| `beacon_ssh_paused` | | 暂停访问机器时为 1 |
| `beacon_ssh_sessions_total` | `kind`、`via` | 机器上的会话数，按类型和来源 |
| `beacon_ssh_connections_refused_total` | `reason` | SSH 服务在握手前关闭的连接数：`blocked`（该地址握手失败次数太多）或 `busy`（同时进行的握手太多） |
| `beacon_audit_write_failures_total` | | 改动已经完成，但操作日志没有写入的次数。数值增加时请检查存储 |
| `go_goroutines`、`go_memstats_heap_inuse_bytes`、`go_memstats_sys_bytes`、`process_resident_memory_bytes` | | Beacon 进程的资源占用 |

## 检测结果 {#the-probes-results}

检测结果使用 Blackbox Exporter 的指标名：`probe_success`、`probe_duration_seconds`、`probe_http_status_code`、`probe_ssl_earliest_cert_expiry`。另有 `probe_failure_info{reason}`（失败原因）和 `beacon_probe_attempts`（尝试次数）。部分类型还有自己的指标：

- gRPC：`probe_grpc_status_code` 和 `probe_grpc_healthcheck_response{serving_status}`；
- Docker：`probe_docker_container_state{state}`；
- SNMP：`probe_snmp_value`，值是数字时才有；
- 游戏服务器：`probe_game_players` 和 `probe_game_max_players`；
- Tailscale ping：`probe_tailscale_latency_seconds` 和 `probe_tailscale_direct`（直连为 1，经 DERP 中继为 0）；
- 域名（`rdap`）：`probe_domain_expiry_timestamp_seconds`；
- DNS：`probe_dns_answer_rrs`，应答的记录数。

网关给每个结果加上目录里的 `location`、`region`、`network` 和 `host` 标签，以及 `job="probe"`。规则和卡片还能使用监控项的标签：`service` 和 `monitor`（都是监控项的 id）、`severity`、`failure_domain`、`module` 和它自己的 `labels`。

主机指标是读自 `/proc` 的 `node_*`，例如 `node_cpu_seconds_total`、`node_memory_*_bytes`、`node_disk_*_total`、`node_network_*_total` 和 `node_time_seconds`。拨测节点的主机指标带 `job="probe"`，主机的带 `job="host"`。心跳是一个样本 `beacon_heartbeat_last_success_timestamp_seconds{heartbeat}`：用自己的令牌推送时带 `job="heartbeat"`，写进拨测节点或主机的 textfile 目录时带那台机器的 job。

## 拨测程序指标 {#the-probe-agent-about-itself}

拨测程序每次推送时上报：

- `beacon_probe_build_info`
- `beacon_probe_targets`
- `beacon_probe_queue_batches` 和 `beacon_probe_queue_bytes`：磁盘队列里等待发送的内容
- `beacon_probe_push_errors_total`
- `beacon_probe_last_push_timestamp_seconds`

## 告警规则 {#the-alert-rules}

监控项是否故障由 Beacon 根据检测结果判断，按每个监控项的重试、间隔、暂停和维护发出 `ServiceDown`、`ServiceDegraded`、`MainlandPathDegraded`、`CertificateExpiring` 和 `DomainExpiring`（[监控项什么时候算故障](../guide/monitoring.md#evaluation)）。下面的参考规则负责其余的告警。

规则按 `job` 选取样本：检测结果取 `job="probe"`，目录和网关的指标取 `job="beacon"`，拨测程序的队列取 `job=~"probe|host"`。所以抓取中心时要使用 `deploy/metrics/scrape.yml` 里的任务名，vmalert 也不能加名为 `job` 的外部标签。

### 服务可用性 {#service-availability}

`deploy/rules/probes.yml`，使用 `probe_success{job="probe"}`，检查拨测节点是否正常上报。

| 告警 | 级别 | 持续 | 何时 |
| --- | --- | --- | --- |
| `ProbeLocationDown` | `warning` | 5m | 拨测节点 10 分钟没有上报任何数据（用 `beacon_expected_location` 对比 `probe_success` 和 `beacon_probe_targets`） |

### 到期提醒 {#things-that-run-out}

`deploy/rules/expiry.yml`，使用目录导出的指标。监控项检测到的证书和域名由 Beacon 提醒，提前天数是各监控项的 `cert_expiry_days`。

| 告警 | 级别 | 持续 | 何时 |
| --- | --- | --- | --- |
| `ResourceExpiring` | `warning`，之后 `critical` | — | 目录里的资源 30 天内到期；7 天内转为 `critical` |

### DNS 轮换 {#dns-rotations}

`deploy/rules/cdn.yml`，使用 `beacon_location_in_rotation` 等指标，适用于写了地址和轮换的 CDN 节点。

| 告警 | 级别 | 持续 | 何时 |
| --- | --- | --- | --- |
| `CDNNodeOutOfRotation` | `warning` | 15m | 主节点正常，但集群的 DNS 应答里没有它的地址，它没有流量 |
| `CDNStandbyInRotation` | `info` | 5m | 备用节点正在提供服务：某个主节点故障或被摘除 |
| `CDNRotationUnknownAddress` | `warning` | 30m | DNS 应答里有不属于目录中任何拨测节点的地址 |
| `CDNRotationResolveFailing` | `warning` | 10m | 中心解析不出轮换的 DNS 名称 |

### 监控系统自身 {#the-monitoring-itself}

`deploy/rules/meta.yml`，使用中心、vmalert 和 VictoriaMetrics 的抓取指标（`deploy/metrics/scrape.yml`）。

Watchdog 告警一直在触发。Beacon 能收到它，并且告警能通知到人时，每分钟 ping 一次 healthchecks.io。整台机器停止运行时 ping 中断，由 healthchecks.io 发出告警。

| 告警 | 级别 | 持续 | 何时 |
| --- | --- | --- | --- |
| `Watchdog` | `none`（不显示） | — | 规则引擎和网关正常时一直触发；Beacon 用它判断是否就绪 |
| `VMAlertRuleErrors` | `warning` | 5m | vmalert 计算某个规则组失败，组里的告警可能不会触发 |
| `VictoriaMetricsDiskLow` | `warning` | 10m | 数据卷可用空间低于 5 GB；低于最低要求后 VictoriaMetrics 不再接收数据 |
| `GatewayErrors` | `warning` | 10m | 网关的某条路径连续 10 分钟返回服务器错误，通常是 VictoriaMetrics 拒绝写入 |
| `ProbeQueueBacklog` | `warning` | 15m | 拨测节点的磁盘队列超过 8 MB；达到 64 MB 时丢弃最早的批次 |
