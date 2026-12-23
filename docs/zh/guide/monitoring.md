---
sourceHash: sha256-d0a975bb
---

# 监控服务

定时任务和到期资源见[推送监控](heartbeats.md)。

**你需要：**

- 至少有一个拨测节点在上报。新安装的 Beacon 会从自身检测，但参考部署和试用环境默认关闭（[Beacon 自身的拨测节点](../self-hosting/probes.md#beacons-own-location)）。添加更多拨测节点见[拨测节点](../self-hosting/probes.md)。
- 一个有 `config:write` 的控制台账号或凭据。只读取时需要 `status:read`。

参考部署用 `docker exec beacon beacon …` 执行命令。

## 添加监控项 {#add-an-http-monitor}

1. **在控制台打开监控 › 监控项**，点**添加监控项**。
2. **选择[类型](../reference/monitors.md)，填写目标和名称。** 名称留空时，用 URL 的主机名或目标本身作为名称。
3. **选择拨测节点和检测间隔**，以及连续失败多少次算故障。
4. **保存。** 立即生效。

也可以用 API 添加，凭据需要 `config:write`：

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  "https://status.example.com/api/v1/monitors?note=the+shop" \
  -d '{"name": "Shop", "type": "http", "target": "https://shop.example.com/healthz",
       "interval": 60, "retries": 2, "http": {"keyword": "ok"}}'
