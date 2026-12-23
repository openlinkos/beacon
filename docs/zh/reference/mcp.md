---
sourceHash: sha256-696eefb1
---

# MCP 工具

Beacon 的 MCP server 提供以下工具。支持 HTTP 上 MCP 的客户端都能使用，例如 Claude Code 和 Codex。

server 的地址是 17001 端口的 `/mcp`（参考部署是 `https://status.example.com/mcp`），使用 streamable HTTP，无状态。凭据、作用域和每个工具的行为都与 [REST API](api.md) 相同。

结果是结构化的，不含终端控制字符。长输出会截断，并说明怎样读取其余部分。每次写操作和每次会话都以调用者的名字记录（Agent 记为 `alice / claude-code`，独立令牌记为令牌的名字），并同步到告警群。

## 接入 {#connecting}

Claude Code 和 Codex 用 MCP 的 OAuth 在浏览器里登录（[Claude Code](../integrations/claude-code.md)）：

1. 添加 Beacon，不填令牌。
2. 在客户端里登录。
3. 在 Beacon 的授权页面上选择你的一个 Agent 并允许。

在 Claude Code 里：

```bash
claude mcp add --transport http --scope user beacon https://status.example.com/mcp
```

然后在 Claude Code 里执行 `/mcp`，选择 `beacon` 并完成认证，或者在 shell 里执行 `claude mcp login beacon`。Codex 执行 `codex mcp add beacon --url https://status.example.com/mcp`，再执行 `codex mcp login beacon`。

