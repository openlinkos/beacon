---
sourceHash: sha256-4e648487
---

# 指标与告警规则 {#metrics-and-alert-rules}

本页按家族列出 Beacon 的指标，以及参考部署在 `deploy/rules/` 里自带的每条告警规则。

检测结果和主机指标存在 VictoriaMetrics 里（[数据来源](sources.md)）。监控的告警由 Beacon 自己发出；其余告警是在指标上计算的 vmalert 规则。每条告警都指向 `deploy/runbooks/` 里它的手册。

自己的规则也照这样写：vmalert 的格式，像发给 Alertmanager 一样发给网关。带上标签 `severity` 和 `service`，以及注释 `summary`。

## 每个指标从哪来 {#where-each-metric-comes-from}

- **检测点推送**检测结果和各位置的主机指标到网关，网关按目录打标签（[数据来源](sources.md#probes)）。
- **中心导出**自己的状态，在 `/metrics`、17001 端口，只应答直连。VictoriaMetrics 每分钟抓取一次，连同 vmalert 和 VictoriaMetrics 自己，按 `deploy/metrics/scrape.yml` 的配置。
- **检测程序随每次推送**报告它自己，所以每个位置的队列和推送错误按位置可见。
- **中心自己写入**一个序列，每分钟一次：`beacon_monitor_up{job="beacon", monitor, service}`，推送监控或分组正常时为 1，中断时为 0。没有检测点汇报这些监控，所以状态页从这里读它们的历史（[状态页](../guide/status-pages.md#what-the-page-says-and-why)）。

`job` 标明一个样本属于哪一种。抓取时它是抓取任务的名字（`beacon`、`vmalert`、`victoriametrics`）。机器经网关写入的一切，网关都把它设成机器令牌的种类：`probe`、`host` 或 `heartbeat`。参考规则按它选取，所以机器的样本冒充不了中心的，主机或心跳的样本也冒充不了检测点的。

## 中心自己的指标 {#the-centres-own-metrics}

在 `/metrics` 上（参考抓取配置里的 job `beacon`）：

| 指标 | 标签 | 含义 |
| --- | --- | --- |
| `beacon_build_info` | `version`、`go` | 运行中的构建 |
| `beacon_start_time_seconds` | | 服务何时启动 |
| `beacon_bridge_ready` | | 此刻告警能否送到人，1 表示能 |
| `beacon_alert_groups_firing` | `severity` | 触发中的告警组，按级别 |
| `beacon_alerts_firing` | | 路由器持有的触发中告警 |
| `beacon_notifications_total` | `channel`、`result` | 已发送的通知，按渠道和结果 |
| `beacon_feishu_api_calls` | | 本月飞书应用 API 调用，对着预算 |
| `beacon_gateway_requests_total` | `route`、`code` | 指标网关的请求，按路径和状态码 |
| `beacon_gateway_changes_limited_total` | | 因令牌每分钟发送超过 60 个而被拒的变更事件 |
| `beacon_gateway_alerts_limited_total` | `token` | 因 `alerts:send` 令牌每分钟发送超过 120 次而被拒的告警请求 |
| `beacon_gateway_alerts_capped_total` | `token` | `alerts:send` 令牌一次发送中前 200 条之外被丢弃的告警 |
| `beacon_router_alerts_capped_total` | `sender`、`reason` | `alerts:send` 令牌已有 500 条正在告警（`alerts`）或 50 个告警组（`groups`）时被丢弃的新告警 |
| `beacon_gateway_alerts_dropped_total` | `token` | 因只有规则引擎能发 Watchdog 和级别为 `none` 的告警，而从 `alerts:send` 令牌丢弃的告警 |
| `beacon_gateway_samples_dropped_total` | `subject`、`reason` | 网关丢弃的检测点或主机样本：不是普通文本格式（`syntax`）、用 `__name__` 写指标名（`name_label`）、同一标签写了两次（`labels`）、标签超过 64 个（`too_many_labels`）、没有指定这台机器的推送监控的心跳（`heartbeat`），或规则引擎留给自己的指标名（`reserved`） |
| `beacon_probe_now_requests_open` | | 等检测点应答的按需检测请求 |
| `beacon_probe_now_requests_total` | | Agent 发起的按需检测请求 |
| `beacon_probe_now_answers_total` | `location` | 检测点对按需检测请求的应答 |
| `beacon_probe_now_missing_total` | `location` | 没有按时应答的位置 |
| `beacon_monitor_status` | `monitor`、`type`、`state` | Beacon 判定的每个监控项当前状态为 1（`up`、`down`、`degraded`、`pending`、`maintenance`、`paused`、`unknown`），其余为 0：`beacon_monitor_status{state="down"} == 1` 就列出宕机的 |
| `beacon_monitor_response_seconds` | `monitor`、`type` | 每个监控项最近一次通过的检测的响应时间 |
| `beacon_monitor_uptime_ratio` | `monitor`、`type`、`window` | 每个监控项在 `24h`、`7d`、`30d`、`1y` 内正常的时间所占比例，按 Beacon 自己对检测的计数，每次检测代表从上一次以来的时间，最多一个间隔 |
| `beacon_monitor_cert_expiry_timestamp_seconds` | `monitor`、`type` | 监控项检测到的证书何时到期 |
| `beacon_monitor_domain_expiry_timestamp_seconds` | `monitor`、`type` | 监控项查到的域名何时到期 |
| `beacon_expected_location` | `location`、`region`、`network` | 此刻应该上报的每个位置为 1：谁没了声音一条规则就能查出 |
| `beacon_resource_expiry_timestamp_seconds` | `resource`、`kind` | 服务器、域名、证书或令牌何时到期，来自目录 |
| `beacon_rotation_resolve_success` | `rotation` | CDN 集群的 DNS 名是否解析成功 |
| `beacon_rotation_members` | `rotation` | CDN 集群的 DNS 名解析出几个地址 |
| `beacon_location_in_rotation` | `location`、`rotation`、`role` | 位置的 CDN 节点是否在其集群的 DNS 应答里 |
| `beacon_rotation_unknown_address` | `rotation`、`address` | 目录里没有位置认领的一个应答地址 |
| `beacon_token_expiry_timestamp_seconds` | `token`、`subject` | API 或网关令牌何时过期 |
| `beacon_ssh_connections_refused_total` | `reason` | 握手之前就被 SSH 通道关闭的连接：`blocked`（该地址握手失败太多）或 `busy`（同时进行的握手太多） |
| `beacon_audit_write_failures_total` | | 改动已经做了、审计条目却没写进去的次数；只要增加，就该检查存储 |
| `go_goroutines`、`go_memstats_heap_inuse_bytes`、`go_memstats_sys_bytes`、`process_resident_memory_bytes` | | 进程本身 |

## 检测结果 {#the-probes-results}

检测结果沿用 Blackbox Exporter 的指标名，为谁写的规则都能用：`probe_success`、`probe_duration_seconds`、`probe_http_status_code`、`probe_ssl_earliest_cert_expiry`。另有两个：`probe_failure_info{reason}` 说明失败原因，`beacon_probe_attempts` 说明试了几次。gRPC 检测还有 Blackbox Exporter 的 `probe_grpc_status_code` 和 `probe_grpc_healthcheck_response{serving_status}`，Docker 检测还有 `probe_docker_container_state{state}`，值是数字的 SNMP 检测还有 `probe_snmp_value`，游戏服务器检测还有 `probe_game_players` 和 `probe_game_max_players`，Tailscale ping 还有 `probe_tailscale_latency_seconds` 和 `probe_tailscale_direct`（直连为 1，经 DERP 中继为 0）。

网关给每个结果打上目录里的 `location`、`region`、`network` 和 `host` 标签，以及 `job="probe"`。监控的标签（`service` 和 `monitor`，都是它的 id，以及 `severity`、`failure_domain`、`module` 和它自己的 `labels`）直达规则和卡片。

主机以 `node_*` 指标上报，读自 `/proc`：`node_cpu_seconds_total`、`node_memory_*_bytes`、`node_disk_*_total`、`node_network_*_total`、`node_time_seconds`。检测点的主机指标带 `job="probe"`，主机的带 `job="host"`。心跳是一个样本：`beacon_heartbeat_last_success_timestamp_seconds{heartbeat}`；用它自己的令牌推送时带 `job="heartbeat"`，写进检测点或主机的 textfile 目录时带那台机器的 job。

## 检测程序自己 {#the-probe-agent-about-itself}

检测程序随每次推送上报这些指标，因此按位置可见：

- `beacon_probe_build_info`
- `beacon_probe_targets`
- `beacon_probe_queue_batches` 和 `beacon_probe_queue_bytes`：磁盘上等着发给网关的内容
- `beacon_probe_push_errors_total`
- `beacon_probe_last_push_timestamp_seconds`

## 告警规则 {#the-alert-rules}

参考规则是四个文件，每组说明自己看哪个指标。监控是否故障不在其中：Beacon 根据检测点推送的结果自己判断监控，按每个监控自己的重试、间隔、暂停和维护发出 `ServiceDown`、`ServiceDegraded`、`MainlandPathDegraded`、`CertificateExpiring` 和 `DomainExpiring`（[监控什么时候算故障](../guide/monitoring.md#evaluation)）。规则只管时序数据库才看得到的东西。

每条规则都按 `job` 选取输入：检测结果取 `job="probe"`，目录的指标和网关自己的计数取 `job="beacon"`，检测程序的队列取 `job=~"probe|host"`。所以中心要按 `deploy/metrics/scrape.yml` 里的抓取任务名来抓取，vmalert 也不要加名为 `job` 的外部标签。

### 服务可用性 {#service-availability}

`deploy/rules/probes.yml`，基于 `probe_success{job="probe"}`。监控自己的告警由 Beacon 发出（[监控什么时候算故障](../guide/monitoring.md#evaluation)）；这条规则看的是检测点。

| 告警 | 级别 | 持续 | 何时 |
| --- | --- | --- | --- |
| `ProbeLocationDown` | `warning` | 5m | 一个位置 10 分钟没有上报（`beacon_expected_location` 对 `probe_success`） |

### 会到期的东西 {#things-that-run-out}

`deploy/rules/expiry.yml`，基于目录的导出。监控读到的证书和域名通过 Beacon 预警，提前天数取每个监控的 `cert_expiry_days`。

| 告警 | 级别 | 持续 | 何时 |
| --- | --- | --- | --- |
| `ResourceExpiring` | `warning`，之后 `critical` | — | 目录里的资源 30 天内到期；7 天内转紧急 |

### DNS 轮换 {#dns-rotations}

`deploy/rules/cdn.yml`，基于 `beacon_location_in_rotation` 及其同类，面向写了地址和轮换的 CDN 节点。

| 告警 | 级别 | 持续 | 何时 |
| --- | --- | --- | --- |
| `CDNNodeOutOfRotation` | `warning` | 15m | 主节点活着，集群 DNS 却不回答它的地址：它不服务任何人 |
| `CDNStandbyInRotation` | `info` | 5m | 备用节点在服务：某个主节点故障或被摘除 |
| `CDNRotationUnknownAddress` | `warning` | 30m | 轮换回答了一个目录里没有位置认领的地址：没人在看的节点 |
| `CDNRotationResolveFailing` | `warning` | 10m | 轮换的 DNS 名从监控主机解析不出来 |

### 监控本身 {#the-monitoring-itself}

`deploy/rules/meta.yml`，基于对中心、vmalert 和 VictoriaMetrics 的抓取（`deploy/metrics/scrape.yml`）。

「监控挂了」不是这里的规则。Watchdog 一直在触发。Beacon 收到它且告警能送达时，每分钟 ping 一次 healthchecks.io。整台机器停下时 ping 也停下，healthchecks.io 从外部报警。

| 告警 | 级别 | 持续 | 何时 |
| --- | --- | --- | --- |
| `Watchdog` | `none`（从不展示） | — | 链路正常时一直在触发；Beacon 把它计入就绪判断 |
| `VMAlertRuleErrors` | `warning` | 5m | vmalert 评估某个规则组失败；组里的告警可能不触发 |
| `VictoriaMetricsDiskLow` | `warning` | 10m | 数据卷可用空间低于 5 GB；低于下限后 VictoriaMetrics 不再收数据 |
| `GatewayErrors` | `warning` | 10m | 网关某条路径连续 10 分钟答服务器错误，通常是 VictoriaMetrics 拒写 |
| `ProbeQueueBacklog` | `warning` | 15m | 某位置的检测程序磁盘队列超过 8 MB；到 64 MB 会丢最老的批次 |
