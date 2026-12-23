---
sourceHash: sha256-c89331ea
---

# 数据来源

机器和工具把数据发到 17006 端口的网关，各用自己的令牌。成员和 Agent 使用 17001 端口，SSH 使用 17002 端口。路径列表见 [REST API](api.md#the-gateway)。

机器写入的每个样本，网关都把 `job` 设为令牌的种类：`probe`、`host` 或 `heartbeat`，与机器发送的值无关。参考规则只使用 `job="probe"` 的检测结果，以及 Beacon 自己抓取的目录指标（`job="beacon"`）。一次导入最多 200,000 个样本、64 MiB 文本，超过时返回 `import.too_large`。网关会丢弃不合要求的样本，见[网关校验](#what-the-gateway-passes)。

| 来源 | 路径 | 令牌 | 格式 |
| --- | --- | --- | --- |
| 拨测节点 | `POST /api/v1/import/prometheus` | `probe:write`，限自己的拨测节点 | Prometheus 文本格式，gzip |
| 主机 | `POST /api/v1/import/prometheus`、`POST /api/v1/write` | `host:write`，限自己的主机 | 文本格式，或 Prometheus remote write |
| 心跳 | `POST /api/v1/import/prometheus` | `heartbeat:write` | 每个任务一个样本 |
| 规则引擎 | `POST /api/v2/alerts` | 规则引擎的令牌；其他发送方用 `alerts:send` | Alertmanager API v2 |
| CI 和脚本 | `POST /api/v1/changes` | `changes:write` | Beacon 的变更事件，JSON |
| Flux | `POST /api/v1/changes/flux` | `changes:write` | Flux 的 `generic` provider |
| 告警群 | 飞书长连接，或 `POST /hooks/feishu` | 应用的凭据 | 飞书卡片回调 |
| 成员和 Agent | `/api/v1`、`/mcp`、SSH 服务 | 各自的令牌 | JSON、MCP、SSH |

## 拨测节点 {#probes}

每个拨测节点运行 `beacon-probe agent`，令牌用 `beacon enroll probe <拨测节点>` 生成。它每分钟：

1. 从网关拉取检测任务和设置：`GET /api/v1/targets`、`GET /api/v1/modules` 和 `GET /api/v1/agent`；
2. 执行检测；
3. 把结果按 Prometheus 文本格式压缩（gzip）后推送。

断网时，结果先保存在磁盘队列里。拨测程序还保持一个长轮询连接，用于[按需检测](../guide/on-call.md#probe-again-now)。

网关按目录给拨测节点写入的数据加上 `location`、`region`、`network`、`host` 标签和 `job="probe"`，替换拨测节点自己写的同名标签。拨测节点不在目录里或机器已经到期时，返回 `location.inactive`。

结果使用 Blackbox Exporter 的指标名（`probe_success`、`probe_duration_seconds`、`probe_http_status_code`、`probe_ssl_earliest_cert_expiry` 等），另有失败原因 `probe_failure_info{reason}` 和尝试次数 `beacon_probe_attempts`，见[指标](metrics.md#the-probes-results)。拨测节点还推送一些来自 `/proc` 的主机指标，以及写入 textfile 目录的心跳。

要用自己的抓取程序时，运行 `beacon-probe serve`，它和 Blackbox Exporter 一样提供 `/probe` 和 `/metrics`。

## 主机 {#hosts}

不做拨测节点的机器以主机身份上报，令牌用 `beacon enroll host <名字>` 生成。文本格式发到 `POST /api/v1/import/prometheus`，Prometheus remote write 发到 `POST /api/v1/write`。网关给写入的数据加上 `host` 标签和 `job="host"`。主机抓取程序设置的 `job` 会被替换，请用 `instance` 区分不同抓取任务的序列。

remote write 使用 Prometheus 协议第 1 版，snappy 压缩，这是 Prometheus 的默认值（`protobuf_message: prometheus.WriteRequest`）。限制和错误：

- 每个请求解压后最多 16 MiB，超过时返回 `import.too_large`（400），发送方会丢弃这个请求。vmagent 的 `-remoteWrite.maxBlockSize` 默认 8 MiB，不要设到 16 MiB 以上。
- VictoriaMetrics 自己的协议（zstd）返回 `write.encoding`（415），vmagent 收到后会改用 Prometheus 协议。
- remote write 2.0（`Content-Type: application/x-protobuf;proto=io.prometheus.write.v2.Request`）和其他版本返回 `write.protocol`（415），样本不会保存。

## 心跳 {#heartbeats}

需要定时上报的任务（备份、定时任务）使用推送监控（[推送监控](../guide/heartbeats.md)）。任务用监控项的令牌请求网关的 `GET /api/v1/push/<token>?status=up&msg=OK`；旧方式仍然可用：用 `beacon enroll heartbeat <id>` 生成的令牌推送一个样本：

```bash
curl -fsS -H "Authorization: Bearer $TOKEN" --data-binary \
  "beacon_heartbeat_last_success_timestamp_seconds{heartbeat=\"nas-backup\"} $(date +%s)" \
  https://metrics.example.com/api/v1/import/prometheus
```

每个推送监控有自己的令牌，只能写这一个监控项的心跳。网关给样本加上 `heartbeat` 标签（监控项的 id）和 `job="heartbeat"`，与样本里写的无关。写入其他指标返回 `heartbeat.metric`；一次超过 100 个样本返回 `import.too_large`；令牌没有对应的推送监控时返回 `heartbeat.unnamed`。

在装了拨测程序的机器上，任务可以把同样的一行写进拨测程序的 textfile 目录。这种样本只对指定了这台机器的推送监控有效：监控项的 `machine` 是这个拨测节点，或者主机令牌登记时的名字。没有写 `machine` 的推送监控只能用它自己的令牌写入。间隔和级别在监控项里设置（[监控项](catalogue.md#monitors)）。

拨测程序会忽略 textfile 目录里的这些行：检测结果（`probe_…`）、心跳以外的 Beacon 指标（`beacon_…`），以及规则引擎保留的名字（带冒号的名字、`ALERTS` 和 `ALERTS_FOR_STATE`）。没有 `job` 的行会自动加上；网关收到后总会重新设置 `job`。

## 网关校验 {#what-the-gateway-passes}

网关只接受符合以下要求的样本：

- **普通的文本格式。** 一行写成 `name{label="value",…} value [timestamp]`，指标名在大括号前面，标签名不加引号。不接受大括号里带引号的指标名，也不接受用 `__name__` 标签代替指标名。一行不能超过 64 KiB。
- **标签不重复。** 同一个标签不能写两次。由网关设置的标签除外，网关会替换它们：`job`；拨测节点的 `location`、`region`、`network` 和 `host`；主机的 `host`；心跳的 `heartbeat`、`source` 和 `sender`。
- **最多 64 个标签。** 不包括指标名。
- **心跳只来自指定的机器。** 拨测节点或主机只能为 `machine` 指定了自己的推送监控写入 `beacon_heartbeat_last_success_timestamp_seconds`。
- **不使用规则引擎保留的名字。** 拨测节点和主机不能写入名字带冒号的指标（记录规则的序列，如 `beacon:service_down`、`beacon:heartbeat_last_success`），也不能写入 `ALERTS` 和 `ALERTS_FOR_STATE`。主机自己的记录规则要在发送前改名，或改在中心上执行。

拨测节点或主机发来的不合要求的样本会被丢弃，其余照常写入。`beacon_gateway_samples_dropped_total` 按机器（`subject`）和原因（`reason`：`syntax`、`name_label`、`labels`、`too_many_labels`、`heartbeat` 或 `reserved`）计数，每种情况第一次出现时写日志。心跳令牌的导入里有这样的行时，整个导入被拒绝：写了其他指标或 `__name__` 标签返回 `heartbeat.metric`，其余返回 `bad_input`。

## 规则引擎 {#the-rule-engine}

vmalert 在 VictoriaMetrics 上计算规则，把触发的告警发给网关，用法与 Alertmanager 相同：

```bash
vmalert -notifier.url=http://beacon:17006 -notifier.bearerTokenFile=/etc/vmalert/rules-token   # `beacon config rules-token` 打印的令牌
```

告警需要标签 `severity`（`critical`、`warning` 或 `info`）和 `service`，以及注解 `summary`；`description`、`runbook` 和 `dashboard` 可选。名为 `Watchdog` 的告警一直触发，用来确认告警能正常到达 Beacon，不会显示出来。

其他发送方可以用 `alerts:send` 令牌发送告警：

- Beacon 加上 `sender` 标签（令牌的名字），与规则引擎的告警分开分组。发送方只能恢复、修改和抑制自己的告警。
- 告警里的 `runbook` 和 `dashboard` 注解不会替换配置的链接。
- 不能发送 `Watchdog` 和级别为 `none` 的告警，这些会被丢弃，计入 `beacon_gateway_alerts_dropped_total`。
- 告警先保存再返回结果，保存到通知发出为止，所以发送一次就够。返回 `503` 和 `alerts.not_kept` 时告警没有保存，需要重新发送。
- 每分钟最多 120 次，超过时返回 `429` 和 `alerts.too_many`。
- 每次最多 200 条，多出的被丢弃，计入 `beacon_gateway_alerts_capped_total`。
- 同时最多有 500 条正在触发的告警、50 个告警组，超过时新告警被丢弃，计入 `beacon_router_alerts_capped_total`，每小时最多记一次日志；已有的告警照常更新和恢复。

这些限制不适用于规则引擎。

参考部署自带的规则见[指标](metrics.md#the-alert-rules)。

## 变更事件 {#change-events}

部署和配置变更以变更事件发送到 Beacon，显示在告警的时间线上，不会发送通知。

- CI 任务或脚本把 JSON 事件发到 `POST /api/v1/changes`。
- Flux 的 notification-controller 通过类型为 `generic` 的 Provider 发到 `POST /api/v1/changes/flux`。

两者都需要 `changes:write` 令牌，每分钟最多 60 个事件。字段和 Flux 的配置见[部署事件](../integrations/change-events.md)。

## 告警群 {#the-chat}

在告警群的卡片上可以认领（可填写备注），或静默 1、4 或 24 小时。只有接收人（`feishu.on_call`）能操作。Telegram 和 Slack 渠道的消息也可以带同样的按钮（[在聊天里处理告警](../guide/monitoring.md#chat-actions)）。

飞书通过长连接（`feishu.callback: websocket`）把卡片操作发给 Beacon，或者发到 17001 端口的 `POST /hooks/feishu`（`feishu.callback: http`）。后者用应用的 Encrypt Key 加密并签名，每个回调只接受一次，时间戳要在 5 分钟以内。飞书一侧的配置见[配置飞书应用](../integrations/feishu.md)。

在 Pushover 里确认紧急通知，也会认领 Beacon 里对应的告警。

## 成员操作 {#people-and-agents}

成员和 Agent 通过 REST API、MCP 和堡垒机添加备注、认领、静默、修改配置和登录机器，各用自己的令牌。每次写操作都记入操作日志，并同步到告警群。见 [REST API](api.md)、[MCP 工具](mcp.md)和[管理机器](../guide/machines.md)。
