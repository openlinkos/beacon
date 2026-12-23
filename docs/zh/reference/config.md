---
sourceHash: sha256-9afe89c6
---

# 系统设置

Beacon 的运行参数和密钥都保存在它自己的数据库里，不使用本地 `config.yaml` 文件。`beacon serve` 启动时打开数据目录（`-data-dir`，默认 `/var/lib/beacon`），生成或加载 `<data-dir>/master.key`，用它加密密钥（AES-256-GCM）。

在控制台的**系统设置**（`/workspace/settings`）里修改，或者用 API：`GET` 与 `PATCH /api/v1/settings/{section}` 操作一个分区，`GET` 与 `PUT /api/v1/settings` 操作全部设置（见[配置](../self-hosting/configuration.md)）。需要所有者身份，或者带 `accounts:write` 和 `config:write` 的独立令牌；Agent 不能读取或修改。修改立即生效，无需重启，并记入操作日志、同步到告警群。带上 `if_version` 时，如果别人已经先改过，修改会被拒绝，返回 `409 settings.conflict`。

| 分区 | 控制台 | 键 | 密钥 |
| --- | --- | --- | --- |
| `general` | **系统设置 › 常规** | `public_url`、`gateway`、`trusted_proxies`、`language`、`timezone`、`branding`、`links`、`pages`、`oauth`、`healthchecks` | `healthchecks_bridge_url` |
| `security` | **系统设置 › 安全** | `security` | — |
| `ssh` | **堡垒机 › SSH 访问** | `ssh` | `s3_access_key_id`、`s3_secret_access_key` |
| `storage` | **系统设置 › 存储** | `storage`、`victoriametrics`、`rule_engine`、`gateway` | `victoriametrics_password` |
| `probe` | **监控 › 拨测节点**里的 `beacon` | `builtin_probe` | — |
| `alerting` | **监控 › 通知规则**、**监控 › 通知渠道**、**监控 › 故障自愈**；healthchecks.io 在**系统设置 › 常规** | `routing`、`escalation`、`ack_ttl`、`feishu`、`pushover`、`bark`、`healthchecks`、`agents`、`changes`、`notification_webhook`、`slack` | 飞书、Pushover、Bark、healthchecks.io、通知 Webhook 和 Slack 的密钥，以及自愈规则的 `agent_secrets` |
| `vault` | **密码库 › 设置**（所有者） | `credentials` | `hibp_api_key` |
| `email` | **系统设置 › 邮箱** | `email` | `email_password` |