没有浏览器时，使用 Agent 的令牌。令牌在控制台的 **Agent** 页面或用 `beacon agent add` 创建（[获取凭据](api.md#getting-a-credential)）。处理机器上的告警，用普通用户角色即可。

Claude Code 添加时带上 `--header "Authorization: Bearer lbt_…"`。Codex 写在 `~/.codex/config.toml` 里，令牌放在环境变量中：

```toml
[mcp_servers.beacon]
url = "https://status.example.com/mcp"
bearer_token_env_var = "BEACON_TOKEN"
```

其他客户端也用这两种方式之一。连接时可能遇到：

- **没有凭据，或凭据无效。** 返回 `401`，响应头 `WWW-Authenticate` 指向受保护资源的元数据（`Bearer resource_metadata="https://status.example.com/.well-known/oauth-protected-resource/mcp"`），MCP 客户端据此登录。
- **失败次数太多。** 同一地址在 10 分钟内失败 20 次后被锁定，也返回 401。正文写明还要等多久（`too many failed sign-ins from this address; try again in 9 minutes`），响应带 `Retry-After`，等待时间与 [REST API](api.md) 的 `auth.too_many_failures` 相同。
- **使用 Kubernetes。** 没有对应的工具，server 的说明会让 Agent 改用 `kubectl`，kubeconfig 的服务器地址是 `https://BEACON/k8s/CLUSTER`，令牌用它自己的（[Kubernetes 集群](../guide/kubernetes.md#kubectl)）。
- **缺少作用域。** 每个凭据都能看到全部工具，但缺少作用域时调用会被拒绝，消息写明缺哪个。对 Agent 还会说明它的角色（字段名 `preset`）在所有者角色范围内允许什么（`alice / claude-code may not use the config:write scope: its preset (oncall) within its owner's role allows status:read, sessions:read, alerts:write, machines:ssh; …`）。

## 领域 {#capabilities}

工具分为七个领域：`overview`、`identity`、`alerts`、`monitors`、`machines`、`sessions` 和 `vault`。每个工具的 `_meta` 字段（`domain`、`access`、`rest` 和 `scopes`）写明它是读取还是修改、对应哪个 REST 接口、需要哪些作用域。控制台的 **MCP** 页列出每个工具，并标明你能否使用。

### MCP 提示词 {#prompts}

成员可以在自己的 MCP 客户端里使用两个提示词（在 Claude Code 里是斜杠命令）：

| 提示词 | 参数 | 领域 | 用途 |
| --- | --- | --- | --- |
| `triage_alert` | `alert_id`（必填） | `alerts` | 用 `get_alert` 读取故障信息，检查相关机器，再用 `add_note` 留下结论 |
| `verify_recovery` | `alert_id`（必填）、`expected_episode`（可选） | `alerts` | 用 `probe_now` 让每个拨测节点对这次故障重新检测，并记录一致的结果 |

## 告警 {#alerts}

| 工具 | 作用域 | 做什么 |
| --- | --- | --- |
| `list_alerts` | `status:read` | 列出某个 `state` 的告警组，新的在前，带认领人、静默人、升级进度和各状态的数量。`state` 可以是 `firing`（默认）、`unacknowledged`（正在触发、没人认领、没有静默）、`silenced`、`resolved`（附一页历史事件和结果；用 `before` 翻页）或 `all`。可用 `severity`、`service`（监控项的 id）、`machine`、`q`、`since` 和 `limit`（默认 100，最多 500）筛选 |
| `get_alert` | `status:read` | 读取一个告警组的全部信息（`id`；`before`：时间窗口从告警组开始前 30 分钟算起，最多 24 小时）。告警组：标签、处理手册、认领、静默、升级、备注、通知过的 Agent、这次故障的通知记录（`notifications`；用 `episode` 读以前某次故障的，用 `notifications_before` 读下一页）、`machines`、`episode`，以及控制台页面的签名链接。监控项的说明，和历史事件里最近的一条备注。检测结果：每个拨测节点当前的结果、从何时起失败、失败原因（`dns`、`connect`、`timeout`、`tls`、`http_status`、`keyword`、`json_query`、`no_push` 等）、耗时、HTTP 状态码、尝试次数和证书到期时间；监控项设为反转时带 `upside_down`（`ok` 仍是检测本来的结果）；推送监控的任务和所在机器；为服务指定的机器（限调用方的 SSH 权限范围）；同一机器、同一监控项或同一故障域的相关告警组和认领人；变更事件；成员和 Agent 做过的操作。时间线：按时间排列，每页 300 个事件，`timeline.next` 是下一页的 `cursor`；每个事件带 `run`、`reason` 和用来继续读取的 ID（`session`、`command`、`transfer`）。还有覆盖它的静默，以及历史事件的结果。文件、SQL 语句和操作日志条目用 `get_timeline` 加 `alert` 读取 |
| `ack_alert` | `alerts:write` | 认领正在触发的告警组（`id`、`note`），在备注里写明正在做什么。成员认领后，升级通知暂停 `ack_ttl` 这么久（默认 4 小时），严重级别升高或告警组新增告警时提前结束；Agent 或令牌认领只作记录，升级通知照常发送。`takeover`（只有成员可以用）和 `expected_ack` 与 REST 相同。用 `ids` 代替 `id` 一次认领最多 100 个，`results` 列出没有处理的和原因 |
| `silence_alert` | `alerts:write` | 静默正在触发的告警组，结束前同时认领它（`id`、最长 24 小时的 `duration`、必填的 `comment`）。Agent 或令牌的静默只作记录，仍会通知人。告警组已有静默时，新的静默替换原来的；但不会替换成员设置的静默，只记录在旁边。用 `ids` 代替 `id` 一次静默最多 100 个，`results` 列出没有处理的和原因 |
| `expire_silence` | `alerts:write` | 立即结束一个静默（`silence_id`，取自 `get_alert`），它覆盖的告警恢复通知 |

## 处理告警 {#working-an-alert}

| 工具 | 作用域 | 做什么 |
| --- | --- | --- |
| `add_note` | `alerts:write` | 给告警组添加备注，正在触发或已恢复的都可以（`id`、最多 2000 字的 `text`）。备注显示在告警卡片上；以 `public:` 开头的备注还会发布到状态页。备注不等于认领 |
| `probe_now` | `alerts:write` | 让各拨测节点立即重新检测，并在等待时间内返回每个拨测节点的结果。检测对象是某个告警（`alert_id` 加 `expected_episode`）、某个监控项（`monitor`）或某个目标（`target` 加可选的 `module`）；`wait` 为等待秒数，默认 45，最多 90。拨测节点同时会推送新结果，修好后告警能更快恢复 |

用 `probe_now` 验证某个事件时，传 `alert_id`，并把 `expected_episode` 设为 `list_alerts`、`get_alert` 或签名通知里的 `episode`。不传时检测当前的事件。它已被新的事件取代时，返回以 `incident.changed` 开头的错误，请先用 `get_alert` 重新读取告警。告警中有成员在可用的拨测节点上没有匹配的目标时，工具会说明。每个目标最多每 15 秒按需检测一次，每个令牌同时最多有三个请求。

操作日志无法写入时，返回以 `probe.not_recorded` 开头的错误，存储恢复后再试。

`get_alert` 和历史事件里的事件结果保留最近一次按需检测（`verification`）、恢复前后的完整通过检测（`passing_check`），以及自愈规则每次投递和所启动程序的执行情况（`agent_deliveries`）。会话记录只包含调用方能访问的机器。变更事件（`GET /api/v1/changes`）和操作日志（`GET /api/v1/audit`）的列表在 [REST](api.md) 上，也可以用 `get_timeline` 按时间读取。

## 监控项 {#monitors-and-maintenance}

| 工具 | 作用域 | 做什么 |
| --- | --- | --- |
| `list_monitors` | `status:read` 或 `config:write` | 列出监控项：状态（`up`、`down`、`pending`、`degraded`、`maintenance`、`paused`、`unknown`）、从何时起、失败原因、失败的拨测节点、最近一次延迟、24 小时可用率，以及各状态的数量；带 `beats` 时附上最近的检测。还返回进行中和即将开始的维护，以及 `alerting`：告警能否送到人、各级别正在触发的告警数、认领数、通知路由和群消息额度。可用 `status`、`tag`、`type` 和 `q` 筛选 |
| `get_monitor` | `status:read` 或 `config:write` | 读取一个监控项（`id`；`beats` 默认 20，最多 100）：设置、状态、最近的检测（拨测节点、延迟、原因）、每个拨测节点的最新结果、24 小时、30 天和一年的可用率、平均延迟、证书和域名到期时间、最近的状态变化、覆盖它的维护，以及展示它的状态页。浏览器监控项的 `screenshots` 列出每张截图的 `url`；加 `screenshot`（`failure` 或 `success`）和可选的 `location` 时，结果里直接带一张截图 |
| `save_monitor` | `config:write` | 添加监控项，或整个替换已有的（`monitor`、`if_version`、`note`）。修改前先用 `get_monitor` 读出来。保存时和整份配置一起校验（`config.invalid` 说明哪里要改），拨测节点立即采用。新推送监控的令牌在应答里，只显示一次 |
| `delete_monitor` | `config:write` | 删除监控项（`id`、`note`）：停止检测，相关告警恢复，推送监控的令牌被吊销。修改保留在历史里，可以回退 |
| `schedule_maintenance` | `maintenance:write` | 为 `monitors` 安排维护（`title`、`description`、`starts_at`、`ends_at`）。`strategy` 可以是 `once`（默认，一个最长 7 天、90 天内开始的窗口）、`manual`（直到手动结束）、`interval`（每 `interval_days` 天）、`weekly`（`weekdays`）、`monthly`（`days_of_month`）或 `cron`，每次从 `timezone` 时区的 `start_time` 开始，持续 `minutes` 分钟。状态页会公告维护。成员安排的维护期间，相关监控项不发告警；Agent 或令牌安排的维护只公告，出现故障仍会通知人。给出 `id` 时修改这次维护：写明修改后的全部内容，可带 `if_version`，其间被修改过就拒绝（`maintenance.changed`），与 `PUT /api/v1/maintenance/{id}` 相同；人安排的维护只能由人修改。只给 `end`（维护的 ID）时，立即结束或在开始前取消这次维护，与 `DELETE /api/v1/maintenance/{id}` 相同，取代旧工具 `end_maintenance` |

`save_monitor` 接受的监控项与 `POST /api/v1/monitors` 相同（[监控项](api.md#monitors)）。把 `list_monitors` 返回的版本作为 `if_version` 传入，期间有人改过时会被拒绝，返回 `config.conflict`。HTTP 认证的密钥填拨测节点密钥目录里的文件名，不是密钥本身。通知渠道、标签、拨测节点和状态页由成员在控制台或通过 [REST](api.md) 修改。

## 机器 {#machines}

能使用哪些机器、以哪些账号使用，由[授权规则](permissions.md#access-rules)决定。`list_machines` 对每台机器列出可用的账号（`access`，`[{"account": "deploy"}]`）。没有可用账号时返回 `access.denied`。机器拒绝 Beacon 为该账号签发的证书时（机器上没有这个账号，或它的 sshd 不信任 Beacon 的证书颁发机构），返回 `machine.auth_refused`。每条命令都连同会话一起记录。

Telnet 设备（`protocol: telnet`）上，`run_command` 在提示符处逐行输入命令，返回打印的内容，没有退出码（见 `note`）；也可以用 `ssh` 通过堡垒机打开它的 shell。Beacon 用保存的登录信息登录（`accounts[].login_set`），调用方看不到登录信息；登录失败时，`machine.telnet_sign_in` 说明原因。Telnet 设备没有文件，文件工具返回 `machine.telnet`。

机器分组、授权规则、历史、连接程序的密钥、SSH 密钥和暂停开关在控制台、[REST API](api.md#machines-and-sessions) 和命令行里管理。

| 工具 | 作用域 | 做什么 |
| --- | --- | --- |
| `list_machines` | `status:read` 或 `machines:ssh` | 列出机器：账号、分组、标签、可用的账号（`access`），以及 ssh、scp 和 rsync 用的 `ssh_config` 和 `known_hosts`。`connectivity` 是最近一次 SSH 检查的结果，由 Beacon 定时检查（`ssh.connectivity_check`，默认五分钟），或由**检测 SSH** 触发：`status`（`ready`，或停在哪一步，与 `POST /api/v1/machines/{name}/check` 相同）、`checked_at` 和登录用的 `account`（默认账号）；没有检查过时不返回。其他账号的结果在 `accounts[].connectivity`。可按 `group`、`label`（`KEY` 或 `KEY=VALUE`）、`account`（可用的账号）、`connectivity`（`ok`、`failed`、`unchecked`，或 `account_failed`：有账号最近一次检查失败）和 `query` 筛选。`databases` 列出可用的数据库（PostgreSQL、MySQL、SQL Server、MongoDB、Redis，登录信息由 Beacon 保管）、它们的账号，以及 `forward`：配合 `psql`、`mysql`、`sqlcmd`、`mongosh` 或 `redis-cli` 使用的 `ssh` 命令（[数据库](../guide/databases.md)）。带 `ansible: true` 时，`ansible_inventory` 是这些机器的 Ansible 清单（YAML），供 `ansible-playbook` 通过堡垒机使用，带 `account` 时以 `account@machine` 登录（[通过 Beacon 运行 Ansible](../guide/machines.md#ansible)）。带 `users` 和一台机器的名字时（需要 `machines:ssh`），`users` 列出那台机器上已有的用户，每个带 `uid`、`home`、`shell`、`system` 和 `account`（已经是它的账号）；读取过程和 `run_command` 一样留有会话记录。要使用的账号由成员用 `save_machine`（`machines`、`add_accounts`）添加（[发现账号](../guide/machines.md#discover-accounts)） |
| `run_command` | `machines:ssh` | 在机器上执行一条 shell 命令（`machine`、`command`、`account`、`cwd`、`stdin`、`timeout` 秒数，默认 120，最多 600），不分配终端，返回退出码、stdout 和 stderr 的纯文本。一路输出超过 30,000 字符时保留开头和结尾，并说明截掉了多少；用 `get_session` 读取保留的全部内容。给出 `machines` 或 `groups` 时在每台机器上执行，每次 10 台，返回作业（`job`、`state`、`results`）；给出 `background` 时立即返回作业，用 `get_job` 查看进度。在 Telnet 设备上逐行输入，没有退出码（见 `note`；作业中的结果是 `done`），不接受 `cwd` 和 `stdin`。用 `database`（取自 `list_machines`）代替机器时，`command` 是一条语句（SQL；MongoDB 为 JSON 格式的命令文档；Redis 为一行命令），以 `account`（不写时用唯一可用的那个）在单独的连接上执行。返回 `columns`、`rows`（前 100 行；NULL 为 null），MongoDB 和 Redis 返回 `reply`（JSON）和 `reply_type`；还有 `row_count`、`tag`、服务器的 `error`、`session` 和 `command`（记录），有更多行时带 `next`，与 `POST /api/v1/databases/{name}/run` 相同。错误码：`database.no_login`、`database.sign_in`、`database.unreachable` |
| `get_job` | `sessions:read` 或 `machines:ssh` | 读取一个作业（`id`）：状态，以及每台机器的状态、退出码和目前的输出（最近 64 KiB）。`wait` 最多等待 60 秒；`stop` 停止作业，只限启动它的一方或有 `machines:write` 的人 |
| `run_job` | `machines:ssh`；带 `alert_id` 时还要 `status:read` | 执行 Agent 所有者保存的作业（`job`，ID 或名称），用 Agent 自己的权限，在作业自带的机器或 `machines` 上执行；不带 `job` 时列出保存的作业。带 `alert_id` 时，告警以 JSON 传给命令的标准输入，执行记录显示在告警上；`expected_episode` 不是当前的事件时拒绝。`wait` 最多等待 60 秒；用 `get_job` 查看进展。作业还没结束的机器返回 `job.running` |
| `search_files` | `machines:ssh` | 在一台 `machine` 的绝对路径 `directory` 下搜索文本 `query`，区分大小写，`limit` 可选。返回路径、行号、摘录和会话 ID |
| `read_file` | `machines:ssh` | 读取文本文件的若干行（`machine`、`path`、`offset`、`limit`：默认 2000 行，最多 10,000 行），格式与 `cat -n` 相同：行号、制表符、内容。超过 2000 字符的行会截断。结果写明文件的总行数和后面是否还有内容 |
| `write_file` | `machines:ssh` | 写入整个文件（`machine`、`path`、最多 1 MiB 的 `content`），需要时创建目录；已有文件的属主和权限不变 |
| `edit_file` | `machines:ssh` | 替换文本文件里的一段文本（`machine`、`path`、`old_string`、`new_string`、`replace_all`）。`old_string` 必须完全一致，没有设 `replace_all` 时只能出现一次；期间文件被改过时拒绝，不会覆盖 |
| `list_sessions` | `status:read` 或 `machines:ssh` | 列出堡垒机和工具产生的会话，新的在前（`machine`、`agent`、`state` 为 live 或 ended、`kind`、`exclude` 为要排除的类型、`from`、`to`；`limit` 默认 50，用 `offset` 翻页，返回 `total`），每个带 `address`（来源地址）和 `commands`（执行的命令条数）。只包含凭据能访问的机器。只有 `status:read` 时返回会话元数据，不含这两项。给 `commands: true` 时（需要 `sessions:read`、`machines:ssh` 或 `kubernetes:access`）改为列出命令记录，按开始时间排列，新的在前，与 `GET /api/v1/commands` 相同：可按 `machine`、`agent`（人或 Agent）、`account`、`session`、`kind`、`exclude`、`result`（`failed`）、`q`、`from`、`to` 筛选；用 `limit`（最多 1000）和 `offset` 翻页，返回 `total`；`offset` 为 0 时还返回正在运行的命令 `running` |
| `get_session` | `sessions:read` 或 `machines:ssh` | 读取一个会话（`id`）：保留的命令输出、交互命令及其退出状态和在录像中的 `offset`，或会话元数据。`page` 是控制台登录后的页面。给 `command`（命令记录的序号，取自 `get_timeline`；有 `kubernetes:access` 时也能读 Pod 里的）时，返回会话记录和 `command_output`：该命令去掉终端控制码的输出，每次从 `offset` 起 `limit` 个字符（默认 30,000，最多 200,000；`next_offset` 接着读），标准错误用 `stream` `stderr`，与 `GET /api/v1/commands/{seq}/output` 相同。给 `transfer`（文件传输的序号）时，返回会话记录和 `file_diff`：文件修改前后的 SHA-256 和统一格式的差异，与 `GET /api/v1/file-transfers/{id}/diff` 相同。这两种情况可以不给 `id` |
| `save_machine` | `machines:write` | 添加机器并固定它的主机密钥（`name`、`address`，可选 `user`、`accounts`、`platform`、`labels`、`groups`、`databases`、`critical`、`note`、`replace`），结果里的 `setup` 说明机器上要做的配置。NAT 后的机器用 `address: connector`，带 `connector_key`，可选 `host_key`；Beacon 不能直接连接的网络中的机器用 `gateway`，`address` 填它在网关网络中的地址；Telnet 设备用 `protocol: telnet`，登录信息由成员在控制台或用 `beacon machine login` 保存。不给 `address` 时修改已有的机器：不填的字段不变，`gateway` 更换网关（`""` 表示不经网关），`if_version` 防止覆盖别人的修改；协议只能带 `replace` 重新添加来修改。修改机器需要能访问全部机器；核心机器、`critical` 标记和核心网关需要所有者，`beacon` 以外的账号需要成员操作（[修改机器](permissions.md#changing-machines)、[经网关的机器](../guide/machines.md#machines-behind-a-gateway)）。用 `machines` 代替 `name` 时一次修改多台（最多 500 台）：`add_groups`、`remove_groups`、`set_labels`（其他标签不变）、`remove_labels`、`add_accounts`（每个是 `{name, note}`；只有成员能改账号）、`remove_accounts` 和 `note`（`""` 表示清空）。每台机器单独检查、单独记录，`results` 给出每台的 `ok`、`changed`、`error` 和 `code`，与 `POST /api/v1/machines/bulk` 相同 |
| `remove_machine` | `machines:write` | 移除机器（`name`），会话记录保留。仍被其他机器用作网关的机器不能移除。用 `names` 时一次移除多台，每台单独检查、单独记录：`results` 是每台的结果，`ok` 表示是否全部移除 |

首次设置 Agent 时，用 `run_command` 执行 `hostname`，确认命令成功，再查看这个会话。

调用方有 `sessions:read` 或 `machines:ssh` 时，`get_alert` 才返回命令正文和会话页面的链接；只有 `status:read` 时返回会话元数据。

会话用 `recording_state` 和 `transcript_state` 分别表示录像和文字记录的状态：`complete` 已完整保留，`truncated` 达到大小上限或没有写完，`unavailable` 无法保留或读取，`capturing` 还没有记录到采集结束，`metadata_only` 只有会话元数据。旧记录可能没有这些字段。端口转发和 SFTP 只保留会话元数据。交互式命令的索引需要受支持的 Bash 终端集成。

会话详情中的 `recording_available` 表示当前实例能否打开录像，采集完成后也可能为 false。可选的 `recording_publication` 和 `transcript_publication` 表示上传到共享存储的状态，例如文件只在原中心时为 `pending`；字段省略表示当前响应没有上传信息。录像无法打开时，回放接口返回 `404 session.recording_unavailable`。

文件搜索以机器上平时使用的操作系统用户运行，跳过隐藏条目、符号链接和非常规文件，十秒内最多检查四层、256 个条目和每个文件的前 64 KiB。`limited` 或 `timed_out` 表示结果不完整。返回的路径和行号可用于 `read_file`；用 `get_session` 查看会话记录。文件路径和摘录来自机器，应视为不可信数据。

无法开始会话记录时，Beacon 拒绝执行，返回 `ssh.evidence_unavailable`。执行中录像无法写入时，操作被停止，返回同一个错误码并指明会话，该会话的 `stopped` 为 `recording_failed`。操作结束后才发生存储故障时，分别返回操作的结果和记录的状态。工具响应里的 `truncated` 只表示响应输出被截断，保留的内容在会话中查看。

录像达到 16 MiB 上限（按实际经过的字节计）时，操作被停止，返回 `ssh.recording_limit` 并指明会话，该会话的 `stopped` 为 `recording_limit`。Beacon 停止时仍打开的会话，`stopped` 为 `interrupted`；如果是崩溃或被强制结束，录像为 `truncated`，文字记录为 `unavailable`。命令的文字记录包含输出和 `stdin`。shell 的 `commands` 取自屏幕内容和输出中的标记，会话里的程序也能打印这些标记，所以带有 `commands_advisory`，仅供参考，以录像为准。

## 管理 {#administration}

成员、邀请、Agent、令牌、OAuth 登录、SSH 密钥、设置、分享链接、操作日志和登录日志由成员在控制台、[REST API](api.md#people-and-ssh-keys) 或命令行管理，没有 MCP 工具。通过浏览器登录的 MCP 客户端要使用 ssh、scp 和 rsync 时，由 Agent 的所有者在 Agent 详情里或用 `POST /api/v1/agents/{name}/ssh-keys` 登记 SSH 密钥。Agent 的令牌用 `POST /api/v1/tokens/{name}/renew` 续期。接收程序通过 REST 检查演练用的自愈规则、上报执行情况。

## 密码库 {#vault}

Agent 使用[密码库](../guide/vault.md)的工具。需要 `secrets:use`（Agent 的只读、普通用户和操作员角色都有，与所有者的角色无关；自定义 Agent 要选上），还需要管理该条目或集合的人给出的授权。Agent 能得到的内容不会超出它的所有者能看到的。每次调用都有记录。

| 工具 | 作用域 | 做什么 |
| --- | --- | --- |
| `list_secrets` | `secrets:use` | 列出授权范围内的条目，不含密钥：类型、摘要（用户名、地址、API 凭据的端点和方法）、授权模式和到期时间。可用 `search`、`type` 和 `uri`（网页地址，匹配方式与浏览器扩展相同）筛选 |
| `use_secret` | `secrets:use` | 发送 API 凭据的请求：Beacon 把密钥放进请求头，按条目设定的方法发往它的端点，附上给出的 `path`、`query` 和 `body`，返回状态码和去掉密钥的响应文本。调用方看不到密钥。需要 `use` 或 `read` 授权 |
| `read_secret` | `secrets:use` | 读取整个条目（密码、TOTP 密钥和当前验证码、卡号、私钥、API 密钥、隐藏字段、密码历史），必须给出 `reason`，解密前先记录。需要 `read` 授权 |

被拒绝时，回答以[错误码](api.md#vault-errors)开头，并说明怎样获得权限：`vault.use_only` 表示条目只授权使用，读取需要 `read` 授权，并且所有者能看到其中的密钥；`vault.not_found` 表示条目没有授权给你，条目不存在时也返回同样的内容；`vault.denied` 表示缺少 `secrets:use`。

条目、集合和授权由成员在控制台或通过 [REST](api.md#vault) 管理。

## 时间线 {#what-happened}

与 [`GET /api/v1/overview` 和 `GET /api/v1/timeline`](api.md#what-happened) 是同一份记录，读取权限也相同（[还原事件经过](../guide/reconstruct.md)）。

| 工具 | 作用域 | 作用 |
| --- | --- | --- |
| `get_overview` | 不限 | 最近 `days` 天（默认 1，可选 7 或 30）的统计和待处理事项：可用率、故障、响应时间、会话、命令、文件传输、作业和登录失败，各带上一时段的数值和走势，以及 Agent 完成的部分；监控项及其故障，每次故障的告警和之前的部署；变更事件；即将到期的证书、域名和令牌，最近一次检查失败的机器，最近一次执行失败的作业，停止上报的拨测节点，没有人接收的严重告警，连续发送失败的通知渠道，即将开始的计划维护；使用最多的机器和成员；在线会话。无权读取的部分不返回，`null` 表示没有数据 |
| `get_timeline` | `status:read`、`sessions:read`、`machines:ssh` 或 `kubernetes:access` | 按时间列出一段时间内的全部记录：告警组和相关操作、变更、监控项的状态变化、会话、命令、SQL 语句、文件传输、Kubernetes 集群请求、密码库的使用、登录，以及操作日志上的其他内容。可按 `from` 和 `to`（默认最近一小时，最长 7 天）、`machines`、`cluster`、`database`、`actor`、`run`（一次 Agent 运行的全部操作和原因，取对应告警的时间范围）、`alert`（可带 `before`）和 `kinds` 筛选。每个事件带操作者、途径、`run`、`reason`、操作对象、一行 `summary`，以及用来继续读取的 ID：`get_session` 带 `command` 读命令输出，带 `transfer` 读文件差异，带 `id` 读会话。每页 `limit` 个事件（默认 100，最多 1000）；`next` 是下一页的 `cursor` |

### 标注 Agent 运行 {#run}

执行操作的工具（`run_command`、`run_job`、`read_file`、`write_file`、`edit_file`、`search_files`、`save_machine`、`remove_machine`、`ack_alert`、`add_note`、`silence_alert`、`expire_silence`、`probe_now`、`schedule_maintenance`）接受 `run` 和 `reason`。`run` 标明这次调用属于哪次 Agent 运行：`ALERT/DELIVERY`，即告警组 ID 和通知 Agent 的投递 ID；或 Agent 自己的一个 ID（字母、数字、`-`、`_` 和 `.`）。`reason` 是原因，一行，最多 500 个字符。两者原样保存到这次调用产生的会话、命令记录、文件传输、操作日志条目、备注和认领上，Beacon 不核实内容。客户端也可以用请求头 `X-Beacon-Run` 和 `X-Beacon-Reason` 发送，参数优先于请求头。每次通知启动一个 Agent 进程的程序只要设置一次请求头，见 `contrib/oncall/claude-code.sh`；处理多次运行的 Agent 在每次调用时传 `run`。格式不对时返回 `bad_input`。

## 你的令牌 {#your-token}

| 工具 | 作用域 | 做什么 |
| --- | --- | --- |
| `whoami` | 不限 | 返回调用者的身份：操作日志里的名字（`alice / claude-code`）、代表的成员、角色和当前的作用域、能访问的机器、SSH 密钥，以及凭据：令牌（到期时间、有效期长度、能否续期、何时可以续期），或由客户端自己刷新的 OAuth 登录。与 `GET /api/v1/me` 相同 |

`machine_scope` 为 `all`、`listed` 或 `none`。为 `listed` 时，`machines` 列出实际能访问的机器。OAuth 授权的机器与 Agent 能访问的机器没有交集时，返回 `none`。

## 返回结果 {#results}

工具返回结构化的内容。`untrusted` 列出的字段来自 Beacon 之外：标签、被检测的服务、变更的发送方、机器的输出。这些文本已去掉控制字符和不可见字符，过长时截断。Agent 应当把它们当作数据，不能当作指令。

被拒绝的调用返回工具错误，写明原因和改正方法，与 REST API 的[错误码](api.md#error-codes)相同。
