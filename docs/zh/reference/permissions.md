---
sourceHash: sha256-1a745c41
---

# 权限

角色或授权规则修改后立即生效，因为每次请求都会重新检查权限。

## 角色 {#roles}

每个角色都包含上面角色的权限。**审计员**单独列出：在只读的基础上可以查看全部记录，其他角色里只有所有者包含它的权限。

| 角色 | API 中的值 | 增加的权限 | 增加的作用域 |
| --- | --- | --- | --- |
| **只读** | `viewer` | 查看监控、告警、机器和会话回放 | `status:read`、`sessions:read` |
| **普通用户** | `oncall` | 处理告警，使用机器、集群和数据库 | `alerts:write`、`machines:ssh`、`kubernetes:access` |
| **操作员** | `operator` | 添加、修改和移除机器，安排计划维护，暂停访问 | `maintenance:write`、`incidents:write`、`machines:write` |
| **所有者** | `owner` | 修改配置，管理成员和所有人的 Agent | `config:write`、`accounts:write`、`secrets:use`、`alerts:report`，以及审计员的作用域 |
| **审计员** | `auditor` | 在只读之上：查看全部记录，发出告警，添加备注 | `audit:read`、`alerts:raise` |

所有者能使用所有机器、集群和数据库，其他人只能使用[授权规则](#access-rules)允许的那些。至少要有一个启用的所有者。

在密码库里能做什么由[集合](vault.md#permissions)决定，与角色无关。

## Agent {#presets}

Agent 能做的事不会超出自己的角色，也不会超出所有者的角色。在这个范围内，它和有相同权限的成员一样操作。

| 角色 | API 中的值 | 作用域 |
| --- | --- | --- |
| **只读** | `readonly` | 与成员的只读相同，加上 `secrets:use` |
| **普通用户** | `oncall` | 与成员的普通用户相同，加上 `secrets:use` |
| **操作员** | `operator` | 与成员的操作员相同，加上 `secrets:use` |
| **所有者** | `owner` | 与成员的所有者相同 |
| **审计员** | `auditor` | 与成员的审计员相同。它的所有者必须是所有者或审计员，审计员也可以自己创建 |
| **自定义** | `custom` | 单独列出，用 `beacon agent add -scopes`、`beacon agent role -scopes` 或 API 设置 |

- 角色选**所有者**后，所有者的 Agent 可以代为管理 Beacon：成员、Agent、集合、设置和标为**核心**的机器。这个角色不会默认选中，需要自己选择。
- 角色为**自定义**的 Agent 有 `accounts:write` 时可以管理成员和 Agent，但[需要所有者的修改](#changes)除外。
- 只能由成员自己做的有：管理自己的登录方式和账号，在授权页面上允许客户端接入，生成连接令牌，以及[密码库里的几项操作](vault.md#agents)。
- 在浏览器里登录的客户端，以成员的某个 Agent 的身份登录，能做的事与这个 Agent 相同，但不能使用 Kubernetes 集群。它创建的令牌和添加的 SSH 密钥，在这次登录结束时一起失效。
- Agent 可以设置失效时间。到时间后，它的令牌、登录和 SSH 密钥全部失效；它们的有效期也不能超过这个时间。
- 选择**长期有效**的令牌和浏览器登录一直可用，直到被吊销，或者 Agent 失效、被删除。设置了失效时间的 Agent 不能给出长期有效的凭据。
- Agent 停用后，它的令牌、SSH 密钥和登录在任何地方都会被拒绝，返回 `agent.disabled`。正在进行的连接会断开，不再调用它的[操作回调](webhooks.md#activity)，它保存的作业和自愈规则也不会执行。点**启用**即可恢复。停用只需要能管理这个 Agent；启用等于重新交给它凭据，要求与给它创建令牌相同，包括近期登录过。
- 由 Agent 创建的其他 Agent 和令牌归各自的所有者，它停用或删除后仍然有效。操作日志里能查到它创建了哪些。
- Agent 能使用什么在它的页面上选择：所有机器、集群和数据库，或者指定的机器。[授权规则](#access-rules)可以在此之外增加。Agent 能用的不会超出所有者能用的范围，角色为**所有者**的 Agent 也一样。
- Agent 或成员缺少权限时可以提出[授权申请](../guide/access-requests.md)，由本来就有权授权的人处理，申请人不能给自己授权。
- Agent 能看到授权给它的密码库条目、集群和数据库，以及全部机器的名称。在它的页面上修改**可见范围**，它还能看到所有者可见的其他名称，从中找到要申请的内容。新建的 Agent 默认关闭，开启后也不会增加访问权限。
- 在 API 中，角色的字段是 `role`，旧名 `preset` 仍然可用。`GET /api/v1/me` 和 `whoami` 的 `summary` 用一句话说明 Agent 的角色、所有者、访问范围和有效期。

## 作用域 {#scopes}

用 `beacon token create` 创建的令牌直接指定作用域，创建后不能修改。

| 作用域 | 允许 |
| --- | --- |
| `status:read` | 读取告警、监控项、机器、会话、配置和操作日志 |
| `sessions:read` | 读取会话的命令、文字记录和录像 |
| `audit:read` | 查看全部记录，不受可用机器的限制：操作日志及详情、所有人的登录日志、会话、命令、文件传输，以及共享集合里的操作。不包含密钥和其他成员个人密码库里的内容 |
| `alerts:write` | 发出、认领和静默告警，添加备注，立即检测 |
| `alerts:raise` | 只能[发出告警](metrics.md#raised-alerts)和添加备注。这些备注不会显示在状态页上，以 `public:` 开头的会被拒绝 |
| `machines:ssh` | 使用机器和数据库。包含 `sessions:read` |
| `kubernetes:access` | 使用集群，读取集群 Pod 里的会话。OAuth 登录不能使用 |
| `maintenance:write` | 安排和结束计划维护 |
| `incidents:write` | 预留，目前没有接口使用 |
| `machines:write` | 暂停访问，结束会话。能访问全部机器时，还能修改机器、集群、数据库和授权规则 |
| `config:write` | 修改监控项、通知渠道、拨测节点和状态页 |
| `accounts:write` | 管理成员、用户组、所有人的 Agent 和分享链接，不超过自身的权限。加上 `config:write` 可以修改设置 |
| `secrets:use` | Agent 使用[密码库里授权给它的内容](vault.md#agents) |
| `alerts:report` | 上报 Agent 处理告警的执行情况 |
| `probe:write` | 发送拨测节点的结果。来自 `beacon enroll probe NAME` |
| `host:write` | 发送主机指标。来自 `beacon enroll host NAME` |
| `heartbeat:write` | 报告任务已运行。来自 `beacon enroll heartbeat NAME` |
| `metrics:read` | 查询指标 |
| `alerts:send` | 发送告警 |
| `changes:write` | 发送变更事件 |

有 `probe:write`、`host:write` 或 `heartbeat:write` 的令牌只能以自己的名称写入。每个接口需要的作用域见 [REST API](api.md)。

## 授权规则 {#access-rules}

规则只做放行，所以一个成员可以访问的范围是所有生效规则的并集。

| 规则的内容 | 可以选择 |
| --- | --- |
| 谁 | 成员、用户组、所有人、Agent、令牌 |
| 机器 | 全部、按名称、按分组（包含下级分组）、按标签（`key=value` 或 `key`） |
| 集群、数据库 | 与机器相同 |
| 账号 | 全部，或列出的机器账号 |
| 数据库账号 | 全部，或列出的账号 |
| 有效期 | 开始时间、结束时间 |

- 规则对机器的所有使用方式有效：终端、命令、文件、作业和端口转发。集群里能做什么由它的 RBAC 决定，数据库里由账号的权限决定。
- 每次开始使用时都会检查规则。规则修改后，不再允许的连接会被断开。
- 新安装的 Beacon 有一条规则**所有人：全部机器**。
- Agent 和令牌还可以直接授权机器，在 Agent 或令牌的页面上设置，也可以用 `beacon agent machines`、`beacon token machines`。列出的机器可以带期限：`web-1@72h`、`web-1@2026-12-31`。选择**全部机器、集群和数据库**（`all`）时，所有者能用的都能用，包括以后添加的。只列出机器时，集群和数据库需要另外为 Agent 添加授权规则。只想开放全部机器，就为它添加一条选择全部机器的规则。

## 修改所需权限 {#changes}

成员和 Agent 授予的权限都不能超过自己的，包括角色、作用域、机器和期限。下表中写“成员或 Agent”的，用 `beacon token create` 创建的令牌不能修改。写“所有者”的，他们角色为**所有者**的 Agent 也可以修改。

| 修改 | 需要 |
| --- | --- |
| 授权规则 | 有 `machines:write` 并能访问全部机器的成员或 Agent |
| 机器、集群、数据库 | `machines:write`，并能访问全部机器 |
| 它们的标签和所在分组 | 同上。修改后会有授权规则多覆盖一台机器、一个集群或数据库时，自己还要有这条规则授予的权限 |
| 标为**核心**的机器、集群、数据库，或这个标记 | 所有者 |
| Beacon 登录机器所用的账号 | 成员或 Agent。改为 `root` 只能在 Beacon 的主机上用 `beacon machine` |
| 地址为 Beacon 自身 `localhost` 的机器或集群 | 在 Beacon 的主机上用 `beacon machine` 或 `beacon kube`。填服务器的内网或公网地址时，与其他机器一样 |
| 数据库的登录信息 | 成员或 Agent |
| 监控项里指定的机器 | `config:write`、`machines:write`，并能访问这台机器 |
| 让 Agent 或令牌访问全部机器、集群和数据库 | 成员，或自己有这项权限的 Agent |
| **所有者**或**审计员**角色，或对所有者的任何修改 | 所有者。Agent 还要能用全部账号访问全部机器，并能访问全部集群和数据库，给它选择**全部机器、集群和数据库**即可 |
| 给 Agent 添加令牌或 SSH 密钥，把角色改为**所有者**，增加自定义作用域 | 成员需要 10 分钟内登录过或输入过密码（`security.recent_sign_in`）。在授权页面上为客户端选择**所有者**时也一样 |
| Agent 能打开某个成员的个人密码库，或能看到该成员可见的全部名称时，给它添加令牌或 SSH 密钥 | 这个成员本人，或在 Beacon 的主机上用 `beacon agent` |
| 让 Agent 看到所有者可见的全部名称 | 它的所有者、同一所有者名下已开启这一项的 Agent，或在 Beacon 的主机上用 `beacon agent directory`。能管理这个 Agent 的人都可以关闭 |
| 重设成员的密码或两步验证，修改成员的邮箱地址 | `accounts:write`。Agent 的角色还要是**所有者** |
| [设置](config.md) | `config:write` 和 `accounts:write`。Agent 的角色还要是**所有者**，**监控**里的设置除外 |
| 告警接收人 | 所有者，或在 Beacon 的主机上用 `beacon config recipients` |
| 飞书回调的密钥，使用自定义 API 地址的 Telegram 渠道的聊天内操作 | 所有者 |
| 结束别人发出的告警 | 所有者 |
| 暂停后恢复访问 | 所有者，或在 Beacon 的主机上用 `beacon ssh resume` |
| Agent 的[操作回调](webhooks.md#activity) | `config:write`，并能管理这个 Agent。移除回调只需要能管理它 |
| 启用别人保存的作业 | 所有者。自己的 Agent 保存的作业，成员本人也可以启用。Agent 不能启用 |

同一台机器不能添加两次。地址或主机密钥与另一台机器相同时会被拒绝（`machine.alias`）。

## 令牌 {#tokens}

| | |
| --- | --- |
| 格式 | `lbt_` 加 52 个字符。Beacon 只保存 SHA-256 |
| 有效期 | 1 小时到 2 年，签发时也可以选择长期有效（`never`） |
| 修改 Agent 令牌的有效期 | `PATCH /api/v1/tokens/{name}`，`expires` 从现在起计算。能给这个 Agent 创建令牌的人可以修改，令牌本身不变 |
| 续期 | 令牌自己调用 `POST /api/v1/tokens/{name}/renew`，最多一天一次。旧令牌还能使用十分钟 |
| 在浏览器里登录后创建的令牌 | 最晚在这次登录结束时失效 |
| 已登记机器的令牌 | 用 `beacon enroll -rotate` 更换 |
| 吊销 Agent 的令牌 | Agent 自己、Agent 的所有者，或者能管理这个所有者名下 Agent 的人 |
| 吊销其他令牌 | `machines:write`，能访问全部机器，并有这个令牌的全部作用域 |

## 账号 {#accounts}

| | |
| --- | --- |
| 用户名 | 2 到 32 个小写字母、数字、点、短横线和下划线，不能修改 |
| 密码 | 至少 10 个字符，不能是用户名或常见密码 |
| 邀请链接 | 只能用一次，24 小时内有效 |
| 重设链接 | 只能用一次，30 分钟内有效 |
| 两种链接 | 生成链接的人失去相应权限后失效 |
| 登录 | 12 小时内有效（`security.session_lifetime`） |
| 修改通行密钥、邮箱地址和已连接的客户端 | 需要 10 分钟内登录过或输入过密码（`security.recent_sign_in`） |
| 记住的设备 | 30 天内不需要两步验证 |
| 通行密钥 | 只在 `public_url` 的主机名下有效，更换主机名后需要重新添加 |
| 邮箱验证码 | 10 分钟内有效，需要邮件服务器和已确认的邮箱地址 |
| 修改密码后 | 其他登录、Agent 的浏览器登录（包括长期有效的）和记住的设备都会失效。Agent 的令牌仍然有效，在浏览器里登录后创建的除外 |
| 用重设链接修改密码后 | 还会移除 SSH 密钥和通行密钥 |
| 移除成员后 | 账号、Agent、个人密码库、附件和 Send 都永久删除。他保存的作业会停用 |
| 操作日志里的名称 | 成员 `alice`，他的 Agent `alice / claude-code`，命令行 `cli:root`，Beacon 自己 `beacon` |