控制台的表单只列出大多数部署会改的键。分区里的其他键用该分区的 `PATCH` 修改，请求体是分区各键的 [JSON merge patch](https://www.rfc-editor.org/rfc/rfc7386)：

```bash
curl -X PATCH https://status.example.com/api/v1/settings/alerting \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
  -d '{"if_version": 42, "settings": {"feishu": {"monthly_budget": 20000}}}'
```

`GET /api/v1/settings/{section}` 返回 `version`，修改时把它作为 `if_version` 传入。请求里有其他分区的键或密钥时会被拒绝，返回 `400 settings.not_in_section`。规则引擎的令牌不属于任何分区，用 `beacon config rules-token` 或 `POST /api/v1/settings/rules-token` 管理。

- **不接受未知的键。** `PUT /api/v1/settings` 遇到未知字段返回 `400 bad_input`；分区的 `PATCH` 遇到其他分区的键返回 `400 settings.not_in_section`；值无效时返回 `422 settings.invalid`。这些情况都不会修改任何设置。
- **密钥只能写入，不能读取。** 密钥放在请求的 `secrets` 对象里，不放在 `settings` 里，用 `master.key` 加密保存。`GET /api/v1/settings` 和分区的 `GET` 都不返回明文，`configured_secrets` 只说明是否已设置。传入 `""` 清空密钥；省略字段则保留原值。
- **已保存的密钥只发往保存时的服务器。** 地址改为另一台主机或另一个端口，或者关闭 TLS 时，要在同一个请求里重新提交密钥，或者用 `""` 清空；没有提交时返回 `422 settings.invalid`（`the destination changed`）。只改路径不需要重新提交。各地址对应的密钥：

  | 地址 | 密钥 |
  | --- | --- |
  | `victoriametrics.url` | `victoriametrics_password` |
  | `email.host`、`email.port`，以及 `email.security` 改为 `none` | `email_password` |
  | `ssh.recordings_s3.endpoint` | `s3_access_key_id`、`s3_secret_access_key` |
  | `pushover.api` | `pushover_user_key`、`pushover_token` |
  | `feishu.domain` | `feishu_app_id`、`feishu_app_secret` |
  | `agents.url`、`agents.api`、`agents.kind` | 规则的请求头或令牌（[自愈规则](#agent-hooks)） |

时长用 Go 的写法：`30s`、`5m`、`4h`、`720h`。控制台把一天及以上的时长显示成天数（`4320h` 显示为 `180d`，`36h` 显示为 `1d12h`），也可以按天填写。

## 服务 {#the-service}

监听地址和数据库驱动由 `beacon serve` 的启动参数指定（`-data-dir`、`-listen`、`-gateway-listen`、`-ssh-listen`、`-storage`、`-postgres-dsn-file`、`-ha`、`-ha-name`、`-ha-id`；见[命令行](cli.md)）。用空数据库首次启动时，可以用 `BEACON_*` 环境变量写入初始值：`BEACON_PUBLIC_URL`、`BEACON_SSH_PUBLIC_ADDRESS`、`BEACON_VM_URL`、`BEACON_TRUSTED_PROXIES`、`BEACON_LANGUAGE`、`BEACON_TIMEZONE` 和 `BEACON_BUILTIN_PROBE`（中心旁边已经运行着你自己的拨测程序时设为 `off`）。还可以设置 `BEACON_VM_USER`、`BEACON_VM_PASSWORD`、`BEACON_SSH_HOST_KEY` 和 `BEACON_SSH_CA_KEY`（两个一起）、`BEACON_RULES_TOKEN`；除第一个外，都可以在名字后加 `_FILE`，改为填写文件路径。没有设置 `BEACON_LANGUAGE` 和 `BEACON_TIMEZONE` 时，取第一个所有者初始化 Beacon 时浏览器的语言和时区。

**系统设置 › 常规**（分区 `general`）里有 `public_url`、`trusted_proxies`、`language` 和 `timezone`。**系统设置 › 存储**（分区 `storage`）里有下表的两项保留时长；`storage.audit.checkpoint_interval` 用 `PATCH /api/v1/settings/storage` 设置。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `public_url` | URL | — | Beacon 在反向代理后的公开地址，用于它发出的链接（控制台、一次性链接）和 MCP 客户端登录时的 issuer。调用 HTTP 地址或 GitHub 工作流的自愈规则也需要它 |
| `trusted_proxies` | 地址、CIDR 段或 `docker` 的列表 | — | Beacon 前面的反向代理，填 Beacon 看到的地址。设置后 API 才能识别客户端的真实地址。`docker` 指 Beacon 容器自己的网络 |
| `language` | `zh` 或 `en` | 第一个所有者浏览器的语言，否则 `zh` | 卡片、聊天消息和控制台的默认语言 |
| `timezone` | 时区 | 第一个所有者浏览器的时区，否则 `Asia/Shanghai` | 卡片上的时间和通知渠道的适用时段使用的时区；状态页历史按这个时区的零点划分每一天 |
| `storage.audit.checkpoint_interval` | 时长 | `24h` | 每隔多久为操作日志的哈希链生成一个签名检查点。至少 `1m` |
| `storage.audit.retention` | 时长 | `8760h` | 操作日志保留多久（365 天）；清理旧条目后，哈希链仍可校验。至少 `24h` |
| `storage.incident_retention` | 时长 | `4320h` | 告警恢复后，事件结果保留多久（180 天）。完整的告警组最多保留七天 |

## 告警路由 {#rules-and-routing}

告警路由在 `alerting` 分区，控制台里没有表单，用 `PATCH /api/v1/settings/alerting` 设置。

| 密钥字段 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `secrets.rules_token` | 密钥 | 自动生成 | 规则引擎（`vmalert` 或 Prometheus）向 `/api/v2/alerts` 发送告警时使用的 bearer 令牌。用 `beacon config rules-token` 读取，用 `POST /api/v1/settings/rules-token` 轮换。至少 24 个字符 |

告警路由相当于 Alertmanager 的 `route` 和 `inhibit_rules`。新安装自带针对 `ServiceDown`、`ServiceDegraded` 和 `MainlandPathDegraded` 的路由和抑制规则，读取这个分区就能看到。严重告警只抑制 `alertname`、`service`、`machine`、`host` 和 `instance` 都相同的警告。两条告警都同时符合一条规则的源和目标时，互不抑制。`match`、`source` 和 `target` 里的标签值是正则表达式，要匹配整个值。用 `alerts:send` 令牌发来的告警带 `sender` 标签（令牌的名字），和规则引擎的告警分开分组，相当于每个 `group_by` 都包含 `sender`。源告警来自规则引擎，或者和目标告警来自同一个发送方时，才会抑制目标告警。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `routing.group_by` | 标签名列表 | `[alertname, service]` | 按哪些标签把告警归成一组 |
| `routing.group_wait` | 时长 | `30s` | 组内出现第一条告警后，等待多久再发卡片，以便合并后续告警 |
| `routing.group_interval` | 时长 | `2m` | 首次发送后，组里的新情况（如新增告警）最多每隔这么久发送一次 |
| `routing.resolve_timeout` | 时长 | `5m` | 规则引擎停止发送某条告警后，过多久算作恢复 |
| `routing.routes.match` | 标签到正则的映射 | — | 按顺序取第一条匹配的路由，它可以覆盖分组标签和首次等待时长 |
| `routing.routes.group_by` | 标签名列表 | — | 这条路由使用的分组标签，可用来把多个服务合并到一张卡片 |
| `routing.routes.group_wait` | 时长 | `routing.group_wait` | 匹配告警的首次等待时长，`0s` 表示不等待。组内有多个等待时长时，取其中最短的，不计已静默或抑制的告警。只设置这一项时，分组标签不变 |
| `routing.inhibit.source` | 标签到正则的映射 | — | 源告警。它正在触发时，抑制规则生效 |
| `routing.inhibit.target` | 标签到正则的映射 | — | 目标告警。`equal` 列出的标签取值与源告警相同时，目标告警不发通知 |
| `routing.inhibit.equal` | 标签名列表 | — | 源告警和目标告警必须取值相同的标签。两边都没有的标签视为相同：一条规则覆盖多台机器时，要列出 `machine` 或 `instance` |

## 网关 {#the-gateway}

机器用 `beacon enroll` 生成的令牌向网关写入数据，用 `metrics:read` 令牌查询指标（[REST API](api.md#the-gateway)）。下面的键在 `storage` 分区。**系统设置 › 存储**里有 VictoriaMetrics 的地址、用户名和密码；`gateway.exercise_target` 用 `PATCH /api/v1/settings/storage` 设置。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `gateway.public_url` | URL | 空 | 给机器用的地址：拨测节点、推送监控项。留空时用 `public_url`，它也接收机器的请求。对应**系统设置 › 常规**里的**机器上报地址** |
| `gateway.exercise_target` | HTTPS URL | 空 | 演练目标的地址。检测 `public_url` 上内置的 `/drill/healthz` 时，用来收集经过验证的演练响应，中心和拨测节点都要支持。`beacon drill status` 列出已确认收到故障响应的拨测节点 |
| `rule_engine.expected` | 布尔值 | `false` | 收不到 vmalert 的 Watchdog 时，是否视为未就绪。收到第一个 Watchdog 后自动打开。对应**系统设置 › 存储**里的**Watchdog 中断时提醒** |
| `victoriametrics.url` | URL | `http://127.0.0.1:8428` | 存放检测结果的 VictoriaMetrics。网关写入这里，告警卡片从这里读取每个拨测节点的结果。URL 里不要写用户名和密码 |
| `victoriametrics.username`、`secrets.victoriametrics_password` | 文本、密钥 | 无 | VictoriaMetrics 启用 HTTP 认证时，Beacon 查询和网关读写都使用这组 basic auth |

## Beacon 自身的拨测节点 {#beacons-own-probe-location}

Beacon 可以从自己的服务器检测监控项，这个拨测节点的 id 是 `beacon`，拨测程序在 Beacon 的进程里运行（[拨测节点](../self-hosting/probes.md#beacons-own-location)）。它需要网关（`-gateway-listen`）。开启后，这个拨测节点出现在目录里，但不会随文件保存、导出或导入，也不需要令牌。下面每个键都在**监控 › 拨测节点**里 `beacon` 的表单中（分区 `probe`）。关闭后，用这一页 **…** 菜单里的 **Beacon 自身检测**打开表单。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `builtin_probe.enabled` | 布尔 | 新安装为 `true`，除非首次启动时设了 `BEACON_BUILTIN_PROBE=off`；从旧版本升级的为 `false` | Beacon 是否从自己的服务器检测。中心的主机上已经运行着拨测程序时，请关闭它。有监控项指定拨测节点 `beacon` 时不能关闭；已保存的拨测节点占用了这个 id 时不能开启 |
| `builtin_probe.name` | 文本 | `Beacon` | 拨测节点的公开名称，显示在状态页和卡片上。写地点和网络，不写服务商。一行，最多 80 个字符 |
| `builtin_probe.region` | `overseas` 或 `mainland` | `overseas` | 拨测节点所在的地区。中心在中国大陆时填 `mainland` |

## SSH {#the-ssh-channel}

Beacon 首次启动时为堡垒机生成 Ed25519 主机密钥和 CA 密钥，加密保存在数据库里（[管理机器](../guide/machines.md)）。`beacon serve` 带上 `-ssh-listen off` 时不开启 SSH 服务。下面每个键都在**堡垒机 › SSH 访问**（分区 `ssh`）里。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `ssh.public_address` | host:port | — | SSH 服务的对外地址，写入 Beacon 生成的 ssh 配置 |
| `ssh.source_addresses` | CIDR 段列表 | — | 设置后，Beacon 签发的证书只能从这些地址使用（NAT 后的机器还允许回环地址）。网关之后的机器，证书不限制来源地址；网关自己的证书仍然限制 |
| `ssh.keep` | 时长 | `4320h`（180 天） | 会话及其录像、命令记录、文件传输和作业执行历史保留多久。至少 `24h` |
| `ssh.connectivity_check` | 字符串 | `5m` | 每隔多久自动检查一次每台机器的 SSH，与**检测 SSH** 相同：`5m`、`15m`、`1h`，或 `off`（只在有人手动检查时执行）。每次检查在 sshd 日志里是一次证书登录 |
| `ssh.connectivity_accounts` | `default` 或 `all` | `default` | 自动检查用每台机器的默认账号登录，还是用它的每个账号。每个账号分别保存结果和历史 |
| `ssh.recordings` | `dir` 或 `s3` | `dir` | 会话录像保存在哪里：数据目录下的录像目录，或 S3 兼容的存储桶（用 `ssh.recordings_s3` 指定） |
| `ssh.recordings_s3.endpoint` | URL | — | 存储桶的地址，例如 `https://s3.example.com`；内网 MinIO 用 `http://10.0.0.5:9000`。只支持路径风格的地址 |
| `ssh.recordings_s3.region` | 字符串 | `us-east-1` | 签名使用的区域 |
| `ssh.recordings_s3.bucket` | 字符串 | — | 存储桶名称 |
| `secrets.s3_access_key_id`、`secrets.s3_secret_access_key` | 密钥 | 用 `s3` 时必填 | `ssh.recordings: s3` 使用的 Access Key ID 和 Secret Access Key |

## 其他常规设置 {#links-pages-and-branding}

下面的键在 `general` 分区。**系统设置 › 常规**里有 `pages.link_ttl` 和 `branding`；`links` 和 `oauth` 用 `PATCH /api/v1/settings/general` 设置。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `links.grafana_service` | URL 模板 | — | 告警卡片上的面板链接，`{service}` 会替换成服务名。规则引擎的告警带有 `dashboard` 注解时，以注解为准 |
| `links.runbook` | URL 模板 | — | 处理手册链接，`{alertname}` 会替换成告警名。规则引擎的告警带有 `runbook` 注解时，以注解为准 |
| `pages.link_ttl` | 时长 | `720h`（30 天） | 控制台页面（告警时间线、会话回放）签名链接的有效期。介于 `1h` 与 366 天之间 |
| `branding.title` | 字符串 | `Beacon` | 没有状态页时，`/` 首页显示的名称。一行，最多 80 个字符 |
| `branding.powered_by` | 布尔 | `true` | 设为 `false` 时，公开页面的页脚不显示 "Powered by Beacon, open source" |
| `oauth.client_id_documents` | 布尔 | `true` | 是否接受以元数据文档地址作为 `client_id` 的 MCP 客户端（例如 Claude Code 和 Codex）。Beacon 不能访问互联网时设为 `false`，客户端会改为自行注册 |

## 登录 {#signing-in}

成员登录控制台的规则（[两步验证](../guide/people.md#two-factor-sign-in)）。新密码至少 10 个字符，不能是用户名，也不能是最常见的密码；密码要求不能修改。下面每个键都在**系统设置 › 安全**（分区 `security`）里。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `security.require_two_factor` | 布尔 | `false` | 要求每个成员登录时都做两步验证：身份验证器应用、通行密钥、安全密钥或邮箱验证码。没有设置的成员下次登录时必须先设置身份验证器应用。开启期间不能移除最后一种验证方式。已经登录的会话不受影响 |
| `security.session_lifetime` | 时长 | `12h` | 登录控制台一次的有效期。介于 `1h` 与 30 天（`720h`）之间 |
| `security.recent_sign_in` | 时长 | `10m` | 登录或再次输入密码后，多长时间内修改自己的登录方式和凭据时不用再输入密码：添加或移除通行密钥和安全密钥、开启或关闭邮箱验证码、更换邮箱地址、连接浏览器扩展、创建连接令牌、获取 kubectl 凭据。介于 `1m` 与 `12h` 之间。密码库不使用这项设置（[安全](../guide/vault.md#security)） |

## 邮件 {#email}

Beacon 发送的邮件（[邮件](../guide/people.md#email)）：所有者选择用邮件发送的邀请链接和重设密码链接、确认成员邮箱地址的链接，以及安全通知。下面每个键都在**系统设置 › 邮箱**（分区 `email`）里。**发送测试邮件**会给你自己的地址发一封。没有设置 `email.host` 时 Beacon 不发邮件。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `email.host` | 主机名或地址 | — | 邮件服务器，例如 `smtp.example.com`，不带端口。还要设置 `email.from` 和 `public_url`，邮件里的链接指向 `public_url` |
| `email.port` | 整数 | `587` | 端口。STARTTLS 用 587，TLS 用 465 |
| `email.security` | `starttls`、`tls` 或 `none` | `starttls` | 连接的加密方式。`starttls` 使用 STARTTLS，服务器不支持时不发送；`tls` 从建立连接起就使用 TLS；`none` 不加密，只用于同一主机或同一网络里的中继 |
| `email.username`、`secrets.email_password` | 字符串、密钥 | — | 登录邮件服务器的用户名和密码（SMTP `AUTH PLAIN`）。只在连接使用 TLS 或服务器就在本机时发送。用户名最多 256 个字符 |
| `email.from` | 地址 | — | 发件地址，例如 `beacon@example.com`，不带名字 |
| `email.from_name` | 字符串 | `branding.title` | 发件人名字 |

待发送的邮件用主密钥加密，保存在数据库的队列里，最多 500 封。发送失败的一分钟后重试，间隔逐渐加长，最长一小时；一天后放弃，操作日志记为 `mail_give_up`。**系统设置 › 邮箱**显示等待发送的邮件数，以及最近一次失败出在哪一步。

## 密码库 {#vault}

单中心部署始终启用[密码库](../guide/vault.md)，内容用 `<data-dir>/master.key` 加密。所有者在**密码库 › 设置**（分区 `vault`）里修改下面的键。

| 配置项 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `credentials.allowed_hosts` | 字符串列表 | — | API 凭据的请求可以发往哪些主机，写完整主机名；端点带端口时，端口也要写上。留空时可以发往任何公网主机，但不能发往回环、私有或链路本地地址 |
| `secrets.hibp_api_key` | 密钥 | — | Have I Been Pwned 的 API 密钥，密码库的数据泄露报告要用。没有设置时不提供这份报告 |
| `credentials.exposed_password_check` | 布尔 | `false` | 密码库的报告是否查询 Have I Been Pwned，检查密码是否出现在已知的泄露事件中。查询时每个密码只发送其 SHA-1 的前五位十六进制数字。关闭时不访问外部服务 |
| `credentials.admins` | 字符串列表 | `[]` | 所有者之外的密码库管理员，相当于 Bitwarden 的管理员角色。填用户名，或 `group:组名`。管理员管理所有集合、导出整个组织的数据；密码库设置仍然只有所有者能改（[共享条目](../guide/vault.md#sharing)） |
| `credentials.two_factor_directory_check` | 布尔 | `false` | 密码库的报告是否读取 [2fa.directory](https://2fa.directory) 的名单（支持验证器应用的网站），找出没有开启两步验证的登录条目。名单每天最多下载一次，每次下载整份；密码库里的内容不会发送出去 |
| `credentials.attachment_max_mib` | 整数 | `0`（100） | 条目上单个附件的大小上限，单位 MiB，1 到 4096 |
| `credentials.attachment_vault_max_mib` | 整数 | `0` | 一个密码库全部附件的大小上限，单位 MiB。每个人的个人密码库（包括其 Send 的文件）单独计算，共享集合合在一起计算。最多 1048576。`0` 表示只受磁盘限制 |
| `credentials.send_file_max_mib` | 整数 | `0`（100） | Send 单个文件的大小上限，单位 MiB，1 到 4096 |

## 飞书 {#feishu}

自建应用（卡片、按钮回调、飞书加急）和群机器人的设置（[配置飞书应用](../integrations/feishu.md)）。它们在 `alerting` 分区。**监控 › 通知渠道**里有域名、告警群 ID、应用的 ID 和密钥，以及群机器人的 Webhook URL 和签名密钥；接收人（`feishu.on_call`）在**监控 › 通知规则**里。`feishu.callback`、`feishu.monthly_budget`、`feishu.webhook_keyword` 以及回调的 Verification Token 和 Encrypt Key 用 `PATCH /api/v1/settings/alerting` 设置。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `secrets.feishu_app_id`、`secrets.feishu_app_secret` | 密钥 | — | 应用的 App ID 和 App Secret。与 `feishu.chat_id` 都设置后，应用才启用 |
| `feishu.domain` | `feishu` 或 `lark` | `feishu` | 使用 open.feishu.cn 或 open.larksuite.com |
| `feishu.callback` | `websocket` 或 `http` | `websocket` | 按钮回调的接收方式：飞书长连接，或 POST 到 `/hooks/feishu` |
| `secrets.feishu_verification_token`、`secrets.feishu_encrypt_key` | 密钥 | — | Verification Token 和 Encrypt Key；`feishu.callback` 为 `http` 时两项必填 |
| `feishu.chat_id` | 字符串 | 配置了应用时必填 | 接收告警卡片的群 |
| `feishu.on_call` | 列表 | 配置了应用时必填 | 接收人。只有他们能在聊天里处理告警，包括飞书卡片，以及开启了聊天内操作的 Telegram 和 Slack 渠道上的按钮（[在聊天里处理告警](../guide/monitoring.md#chat-actions)）；飞书加急也发给他们。每人要填姓名和下面三种 id 中的至少一种；使用飞书应用时，至少一人要有 open id |
| `feishu.on_call.open_id` | 字符串 | — | 接收人在飞书应用里的 `ou_…` id |
| `feishu.on_call.telegram_id` | 字符串 | — | 接收人的 Telegram 用户 id，一串数字 |
| `feishu.on_call.slack_id` | 字符串 | — | 接收人的 Slack 成员 id（`U…` 或 `W…`） |
| `feishu.on_call.name` | 字符串 | — | 姓名，显示在卡片上 |
| `feishu.monthly_budget` | 整数 | `10000` | 应用每月可用的 API 调用次数，默认值是飞书免费版的额度。至少 100 |
| `secrets.feishu_webhook_url`、`secrets.feishu_webhook_secret` | 密钥 | — | 群机器人的 Webhook 地址和可选的签名密钥 |
| `feishu.webhook_keyword` | 字符串 | `Beacon` | 机器人的安全设置使用关键词时，填这个关键词 |

## 通知 Webhook {#notification-webhook}

把触发和恢复通知发送到[你运行的接收端](../integrations/notification-webhook.md)。两项密钥都设置后才启用。它们在 `alerting` 分区，控制台里没有表单；新的接收端请直接添加[通知渠道](../guide/monitoring.md#channels)。从没有通知渠道的版本升级时，Beacon 会用同样的地址和密钥创建一个 `webhook` 类型的通知渠道；在**通知渠道**里对它点**清除旧设置**后，改由它发送。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `secrets.notification_webhook_url` | 密钥 | — | 接收端的 HTTP 或 HTTPS 绝对地址，不含用户信息和片段 |
| `secrets.notification_webhook_secret` | 密钥 | — | 用于给每次请求签名的共享密钥 |

## Slack

密钥在 `alerting` 分区，控制台里没有表单；新的 Slack 目的地请直接添加通知渠道。升级时创建的 `slack` 类型通知渠道，在这项设置清除后才开始发送。接收人在 Slack 和 Telegram 里点的按钮在通知渠道上设置：渠道的 `actions`，以及密钥 `bot_token` 和 `app_token`（[在聊天里处理告警](../guide/monitoring.md#chat-actions)）。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `secrets.slack_webhook_url` | 密钥 | — | Slack 应用的[传入 Webhook URL](../integrations/slack.md) |

## Pushover、Bark、healthchecks.io {#pushover-bark-and-healthchecksio}

下面的键在 `alerting` 分区。Pushover 和 Bark 在**监控 › 通知渠道**里设置，healthchecks.io 在**系统设置 › 常规**里设置，`pushover.api` 用 `PATCH /api/v1/settings/alerting` 设置。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `secrets.pushover_user_key`、`secrets.pushover_token` | 密钥 | — | Pushover 的 User Key 和应用 Token |
| `pushover.retry` | 时长 | `60s` | 紧急通知在有人确认前，每隔多久重复一次。至少 `30s` |
| `pushover.expire` | 时长 | `3h` | 重复多久后停止。最多 `3h` |
| `pushover.api` | URL | `https://api.pushover.net` | Pushover 的 API 地址，使用代理或测试时修改 |
| `secrets.bark_url` | 密钥 | — | Bark 推送地址，向 iOS 发送会响铃的紧急通知：`https://api.day.app/<key>`，或自建服务的地址 |
| `secrets.healthchecks_bridge_url` | 密钥 | — | 告警链路和已配置的飞书应用正常时，每分钟 ping 一次这个地址，否则 ping `/fail`。通知是否收到需要另外核对 |

在 Beacon 中认领或静默告警，或者告警恢复时，Beacon 会请求 Pushover 停止重复对应的[紧急通知](https://pushover.net/api/receipts#cancel)。提交失败时一分钟后重试，直到该通知到期（没有记录到期时间的旧通知按三小时计）。无法确认渠道的旧通知显示为未确认。在手机上确认，也会停止这条通知的重复提醒。

## 升级通知 {#escalation-and-acknowledgements}

各级别的告警怎样通知人。时长设为零表示关闭这一步。设置在 `alerting` 分区：**监控 › 通知规则**里有 `ack_ttl` 和 `escalation.critical`（渠道 `app`、`webhook` 或 `none`，以及飞书加急、Pushover 和 Bark 的延时）。其他级别，以及 `notification_webhook` 和 `slack` 渠道，用 `PATCH /api/v1/settings/alerting` 设置。

没有设置 `escalation` 时，按以下顺序使用第一个已配置的渠道。

1. 飞书应用。
2. 飞书群机器人。
3. 通知 Webhook。
4. Slack。
5. `none`。不发通知，告警只显示在控制台、API 和 MCP 里。

这时，配置了飞书应用的，critical 告警 10 分钟后发飞书加急；配置了 Pushover 的，15 分钟后发送 Pushover 手机通知。只配置了 Pushover 时，critical 告警一触发就通过它发送。info 告警在飞书应用和群机器人都配置时，发到群机器人。

`channel: none` 时，只有单独配置的手机通知（Pushover 或 Bark）会发送。告警可能通知不到人时，**概览**会提示；告警的时间线记录每条通知是被接受还是失败。演练时，请在接收设备上确认收到了通知。

设置 `public_url` 后，通知里的链接指向控制台里的同一个事件，打开时需要登录。Beacon 自动选择 Pushover 作为唯一渠道时，首次提交失败会在一分钟后重试。飞书群消息发送失败时，只要告警仍在触发且没有人认领，一分钟后重试；严重告警的消息被拒绝或 10 秒内没有发出时，立即发送手机通知。其他手机通知仍按原定时间发送。

请填写通知服务商的最终地址，Beacon 把重定向当作提交失败。飞书群机器人要返回表示成功的 `code` 或旧字段 `StatusCode`，Bark 要返回带有 `code: 200` 的 JSON。这些响应只表示服务商已接受通知。

| 键 | 默认值 | 含义 |
| --- | --- | --- |
| `escalation.critical.channel` | 已配置渠道中最优先的一个 | `app`（飞书卡片）、`webhook`（飞书群机器人）、`notification_webhook`（带签名的通知）、`slack` 或 `none`（告警首次触发时不发通知） |
| `escalation.critical.buzz` | 配置了应用时 `10m`，否则关闭 | 过多久对接收人发飞书加急 |
| `escalation.critical.pushover` | 配置了 Pushover 时 `15m`，否则关闭 | 过多久发送 Pushover 紧急手机通知 |
| `escalation.critical.bark` | 关闭 | 过多久发送 Bark 手机通知 |
| `escalation.warning.channel` | 已配置渠道中最优先的一个 | 同 `escalation.critical.channel` |
| `escalation.warning.buzz` | 关闭 | 同 `escalation.critical.buzz` |
| `escalation.warning.pushover` | 关闭 | 同 `escalation.critical.pushover` |
| `escalation.warning.bark` | 关闭 | 同 `escalation.critical.bark` |
| `escalation.info.channel` | 已配置渠道中最优先的一个；飞书应用和群机器人都配置时用群机器人 | 同 `escalation.critical.channel` |
| `escalation.info.buzz` | 关闭 | 同 `escalation.critical.buzz` |
| `escalation.info.pushover` | 关闭 | 同 `escalation.critical.pushover` |
| `escalation.info.bark` | 关闭 | 同 `escalation.critical.bark` |
| `ack_ttl` | `4h` | 认领多久后到期。到期时告警仍在触发，就再次通知渠道和接收人，并重新开始升级。至少 `10m` |

## 自愈规则 {#agent-hooks}

新的告警组首次发通知时，除了通知人，Beacon 还按自愈规则处理（[故障自愈](../guide/on-call.md)）。规则有三种类型：`kind: job`（在机器上执行保存的作业）、`kind: webhook`（向 Agent 或其他程序发送签名的 JSON POST，见 [Webhook](../integrations/webhooks.md)）、`kind: github`（触发 GitHub 工作流）。

在**监控 › 故障自愈**里点**添加规则**，填写下表中的字段。签名密钥（`github` 类型是令牌）只能设置或替换，不能读取。**生成**会填入 43 个随机字符，只显示一次，请写进接收端的密钥文件。每条单独保存，立即生效。`webhook` 和 `github` 类型的规则保存后可以点**发送测试**（见[测试回调](#try-a-hook)）。

添加或修改 `job` 类型的规则，需要用户登录控制台，有 `accounts:write` 和 `machines:ssh` 权限，并选用自己保存的作业。启用、停用和删除需要 `accounts:write`。

通过 API 设置时，列表是 `alerting` 分区的 `agents`，密钥是同一个 `PATCH` 里的 `secrets.agent_secrets`。两者要一起提交：没有密钥也没有请求头的 `webhook`，以及没有令牌的 `github`，都会被拒绝。合并补丁会替换整个 `agents` 列表，所以要先读出这个分区，加上新的一条，再连同读到的版本号整个发回去：

```bash
curl -sS https://status.example.com/api/v1/settings/alerting -H "Authorization: Bearer $BEACON_TOKEN" |
  jq --arg secret "$HOOK_SECRET" '{if_version: .version,
      settings: {agents: ((.settings.agents // []) + [{name: "oncall", kind: "webhook", url: "https://agent.example.com/beacon"}])},
      secrets: {agent_secrets: {oncall: {secret: $secret}}}}' |
  curl -sS -X PATCH https://status.example.com/api/v1/settings/alerting -H "Authorization: Bearer $BEACON_TOKEN" \
    -H 'Content-Type: application/json' -d @-
```

`agent_secrets` 按名字逐条合并：没有写的规则保留原来的密钥，没有写的字段保留原值，`""` 清除一个值。规则的 `url` 或 `api` 改为另一台主机或另一个端口、关闭 TLS，或者 `kind` 在这两种之间改变时，要在同一个请求里重新提交它的请求头（`webhook`）或令牌（`github`）。只改路径不需要重新提交；规则仍是 `webhook` 时，签名密钥保持不变。为 `agents` 里没有的规则提交密钥会被拒绝（`422 settings.invalid`）。`PUT /api/v1/settings` 对 `agent_secrets` 的处理相同。

`webhook` 和 `github` 类型的规则需要 `public_url`。从 `agents` 里删掉一条，它的密钥也随之删除。分区里的 `configured_agent_secrets` 和完整设置里的 `configured_secrets.agent_secrets` 说明哪些规则设置了密钥或请求头。

| 键 | 类型 | 含义 |
| --- | --- | --- |
| `agents.name` | 全部 | 规则名称，最多 150 个字符 |
| `agents.id` | 全部 | 规则的标识，用在 `agent_secrets`、API 路径和载荷的 `hook` 里：小写字母、数字、点、连字符和下划线，最多 63 个字符，以字母或数字开头。不填时，名称符合要求就用名称，否则由 Beacon 生成。`agent_secrets` 和 API 路径也可以用名称 |
| `agents.kind` | 全部 | `job`、`webhook` 或 `github` |
| `agents.enabled` | 全部 | `false` 停用规则。默认 `true` |
| `agents.severities` | 全部 | 适用哪些级别的告警。默认 `[critical]` |
| `agents.service` | 全部 | 匹配整个 `service` 标签的正则表达式；留空匹配任何服务 |
| `agents.job` | job | 保存的作业的 ID，由 `GET /api/v1/job-schedules` 返回 |
| `agents.machines` | job | `job`（默认）是作业自带的机器，`alert` 是告警对应的机器 |
| `agents.external` | job | `true` 时，用 `alerts:send` 令牌发来的告警也会执行作业，机器、服务和严重级别由持有令牌的一方决定。默认 `false`，只处理 Beacon 的监控项和规则产生的告警 |
| `agents.saved_by` | job | `user:NAME`，最后保存这条规则的人，作业用这个人的权限执行。由 Beacon 设置，提交的值会被忽略 |
| `agents.resolved` | webhook、github | 告警组恢复时是否也调用 |
| `agents.resolved_after` | webhook、github | 恢复后等待多久再调用，让 Agent 上一次运行先写完收尾备注。默认 `1m`，最多 `5m`；`0` 表示立即发送 |
| `agents.reporter` | webhook、github | 可选。由谁上报执行情况：`token:NAME` 或 `agent:NAME`，对之后的通知生效。它的凭据需要 `alerts:report` |
| `agents.url` | webhook | 接收 JSON 载荷的地址，用 POST 发送 |
| `secrets.agent_secrets.<id>.secret` | webhook、github | `webhook` 类型是 HMAC-SHA256 签名密钥（至少 24 个字符），签名放在 `X-Beacon-Signature`；`github` 类型是可以触发该 workflow 的令牌 |
| `secrets.agent_secrets.<id>.headers` | webhook | 可选。每次调用附带的 `Name: value` 请求头；设置了自定义请求头时可以不设 `secret` |
| `agents.repository` | github | 仓库，`owner/name` |
| `agents.workflow` | github | workflow 的文件名（如 `oncall.yml`）或 id |
| `agents.ref` | github | 默认 `main` |
| `agents.api` | github | 默认 `https://api.github.com`；GitHub Enterprise 填自己的地址 |

除 `id`、`api` 和 `saved_by` 外，上表的键都可以在控制台的表单里设置。表单可以替换已有的请求头；首次添加请求头和设置 `api` 要通过 API。表单里没有的键，保存时保持不变。

### 测试回调 {#try-a-hook}

在已保存的 `webhook` 或 `github` 规则上点**发送测试**，或以所有者身份调用 `POST /api/v1/agent-hooks/{name}/test`，会立即发出一次调用并返回结果（`ok`、接收端的 HTTP `status`、`error`）。测试不会重试，操作日志记为 `agent_hook_test`。

- `webhook` 类型收到一次签名的 POST，`event` 为 `test`（`X-Beacon-Event: test`），`alert.id` 为 `test`，没有对应的告警。接收端应返回 2xx，不启动 Agent。`beacon-oncall` 返回 `200 test received`，不运行任何程序；旧版返回 `400 unknown event`，表示签名校验已经通过。返回 `401` 说明两边的密钥不一致。
- `github` 类型用它的令牌读取 workflow（`GET /repos/{owner}/{name}/actions/workflows/{workflow}`），不会启动运行。

第一次演练前，用 [`beacon-oncall check -hook NAME`](../self-hosting/install.md#prepare-a-first-wake-on-the-centre) 从接收端检查同一条规则。

## 变更事件 {#change-events}

下面的键在 `alerting` 分区，用 `PATCH /api/v1/settings/alerting` 设置。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `changes.keep` | 时长 | `720h`（30 天） | 发送到网关的变更事件（部署、Flux 调和）保留多久。至少 `24h` |
