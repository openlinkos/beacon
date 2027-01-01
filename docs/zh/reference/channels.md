---
sourceHash: sha256-4e382da7
---

# 通知渠道类型

添加渠道的步骤见[告警通知](../guide/notifications.md)。

## 类型 {#channel-types}

第一列是控制台**类型**列表里的名称，第二列是 API 里的 `type`。每种类型的全部字段在 `GET /api/v1/notification-channels` 返回的 `providers` 里。

### 团队聊天 {#team-chat}

| 渠道 | `type` | 要填什么 |
| --- | --- | --- |
| 飞书群机器人 | `feishu` | 机器人的 Webhook URL；开启了签名校验时，还有签名密钥。Lark 的机器人也可以用。需要在聊天里处理告警时用[飞书应用](#feishu-app) |
| 钉钉 | `dingtalk` | 群机器人的 Webhook URL；安全设置选了加签时，还有签名密钥 |
| 企业微信 | `wecom` | 群机器人的 Webhook URL |
| Slack | `slack` | 传入 Webhook 的 URL。需要按钮时，改填机器人令牌、频道 ID 和应用级令牌（[步骤](#slack)） |
| Discord | `discord` | Webhook 的 URL，在频道设置的“整合 › Webhook”里创建 |
| Microsoft Teams | `teams` | Webhook 的 URL |
| Google Chat | `google_chat` | Webhook 的 URL，在聊天室的“应用和集成”里创建 |
| Mattermost | `mattermost` | 传入 Webhook 的 URL。可选：另一个频道，服务器允许时还有用户名 |
| Rocket.Chat | `rocket_chat` | 传入 Webhook 的 URL |
| Zulip | `zulip` | 站点、机器人的邮箱和 API 密钥。发到频道时填频道和话题（话题留空时用监控项自己的），发私信时填收件人的邮箱，用逗号分隔 |
| Webex | `webex` | 机器人的访问令牌、机器人所在空间的 ID |
| Flock | `flock` | 传入 Webhook 的 URL |
| Stackfield | `stackfield` | 房间的 Chat Message Webhook 的 URL |
| Bitrix24 | `bitrix24` | 带 `im` 权限的入站 Webhook 的 URL，例如 `https://example.bitrix24.com/rest/1/abc123/`。聊天填 `chat42` 这样的群聊编号，或用户编号 |
| Matrix | `matrix` | homeserver、房间 ID 和访问令牌 |

### 即时通讯 {#messengers}

| 渠道 | `type` | 要填什么 |
| --- | --- | --- |
| Telegram | `telegram` | 机器人令牌和聊天 ID（[步骤](#telegram)） |
| Signal | `signal` | 一台 [signal-cli-rest-api](https://github.com/bbernhard/signal-cli-rest-api) 服务器、发送用的号码、接收者的手机号或群组 ID（用逗号分隔） |
| LINE | `line` | Messaging API 的频道访问令牌，用户、群组或聊天室的 ID |
| Threema | `threema` | 基本模式的 Gateway ID（`*…`）、API 密钥和接收者的 Threema ID |
| KOOK | `kook` | 机器人令牌、它可以发言的文字频道的 ID |
| OneBot（QQ） | `onebot` | [OneBot v11](https://github.com/botuniverse/onebot-11) 服务器的 HTTP 地址、访问令牌（设置了才填）、QQ 号或群号 |
| Whapi.Cloud（WhatsApp） | `whapi` | API 令牌。接收者填不带 `+` 的手机号，或以 `@s.whatsapp.net`、`@g.us` 结尾的聊天 ID |
| WAHA（WhatsApp HTTP API） | `waha` | 一台 [WAHA](https://waha.devlike.pro) 服务器、API 密钥、会话（`default`）和聊天 ID，例如 `15551234567@c.us`，群组以 `@g.us` 结尾 |

### 推送通知 {#push-notifications}

| 渠道 | `type` | 要填什么 |
| --- | --- | --- |
| Bark | `bark` | 应用里显示的设备 URL |
| Server酱 | `serverchan` | Turbo 版的 SendKey（`SCT…`），不接受 `sctp` 开头的 |
| PushPlus 推送加 | `pushplus` | 令牌 |
| PushDeer | `pushdeer` | PushKey；自建服务器时还有服务器地址 |
| Pushover | `pushover` | 用户密钥、应用令牌和优先级 |
| ntfy | `ntfy` | 服务器（`https://ntfy.sh`）、主题、需要时的令牌和优先级 |
| Gotify | `gotify` | 服务器、应用令牌和优先级 |
| Pushbullet | `pushbullet` | 访问令牌，发到你的所有设备 |
| Pushsafer | `pushsafer` | 私钥或别名密钥。设备填设备 ID、设备组 ID（`gs…`）或 `a`（全部设备） |
| gorush | `gorush` | 一台 [gorush](https://github.com/appleboy/gorush) 服务器、设备令牌（用逗号分隔）、平台，iOS 还要 Bundle ID |
| Techulus Push | `techulus_push` | API 密钥；不发到 feed 时，填写频道 |
| Apprise API | `apprise_api` | 一台 [Apprise API](https://github.com/caronc/apprise-api) 服务器。填写服务器上已保存配置的键，或 Apprise URL。可选：标签、用户名和密码 |
| Home Assistant | `home_assistant` | 服务器、长期访问令牌和通知动作，例如 `mobile_app_my_phone` |

### 邮件 {#email}

| 渠道 | `type` | 要填什么 |
| --- | --- | --- |
| 电子邮件（SMTP） | `email` | 服务器、端口、加密方式（`starttls`、`tls` 或 `none`）、用户名、密码、发件人和收件人 |
| Mailgun | `mailgun` | API 密钥或域名的发信密钥、域名、发件人、收件人和区域 |
| SendGrid | `sendgrid` | API 密钥、已验证的发件人、收件人和区域 |
| Resend | `resend` | API 密钥、已验证域名上的发件人、收件人（最多 50 个） |
| Brevo | `brevo` | API 密钥、已验证的发件人和收件人 |

标题作为邮件主题，正文是纯文本。多个收件人用逗号分隔。区域是 `us` 或 `eu`。

### 短信 {#sms}

| 渠道 | `type` | 要填什么 |
| --- | --- | --- |
| Twilio 短信 | `twilio` | 账户 SID、身份验证令牌、你的 Twilio 号码和接收号码 |
| seven.io 短信 | `sevenio` | API 密钥、接收号码，可选发送方 |
| 46elks 短信 | `46elks` | API 用户名和密码、发送方（3 到 11 个字母和数字，或号码）和一个接收号码 |
| Octopush 短信 | `octopush` | 账号的邮箱和 API 密钥、接收号码、运营商允许时的发送方和类型（`sms_premium` 或 `sms_low_cost`） |
| SMSC | `smsc` | 登录名和密码、接收号码、可选的已登记发送方和站点（`https://smsc.ru`） |
| SMSEagle | `smseagle` | 设备地址、可以发短信的 API v2 访问令牌和接收号码 |

号码用国际格式，例如 `+8613800000000`。

### 事件管理 {#incident-management}

| 渠道 | `type` | 要填什么 |
| --- | --- | --- |
| PagerDuty | `pagerduty` | Events API v2 集成的集成密钥和区域 |
| Opsgenie | `opsgenie` | API 集成的密钥和区域 |
| Splunk On-Call（VictorOps） | `splunk_oncall` | REST 端点 URL，末尾是路由键 |
| Grafana OnCall | `grafana_oncall` | Formatted Webhook 集成的 URL |
| GoAlert | `goalert` | Generic API 集成密钥的 URL |
| PagerTree | `pagertree` | Webhook 集成的 URL |
| SIGNL4 | `signl4` | 团队的 Webhook URL，末尾是团队密钥 |
| Squadcast | `squadcast` | Incident Webhook 告警源的 Webhook URL |
| Alerta | `alerta` | API 的地址，例如 `https://alerta.example.com/api`，API 密钥和环境（`Production`） |
| Keep | `keep` | Keep 的 API 地址和带 `write:alert` 权限的 API 密钥 |

触发和恢复怎样对应到这些工具，见[事件管理工具](#incident-tools)。

### Webhook {#webhook}

| 渠道 | `type` | 要填什么 |
| --- | --- | --- |
| Webhook（签名 JSON） | `webhook` | URL、签名密钥和格式版本（`2` 或 `1`）。格式见 [Webhook](webhooks.md#notifications) |

## 通用设置 {#common}

| 字段 | API | 作用 |
| --- | --- | --- |
| **适用级别** | `severities` | 接收哪些级别的告警：严重、警告、提示。都不选表示全部 |
| **适用时段** | `hours` | 什么时间接收：星期、开始和结束时间，最多 20 条，时区在**系统设置 › 常规**里设置。不添加表示全天 |
| **用于：所有监控项** | `every_monitor` | 接收所有监控项的告警，包括选了其他渠道的监控项，也包括不属于任何监控项的告警 |
| **用于：未指定渠道的监控项** | `default` | 接收没有选渠道的监控项的告警，也接收不属于任何监控项的告警。新建监控项时已选好它 |
| **用于：指定了它的监控项** | 上面两项都不设 | 只接收在设置里选了它的监控项的告警 |
| **用于：通知规则** | [通知规则渠道](#rule-channels) | 飞书群机器人、Pushover 和 Bark 可选 |
|  | `apply_to_all` | 加到已有的监控项上，仅 API 可用 |
| **消息模板** | `title_template`、`body_template` | [自定义内容](#message-templates) |

- 适用时段开始时，仍在触发的告警会补发一次，除非已有人认领或静默。
- 恢复消息发给收到过这个告警的每个渠道，不受时段限制。
- 修改后如果某个时段的严重告警无人接收，则无法保存，提示里会写明是哪个时段。
- 密钥保存后不再显示。修改主机、端口或区域后，需要重新填写密钥。
- 密钥可以来自[密码库条目](vault.md#links)，以后只需修改条目：在密钥一栏点**使用密码库条目**。选择密码时，会同时使用条目里的用户名。使用 API 时，在 `vault_secrets` 里指定条目，例如 `{"app_token": {"vault_item": "ITEM_ID", "destination": "https://gotify.example.com"}}`，直接填写的密钥仍放在 `secrets` 里。`destination` 的值见渠道的 `destinations`，新建渠道时无需填写。
- Telegram 渠道开启了聊天内操作并使用自定义 API 地址时，机器人令牌需要手动填写。

**发送。** 失败的消息一分钟后重试，间隔逐次翻倍，最长一小时，一天后放弃。每个渠道每分钟最多发送：

| 钉钉、企业微信、Telegram | Discord | Slack | 飞书 | 其他 |
| --- | --- | --- | --- | --- |
| 20 条 | 30 条 | 60 条 | 100 条 | 90 条 |

由旧版设置里的 Webhook 或 Slack 地址转成的渠道，会对失败的消息重试七天，间隔最长十分钟，新告警优先发送。这类渠道不发送提醒，有消息等待重试时，`/readyz` 返回 `503`。

## Slack {#slack}

只收消息：

1. 在 [Slack 应用](https://api.slack.com/apps)里开启 **Incoming Webhooks**，为频道添加一个。
2. 把它的 URL（`https://hooks.slack.com/services/…`）填到 **Webhook URL**。

要带**认领**和**静默**按钮，不需要 Webhook：

1. [新建一个 Slack 应用](https://api.slack.com/apps)，只给 Beacon 使用。
2. **Socket Mode**：开启，并创建带 `connections:write` 的应用级令牌（`xapp-…`）。
3. **Interactivity & Shortcuts**：开启。
4. **OAuth & Permissions**：添加机器人权限 `chat:write`，安装应用，复制机器人令牌（`xoxb-…`）。
5. 在 Slack 里把应用加入频道（`/invite @应用名`），在频道详情里复制频道 ID（`C…`）。
6. 在 Beacon 里把**聊天内操作**设为**已开启**，填写两个令牌和频道 ID。
7. 在**监控 › 通知规则**里添加接收人，填写 **Slack 成员 ID**：在对方的个人资料里点 **⋮** › **复制成员 ID**（`U…`）。

## Telegram {#telegram}

1. 向 [@BotFather](https://t.me/BotFather) 发送 `/newbot`，保存令牌。这个机器人只给 Beacon 使用。
2. 把机器人加入群；用频道时，把它设为可以发消息的管理员。
3. 找到聊天 ID：群的以 `-` 开头，超级群和频道的以 `-100` 开头。公开的可以直接写 `@name`。
4. 要带按钮，把**聊天内操作**设为**已开启**，再到**监控 › 通知规则**里添加接收人，填写 **Telegram 用户 ID**。每个人可以向 @userinfobot 查询自己的 ID。

如果**发送测试**提示机器人已设置 Webhook，用 `deleteWebhook` 删掉这个 Webhook，或者另建一个机器人。

## 飞书应用 {#feishu-app}

告警以卡片发送，接收人可以直接在卡片上处理。卡片可以发到群里，也可以直接发给每位接收人。有人操作或告警恢复后，更新同一张卡片。

卡片上有告警的开始时间、对象、处理情况和自愈作业的执行结果，触发期间还有说明。完整的备注和处理记录在告警页面，点**打开告警**打开。告警触发期间和恢复后 7 天内，打开这个页面无需登录；同一告警再次触发后，之前卡片上的链接需要登录。链接的最长有效期由**分享链接有效期**决定，默认 30 天，过期后只有已登录的成员能打开。

处理告警时，点卡片上的**处理**，选择**认领**或静默，选择后立即生效。静默可以持续 1、4 或 24 小时，也可以持续到告警恢复。列表里只保留还可以做的操作。

已经知道原因、正在修复的故障，可以选择**抑制**：告警恢复之前不再通知，同一告警再次触发时照常通知。如果告警一直没有恢复，抑制在 30 天后结束。

### 扫码创建 {#feishu-scan}

由所有者扫码确认，飞书会创建好应用并连接到 Beacon，无需复制应用凭证。

1. 打开**监控 › 通知渠道**，点**添加渠道**，类型选**飞书应用**，**应用**保持**一键创建**。
2. 选择**飞书版本**，在**接收人**里填写扫码人的姓名，点**创建应用**。
3. 用飞书扫描二维码，或者点**在浏览器中打开**，在已登录飞书的浏览器里确认。飞书的确认页面会列出应用获得的权限。二维码下方显示飞书最近一次的返回结果和时间。如果确认一分钟后窗口仍在等待，点**停止创建**，再重新创建应用。
4. 窗口显示应用已连接，扫码人会收到一张测试卡片。如果还有未完成的步骤，点旁边的链接处理，再点**重新检测**：

   | 步骤 | 出现的原因 |
   | --- | --- |
   | 请飞书管理员审批应用 | 组织要求审批新应用，通过后才能收到卡片 |
   | 为应用开通权限 | 创建时飞书没有开通这项权限，需要添加并发布一个版本 |
   | 将应用加入告警群 | 填写了**告警群 ID**，而新应用不在这个群里 |
   | 重新填写 open ID | 接收人的 open ID 属于更换前的应用 |

新应用只能给创建它的人发消息。添加其他接收人之前，先在飞书开放平台扩大应用的**可用范围**并发布一个版本，再按[手动创建](#feishu-manual)的第 3 步查找他们的 open ID。如果在卡片的**处理**里选择后没有反应，按第 6、7 步检查回调配置。

拥有所有者角色的 Agent 可以替你发起创建：`POST /api/v1/settings/alerting/feishu-app` 返回需要你确认的链接，用 `GET` 请求同一地址查看结果，确认之前可以从 `last_answer` 看到飞书最近一次的返回结果。

::: warning
应用连接后，在这个渠道里点**更换应用**可以换成新应用。更换后，已发出的卡片不再更新，也无法操作，其他接收人都要重新填写 open ID。
:::

### 手动创建 {#feishu-manual}

1. 在[飞书开放平台](https://open.feishu.cn/app)创建**企业自建应用**，只给 Beacon 使用，并添加**机器人**能力。Lark 在 [Lark 开放平台](https://open.larksuite.com/app)创建。
2. 开通下面的权限，发布一个版本，**可用范围**包含所有接收人，等管理员审批：

   | 权限 | 用途 |
   | --- | --- |
   | `im:message:send_as_bot` | 发送卡片 |
   | `im:message` 或 `im:message:update` | 更新卡片 |
   | `im:message.urgent` | 飞书加急 |
   | `im:chat:readonly` | 查询群，卡片发到群里时需要 |

3. 在开放平台的 API 调试台里选中这个应用，按[飞书的说明](https://open.feishu.cn/document/faq/trouble-shooting/how-to-obtain-openid)复制每位接收人的 open ID（`ou_…`）。同一个人在不同应用里的 open ID 不同。如果卡片要发到群里，再把应用加入这个群，用 [`GET /im/v1/chats`](https://open.feishu.cn/document/server-docs/group/chat/list) 查询群的 `chat_id`（`oc_…`）。
4. 在 Beacon 的**监控 › 通知渠道**里添加**飞书应用**，**应用**选**使用已有应用**，填写**飞书版本**、**应用 ID** 和**应用密钥**，再填第一位接收人和对应的 open ID。卡片发到群里时填写**告警群 ID**，留空则直接发给每位接收人。
5. 其他处理告警的人，在**监控 › 通知规则**里添加，填写各自的**飞书 open ID**。
6. 回到开放平台，在**事件与回调 › 回调配置**里选择**使用长连接接收回调**。Beacon 连上之后，飞书才允许保存。
7. 添加回调**卡片回传交互**（`card.action.trigger`），再发布一次。

### 额度 {#feishu-quota}

飞书免费版每月有 10,000 次 API 调用，由组织内所有自建应用共用。发一张卡片、更新一次、加急一次各算一次，不用群时按接收人分别计算。有人在卡片上操作时，被操作的那张卡片更新不算。额度不同时，修改 `feishu.monthly_budget`（[系统设置](config.md#feishu)）。用到 70% 后只有严重告警通过应用发送，90% 后只在接收人操作和告警恢复时更新卡片，100% 后本月不再通过应用发送。同时添加了飞书群机器人时，应用不发的消息由群机器人发送。

### 直接发给接收人 {#feishu-direct}

每位接收人各收到一张卡片，有人认领或静默后，所有人的卡片都会更新。有人没收到卡片时，其他人照常收到，告警的**通知记录**里写明是谁和失败原因。连续失败两次后，这个人会列在概览的**待处理**里。会话、变更和申请等消息只由[飞书群机器人](#rule-channels)发送，与是否填写告警群无关。

想改用 HTTP 接收卡片上的操作，见[系统设置](config.md#feishu)里的 `feishu.callback`。

## 聊天内操作 {#chat-actions}

- 只有**监控 › 通知规则**里的接收人能处理告警，Beacon 按接收人在这个聊天工具里的 ID 识别身份。其他人操作只会收到一条提示。
- **认领**后不再升级通知。**静默**可选 1、4 或 24 小时；**抑制**持续到告警恢复，最长 30 天。两个操作都记在操作人名下。
- 告警恢复后不能再从消息里操作，上一次故障的消息也一样。
- 接收点击无需公网地址。Telegram 渠道使用自定义 API 地址时，只有所有者可以开启聊天内操作。收不到点击时，渠道的窗口里会显示原因。

## 通知规则渠道 {#rule-channels}

飞书应用，以及**用于**设为**通知规则**的飞书群机器人、Pushover 和 Bark，是通知规则使用的渠道，每种只能添加一个。它们接收所有监控项的告警，[告警升级](config.md#escalation-and-acknowledgements)也用它们。

| 渠道 | 要填什么 | 用途 |
| --- | --- | --- |
| 飞书应用 | [步骤](#feishu-app) | 可以处理告警的卡片和飞书加急 |
| 飞书群机器人 | Webhook URL 和签名密钥。设置了关键词时，用 `Beacon`，或与 `feishu.webhook_keyword` 相同 | 发送应用不发的消息 |
| Pushover | 用户密钥和应用令牌。**重复间隔**至少 30 秒，**最长重复** 3 小时 | 手机通知，有人认领后停止 |
| Bark | 设备 URL | 手机通知，静音时也响铃 |

## 事件管理工具 {#incident-tools}

告警触发时创建一个事件，键为 `beacon-<告警>-<故障>`。新增告警、级别升高、静默结束和认领到期时各创建一个新事件，键后依次加 `-2`、`-3`，这样即使有人已在工具里认领了前一个事件，工具仍会再次通知。恢复时全部关闭。告警再次触发算新的故障，使用新的键：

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
- **测试**：**发送测试**会创建一个事件，需要到工具里手动关闭：PagerDuty 和 Keep 的严重程度为 `info`，Opsgenie 和 Squadcast 的为 `P5`，Alerta 的为 `informational`。在 Splunk On-Call 里，测试是时间线上的一条 `INFO` 消息，不会创建事件。

## 消息模板 {#message-templates}

在渠道表单的**消息模板**里填写**标题**和**消息正文**（API 中是 `title_template` 和 `body_template`）。模板用于告警的所有消息；留空时使用默认内容。[手动发出的告警](metrics.md#raised-alerts)总会在开头标明发出者，与模板无关。模板有错误时无法保存。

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

- **不支持的写法**：`range`、引用其他模板、`printf`、`call` 等其他函数。
- **长度**：标题只能有一行，模板最多 300 个字符，生成的标题最多 250 个字符；正文模板和生成的正文都最多 4000 个字符。
- **链接**：在正文里需要链接的位置写 `{url}`；使用自定义正文后，Beacon 不会再给纯文本消息加链接。正文以外的链接不受影响，例如 Slack 的按钮、PagerDuty 的 `client_url` 和签名 Webhook 的 `alert.url`。
- **模板出错**：渠道使用默认内容发送，并在日志里记录这次失败。
