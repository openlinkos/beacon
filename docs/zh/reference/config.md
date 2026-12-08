---
sourceHash: sha256-b4c568ca
---

# 系统设置

保存在 Beacon 数据库中的每一个运行参数和密钥字段。Beacon 不使用本地 `config.yaml` 文件：`beacon serve` 打开数据目录（`-data-dir`，默认 `/var/lib/beacon`），生成或加载 `<data-dir>/master.key`，并从数据库中读取全部运行设置和 AES-256-GCM 加密密钥。

设置在控制台的**设置**页面（`/workspace/settings`）在线修改，也可以用 `GET` 与 `PATCH /api/v1/settings/{section}` 逐个分区修改，或用 `GET` 与 `PUT /api/v1/settings` 一次改全部（见[配置](../self-hosting/configuration.md)）。两者都需要所有者，或带 `accounts:write` 和 `config:write` 的独立凭据；受委托的 Agent 既不能读也不能改。每次更新都会校验全部字段、写入审计记录、回显到告警群，并热重载到运行中的服务，无需重启。带上 `if_version` 时，如果别人先改了，更新会被拒绝，返回 `409 settings.conflict`。

| 分区 | 控制台 | 键 | 密钥 |
| --- | --- | --- | --- |
| `general` | **设置 › 常规** | `public_url`、`trusted_proxies`、`language`、`timezone`、`branding`、`links`、`pages`、`oauth` | — |
| `security` | **设置 › 安全** | `security` | — |
| `ssh` | **设置 › SSH 通道** | `ssh` | `s3_access_key_id`、`s3_secret_access_key` |
| `storage` | **设置 › 存储** | `storage`、`victoriametrics`、`gateway` | `victoriametrics_password` |
| `probe` | **设置 › 从 Beacon 自身检查** | `builtin_probe` | — |
| `alerting` | **设置 › 告警** | `routing`、`escalation`、`ack_ttl`、`feishu`、`pushover`、`bark`、`healthchecks`、`agents`、`changes`、`notification_webhook`、`slack` | 飞书、Pushover、Bark、healthchecks.io、通知 Webhook 和 Slack 的密钥，以及 hook 的 `agent_secrets` |
| `vault` | **密码库 › 工具**里的**密码库设置**（所有者） | `credentials` | `hibp_api_key` |
| `email` | **设置 › 邮箱** | `email` | `email_password` |