```

修改会同步到告警群。不写 `id` 时，Beacon 用名称生成一个（`shop`）。这个 id 就是监控项的检测结果、告警、状态页组件和静默共用的 `service` 标签。Agent 用 MCP 工具 `save_monitor` 添加监控项。

**监控项的详情**显示 24 小时、30 天和一年的可用率，各拨测节点的响应时间、最新结果和失败原因，还有状态变化。点**立即检测**会马上检测一次（需要 `alerts:write`）；推送监控、分组和已暂停的监控项没有这个按钮。

- **可用率按时间计算。** 每次检测代表从同一拨测节点上一次检测（或上一次推送）到这一次的时间，最多算一个间隔。
- **克隆**会复制出一个已暂停的监控项，可以在它的基础上修改；机器一项不会复制。
- **批量操作**：在列表里勾选监控项，再点**暂停**、**恢复**或**移除**。
- **清除统计数据**（在 **…** 菜单里，需要 `config:write`）会清除可用率、最近的检测和响应时间，还有状态变化。

当前状态、各拨测节点的最新结果、告警，还有拨测节点写入 VictoriaMetrics 的数据，都会保留。清除后无法撤销。

清除会记入操作日志（`monitor_clear_stats`）并同步到告警群；操作日志写入失败时，清除会被拒绝，返回 `audit.not_recorded`。对应的 API 是 `DELETE /api/v1/monitors/{id}/stats`，没有对应的 MCP 工具。

**机器。** 选择被检测的服务所在的机器，推送监控则选任务所在的机器。分组和域名到期没有这一项。需要 `machines:write`，并有权访问这台机器。在 API 和[配置文件](#files-import-and-export)里是 `machine`，填 `GET /api/v1/machines` 返回的 `name` 和 `registration`。机器移除或重新添加后，要重新选择。之后新触发的 `ServiceDown` 告警会附上它的链接。登录时仍用自己的账号和密钥。

## 监控项什么时候算故障 {#evaluation}

Beacon 根据拨测节点推送的结果判断每个监控项的状态：

- **拨测节点判定失败**：某个拨测节点连续失败的次数超过监控项的 `retries`。检测失败后，这个拨测节点隔 `retry_interval`（默认等于检测间隔）再检测一次，期间监控项处于 `pending` 状态。
- **故障**：至少两个拨测节点判定失败，并且不少于有数据的节点的一半；只有一个节点有数据时，它判定失败就算故障。
- **部分故障**：有拨测节点判定失败，但还没达到故障的条件。
- **恢复**：检测成功后，不再满足上面的故障条件，就算恢复。如果此时另有拨测节点失败但未超过 `retries`，监控项处于 `pending`，故障并未结束：告警继续，等状态变为正常才记录恢复和故障时长。
- **停止上报的拨测节点**不计入：没有上报的时间超过三倍 `retry_interval`；如果 `interval` 加两分钟更长，以它为准。
- **推送监控**：任务错过的间隔数，或连续上报 `down` 的次数，超过 `retries` 时算故障。每错过一个间隔都记一次心跳，计入心跳条和可用率。
- **分组**取成员里最差的状态；成员部分故障时，分组算故障。分组自己不做检测，每次状态变化时以及每个间隔，都按这个状态记一次心跳，用来计算心跳条和可用率。

状态有 `up`、`down`、`pending`、`degraded`、`maintenance`、`paused` 和 `unknown`（还没有结果）。

| 告警 | 何时 | 级别 |
| --- | --- | --- |
| `ServiceDown` | 监控项故障 | 监控项自己的级别 |
| `ServiceDegraded` | 至少两个拨测节点失败，但不到一半，持续 5 分钟 | `warning` |
| `MainlandPathDegraded` | 所有大陆拨测节点失败，海外拨测节点成功，监控项又没有算故障，持续 5 分钟。原因多半在线路，不在服务 | `warning` |
| `CertificateExpiring` | 证书在 `cert_expiry_days` 天内到期 | `warning`，7 天内转 `critical` |
| `DomainExpiring` | `rdap` 监控项的域名在 `cert_expiry_days` 天内到期 | `warning`，7 天内转 `critical` |

这些告警会发给接收人和[通知渠道](#channels)，并执行[自愈规则](on-call.md)；监控项恢复时，告警随之恢复。每条告警都带原因和失败的拨测节点，各拨测节点的结果见[故障信息](on-call.md#the-evidence)。

**分组的告警**列出组里失败的监控项和原因（`Shop is down: Shop API (Connection failed), Shop web (HTTP 502, expected 2xx).`）。注解 `members` 按 id 列出它们和原因代码（`shop-api: connect, shop-web: http_status`），`members_http` 列出其中的 HTTP 状态码（`shop-web: 502`），`reason` 取状态最差的那个监控项的原因。时间线里除了分组的状态变化，还有成员的状态变化，每条用 `member_of` 标明所属的分组。

- **反转**（`upside_down: true`）把检测结果反过来：失败算正常，通过算故障。用于必须保持不可达的服务。
  - 告警里保留原本的检测结果：读取告警时看到的是 `ok: true` 和 `upside_down: true`，告警的原因是 `upside_down`。
  - 分组不能反转，请在组里的监控项上设置。给分组设置反转会被拒绝，返回 `config.invalid`。
- **暂停**的监控项不检测，它的告警随之恢复。
- 人安排的**计划维护**期间，相关监控项处于 `maintenance` 状态，不发告警（[计划维护](#maintenance)）。
- **提醒**：设置了 `resend_interval` 时，监控项持续故障，过了设定的检测次数就向通知渠道再发一次，之后间隔翻倍，最长一天。有人认领或静默告警期间不提醒，结束后继续。渠道因时段开始刚收到首条消息时，过一个完整间隔才收到提醒。

`ProbeLocationDown`（拨测节点停止上报）和 `ResourceExpiring`（[到期提醒](heartbeats.md#watch-things-that-expire)）由规则引擎触发，你自己的规则也是。

## 从哪里检测 {#targets}

- **`locations`** 按 id 指定拨测节点。
- **`regions`** 指定区域（`overseas` 或 `mainland`），由该区域的所有拨测节点检测。
- 两者都不写时，所有拨测节点都检测这个监控项。

推送和分组监控项不由拨测节点检测。拨测节点在一分钟内拿到修改，并按每个监控项的间隔检测。

拨测节点会跳过自己不支持的监控项，不上报它们的结果。每一版检测协议都支持上一版的全部内容，并增加：

| 检测协议 | 增加 |
| --- | --- |
| 1 | 第一版能描述的 `http`、`tcp`、`registry`、`git` 和 `rdap` 监控项，按拨测节点自己的周期检测，不按监控项的间隔 |
| 2 | `ping` 和 `dns`；关键词和 JSON 查询、请求体、认证和 TLS 选项 |
| 3 | `postgres`、`mysql`、`mongodb`、`redis`、`mqtt` 和 `smtp` |
| 4 | `grpc` 和 `docker` |
| 5 | 查询 `CAA` 或 `SOA` 记录的 `dns`；使用代理、客户端证书、`ca_file` 或 `server_name`、OAuth 2 或 NTLM 的 HTTP；`sqlserver`、`rabbitmq`、`kafka`、`snmp`、`radius` 和 `game`；设置了 `topic` 的 MQTT；设置了 `username`、`command` 或 `json_query` 的 MongoDB |
| 6 | `browser` |
| 7 | Docker 主机上的 `docker`；`tailscale`；协议为 `bedrock`、`quake3` 或 `fivem` 的 `game` |

升级拨测节点上的 `beacon-probe` 后，它就能检测所有类型。

## 添加拨测节点 {#locations}

一个拨测节点就是一台运行 `beacon-probe agent` 的机器。先把它加进目录，再到那台机器上安装拨测程序；登记目录里没有的 id 会失败。Beacon 自身的拨测节点 `beacon` 在 Beacon 里运行，不用这样添加：在**监控 › 拨测节点**里打开 `beacon`，可以关闭它或修改名称。关闭后，在这一页的 **…** 菜单里点 **Beacon 自身检测**重新开启（[Beacon 自身的拨测节点](../self-hosting/probes.md#beacons-own-location)）。

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  "https://status.example.com/api/v1/config/locations/edge-2?note=new+node" \
  -d '{"name": "Germany - Frankfurt", "region": "overseas", "network": "BGP", "probe": {"timeout": "30s"}}'
```

