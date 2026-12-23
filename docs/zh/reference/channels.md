---
sourceHash: sha256-2ecbcfe1
---

# 通知渠道类型

添加方法见[监控服务](../guide/monitoring.md#channels)。

## 类型 {#channel-types}

| 类型 | 需要什么 |
| --- | --- |
| `webhook` | 一个 URL 和签名密钥：发送签名的 JSON，格式见[通过 Webhook 接收告警](../integrations/notification-webhook.md)，`version` 为 2，并带 `title`、`text` 以及告警的 `monitor`、`service`、`reason`、`seen` 和 `expected`（[失败原因](monitors.md#reasons)） |
| `slack` | 传入 Webhook 的 URL；开启聊天内操作时，改为机器人令牌、频道 ID 和应用级令牌（[在聊天里处理告警](../guide/monitoring.md#chat-actions)） |
| `discord`、`teams`、`google_chat`、`rocket_chat`、`flock`、`wecom` | 传入 Webhook 的 URL |
| `stackfield` | 房间的 Chat Message Webhook 的 URL |
| `bitrix24` | 带 `im` 权限的入站 Webhook 的 URL，如 `https://example.bitrix24.com/rest/1/abc123/`，以及聊天：`chat` 加群聊编号，如 `chat42`；私聊则填用户编号 |
| `mattermost` | 传入 Webhook 的 URL；想发到 Webhook 自己以外的频道、用别的用户名发帖时，再填频道和用户名（用户名要服务器允许集成覆盖才生效） |
| `zulip` | Zulip 站点、机器人的邮箱地址和 API 密钥，再加上频道和话题（不填话题时每个监控项用自己的话题），或者私信的接收方：用户的邮箱地址，用逗号分隔 |
| `webex` | 机器人的访问令牌，以及机器人所在空间的 id |
| `feishu`、`dingtalk` | 群机器人的 Webhook URL，设置了签名时还有签名密钥。Lark 自定义机器人的 Webhook（`open.larksuite.com`）也可以用 `feishu` 发送 |
| `kook` | 机器人令牌，以及机器人可以发言的文字频道的 id |
| `telegram` | 机器人令牌和 chat id；开启聊天内操作时，消息带按钮（[在聊天里处理告警](../guide/monitoring.md#chat-actions)） |
| `email` | SMTP 主机、端口、加密方式（`starttls`、`tls` 或 `none`）、用户名、密码、发件人和收件人 |
| `mailgun` | API 密钥（或该域名的发信密钥）、发信域名、发件人、收件人（用逗号分隔）和区域（`us` 或 `eu`） |
| `sendgrid` | API 密钥、已验证的发件人、收件人和区域（`us`，或欧洲区子用户的 `eu`） |
| `resend` | API 密钥、已验证域名上的发件人，以及至多 50 个收件人 |
| `brevo` | API 密钥、已验证的发件人和收件人 |
| `serverchan` | Server酱 Turbo 版的 SendKey（`SCT…`）；不接受 Server酱³ 的 key（`sctp…`） |
| `pushplus` | PushPlus 推送加的 token |
| `pushdeer` | PushKey；自建服务器时还有服务器地址（默认 `https://api2.pushdeer.com`） |
| `pushover` | 用户 key、应用令牌和优先级 |
| `pushbullet` | 访问令牌；推送发到你的所有设备 |
| `pushsafer` | 私钥或别名密钥，以及设备：设备 id、设备组 id（`gs…`），或者 `a` 表示你的所有设备（默认） |
| `bark` | 设备 URL |
| `ntfy` | 服务器（默认 `https://ntfy.sh`）、主题、需要时的令牌和优先级 |
| `gotify` | 服务器、应用令牌和优先级 |
| `gorush` | 一台 [gorush](https://github.com/appleboy/gorush) 服务器、设备令牌（用逗号分隔）、平台（`ios` 或 `android`），以及 iOS 上服务器需要时应用的 Bundle ID |
| `techulus_push` | 账号或团队的 API 密钥；想发到 feed 以外的频道时再填频道 |
| `apprise_api` | 一台 [Apprise API](https://github.com/caronc/apprise-api) 服务器，以及服务器上已保存配置的键，或者 Apprise URL；可以用标签从配置的 URL 中挑选，服务器要求登录时还要填用户名和密码 |
| `home_assistant` | Home Assistant 服务器、长期访问令牌和通知动作，如 `mobile_app_my_phone` |
| `matrix` | homeserver、房间 id 和访问令牌 |
| `signal` | 一台 [signal-cli-rest-api](https://github.com/bbernhard/signal-cli-rest-api) 服务器、发送用的号码和接收方：手机号或群组 id，用逗号分隔 |
| `threema` | 基本模式的 Threema Gateway ID（`*…`）、它的 API 密钥和接收方的 Threema ID |
| `line` | LINE Messaging API 的频道访问令牌，以及推送给哪个用户、群组或聊天室的 id |
| `onebot` | [OneBot v11](https://github.com/botuniverse/onebot-11) 服务器的 HTTP 地址、访问令牌（服务器设置了才填），以及 QQ 用户或群的号码（`message_type` 为 `private` 或 `group`） |
| `whapi` | [Whapi.Cloud](https://whapi.cloud) 通道的 API 令牌和接收方：不带 `+` 的手机号，或以 `@s.whatsapp.net` 或 `@g.us` 结尾的聊天 id |
| `waha` | 一台 [WAHA](https://waha.devlike.pro) 服务器、它的 API 密钥、会话（默认 `default`）和聊天 id，如 `15551234567@c.us`；群组的以 `@g.us` 结尾 |
| `pagerduty` | Events API v2 集成的集成密钥，以及区域（`us` 或 `eu`） |
| `opsgenie` | API 集成的密钥，以及区域（`us` 或 `eu`） |
| `splunk_oncall` | REST 端点 URL，末尾是路由键 |
| `grafana_oncall` | Grafana OnCall 或 Grafana IRM 中 Formatted Webhook 集成的 URL |
| `goalert` | Generic API 集成密钥的 URL，包含其中的 token |
| `pagertree` | Webhook 集成的 URL |
| `signl4` | 团队的 Webhook URL，末尾是团队密钥 |
| `squadcast` | Incident Webhook 告警源的 Webhook URL |
| `alerta` | API 的地址，如 `https://alerta.example.com/api`，API 密钥和环境（默认 `Production`） |
| `keep` | Keep 的 API（默认 `https://api.keephq.dev`，或你自己的 Keep 后端），以及带 `write:alert` 权限的 API 密钥 |
| `twilio` | 账户 SID、身份验证令牌、发送用的 Twilio 号码和接收号码：发一条短信 |
| `sevenio` | seven.io 的 API 密钥、接收方（用逗号分隔），想用账号以外的发送方时再填发送方名称或号码 |
| `46elks` | API 用户名和密码、发送方（3 到 11 个字母和数字的名称，或者号码）和接收号码 |
| `octopush` | 账号的邮箱地址和 API 密钥、接收方、运营商允许时的发送方名称，以及类型（`sms_premium` 或 `sms_low_cost`） |
| `smsc` | SMSC 的登录名和密码、接收方、需要时已登记的发送方名称，以及站点（默认 `https://smsc.ru`，或你所在国家的，如 `https://smsc.kz`） |
| `smseagle` | [SMSEagle](https://www.smseagle.eu) 设备的地址、允许发送短信的 API 访问令牌（API v2）和接收方 |

- **邮件服务**把标题作为主题，把消息连同链接作为纯文本，从发件人发给每个收件人。
- **短信网关**把标题、消息和链接作为一条短信发送。手机号用国际格式，如 `+15551234567`。

## 事件管理工具 {#incident-tools}

告警触发时打开一个事件，键为 `beacon-<告警>-<故障>`。新增告警、级别升高、静默结束和认领到期时各打开一个新事件，键后依次加 `-2`、`-3`，这样即使有人已在工具里认领了前一个事件，工具仍会再次通知。恢复时全部关闭。告警再次触发时是新的故障，使用新的键：

| 工具 | 触发 | 恢复 | 事件的键所在字段 |
| --- | --- | --- | --- |
| `pagerduty` | `trigger` | `resolve` | `dedup_key` |
| `opsgenie` | 新建告警 | 关闭告警 | `alias` |
| `splunk_oncall` | `CRITICAL` | `RECOVERY` | `entity_id` |
| `grafana_oncall` | `state` 为 `alerting` | `state` 为 `ok` | `alert_uid` |
| `goalert` | 新建告警 | `action` 为 `close` | `dedup` |
| `pagertree` | `create` | `resolve` | `Id` |
| `signl4` | `X-S4-Status` 为 `new` | `X-S4-Status` 为 `resolved` | `X-S4-ExternalID` |
| `squadcast` | `trigger` | `resolve` | `event_id` |
| `alerta` | 新建告警，监控项作为它的 `resource` | 严重程度 `normal`，状态 `closed` | `event` |
| `keep` | `status` 为 `firing` | `status` 为 `resolved` | `fingerprint` |

- **提醒**发到最新的事件，已在工具里认领它的人不会再收到通知。PagerTree、SIGNL4 和 Squadcast 里的事件还开着时不发送提醒，通知记录里会注明。
- **Alerta** 在级别升高时更新已有的告警，已认领的会重新打开。如果它之前已收到过这一级别，则新建告警。
- **数量**：同一告警组的新增告警和级别升高，每个 `routing.group_interval` 最多通知一次。
- **工具自带的分组**（如 PagerDuty 的 Alert Grouping）仍可能把这些事件合并为一个，合并后工具可能不再通知。请为 Beacon 使用的服务关闭分组。
- **严重程度**：严重告警对应 PagerDuty、Alerta 和 Keep 的 `critical`、Opsgenie 和 Squadcast 的 `P1`；警告对应 `warning` 和 `P3`。
- **测试**：**发送测试**会打开一个事件，你需要在工具里关闭它：PagerDuty 和 Keep 的严重程度为 `info`，Opsgenie 和 Squadcast 的为 `P5`，Alerta 的为 `informational`。在 Splunk On-Call 里，测试是时间线上的一条 `INFO` 消息，不会打开事件。

## 消息模板 {#message-templates}

在渠道表单的**消息模板**里填写**标题**和**消息正文**（API 中是 `title_template` 和 `body_template`）。模板用于告警的所有消息；留空时使用默认内容。模板有错误时无法保存。

花括号里的占位符会被替换成对应的值：

| 占位符 | 内容 |
| --- | --- |
| `{monitor}` | 监控项的名称；告警不属于任何监控项时，用告警的标题 |
| `{status}` | 触发中、严重级别升高、新增告警、仍在告警或已恢复，用配置的语言 |
| `{event}` | `firing`、`severity_raised`、`alert_added`、`silence_ended`、`ack_ended`、`reminder` 或 `resolved`，用于条件判断 |
| `{reason}` | 失败原因，如 `http_status`（[失败原因](monitors.md#reasons)） |
| `{locations}` | 失败的拨测节点的名称 |
| `{url}` | 告警详情的链接，打开时需要登录 |
| `{time}` | 触发、恢复或再次通知的时间，如 `2026-12-02 15:04 UTC` |
| `{severity}` | 严重、警告或提示 |
| `{title}` | 默认的标题，如 `【告警】Shop is down` |

::: v-pre
两者都是 Go 模板（[`text/template`](https://pkg.go.dev/text/template)），所以 `{monitor}` 也可以写成 `{{.Monitor}}`（`{url}` 写成 `{{.URL}}`）。模板可以用 `if`、`else` 和 `with` 做选择，用 `eq`、`ne`、`lt`、`le`、`gt`、`ge`、`and`、`or`、`not` 和 `len` 做比较，用 `upper`、`lower`、`trim` 和 `default` 处理取值：
:::

```
{{if eq .Event "resolved"}}✅ {monitor} 已恢复{{else}}🔥 {monitor} 故障：{{default "原因不明" .Reason}}{{end}}
拨测节点：{locations}
{url}
```

- **不支持的写法**：`range`、引用其他模板，以及 `printf`、`call` 等其他函数。
- **长度**：标题只能有一行，模板最多 300 个字符，生成的标题最多 250 个字符；正文模板和生成的正文都最多 4000 个字符。
- **链接**：在正文里需要链接的位置写 `{url}`；使用自定义正文后，Beacon 不会再给纯文本消息加链接。正文以外的链接不受影响，例如 Slack 的按钮、PagerDuty 的 `client_url` 和签名 Webhook 的 `alert.url`。
- **模板出错**：渠道使用默认内容发送，并在日志里记录这次失败。