控制台里每个分区的表单只列出大多数部署会改的键，下面各节写明是哪些。分区里的其他键用该分区的 `PATCH` 设置，请求体是分区键的 [JSON merge patch](https://www.rfc-editor.org/rfc/rfc7386)：

```bash
curl -X PATCH https://status.example.com/api/v1/settings/alerting \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
  -d '{"if_version": 42, "settings": {"feishu": {"monthly_budget": 20000}}}'
```

`GET /api/v1/settings/{section}` 返回要作为 `if_version` 传入的 `version`。别的分区的键或密钥会被拒绝，返回 `400 settings.not_in_section`。只有一项密钥不属于任何分区：规则引擎的令牌（`beacon config rules-token`，或 `POST /api/v1/settings/rules-token`）。hook 的密钥（`agent_secrets`）属于 `alerting` 分区（见 [Agent hook](#agent-hooks)）。

两条规则贯穿整个设置契约：

- **不接受未知键。** `PUT /api/v1/settings` 遇到未知字段返回 `400 bad_input`；分区的 `PATCH` 遇到别的分区的键返回 `400 settings.not_in_section`。无效的值，比如解析不了的时长或正则表达式，返回 `422 settings.invalid`。都不做任何修改。
- **密钥只写不读。** 密钥字段放在 `secrets` 更新对象中（不放在 `settings` 里），由 `master.key` 静态加密保存，`GET /api/v1/settings` 和分区的 `GET` 永远不返回明文（仅在 `configured_secrets` 中返回布尔状态）。传入 `""` 清空密钥；省略字段则保留已保存的密钥。

时长按 Go 的写法：`30s`、`5m`、`4h`、`720h`。控制台的**设置**页把一天及以上的时长按天显示（`4320h` 显示为 `180d`，`36h` 显示为 `1d12h`），也接受按天填写（`180d`、`1d12h`），提交时换算成小时。

## 服务 {#the-service}

进程监听地址与数据库驱动通过 `beacon serve` 启动参数指定（`-data-dir`、`-listen`、`-gateway-listen`、`-ssh-listen`、`-storage`、`-postgres-dsn-file`、`-ha`、`-ha-name`、`-ha-id`；见[命令行](cli.md)）。空数据库首次启动时，可选的 `BEACON_*` 环境变量（`BEACON_PUBLIC_URL`、`BEACON_SSH_PUBLIC_ADDRESS`、`BEACON_VM_URL`、`BEACON_TRUSTED_PROXIES`、`BEACON_LANGUAGE`、`BEACON_TIMEZONE`、`BEACON_BUILTIN_PROBE`：部署自带的检测程序在中心旁边运行时设为 `off`，参考部署和试用部署都是这样）用于写入初始值。没有给出 `BEACON_LANGUAGE` 和 `BEACON_TIMEZONE` 时，由第一个所有者用一次性链接初始化 Beacon 时所用的浏览器给出；浏览器两样都没给，或有人先改过，就用 Beacon 自己的默认值。

**设置 › 常规**（分区 `general`）里有 `public_url`、`trusted_proxies`、`language` 和 `timezone`。**设置 › 存储**（分区 `storage`）里有两项保留时长；`storage.audit.checkpoint_interval` 用 `PATCH /api/v1/settings/storage` 设置。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `public_url` | URL | — | Beacon 在反向代理后的公开地址：发出的链接（控制台、一次性链接）和 MCP 客户端登录用的 issuer。Agent 唤醒钩子也需要它 |
| `trusted_proxies` | 地址或 CIDR 段列表 | — | 前面的反向代理（服务眼中的地址），让 API 看到真实客户端地址 |
| `language` | `zh` 或 `en` | 第一个所有者浏览器的语言，否则 `zh` | 卡片、聊天消息和控制台的默认语言 |
| `timezone` | 时区 | 第一个所有者浏览器的时区，否则 `Asia/Shanghai` | 卡片上的时间；状态页历史的每一天从这里的午夜开始 |
| `storage.audit.checkpoint_interval` | 时长 | `24h` | 审计日志的哈希链多久生成一个签名检查点 |
| `storage.audit.retention` | 时长 | `8760h` | 审计记录保留多久（365 天）；剪除旧记录后链仍可校验 |
| `storage.incident_retention` | 时长 | `4320h` | 内部故障摘要从恢复起保留多久（180 天）。详细告警组保留最多七天 |

## 规则与路由 {#rules-and-routing}

规则引擎的令牌不属于任何分区；路由在 `alerting` 分区，控制台的表单里没有，用 `PATCH /api/v1/settings/alerting` 设置。

| 密钥字段 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `secrets.rules_token` | 密钥 | 自动生成 | 规则引擎（`vmalert` 或 Prometheus）向 `/api/v2/alerts` 发送告警时使用的 bearer 令牌。可用 `beacon config rules-token` 读取，或通过 `POST /api/v1/settings/rules-token` 轮换。至少 24 个字符 |

路由做的是 Alertmanager 的 `route` 和 `inhibit_rules` 的事。`match`、`source` 和 `target` 里的标签值是匹配整个值的正则表达式。`alerts:send` 令牌发来的告警带 `sender`（令牌的名字），和规则引擎的告警分开分组，就像每个 `group_by` 都列了 `sender`。源告警只有是规则引擎的，或者和目标来自同一个发送方时，才会抑制目标。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `routing.group_by` | 标签名列表 | `[alertname, service]` | 告警组共享的标签 |
| `routing.group_wait` | 时长 | `30s` | 一组的第一条告警之后，先等更多告警再发卡片 |
| `routing.group_interval` | 时长 | `2m` | 之后至多按这个频率更新卡片 |
| `routing.resolve_timeout` | 时长 | `5m` | 规则引擎不再发送的告警在这之后转为恢复 |
| `routing.routes.match` | 标签到正则的映射 | — | 第一个匹配的路由可以覆盖分组与首次等待时长 |
| `routing.routes.group_by` | 标签名列表 | — | 该路由自己的分组，多个服务合一张卡 |
| `routing.routes.group_wait` | 时长 | `routing.group_wait` | 匹配告警的首次等待时长。`0s` 表示在路由器下一次运行时发送。只设置等待时长会沿用已有分组键。按组内已触发且未被静默或抑制的告警取最短等待时长 |
| `routing.inhibit.source` | 标签到正则的映射 | — | 源告警触发期间 |
| `routing.inhibit.target` | 标签到正则的映射 | — | `equal` 标签取值相同的目标告警被静默 |
| `routing.inhibit.equal` | 标签名列表 | — | 必须取值相同的标签 |

## 网关 {#the-gateway}

机器的门（[REST API](api.md#the-gateway)）：

- 检测点和主机用 `beacon enroll` 发的令牌写入，并拉取检测任务；
- 任务推心跳；
- 规则引擎发告警，部署和 Flux 发变更事件；
- `metrics:read` 令牌读取。

这些键在 `storage` 分区。**设置 › 存储**里有 VictoriaMetrics 的地址、用户名和密码；`gateway.exercise_target` 用 `PATCH /api/v1/settings/storage` 设置。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `gateway.exercise_target` | HTTPS URL | 空 | 当检测点被分配了 `public_url` 上的内置 `/drill/healthz` 目标时，收集经过验证的演练响应。中心和检测点都需要支持此协议。`beacon drill status` 列出已核实收到主动故障响应的检测点 |
| `victoriametrics.url` | URL | `http://127.0.0.1:8428` | 检测结果所在处：网关写入，卡片从这里取每个检测点的结果。URL 里不放凭据 |
| `victoriametrics.username`、`secrets.victoriametrics_password` | 文本、密钥 | 无 | VictoriaMetrics 启用 HTTP 认证时，Beacon 在每次查询和网关读写中附带的 basic auth |

## Beacon 自身的检测点 {#beacons-own-probe-location}

Beacon 以自己的服务器作为一个独立的检测点 `beacon` 来检查监控项，检测程序的代码就在它自己的进程里运行（[检测点](../self-hosting/probes.md#beacons-own-location)）。它需要网关（`-gateway-listen`）。开启期间这个检测点在目录里，但不随文件存储、导出或导入，也不用令牌。**设置 › 从 Beacon 自身检查**（分区 `probe`）里有下面每个键。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `builtin_probe.enabled` | 布尔 | 新安装为 `true`，除非由 `BEACON_BUILTIN_PROBE=off` 写入；在它之前的安装为 `false` | Beacon 是否从自身检查。如果中心的主机上已经有检测程序作为独立的检测点在运行，就关掉它。有监控项点名检测点 `beacon` 时不能关闭；有已存储的检测点用了这个 id 时不能开启 |
| `builtin_probe.name` | 文本 | `Beacon` | 这个检测点的公开名称，状态页和卡片上这样显示：写地点和网络，不写服务商。一行，最多 80 个字符 |
| `builtin_probe.region` | `overseas` 或 `mainland` | `overseas` | 这个检测点的地区：中心在中国大陆时填 `mainland` |

## SSH 通道 {#the-ssh-channel}

Beacon 首次启动时自动在数据库中生成并加密保存独立的 Ed25519 主机密钥与 CA 密钥（[给 Agent 一台机器](../guide/machines.md)）；为 `beacon serve` 传入 `-ssh-listen off` 可关闭监听。下面每个键都在**设置 › SSH 通道**（分区 `ssh`）里。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `ssh.public_address` | host:port | — | 外部连接通道的地址，用于 Beacon 生成的 ssh 配置 |
| `ssh.source_addresses` | CIDR 段列表 | — | 设置后，证书只从这些地址可用（NAT 后面的机器还加上回环地址）。经网关的机器看到 Beacon 的连接来自网关在它自己网络中的地址，所以它的证书不带来源地址；网关自己的证书仍然带 |
| `ssh.keep` | 时长 | `4320h`（180 天） | 会话及其录像保留多久。至少 `24h` |
| `ssh.connectivity_check` | 字符串 | `5m` | Beacon 自己多久检查一次每台机器的 SSH，和**检测 SSH** 一样：`5m`、`15m`、`1h`，或 `off`（只在有人检查时）。每次检查在机器的 sshd 日志里是一次证书登录 |
| `ssh.connectivity_accounts` | `default` 或 `all` | `default` | 这些检查以哪些账号登录：每台机器的默认账号，或者它的每个账号，逐个检查（每次检查时每个账号都在机器的 sshd 日志里登录一次）。每个账号保存自己最近的结果和历史 |
| `ssh.recordings` | `dir` 或 `s3` | `dir` | 会话录像存放位置：数据目录下的录像目录，或 S3 兼容存储桶（由 `ssh.recordings_s3` 指定） |
| `ssh.recordings_s3.endpoint` | URL | — | 桶的地址，如 `https://s3.example.com`，内网 MinIO 用 `http://10.0.0.5:9000`。一律路径风格寻址 |
| `ssh.recordings_s3.region` | 字符串 | `us-east-1` | 签名用的区域 |
| `ssh.recordings_s3.bucket` | 字符串 | — | 桶名 |
| `secrets.s3_access_key_id`、`secrets.s3_secret_access_key` | 密钥 | 用 `s3` 时必填 | `ssh.recordings: s3` 使用的 Access Key ID 和 Secret Access Key |

## 链接、页面与品牌 {#links-pages-and-branding}

在 `general` 分区。**设置 › 常规**里有 `pages.link_ttl` 和 `branding`；`links` 和 `oauth` 用 `PATCH /api/v1/settings/general` 设置。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `links.grafana_service` | URL 模板 | — | 告警卡片链到的仪表盘；填入 `{service}`，规则引擎告警的 `dashboard` 注解优先 |
| `links.runbook` | URL 模板 | — | 操作手册；填入 `{alertname}`，规则引擎告警的 `runbook` 注解优先 |
| `pages.link_ttl` | 时长 | `720h`（30 天） | 指向控制台页面（告警时间线、会话回放）的签名链接有效期。介于 `1h` 与 366 天之间 |
| `branding.title` | 字符串 | `Beacon` | 没有状态页时 `/` 上那页对部署的称呼。一行，至多 80 个字符 |
| `branding.powered_by` | 布尔 | `true` | `false` 则公共页脚不写 "Powered by Beacon, open source" |
| `oauth.client_id_documents` | 布尔 | `true` | 按 `client_id` 所指名的元数据文档接纳 MCP 客户端（Claude Code 和 Codex 都是），Beacon 需从互联网取它。Beacon 上不了网时设 `false`：客户端改为自行注册 |

## 登录 {#signing-in}

成员如何登录控制台（[两步验证](../guide/people.md#two-factor-sign-in)）。新密码至少 10 个字符，不能是用户名，也不能是最常见的密码；这一点没有设置项。下面每个键都在**设置 › 安全**（分区 `security`）里。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `security.require_two_factor` | 布尔 | `false` | 每个人登录时都还要第二步验证：身份验证器应用、通行密钥或安全密钥，或者邮箱验证码。还没有的人，下次登录时先设置好身份验证器应用，才能进入控制台；开启期间谁也不能移除自己最后一种第二步验证。已经打开的会话持续到各自结束 |
| `security.session_lifetime` | 时长 | `12h` | 一次控制台登录的有效期。介于 `1h` 与 30 天（`720h`）之间 |
| `security.recent_sign_in` | 时长 | `10m` | 登录或再次输入密码之后，多长时间内算作"最近登录"，可以做显示密钥、导出这类敏感操作。介于 `1m` 与 `12h` 之间 |

## 邮件 {#email}

Beacon 自己发的邮件（[邮件](../guide/people.md#email)）：所有者选择通过邮件发送的邀请和重设密码链接、确认成员邮箱地址的链接，以及安全通知。下面每个键都在**设置 › 邮箱**（分区 `email`）里，**发送测试邮件**会立即给你自己的地址发一封。没有 `email.host` 时 Beacon 不发任何邮件，其他一切照旧。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `email.host` | 主机名或地址 | — | 邮件服务器，例如 `smtp.example.com`，不带端口。需要同时设置 `email.from`，以及 `public_url`：Beacon 发出的链接指向那里 |
| `email.port` | 整数 | `587` | 端口：STARTTLS 用 587，TLS 用 465 |
| `email.security` | `starttls`、`tls` 或 `none` | `starttls` | 连接如何保护：STARTTLS，服务器不支持时拒绝发送；从第一个字节起就用 TLS；或者不加密，只用于同一主机或同一网络里的中继 |
| `email.username`、`secrets.email_password` | 字符串、密钥 | — | 登录邮件服务器的用户名和密码（SMTP `AUTH PLAIN`），只经由 TLS 或发往本机时才会发送 |
| `email.from` | 地址 | — | 邮件的发件地址，例如 `beacon@example.com`，不带名字 |
| `email.from_name` | 字符串 | `branding.title` | 发件人名字 |

邮件先在数据库里的一个小队列中等待，最多 500 封，用主密钥封存，因为其中的链接是一次性代码。服务器没有接收的邮件，一分钟后重试，之后间隔逐渐加长，最长一小时，一天后放弃（审计记为 `mail_give_up`）。**设置 › 邮箱**显示等待中的邮件数和最近一次失败：只指出失败的步骤（连接、STARTTLS、登录、发件人、收件人、邮件内容），从不转述服务器的回答。日志也一样，且不含地址。

## 密码库 {#vault}

单中心部署始终启用[密码库](../guide/vault.md)，由 `<data-dir>/master.key` 加密保存。所有者在**密码库 › 工具**的**密码库设置**（分区 `vault`）里设置下面的键。

| 配置项 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `credentials.allowed_hosts` | 字符串列表 | — | API 凭据的请求可以发往的精确主机名（端点写了端口时也要列出端口）。留空：任何公网主机都可以，但绝不允许回环、私有或链路本地地址 |
| `credentials.exposed_password_check` | 布尔 | `false` | 让密码库的报告查询 Have I Been Pwned 的范围 API，检查密码是否出现在已知的泄露事件中。每个密码只有其 SHA-1 的五位十六进制数字会离开 Beacon。关闭时：Beacon 不调用任何外部服务 |
| `credentials.admins` | 字符串列表 | `[]` | 所有者之外的密码库管理员，相当于 Bitwarden 的管理员角色：用户名，或 `group:组名`。他们管理所有集合、导出整个组织；密码库的设置仍只有所有者能改（[个人密码库和集合](../guide/vault.md#sharing)） |
| `credentials.two_factor_directory_check` | 布尔 | `false` | 让密码库的报告读取 [2fa.directory](https://2fa.directory) 的名单（支持用验证器应用做两步验证的网站），找出没开两步验证的登录。每天至多整份下载一次名单；密码库里的任何内容都不会离开 Beacon |
| `credentials.attachment_max_mib` | 整数 | `0`（100） | 密码库条目上单个附件的上限，单位 MiB：1 到 4096 |
| `credentials.attachment_vault_max_mib` | 整数 | `0` | 一个密码库所有附件合计的上限，单位 MiB：每个人自己的密码库（连同其 Send 的文件）各算一份，共享集合合起来算一份。`0`：除磁盘外不设上限 |
| `credentials.send_file_max_mib` | 整数 | `0`（100） | Send 能分享的单个文件的上限，单位 MiB：1 到 4096 |

## 飞书 {#feishu}

自建应用（卡片、按钮回调、加急）和群机器人（[配置飞书应用](../integrations/feishu.md)）。在 `alerting` 分区：**设置 › 告警**里有域名、告警群 ID、应用的 ID 和密钥、值班人员（`feishu.on_call`），以及群机器人的 Webhook URL 和签名密钥。`feishu.callback`、`feishu.monthly_budget`、`feishu.webhook_keyword` 以及回调的 Verification Token 和 Encrypt Key 用 `PATCH /api/v1/settings/alerting` 设置。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `secrets.feishu_app_id`、`secrets.feishu_app_secret` | 密钥 | — | 应用的 App ID 和 App Secret；与 `feishu.chat_id` 一同启用 |
| `feishu.domain` | `feishu` 或 `lark` | `feishu` | open.feishu.cn 或 open.larksuite.com |
| `feishu.callback` | `websocket` 或 `http` | `websocket` | 按钮回调怎么到达：飞书长连接，或 POST 到 `/hooks/feishu` |
| `secrets.feishu_verification_token`、`secrets.feishu_encrypt_key` | 密钥 | — | Verification Token 和 Encrypt Key；`feishu.callback` 为 `http` 时两项必填 |
| `feishu.chat_id` | 字符串 | 配了应用即必填 | 告警卡片发到的群 |
| `feishu.on_call` | 列表 | 配了应用即必填 | 值班人员：只有他们能在聊天里处理告警，包括卡片，以及开启了聊天内操作的 Telegram 和 Slack 渠道上的按钮（[在聊天里处理告警](../guide/monitoring.md#chat-actions)）；应用的加急也是加给他们。每人要有姓名，以及下面三种 id 中的至少一种；使用应用时，至少一人要有 open id |
| `feishu.on_call.open_id` | 字符串 | — | 某个人在飞书应用里的 `ou_…` id |
| `feishu.on_call.telegram_id` | 字符串 | — | 他的 Telegram 用户 id，一串数字 |
| `feishu.on_call.slack_id` | 字符串 | — | 他的 Slack 成员 id（`U…` 或 `W…`） |
| `feishu.on_call.name` | 字符串 | — | 姓名，显示在卡片上 |
| `feishu.monthly_budget` | 整数 | `10000` | 应用每月的 API 调用数，飞书免费版的额度。至少 100 |
| `secrets.feishu_webhook_url`、`secrets.feishu_webhook_secret` | 密钥 | — | 群机器人 Webhook 地址与可选签名密钥 |
| `feishu.webhook_keyword` | 字符串 | `Beacon` | 机器人的安全设置是关键词时填 |

## 通知 Webhook {#notification-webhook}

将触发和恢复通知发送到[你运行的接收端](../integrations/notification-webhook.md)。两项密钥均配置后渠道生效。在有通知渠道的版本首次启动时，会用同样的地址和密钥建一个 `webhook` 类型的通知渠道；这两项还设置着时它保持安静，在**通知渠道**里对这个渠道点**清除旧设置**清除它们后，由它接手（[通知渠道](../guide/monitoring.md#channels)）。这些密钥在 `alerting` 分区，控制台的表单里没有：新的接收端用通知渠道。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `secrets.notification_webhook_url` | 密钥 | — | 接收端的 HTTP 或 HTTPS 绝对地址，不含用户信息和片段 |
| `secrets.notification_webhook_secret` | 密钥 | — | 用于给每次请求签名的共享密钥 |

## Slack

同样会用这项设置建一个 `slack` 类型的通知渠道，这项设置还在时它保持安静。这项密钥在 `alerting` 分区，控制台的表单里没有：新的 Slack 目的地用通知渠道。值班人员在 Slack 里点的按钮，以及它需要的机器人令牌和应用级令牌，也属于通知渠道，Telegram 的按钮也一样：渠道的设置 `actions`，以及密钥 `bot_token` 和 `app_token`（[在聊天里处理告警](../guide/monitoring.md#chat-actions)）。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `secrets.slack_webhook_url` | 密钥 | — | Slack 应用的[传入 Webhook URL](../integrations/slack.md) |

## Pushover、Bark 与 healthchecks.io {#pushover-bark-and-healthchecksio}

在 `alerting` 分区。除了 `pushover.api`（用 `PATCH /api/v1/settings/alerting` 设置），下面的键都在**设置 › 告警**里。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `secrets.pushover_user_key`、`secrets.pushover_token` | 密钥 | — | Pushover 接收方 User Key 与应用 Token |
| `pushover.retry` | 时长 | `60s` | 紧急告警在确认前按这个频率重复。至少 `30s` |
| `pushover.expire` | 时长 | `3h` | 重复多久后放弃。至多 `3h` |
| `pushover.api` | URL | `https://api.pushover.net` | Pushover 的 API，供代理或测试用 |
| `secrets.bark_url` | 密钥 | — | 带响铃紧急级别的 iOS 推送：`https://api.day.app/<key>`，或自建服务 |
| `secrets.healthchecks_bridge_url` | 密钥 | — | 规则链路以及已配置的飞书应用通过健康检查时，每分钟 ping 一次，否则 ping `/fail`。收件情况需要单独核对 |

在 Beacon 中认领或静默事件，或事件恢复时，Beacon 会请求 Pushover 停止重复推送对应的[紧急通知回执](https://pushover.net/api/receipts#cancel)。Beacon 会保存这项请求，提交失败后等待一分钟再通过原渠道重试，直到该通知原定的到期时间。对于能验证渠道但没有记录到期时间的旧回执，使用 Pushover 的三小时上限。渠道无法验证的旧回执显示为未确认。在手机上确认会直接通过 Pushover 停止该回执的重复提醒。

## 升级与确认 {#escalation-and-acknowledgements}

各级告警怎么到达人。时长为零即关闭该步。在 `alerting` 分区：**设置 › 告警**里有 `ack_ttl` 和 `escalation.critical`（渠道 `app`、`webhook` 或 `none`，以及加急、Pushover 和 Bark 的延时）。其他级别，以及 `notification_webhook` 和 `slack` 渠道，用 `PATCH /api/v1/settings/alerting` 设置。

未填写整个 `escalation` 段时，Beacon 按以下顺序选择已配置的渠道。

1. 飞书应用。
2. 飞书群机器人。
3. 通知 Webhook。
4. Slack。
5. `none`。控制台、API 和 MCP 会显示告警。

段缺省时，critical 告警在配了应用时 10 分钟后加急，配了 Pushover 时 15 分钟后升级到手机。只配置了 Pushover 时，Beacon 会立即通过它发送首次 critical 告警。info 级告警在应用之外还有机器人时，走机器人。

`channel: none` 时，只有单独配置的手机升级会发出通知。告警可能送不到人时，**概览**会提示；告警的时间线记录每条通知被接受还是失败。演练时到接收设备上核对是否收到。

设置 `public_url` 后，手机推送、群机器人、Slack 和通知 Webhook 消息中的链接会通过控制台登录页打开同一个事件。自动选择 Pushover 作为唯一渠道时，首次提交失败会在一分钟后重试。飞书聊天送达失败后，只要故障仍在触发且无人接手，Beacon 会在一分钟后重试。手机升级仍按原定时间执行。

请填写通知提供方的最终地址。Beacon 会将重定向记为提交失败。飞书群机器人需要返回表示成功的 `code` 或旧字段 `StatusCode`，Bark 需要返回带有 `code: 200` 的 JSON。收到这些响应后，Beacon 会记录提供方已接收。

| 键 | 默认值 | 含义 |
| --- | --- | --- |
| `escalation.critical.channel` | 已配置的最优通道 | `app`（飞书卡片）、`webhook`（飞书群机器人）、`notification_webhook`（带签名的通知）、`slack` 或 `none`（告警首次触发时不发通知） |
| `escalation.critical.buzz` | 配了应用 `10m`，否则关 | 这段时间后在飞书上加急值班的人 |
| `escalation.critical.pushover` | 配了 Pushover `15m`，否则关 | 这段时间后向手机发紧急推送 |
| `escalation.critical.bark` | 关 | 这段时间后发 Bark 推送 |
| `escalation.warning.channel` | 已配置的最优通道 | 同 `escalation.critical.channel` |
| `escalation.warning.buzz` | 关 | 同 `escalation.critical.buzz` |
| `escalation.warning.pushover` | 关 | 同 `escalation.critical.pushover` |
| `escalation.warning.bark` | 关 | 同 `escalation.critical.bark` |
| `escalation.info.channel` | 已配置的最优通道，飞书应用和群机器人都有时优先群机器人 | 同 `escalation.critical.channel` |
| `escalation.info.buzz` | 关 | 同 `escalation.critical.buzz` |
| `escalation.info.pushover` | 关 | 同 `escalation.critical.pushover` |
| `escalation.info.bark` | 关 | 同 `escalation.critical.bark` |
| `ack_ttl` | `4h` | 确认经过这段时间后失效，升级重新开始。至少 `10m` |

## Agent hook {#agent-hooks}

新的告警组首次通知时唤醒 Agent 的 hook，告诉它证据在哪（[被 webhook 唤醒的 Agent](../integrations/webhooks.md)）。Beacon 不调用任何模型：怎么处理是 Agent 的事。列表里的每项是 `kind: webhook`（签名的 JSON POST）或 `kind: github`（触发 workflow）。

**设置 › 告警**的 **Agent 钩子**列出所有 hook。**添加钩子**打开的表单包含下表中的字段。签名密钥（GitHub hook 则是令牌）只能设置或替换，不能读回。**生成**会填入 43 个随机字符，只显示一次，供你写进接收端的密钥文件。每个 hook 单独保存，立即生效。已保存的 hook 可以用**发送测试**发出一次不涉及任何告警的调用（见[试一下 hook](#try-a-hook)）。校验错误显示在对应字段旁边。

通过 API 设置时，列表是 `alerting` 分区的 `agents`，hook 的密钥是同一个 `PATCH` 里的 `secrets.agent_secrets`。hook 要和它的密钥一起保存，因为没有密钥也没有请求头的 webhook、没有令牌的 GitHub hook 都会被拒绝。`agents` 是列表，合并补丁会整体替换它，所以先读出这个分区，加上 hook，再连同读到的版本号把整个列表发回去：

```bash
curl -sS https://status.example.com/api/v1/settings/alerting -H "Authorization: Bearer $BEACON_TOKEN" |
  jq --arg secret "$HOOK_SECRET" '{if_version: .version,
      settings: {agents: ((.settings.agents // []) + [{name: "oncall", kind: "webhook", url: "https://agent.example.com/beacon"}])},
      secrets: {agent_secrets: {oncall: {secret: $secret}}}}' |
  curl -sS -X PATCH https://status.example.com/api/v1/settings/alerting -H "Authorization: Bearer $BEACON_TOKEN" \
    -H 'Content-Type: application/json' -d @-
```

`agent_secrets` 按 hook 逐个合并：没提到的 hook 保留原密钥，没提到的字段保留原值，`""` 清除它。`agents` 里没有的 hook 的密钥会被拒绝（`422 settings.invalid`）。`PUT /api/v1/settings` 对 `agent_secrets` 的处理相同。

hook 需要 `public_url`。从 `agents` 里删掉的 hook，密钥也随之删除。分区里的 `configured_agent_secrets` 和完整设置里的 `configured_secrets.agent_secrets` 显示哪些 hook 有密钥或请求头。

| 键 | 种类 | 含义 |
| --- | --- | --- |
| `agents.name` | 两者 | hook 的名字：小写字母、数字、点、连字符和下划线 |
| `agents.kind` | 两者 | `webhook` 或 `github` |
| `agents.severities` | 两者 | 哪些级别会唤醒它。默认 `[critical]` |
| `agents.service` | 两者 | 匹配整个 `service` 标签的正则；留空匹配任何服务 |
| `agents.resolved` | 两者 | 组恢复时也调用 |
| `agents.resolved_after` | 两者 | 恢复调用等待多久，让 Agent 上一次运行先收尾留言。默认 `1m`，至多 `5m`；`0` 立即发送 |
| `agents.reporter` | 两者 | 可选。将新投递的执行回报绑定到 `token:NAME` 或 `agent:NAME`。凭据需要 `alerts:report` |
| `agents.url` | webhook | JSON 负载 POST 到的地址 |
| `secrets.agent_secrets.<name>.secret` | 两者 | `webhook` 为以 `X-Beacon-Signature` 发送的 HMAC-SHA256 签名密钥（至少 24 个字符）；`github` 为触发该 workflow 的访问令牌 |
| `secrets.agent_secrets.<name>.headers` | webhook | 可选，每次调用附带的 `Name: value` 请求头；设置了自定义请求头时 `secret` 可省 |
| `agents.repository` | github | 仓库，`owner/name` |
| `agents.workflow` | github | workflow 的文件名（如 `oncall.yml`）或 id |
| `agents.ref` | github | 默认 `main` |
| `agents.api` | github | 默认 `https://api.github.com`；GitHub Enterprise 填自己的 |

控制台的表单可以设置上表中除 `headers` 和 `api` 以外的所有键；这两项只能通过 API 设置，保存表单时保持不变。

### 试一下 hook {#try-a-hook}

在已保存 hook 的表单里点**发送测试**，或以所有者身份调用 `POST /api/v1/agent-hooks/{name}/test`，会立即发出一次调用，并返回结果（`ok`、接收端的 HTTP `status`、`error`）。不会重试，审计日志记为 `agent_hook_test`。

- webhook 收到一次签名 POST，其 `event` 为 `test`（`X-Beacon-Event: test`），`alert.id` 为 `test`，背后没有任何告警。接收端应返回 2xx，不叫醒任何人。`beacon-oncall` 返回 `200 test received`，不运行任何程序。旧版 `beacon-oncall` 返回 `400 unknown event`，它只在签名校验通过后才会这样回答。`401` 说明两边密钥不一致。
- GitHub hook 用它的令牌读取 workflow（`GET /repos/{owner}/{name}/actions/workflows/{workflow}`），不启动任何运行。

第一次演练前，[`beacon-oncall check -hook NAME`](../self-hosting/install.md#prepare-a-first-wake-on-the-centre) 从接收端一侧检查同一个 hook。

## 变更事件 {#change-events}

在 `alerting` 分区，用 `PATCH /api/v1/settings/alerting` 设置。

| 键 | 类型 | 默认值 | 含义 |
| --- | --- | --- | --- |
| `changes.keep` | 时长 | `720h`（30 天） | 发送方发到网关的变更事件（部署、 Flux 调和）保留多久。至少 `24h` |