也可以在控制台的**监控 › 拨测节点**里点**添加节点**，再点一个节点修改或移除它。同时有 `machines:write` 时，表单的**节点令牌**一栏提供**签发令牌**；已有令牌时改为**生成新令牌**，确认之后，拨测程序立即不能再用旧令牌推送。密钥只显示一次。

拨测节点写入数据时，网关会按目录加上 `location`、`region`、`network` 和 `host` 标签，以及 `job="probe"`，覆盖拨测节点自己上报的同名标签。

- `region`（`overseas` 或 `mainland`）让 Beacon 能区分线路问题和服务故障。
- `name` 是公开的，显示在[状态页](status-pages.md)上。请按地点和网络命名拨测节点，不要写服务商。

条目的所有字段见[目录文件](../reference/catalogue.md)。

## 通知渠道 {#channels}

告警通过通知渠道发出。在控制台打开**监控 › 通知渠道**，点**添加渠道**。**发送测试**按表单里填的内容立即发一条消息，不用先保存。已保存渠道的密钥只会发往保存时的地址：改了主机、端口或区域，或关闭 TLS 后，测试或保存前要重新填写密钥。只改路径不用重新填写；只用来签名的密钥不会发出去，会保留不变。各类型需要填写的内容见[通知渠道类型](../reference/channels.md)。

以下规则适用于所有渠道：

