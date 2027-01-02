---
sourceHash: sha256-5f359f20
description: "Beacon 的所有设置，按控制台页面列出：名称、键、默认值和取值。"
pageClass: rf-page rf-fields-page
---

<script setup>
import "../../.vitepress/reference/ref.css"
</script>

# 系统设置

由所有者修改，他们角色为[所有者](permissions.md#presets)的 Agent 也可以。保存后立即生效。时长写成 `30s`、`5m`、`4h` 或 `720h`，在控制台里也可以写天数（`30d`）。

## 系统设置 › 常规 {#general}

| 设置 | 默认 | 取值 | 作用 |
| --- | --- | --- | --- |
| **公开地址**<br>`public_url` |  | URL | 打开 Beacon 的地址，用于各种链接和 MCP 登录 |
| **机器上报地址**<br>`gateway.public_url` | 公开地址 | URL | 拨测节点和定时任务连接 Beacon 的地址 |
| **受信任的代理**<br>`trusted_proxies` |  | 地址、网段或 `docker` | 反向代理。只有它们转发来的客户端地址，Beacon 才采信。`docker` 指 Beacon 容器所在的网络 |
| **语言**<br>`language` | 第一个所有者的 | `zh`、`en` | 卡片、邮件和新账号的语言 |
| **时区**<br>`timezone` | 第一个所有者的 | `Asia/Shanghai` | 卡片上的时间、通知渠道的时段和状态页的日期 |
| **名称**<br>`branding.title` | Beacon | 最多 80 个字符 | 没有状态页时，`/` 上显示的名称 |
| **分享链接有效期**<br>`pages.link_ttl` | `720h` | `1h`–366 天 | 告警和会话的分享链接能用多久 |
| **显示“Powered by Beacon”**<br>`branding.powered_by` | `true` |  | 公开页面底部的一行字 |
| **Ping 地址**<br>`secrets.healthchecks_bridge_url` |  | URL | healthchecks.io：告警能送达时每分钟访问一次，否则访问 `/fail` |

## 系统设置 › 安全 {#security}

| 设置 | 默认 | 取值 | 作用 |
| --- | --- | --- | --- |
| **登录有效期**<br>`security.session_lifetime` | `12h` | `1h`–`720h` | 登录控制台后多久失效 |
| **敏感操作验证有效期**<br>`security.recent_sign_in` | `10m` | `1m`–`12h` | 登录后多久之内，修改通行密钥、邮箱和客户端，添加 Agent 的令牌和 SSH 密钥，获取 kubectl 凭据，都不用再输密码 |
| **要求所有人使用两步验证**<br>`security.require_two_factor` | `false` |  | 没有两步验证的人下次登录时要先设置 |

## 系统设置 › 存储 {#storage}

| 设置 | 默认 | 取值 | 作用 |
| --- | --- | --- | --- |
| **日志保留**<br>`storage.audit.retention` | `8760h` | 至少 `24h` | 操作日志和登录日志 |
| **历史事件保留**<br>`storage.incident_retention` | `4320h` |  | 已恢复的告警的结果 |
| **地址**<br>`victoriametrics.url` | `http://127.0.0.1:8428` | URL | VictoriaMetrics |
| **用户名**<br>`victoriametrics.username` |  |  | VictoriaMetrics 的用户名，和密码一起填 |
| **密码**<br>`secrets.victoriametrics_password` |  |  | VictoriaMetrics 的密码 |
| **Watchdog 中断时提醒**<br>`rule_engine.expected` | `false` |  | [vmalert](deployment.md#vmalert)：收到第一个 Watchdog 后自动打开 |

## 系统设置 › 邮箱 {#email}

| 设置 | 默认 | 取值 | 作用 |
| --- | --- | --- | --- |
| **服务器地址**<br>`email.host` |  | 主机名，不带端口 | 邮件服务器。留空时 Beacon 不发邮件。需要先填公开地址 |
| **端口**<br>`email.port` | `587` | 1–65535 | STARTTLS 用 587，TLS 用 465 |
| **连接**<br>`email.security` | `starttls` | `starttls`、`tls`、`none` | `none` 只用于同一主机或内网的中继 |
| **用户名**<br>`email.username` |  | 最多 256 个字符 | 只在 TLS 下或发往本机时使用 |
| **密码**<br>`secrets.email_password` |  |  |  |
| **发件地址**<br>`email.from` |  | 邮箱地址 | 不带名称，例如 `beacon@example.com` |
| **发件人名称**<br>`email.from_name` | “常规”中的名称 | 最多 80 个字符 | 收件人看到的名称 |

服务器拒收的邮件会在一天内重试，第一次在一分钟后，间隔逐渐变长。最多 500 封邮件排队等待。页面上会显示等待的数量和最近一次失败的原因。

## 堡垒机 › SSH 访问 {#the-ssh-channel}

| 设置 | 默认 | 取值 | 作用 |
| --- | --- | --- | --- |
| **公开地址**<br>`ssh.public_address` |  | `host:port` | 成员和 Agent 用 SSH 连接的地址 |
| **来源地址**<br>`ssh.source_addresses` |  | 网段 | 填写后，Beacon 的证书只在来自这些地址时有效 |
| **间隔**<br>`ssh.connectivity_check` | `5m` | `5m`、`15m`、`1h`、`off` | 多久登录一次每台机器，检查能否连接 |
| **检测的账号**<br>`ssh.connectivity_accounts` | `default` | `default`、`all` | 用默认账号检查，还是检查每个账号 |
| **会话保留**<br>`ssh.keep` | `4320h` | 至少 `24h` | 会话、录像、命令记录、文件传输和执行历史 |
| **录像存放位置**<br>`ssh.recordings` | `dir` | `dir`、`s3` | 数据目录，或 S3 兼容存储 |
| **S3 端点**<br>`ssh.recordings_s3.endpoint` |  | URL | 例如 `https://s3.example.com` |
| **S3 存储桶**<br>`ssh.recordings_s3.bucket` |  |  |  |
| **S3 区域**<br>`ssh.recordings_s3.region` | us-east-1 |  |  |
| **S3 Access Key ID**<br>`secrets.s3_access_key_id` |  |  |  |
| **S3 Secret Access Key**<br>`secrets.s3_secret_access_key` |  |  |  |

每次检查都会在机器上留下一条登录日志。设为 `off` 时，只有点击**检测 SSH**才检查。

## 监控 › 通知规则 {#escalation-and-acknowledgements}

| 设置 | 默认 | 取值 | 作用 |
| --- | --- | --- | --- |
| **接收人**<br>`feishu.on_call.name` |  |  | 卡片上显示的名字。只有接收人能在聊天里处理告警，因此只有所有者可以修改接收人，也可以在 Beacon 的主机上用 `beacon config recipients` 修改 |
| **飞书 open ID**<br>`feishu.on_call.open_id` |  | `ou_…` | 有飞书应用后才能填写，至少要有一人填写 |
| **Telegram 用户 ID**<br>`feishu.on_call.telegram_id` |  | 数字 | 有 Telegram 渠道后才能填写 |
| **Slack 成员 ID**<br>`feishu.on_call.slack_id` |  | `U…`、`W…` | 有 Slack 渠道后才能填写 |
| **严重告警发往**<br>`escalation.critical.channel` | 第一个已配置的渠道 | `app`、`webhook`、`none` | 飞书应用、群机器人，或仅监控项的通知渠道 |
| **多久未认领发送飞书加急**<br>`escalation.critical.buzz` | 有飞书应用时 `10m` | `0s`：不发送 | 到时间还没人认领才发，下面两项也一样 |
| **多久未认领发送 Pushover**<br>`escalation.critical.pushover` | 有 Pushover 时 `15m` | `0s`：不发送 |  |
| **多久未认领发送 Bark**<br>`escalation.critical.bark` | 不发送 | `0s`：不发送 |  |
| **认领有效期**<br>`ack_ttl` | `4h` | 至少 `10m` | 到期后告警仍未恢复，就重新通知。Agent 认领与成员认领的效果相同。用 `beacon token create` 创建的令牌认领时，通知不会暂停 |

只配置了 Pushover 时，严重告警直接发往 Pushover。

## 监控 › 通知渠道 {#notification-channels}

| 设置 | 默认 | 取值 | 作用 |
| --- | --- | --- | --- |
| **应用 ID**<br>`secrets.feishu_app_id` |  |  | [飞书应用](channels.md#feishu-app) |
| **应用密钥**<br>`secrets.feishu_app_secret` |  |  |  |
| **飞书版本**<br>`feishu.domain` | `feishu` | `feishu`、`lark` |  |
| **告警群 ID**<br>`feishu.chat_id` |  | `oc_…` | 卡片发往的群。留空则直接发给每位接收人 |
| **Webhook URL**<br>`secrets.feishu_webhook_url` |  | URL | 飞书群机器人 |
| **签名密钥**<br>`secrets.feishu_webhook_secret` |  |  |  |
| **用户密钥**<br>`secrets.pushover_user_key` |  |  | Pushover |
| **应用令牌**<br>`secrets.pushover_token` |  |  |  |
| **重复间隔**<br>`pushover.retry` | `60s` | 至少 `30s` | 紧急推送的重复间隔 |
| **最长重复**<br>`pushover.expire` | `3h` | 至多 `3h` |  |
| **设备 URL**<br>`secrets.bark_url` |  | URL | Bark，例如 `https://api.day.app/KEY` |

## 监控 › 故障自愈 {#agent-hooks}

| 设置 | 默认 | 取值 | 作用 |
| --- | --- | --- | --- |
| **名称**<br>`agents.name` |  | 最多 150 个字符 |  |
| **严重级别**<br>`agents.severities` | `[critical]` | `critical`、`warning`、`info` | 处理哪些级别的告警 |
| **服务**<br>`agents.service` | 全部 | 正则表达式 | 匹配整个 `service` 标签 |
| **类型**<br>`agents.kind` |  | `job`、`webhook`、`github` | 作业、HTTP 回调、GitHub 工作流 |
| **作业**<br>`agents.job` |  |  | 作业的 ID |
| **机器**<br>`agents.machines` | `job` | `job`、`alert` | 作业的机器，或告警的机器 |
| **外部发来的告警也执行**<br>`agents.external` | `false` |  | 开启后，有 `alerts:send` 令牌或可以[发出告警](metrics.md#raised-alerts)的人也能触发这条规则，三种类型都一样 |
| **URL**<br>`agents.url` |  | URL | 接收[带签名的请求](webhooks.md#callback) |
| **签名密钥**<br>`secrets.agent_secrets.ID.secret` |  | 至少 24 个字符 |  |
| **请求头**<br>`secrets.agent_secrets.ID.headers` |  | `Name: value` | 每行一个 |
| **仓库**<br>`agents.repository` |  | `owner/name` |  |
| **Workflow**<br>`agents.workflow` |  | 文件名或 ID |  |
| **分支**<br>`agents.ref` | `main` |  |  |
| **GitHub 令牌**<br>`secrets.agent_secrets.ID.secret` |  |  | 能启动这个工作流的令牌 |
| **告警恢复时也调用**<br>`agents.resolved` | `false` |  |  |
| **恢复调用前等待**<br>`agents.resolved_after` | `1m` | `0s`–`5m` |  |
| **上报方**<br>`agents.reporter` |  | `token:NAME`、`agent:NAME` | 谁可以[上报运行结果](webhooks.md#report-execution)，需要 `alerts:report` |
| **启用**<br>`agents.enabled` | `true` |  |  |

带作业的规则由保存这个作业的成员或 Agent 添加和修改，成员的 Agent 也可以，都需要 `machines:ssh`。**发送测试**会请求一次这个地址，GitHub 规则只检查令牌。

## 监控 › 拨测节点 › Beacon 自身检测 {#beacons-own-probe-location}

| 设置 | 默认 | 取值 | 作用 |
| --- | --- | --- | --- |
| **从 Beacon 所在的服务器检测**<br>`builtin_probe.enabled` | `true` |  | 有监控项使用拨测节点 `beacon` 时不能关闭 |
| **公开名称**<br>`builtin_probe.name` | `Beacon` | 最多 80 个字符 | 显示在状态页和卡片上 |
| **区域**<br>`builtin_probe.region` | `overseas` | `overseas`、`mainland` | 中国大陆以外，或中国大陆 |

## 密码库 › 设置 {#vault}

| 设置 | 默认 | 取值 | 作用 |
| --- | --- | --- | --- |
| **检查密码是否出现在已知泄露中（Have I Been Pwned）**<br>`credentials.exposed_password_check` | `false` |  | 只发送每个密码 SHA-1 的前五位 |
| **检查网站是否支持两步验证（2fa.directory）**<br>`credentials.two_factor_directory_check` | `false` |  | 每天获取一次公开列表 |
| **Have I Been Pwned API 密钥**<br>`secrets.hibp_api_key` |  |  | 用于按账号查询泄露的报告 |
| **单个附件上限（MiB）**<br>`credentials.attachment_max_mib` | 100 | 1–4096 |  |
| **文件 Send 的上限（MiB）**<br>`credentials.send_file_max_mib` | 100 | 1–4096 |  |
| **每个密码库的附件总量（MiB）**<br>`credentials.attachment_vault_max_mib` | 不限 | 0–1048576 | 每个个人密码库，以及所有集合合计。`0` 表示不限 |
| **允许的 API 主机**<br>`credentials.allowed_hosts` | 任何公网主机 | 主机名 | 使用密钥时可以请求的主机。填写后，其他主机都会被拒绝。内网的主机要填写在这里 |
| **密码库管理员**<br>`credentials.admins` |  | `alice`、`group:NAME` | 与所有者一样管理所有集合 |

## 只能通过 API 修改 {#api-only}

这些设置没有表单，用 `PATCH /api/v1/settings/SECTION` 修改，只需发送要改的部分。表里没有另外说明时，SECTION 是 `alerting`。

```bash
curl -X PATCH https://beacon.example.com/api/v1/settings/alerting \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
  -d '{"settings": {"feishu": {"monthly_budget": 20000}}}'
```

令牌需要 `config:write` 和 `accounts:write`。Agent 的角色不是**所有者**时，只能修改 `alerting` 和 `probe` 两组。`agents`、`routing.routes` 这样的列表会整体替换。带上 `if_version`（`GET` 返回的 `version`），如果这期间有人改过，请求会被拒绝（`settings.conflict`）。

### 飞书 {#feishu}

| 设置 | 默认 | 取值 | 作用 |
| --- | --- | --- | --- |
| `feishu.callback` | `websocket` | `websocket`、`http` | 接收卡片操作的方式：飞书长连接，或 `POST /hooks/feishu` |
| `secrets.feishu_verification_token` |  |  | `http` 时必填 |
| `secrets.feishu_encrypt_key` |  |  | `http` 时必填 |
| `feishu.monthly_budget` | 10000 | 至少 100 | 每月调用飞书 API 的次数 |
| `feishu.webhook_keyword` | `Beacon` |  | 群机器人设置的关键词 |

### 其他级别 {#other-severities}

| 设置 | 默认 | 取值 | 作用 |
| --- | --- | --- | --- |
| `escalation.warning.channel` | 第一个已配置的渠道 | `app`、`webhook`、`none` | 与严重告警相同 |
| `escalation.warning.buzz` | `0s` |  |  |
| `escalation.warning.pushover` | `0s` |  |  |
| `escalation.warning.bark` | `0s` |  |  |
| `escalation.info.channel` | 群机器人，其次是第一个已配置的渠道 | `app`、`webhook`、`none` |  |
| `escalation.info.buzz` | `0s` |  |  |
| `escalation.info.pushover` | `0s` |  |  |
| `escalation.info.bark` | `0s` |  |  |

### 告警分组 {#rules-and-routing}

| 设置 | 默认 | 取值 | 作用 |
| --- | --- | --- | --- |
| `routing.group_by` | `[alertname, service, machine]` | 标签 | 这些标签相同的告警合并为一条 |
| `routing.group_wait` | `30s` |  | 首次通知前等待更多告警 |
| `routing.group_interval` | `2m` |  | 同一组两次通知的最短间隔 |
| `routing.resolve_timeout` | `5m` |  | 告警不再发来，多久后视为恢复 |
| `routing.routes.match` |  | 标签：正则表达式 | 第一个匹配的路由决定下面两项 |
| `routing.routes.group_by` |  | 标签 |  |
| `routing.routes.group_wait` | `routing.group_wait` |  |  |
| `routing.inhibit.id`、`routing.inhibit.name` |  |  | 一条[抑制规则](alert-handling.md#inhibit-rules)，与 `/inhibit-rules` 列出的相同 |
| `routing.inhibit.source`、`routing.inhibit.source_matchers` |  | 标签：正则表达式，以及[匹配器](alert-handling.md#matchers) | 存在这样的告警时… |
| `routing.inhibit.target`、`routing.inhibit.target_matchers` |  | 同上 | …这些告警被抑制 |
| `routing.inhibit.equal` |  | 标签 | 两者必须相同的标签 |

### 通知规则 {#notification-rule-settings}

字段和取值范围见[通知规则](alert-handling.md#notification-rules)。`/notification-rules` 每次修改一条规则。

| 设置 | 默认 | 取值 | 作用 |
| --- | --- | --- | --- |
| `notification_rules.id`、`notification_rules.name` |  |  | 一条规则。列表的顺序就是匹配的顺序 |
| `notification_rules.disabled` | `false` |  | 跳过这条规则 |
| `notification_rules.severities` | 全部 |  | 适用级别 |
| `notification_rules.labels` |  | 匹配器 | 适用标签 |
| `notification_rules.times.days`、`notification_rules.times.from`、`notification_rules.times.to` | 始终 |  | 适用时段 |
| `notification_rules.timezone` | `timezone` |  | 适用时段的时区 |
| `notification_rules.recipients` | 全部 |  | 通知的接收人 |
| `notification_rules.repeat_interval`、`notification_rules.max_notifications` | `0s`、`0` | `1m`–`168h`，最多 `1000` | 重复通知间隔和最大发送次数 |
| `notification_default.repeat_interval` | `0s` | `1m`–`168h` | 默认规则的重复通知间隔 |
| `notification_default.max_notifications` | `0` | 最多 `1000` | 一次故障的最大发送次数。`0` 为不限 |

### 其他 {#others}

| 设置 | 默认 | 取值 | 作用 |
| --- | --- | --- | --- |
| `upgrades` | `1` | 由 Beacon 设置 | 这份设置已完成的升级调整次数。提交的值会被忽略 |
| `own_alerts_off` | `[]` | `OwnerRoleGiven`、`SignInFailures`、`SecretReadsUnusual`、`SecretReflected`、`UnexpectedLogin`、`LoginBruteForce`、`SuspiciousProcess`、`ListeningPortOpened`、`WatchedFileChanged` | 已关闭的[安全告警](metrics.md#security-alerts)和[机器安全事件的告警](security-events.md#alerts)。也可以在**通知规则**里设置 |
| `security.trusted_sources` | `[]` | 地址和 CIDR 网段 | `security`：除 Beacon 外，登录机器的可信来源，见[安全事件](security-events.md#settings) |
| `security.ignore_processes` | `[]` | 进程名和路径模式 | `security`：`SuspiciousProcess` 不计入的进程 |
| `security.allowed_ports` | `{}` | 按机器填写：`tcp/8080`、`udp/53`、`tcp/8000-8100` | `security`：`ListeningPortOpened` 不计入的监听端口 |
| `storage.security_event_retention` | `720h` | `24h`–`8760h` | `storage`：机器安全事件的保留时间 |
| `oauth.client_id_documents` | `true` |  | `general`：Beacon 无法访问互联网时设为 `false`，MCP 客户端改为自行注册 |
| `storage.audit.checkpoint_interval` | `24h` | 至少 `1m` | `storage`：多久为操作日志签名一次 |
| `gateway.exercise_target` |  | 演练地址 | `storage`：`PUBLIC_URL/drill/healthz`，用于证明拨测节点看到了演练 |
| `changes.keep` | `720h` | 至少 `24h` | 变更事件保留多久 |
| `pushover.api` | `https://api.pushover.net` | URL | 使用代理时填写 |
| `agents.id` | 由名称生成 | 最多 63 个 `a-z0-9._-` | 自愈规则在 API 中的键 |
| `agents.api` | `https://api.github.com` | URL | 用于 GitHub Enterprise |
| `agents.saved_by` |  | `user:NAME`、`agent:NAME` | 保存规则的成员或 Agent，由 Beacon 填写。作业以其权限执行，Agent 在浏览器里登录后保存的，不超出这次登录的权限。Agent 停用或授权失效后，它保存的规则不再执行 |

## 密钥 {#secrets}

以 `secrets.` 开头的键放在 `secrets` 里，与 `settings` 并列。密钥用 `master.key` 加密保存，保存后不再显示，已设置的密钥列在 `configured_secrets` 里。`""` 表示清除。

密钥只发往当初填写的服务器。修改下面的设置时，要在同一个请求里重新填写密钥：

| 设置 | 密钥 |
| --- | --- |
| `victoriametrics.url` | `victoriametrics_password` |
| `email.host`、`email.port`、`email.security` 改为 `none` | `email_password` |
| `ssh.recordings_s3.endpoint` | `s3_access_key_id`、`s3_secret_access_key` |
| `feishu.domain` | `feishu_app_id`、`feishu_app_secret` |
| `pushover.api` | `pushover_user_key`、`pushover_token` |
| `agents.url`、`agents.api`、`agents.kind` | 规则的请求头或令牌 |

规则引擎令牌 `secrets.rules_token` 用 `beacon config rules-token` 查看。

### 来自密码库条目 {#vault-secrets}

密钥可以来自[密码库条目](vault.md#links)，以后只需修改条目。使用 API 时，在 `vault_secrets` 里指定条目，并在 `destination` 里填写密钥发往的地址。这个地址见 `GET` 该分组时响应里的 `destinations`：

```bash
curl -X PATCH https://beacon.example.com/api/v1/settings/email \
  -H "Authorization: Bearer $BEACON_TOKEN" -H "Content-Type: application/json" \
  -d '{"vault_secrets": {"email_password": {"vault_item": "ITEM_ID", "destination": "smtp.example.com:587"}}}'
```

| 密钥 | 条目 | 同时取自条目 |
| --- | --- | --- |
| `email_password`、`victoriametrics_password` | 登录信息 | 用户名 |
| `s3_secret_access_key` | 登录信息或 API 凭据 | `s3_access_key_id`，取登录信息的用户名 |
| `feishu_app_secret` | 登录信息或 API 凭据 | `feishu_app_id`，取登录信息的用户名 |
| `feishu_webhook_url`、`feishu_webhook_secret`、`pushover_user_key`、`pushover_token`、`bark_url`、`healthchecks_bridge_url`、`hibp_api_key` | API 凭据 |  |
| `agent_secrets/ID`，自愈规则的签名密钥或 GitHub 令牌 | API 凭据 |  |

- 同一个请求里，可以有的密钥直接填写，有的取自条目。同一个密钥只能选一种方式。
- 请求里填写了新的用户名或 ID 时，以填写的为准，不取条目里的。
- 直接填写密钥，或者修改它发往的地址，关联随之解除。修改取自条目的用户名或 ID 也是如此。
- 填写自愈规则的密钥，或者改为取自条目的人，会成为这条规则的 `agents.saved_by`。
- 响应里的 `links` 列出每个密钥来自哪个条目，最新的值是否已经送达。
- `feishu_verification_token`、`feishu_encrypt_key` 和自愈规则的请求头需要手动填写。