- **密钥**（带令牌的 URL、密码、机器人令牌）用主密钥加密保存，之后不再显示；控制台只显示哪些密钥已设置。修改时没填的密钥保持不变。
- **哪些渠道收到告警**：由监控项的 `channels` 决定。监控项没有指定渠道，或者告警不属于任何监控项时，发到默认渠道，即勾选了**新监控项默认使用**的渠道；新监控项没有指定渠道时也使用默认渠道。勾选**添加到所有监控项**，保存时会把渠道加到所有监控项；勾选**已停用**会停用渠道。
- **适用级别**（`severities`）：渠道接收哪些告警，可选严重、警告、提示。不选则全部接收。
- **适用时段**（`hours`）：什么时候接收，每段包括星期、开始时间和结束时间，最多 20 段。结束时间不晚于开始时间时，算到第二天。不设置则全天接收。时区是**系统设置 › 常规**里的**时区**。时段开始时告警仍在触发、又没有人认领或静默，就在这时发送。
- **消息内容**：触发、级别升高、告警组新增告警、静默结束或认领到期而告警仍在触发、恢复时发送，监控项设置了提醒时也发送提醒，使用配置的语言。收到过告警的渠道都会收到恢复通知，不受时段限制。每条消息写明监控项、原因和失败的拨测节点，并附告警链接；分组的消息列出失败的监控项和原因。内容可以用[消息模板](../reference/channels.md#message-templates)自定义。
- **投递**：失败的消息一分钟后重试，之后间隔翻倍，最长一小时，一天后放弃。各渠道互不等待，同一渠道按顺序发送，每分钟的上限为：钉钉、企业微信和 Telegram 20 条，Discord 30 条，Slack 60 条，飞书 100 条，其他 90 条。服务返回 `429` 时，该渠道按其要求的时长暂停。渠道的表单里显示最近一次错误，直到有消息或测试送达。连续失败两次后，渠道列表和概览的**待处理**里显示**连续发送失败**。告警详情的**通知记录**里有每条消息和它的结果（[告警详情](console.md#the-alerts-page)）。
- **会被拒绝的修改**：修改渠道、监控项或通知规则后，某个时段的严重告警既没有渠道也没有接收人。错误里写明时段，例如 `critical alerts would reach nobody from Friday 18:00 to Monday 09:00`。让一个渠道在这个时段接收，或添加接收人。
- **最后一个渠道**：没有接收人时，接收严重告警的最后一个渠道仍可以删除或停用。控制台会先提示，API 的返回里带 `warning`。严重告警没有人接收期间，**通知渠道**和概览的**待处理**里都会显示。

修改渠道需要 `config:write`，由人或独立凭据操作，Agent 不能修改。REST 接口见[通知渠道](../reference/api.md#notification-channels)。

**旧版本的通知设置。** 首次启动时，旧的通知 Webhook 和 Slack 设置会变成同类型的默认渠道，地址和密钥不变。旧设置还生效时，Beacon 继续通过它发送，对应的渠道不发送。要改用渠道，在它的表单里点**清除旧设置**，或者用 `PATCH /api/v1/settings/alerting` 把它的密钥设为 `""`。

### 在聊天里处理告警 {#chat-actions}

`telegram` 和 `slack` 渠道的消息可以带上与飞书卡片相同的按钮。在渠道表单里把**聊天内操作**设为**已开启**（`settings` 里的 `"actions": "on"`；默认 `off`）。之后，它发出的告警消息和提醒会带上**认领**、**静默 1 小时**、**静默 4 小时**和**静默 24 小时**，供接收人在聊天里点。

- **谁能操作**：只有**监控 › 通知规则**里的接收人（`feishu.on_call`）。Telegram 按用户 ID（`telegram_id`）认人，Slack 按成员 ID（`slack_id`）认人。
- **点击后的效果**：和飞书卡片上的按钮一样，以点击者的身份操作。认领会停止升级通知并接手告警；静默会屏蔽这个告警组，直到静默结束。每次操作都记入操作日志，写明操作人和 `via` `telegram` 或 `slack`，并同步到飞书卡片和告警群。
- **失效的按钮**：之前某次触发的消息，或已恢复告警的消息，按钮点了不起作用。
- **接收按钮操作的方式**：不需要公网地址，Telegram 用长轮询（`getUpdates`），Slack 用 Socket Mode，只有主实例接收。Beacon 收不到操作时，渠道的表单里会显示原因（`GET /api/v1/notification-channels/{id}` 里的 `actions_state` 和 `actions_error`），**发送测试**也会失败。
- **不支持的操作**：飞书卡片上的**认领并备注**。需要备注时，请在控制台的告警详情里添加。

#### Telegram

1. **创建机器人**：用 [@BotFather](https://t.me/BotFather)（`/newbot`）创建，保存它的令牌。请给 Beacon 单独建一个机器人：Telegram 只把机器人的更新发给一个接收方，而且机器人设置了 Webhook 时，长轮询收不到更新。Beacon 不会删除已有的 Webhook，请自己删除（`deleteWebhook`），或者另建一个机器人。
2. **把机器人加进去**：加入接收告警的群组；如果是频道，就设为可以发消息的管理员。聊天 ID 是一个数字：群组的以 `-` 开头，超级群组和频道的以 `-100` 开头。公开的聊天也可以写成 `@name`。
3. **填写每位接收人的 Telegram 用户 ID**：这是一个数字，可以向 @userinfobot 这类机器人查询自己的 ID。填在**监控 › 通知规则**里。
4. **添加渠道**：在**监控 › 通知渠道**里添加 **Telegram** 类型的渠道，填入机器人令牌和聊天 ID，把**聊天内操作**设为**已开启**。点**发送测试**；机器人设置了 Webhook 时，测试会失败并说明原因。
5. **做一次[演练](drills.md)。** 先让不是接收人的人点**认领**，再让接收人点。

#### Slack

1. **在你的工作区里[从头创建一个 Slack 应用](https://api.slack.com/apps)。**
2. **在 Socket Mode 里**开启 Socket Mode，并创建一个带 `connections:write` 权限的应用级令牌（`xapp-…`）。
3. **在 Interactivity & Shortcuts 里**开启交互。
4. **在 OAuth & Permissions 里**添加机器人令牌权限 `chat:write`。把应用安装到工作区，复制它的 **Bot User OAuth Token**（`xoxb-…`）。
5. **把应用邀请进告警频道**（`/invite @your-app`），在频道详情里复制频道 ID（`C…`）。
6. **填写每位接收人的成员 ID**（在 Slack 个人资料里点 **⋮** › **Copy member ID**，`U…`）：在**监控 › 通知规则**里填为 **Slack 成员 ID**。
7. **添加渠道**：在**监控 › 通知渠道**里添加 **Slack** 类型的渠道，把**聊天内操作**设为**已开启**，填入机器人令牌、频道 ID 和应用级令牌。不需要传入 Webhook。点**发送测试**。
8. **做一次演练。** 先让不是接收人的人点**认领**（Slack 只对他显示**只有接收人可以处理告警**），再让接收人点。

请给 Beacon 单独建一个 Slack 应用：Slack 会把按钮操作分配到同一个应用的所有 Socket Mode 连接上，而 Beacon 只保持一个连接。

用 REST API 添加同样的渠道：

```bash
curl -fsS -X POST https://status.example.com/api/v1/notification-channels \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name": "Ops in Telegram", "type": "telegram", "default": true,
       "settings": {"chat_id": "-1001234567890", "actions": "on"},
       "secrets": {"bot_token": "123456:…"}}'
curl -fsS -X POST https://status.example.com/api/v1/notification-channels \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name": "Ops in Slack", "type": "slack", "default": true,
       "settings": {"channel_id": "C0123ABCD", "actions": "on"},
       "secrets": {"bot_token": "xoxb-…", "app_token": "xapp-…"}}'
```

## 计划维护 {#maintenance}

在控制台打开**监控 › 计划维护**，点**添加维护**。填写标题，选择监控项，再在**重复**里选择何时生效：

| 重复 | 何时生效 |
| --- | --- |
| **一次**（`once`） | 一段时间，最长 7 天，90 天内开始 |
| **直到手动结束**（`manual`） | 从开始时间起（不填时从现在起），直到有人结束它，最长一年 |
| **每隔几天**（`interval`） | 从开始那天算起，每隔若干天（`interval_days`，1 到 365）在指定时刻开始，持续若干分钟 |
| **每周**（`weekly`） | 在每周选定的几天，从指定时刻开始，持续若干分钟 |
| **每月**（`monthly`） | 在每月选定的日子（或最后一天），从指定时刻开始，持续若干分钟 |
| **Cron**（`cron`） | 在五字段 cron 表达式指定的时刻开始，持续若干分钟 |

每次最长 7 天（10,080 分钟）。重复的维护可以设置时区（API 默认 UTC）和结束日期（默认一年后，最长一年）。一次维护最多包含 50 个监控项。用 API 添加，需要 `maintenance:write`：

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  https://status.example.com/api/v1/maintenance \
  -d '{"services": ["shop"], "title": "Weekly database backup", "description": "The shop is read-only for a few minutes.",
       "schedule": {"strategy": "weekly", "weekdays": [0], "start_time": "02:00", "minutes": 30, "timezone": "Europe/Berlin"}}'
```

- **维护期间**，相关监控项处于 `maintenance` 状态，不发告警。[状态页](status-pages.md#maintenance)会提前公告，并在维护期间显示。
- **结束维护**，或在开始前取消，告警就恢复发送。安排、修改和结束都记入操作日志，并同步到告警群。
- **只有人安排的维护才会屏蔽告警。** Agent 或独立令牌安排的维护会公告，但期间出现的问题仍会通知人。

### 修改维护 {#change-maintenance}

点开一项维护，选择**编辑**。API 用 `PUT /api/v1/maintenance/{id}`，写明修改后的全部内容。修改立即生效，已结束的维护不能修改。修改进行中的维护时：

- **开始时间**不变。改为更晚的时间时，维护先退出，到那时再生效，期间监控项照常告警。
- **移出的监控项**恢复告警，**加入的监控项**从现在起不再告警。
- **状态页**上，修改之前按原安排维护的时间仍算维护；加入的监控项此前的中断仍算中断。

Agent 或独立令牌安排的维护，由你保存后就是你的维护，从那时起相关监控项不再告警。Agent 和独立令牌不能修改人安排的维护（`maintenance.by_person`），只能结束。打开之后如果有别人修改过，保存会被拒绝（`maintenance.changed`），请重新打开。

## 徽章 {#badges}

公开状态页上展示的监控项都有徽章，可以放进 README 或 wiki：

```
https://status.example.com/status/public/monitors/shop/badge.svg?kind=uptime
```

- **`kind`**：`status`（默认）、`uptime`（24 小时）、`uptime-7d`、`uptime-30d`、`uptime-1y`、`response`（最近一次检测的毫秒数）、`avg-response`（24 小时平均）、`cert`（证书剩余天数）或 `domain`（域名剩余天数）。
- **`duration`** 为 `uptime` 和 `avg-response` 自定义时段，最长一年：只写数字时按小时算（`720`），也可以带单位写成小时或天（`72h`、`14d`）。超过两天的时段按整天算，包括今天。
- **`lang=zh`** 让徽章显示中文。

没有在公开状态页上展示的监控项没有徽章。在控制台的状态页编辑器里，打开组件的 **…** 菜单，选择**徽章**，可以设置外观并复制 Markdown。组件只含一个监控项，并且页面的修改已发布时，菜单里才有这一项。

地址里还可以设置徽章的外观：

| 参数 | 设置什么 |
| --- | --- |
| `style` | `flat`（默认）、`flat-square`、`plastic` 或 `for-the-badge` |
| `label` | 左边的文字，代替监控项的名称；留空（`label=`）时不显示左边。最多 40 个字符 |
| `labelColor` | 左边的颜色 |
| `color` | 右边值的颜色，代替按状态显示的颜色 |

颜色可以是十六进制（`dfb317`、`#dfb317` 或 `#abc`），也可以是 shields.io 的颜色名：`brightgreen`、`green`、`yellowgreen`、`yellow`、`orange`、`red`、`blue`、`grey`、`lightgrey`、`success`、`important`、`critical`、`informational` 和 `inactive`。无法识别的值会被忽略：

```
https://status.example.com/status/public/monitors/shop/badge.svg?kind=uptime&style=for-the-badge&label=shop&color=blue
```

页面和组件的徽章（`/status/public/badge.svg`，见[其他输出格式](status-pages.md#json-feed-and-badges)）也支持这些参数。

## 避免覆盖别人的修改 {#change-it-without-stepping-on-anyone}

每次修改都会和整份配置一起校验。校验不通过时，修改会被拒绝，返回 `config.invalid`，配置不变。修改需要 `config:write`，请只授予可以更改监控项配置的人（[作用域](../reference/api.md#scopes)）。

1. **写明你改的是哪个版本。** 先读取配置、之后再写入时，带上 `if_version`，就不会覆盖别人在此期间的修改。Agent 修改配置时也应该带上：

   ```bash
   curl -X PATCH -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
     "https://status.example.com/api/v1/monitors/shop?if_version=12" \
     -d '{"retries": 3}'
   ```

   如果已有更新的版本生效，修改会被拒绝，返回 `config.conflict`。请重新读取配置，再决定怎么改。

2. **查看历史，回滚修改。** 每次修改都是一个版本，记录了修改人、修改方式和备注。保留最近 10,000 个版本。在控制台的**日志审计 › 变更记录 › 监控配置**里点击一个版本，可以查看改了什么，也可以点**回滚**。用命令行：

   ```bash
   docker exec beacon beacon config history
   docker exec beacon beacon config revert 12
   ```

   如果之后的修改动过其中某一项，回滚会被拒绝，返回 `config.conflict`。请先回滚后面那次修改。

## 配置文件 {#files-import-and-export}

配置可以导出成文件，也可以从文件导入：`catalog/*.yaml`（拨测节点、到期资源和状态页）和 `monitors/*.yaml`（监控项和标签，放在 `monitors` 和 `tags` 两个键下）。导出时写到 `monitors/monitors.yaml`。

导入会用这些文件替换全部配置。**文件里没有的条目会被删除**，所以请先预览改动：

```bash
docker exec beacon beacon config import /etc/beacon -dry-run
docker exec beacon beacon config import /etc/beacon -note "ops repository at 4f2c1e0"
```

`config export DIR` 把当前生效的配置写到一个目录。

**旧版本的文件格式**也能导入：检测目标集（`targets/*.yaml`）、模块文件（`targets/modules.yml`）和目录里的心跳。

每个目标按模块变成对应类型的监控项，由目标集名称指定的拨测节点检测；每个心跳变成推送监控。只有一个目标的服务，用服务名作为监控项的 id，状态页、静默和告警历史仍然对应得上；有多个目标的服务，每个目标变成一个监控项，状态页组件随之更新。

首次安装时，安装脚本会导入一次初始文件。之后 Beacon 不会自己读取这些文件，修改文件后要重新导入才生效（[配置](../self-hosting/configuration.md#importing-and-exporting-configuration-files)）。

## 检查一下 {#check-it}

添加监控项一分钟后，打开它的详情。你选的每个拨测节点都有结果，监控项显示**正常**。也可以用 API 查询：

```bash
curl -H "Authorization: Bearer $TOKEN" "https://status.example.com/api/v1/monitors/shop?beats=5"
```

响应里 `state` 有 `"status": "up"`，`location_results` 里每个拨测节点有一条结果。

要验证告警，可以把一个监控项指向返回 503 的 URL，或者做一次[故障演练](drills.md)。

遇到问题时：

- [拨测节点没有数据](../self-hosting/troubleshooting.md#a-probe-location-shows-no-data)
- [某个目标一直失败](../self-hosting/troubleshooting.md#a-target-always-fails)
- [导入之后配置没变](../self-hosting/troubleshooting.md#an-import-or-sighup-did-not-change-the-configuration)
- [配置修改被拒绝](../self-hosting/troubleshooting.md#a-change-is-refused-with-configconflict-or-configinvalid)

## 下一步 {#next}

- [推送监控](heartbeats.md)
- [发布状态页](status-pages.md)
- [授权 Agent 处理告警](on-call.md)
