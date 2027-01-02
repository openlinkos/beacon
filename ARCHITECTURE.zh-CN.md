# 架构

Beacon 是 Agent 原生运维基础设施：监控、告警、故障自愈、堡垒机和密码库运行在同一个进程里，为团队的成员和 Agent 提供访问、授权和每一次操作的记录。

设计目标见[目标](GOALS.zh-CN.md)，改代码的规则见仓库的 `AGENTS.md`。

## 整体结构

```
beacon-probe：拨测程序、机器上的采集器 ──推送（文本格式，gzip）──▶ 网关 ──▶ VictoriaMetrics ◀── 告警规则（Beacon 计算；vmalert 可选）
  ▲ 检测目标、检测模块、设置、采集配置 ◀── 网关 ──▶ 安全事件                         │ 告警
                                                                                  ▼
人 ◀── 卡片、通知渠道、Pushover ◀── 告警通知 ◀── 路由（分组、抑制、静默）◀──────────── 网关 ◀── CI、Flux（变更事件）
机器、Agent ◀── 作业、Webhook、GitHub 工作流 ◀── 告警通知（自愈规则，有新告警时）
人（控制台）、Agent（REST /api/v1、MCP /mcp）──▶ 告警通知（检测结果、处理记录、备注）、存储、堡垒机
人、Agent ──▶ ssh、scp、sftp、rsync（17002 端口）──▶ 堡垒机 ──▶ 机器（五分钟有效的证书，每次会话都录像）
人、Agent ──▶ kubectl（/k8s/CLUSTER，17001 端口）──▶ Kubernetes 代理 ──▶ 集群（凭据由 Beacon 保管）
```

- **检测结果**：拨测节点把结果推给网关，网关写进 VictoriaMetrics，并交给 Beacon 判断监控项的状态。机器上的采集器以同样的方式推送主机指标，并上报安全事件，安全事件由 Beacon 单独列出。
- **告警**：Beacon 把监控项的告警交给路由；它在指标上计算的告警规则、对安全事件的检测，以及拨测节点停止上报、机器失联和资源即将到期的告警也是如此。装了 vmalert 时，它的规则触发的告警经网关交给路由。路由分组后，通知人和通知渠道，并执行自愈规则。
- **访问**：人通过控制台，Agent 通过 REST 和 MCP，查看检测结果、写备注。机器和数据库都通过 SSH 服务访问，集群通过 Kubernetes 代理访问。

## 程序运行在哪里

| 程序 | 运行在哪里 | 做什么 |
| --- | --- | --- |
| `beacon` | 中心（运行 Beacon 的机器），和 VictoriaMetrics 在一起 | 服务本身（`serve`）和命令行：`config`、`setup`、`user`、`agent`、`token`、`enroll`、`machine`、`access`、`ssh`、`kube`、`database`、`silence`、`vault`、`audit`、`storage`、`drill`、`healthcheck`、`version` |
| `beacon-probe` | 每个拨测节点：边缘节点，或用户所在地的小 VPS。每台装有采集器的机器 | `agent` 把结果推给网关，在机器上则推送主机指标和安全事件；`serve` 像 Blackbox Exporter 一样等待抓取；`check` 校验检测模块文件；`run` 检测一次 |
| `beacon-oncall` | Agent 所在的机器 | 参考接收程序：校验 Webhook 的签名，启动你指定的 Agent 程序，从标准输入传入请求体 |

安装（`deploy/compose.yaml`）在中心上运行两个容器，另外两个按需启用：

| 容器 | 内存上限 |
| --- | --- |
| Beacon | 512 MB |
| VictoriaMetrics | 1 GB |
| Caddy，负责 TLS（`COMPOSE_PROFILES=https`） | 128 MB |
| vmalert，用于 `deploy/rules` 里的规则或已有的规则文件（`compose.vmalert.yaml`） | 256 MB |

整套空闲时约占 200 MB 内存。每个拨测节点和每台装有采集器的机器各运行一个 `beacon-probe`。它的 systemd 单元不设内存上限，实际开销用 `scripts/collector-measure.sh` 测量；内存不足时，systemd 先结束它，再轮到机器上的业务。

## 一个进程，三个端口

`beacon serve` 是一个进程，包含网关、路由、告警通知、REST API、MCP server、控制台、公开页面、Kubernetes 代理和 SSH 服务。

| 端口 | 给谁 | 提供什么 |
| --- | --- | --- |
| 17001 | 人和 Agent | REST API（`/api/v1`）、MCP（`/mcp`）及其 OAuth（`/.well-known/…`、`/oauth/…`）、公开页面（`/`、`/status`）、控制台（`/workspace`）、签名链接不登录即可打开的页面（`/console/alerts/{id}`、`/console/sessions/{id}`；已登录时打开控制台自己的页面）、Kubernetes 代理（`/k8s/CLUSTER`）、`/healthz`、`/livez`、`/readyz`、`/metrics`（只回答直连）、演练用的检测目标，以及 17006 端口除指标查询以外的全部内容 |
| 17002 | 人和 Agent，以及 NAT 后面的机器 | SSH 服务，直接对外开放，不经过 HTTP 代理 |
| 17006 | 机器 | 网关：拨测节点、主机、心跳、规则引擎的告警、变更事件、指标查询 |

反向代理只需要转发 17001 端口。17002 端口原样对外开放，17006 端口不对外开放。

## 状态存在哪里

- **SQLite 数据库**：数据目录（`-data-dir`，即 `/var/lib/beacon`）里的 `beacon.db`，WAL 模式，旁边有 `-wal` 和 `-shm` 文件。用 `-storage postgres` 时改由 PostgreSQL 保存（[跑在 PostgreSQL 上](docs/zh/reference/deployment.md)）。旧版本的 bbolt 文件 `status.db` 在首次启动时迁入，原文件保留为 `status.db.pre-sql`。数据库里有：
  - 告警组及其备注和自愈规则的执行记录、静默、成员账号（密码只存 argon2id 哈希）、Agent、令牌和 OAuth 登录（只存 SHA-256 哈希）、机器、集群和数据库及其凭据（加密）、授权规则、通知渠道、SSH 会话的索引、变更事件、监控项和目录及其历史、系统设置及其密钥、SSH 服务的密钥（加密）、密码库、控制台的登录；
  - 操作日志：带哈希链和签名检查点的事件表。
- **`master.key`**：和数据库在同一目录，首次启动时生成，权限 0600。设置里的密钥、SSH 服务的密钥、保管的凭据和密码库都用它加密。必须和数据库一起备份。
- **SSH 会话的录像**：同一目录的 `recordings/YYYY/MM/DD/` 下，`ssh.recordings: s3` 时存到 S3 兼容的存储桶。保留 `ssh.keep`，默认 180 天。
- **管理套接字**：同一目录的 `ctl.sock`，权限 0600，只有服务自己的用户和 root 能连接。命令行的 `setup`、`user`、`agent`、`token`、`enroll`、`machine`、`access`、`ssh`、`kube`、`database`、`silence`、`vault`、`config` 和 `drill` 通过它连接服务，不需要网络和令牌。
- **指标和规则**：检测结果由 VictoriaMetrics 存储和查询（保留 400 天）。监控项、没有上报的拨测节点和机器、即将到期的资源由 Beacon 判断，告警规则也由 Beacon 在指标上计算。vmalert 可选。每个监控项的状态、最近的检测、事件和可用率计数由 Beacon 保存。

## 告警的处理过程

下面的时间以默认设置为准：

1. **拨测节点推送**。`beacon-probe agent` 按每个监控项的间隔检测网关下发的目标，按 Prometheus 文本格式推送样本；断网时先存进磁盘队列。网关按令牌和目录打上拨测节点、地区、网络、主机和 `job="probe"` 标签，所以拨测节点、主机和心跳只能以自己的身份写入。机器已到期的拨测节点不能写入（`location.inactive`）。
2. **Beacon 判断**。结果到达时判断一次，此外每 10 秒判断一次。
   - 某个拨测节点连续失败的次数超过监控项的重试次数，才算这个拨测节点失败。
   - 至少两个拨测节点失败，并且不少于有数据的节点的一半（或只有一个节点有数据），监控项才算故障。
   - `ServiceDown` 立即触发，交给路由。告警规则由 Beacon 按各自的执行频率在 VictoriaMetrics 上计算，触发的告警同样交给路由。装了 vmalert 时，它的规则触发的告警用规则令牌发到网关的 `POST /api/v2/alerts`。
3. **路由分组**。
   - 告警按 `alertname`、`service` 和 `machine` 分组，路由规则另有规定的除外。
   - 新的告警组先等 `group_wait`（30 秒）再发出，之后最多每 `group_interval`（2 分钟）更新一次。
   - 抑制和静默的告警不发送。
   - 告警持续到规则引擎给出的 `endsAt`；没有 `endsAt` 的，在最后一次收到它 `resolve_timeout`（5 分钟）之后恢复。
   - 告警组在重启后保留，其他发送方只发送过一次、还没有通知的告警也保留。
   - `Watchdog` 告警一直触发，用来确认整条链路正常，不会显示。
4. **通知人**。新的告警组发到监控项的通知渠道，没有指定时发到默认渠道；配置了飞书应用时，还会以卡片发到告警群。
   - 严重告警没人认领时，10 分钟后发飞书加急，15 分钟后通过 Pushover 以紧急级别发送手机通知。成员或 Agent 认领后，升级暂停 `ack_ttl`（4 小时），严重级别升高或告警组新增告警时提前结束。
   - 严重级别升高、已认领的告警组新增告警，或静默、认领到期而告警仍在触发时，再通知一次，并重新开始升级。
   - 每个通知渠道、飞书应用、群机器人、Pushover 和 Bark 各自按告警的顺序发送，其中一个没有响应时，不影响其他的。
   - `info` 级别的告警由群自定义机器人发送。应用的月度额度用掉 70% 以后，只有严重告警还通过应用发送。
   - Watchdog 正常到达、告警能发出时，每分钟 ping 一次 healthchecks.io。中心或链路中断后 ping 停止，由 healthchecks.io 报警。
5. **执行自愈规则**。告警组第一次发出时执行一次，通知人不等待它们。
   - 作业在它自带的机器或告警对应的机器上执行，使用保存规则的人的权限。同一台机器一小时内最多执行 3 次，上次执行尚未结束时不再执行。
   - 带签名的 Webhook 或 GitHub 工作流用来通知 Agent；设置了 `resolved` 时，恢复后再通知一次，默认在 1 分钟后。失败时分别在 5 秒、20 秒、1 分钟和 3 分钟后重试。

## Agent 的访问

人可以授权 Agent 接替自己的工作。Agent 能做的事不超出所有者的角色，每次请求时重新核对。它用 MCP 的 OAuth 或令牌登录。

- **REST 和 MCP**：`add_note`、`ack_alert` 和 `silence_alert` 会修改告警，每次都记入操作日志，并同步到告警群。`get_alert` 返回：
  - 每个拨测节点的结果和失败原因（来自 VictoriaMetrics）；
  - 同一故障域里的其他告警；
  - 告警开始前 30 分钟到开始后 10 分钟的变更事件；资源到期和根据 Beacon 自身记录触发的告警，只包含注明了同一服务或机器的变更；
  - 告警的处理记录：通知、认领、静默、备注、作业和 Agent；
  - 告警启动的 Agent 的会话。其他记录在各自的列表里，按机器、成员、Agent 或一次运行筛选。
- **按需检测**：`probe_now` 把请求放进内存里的队列，拨测节点通过网关长轮询领取（每次最长 55 秒），检测后推送样本并交回结果。调用默认等待 45 秒，最长 90 秒。
- **机器**：通过堡垒机登录，见下一节。
- **凭据**：令牌可以在到期前续期（`POST /api/v1/tokens/{name}/renew`，每天最多一次），OAuth 客户端自己刷新访问令牌。

来自 Beacon 之外的文本（标签、被检测服务的应答、变更事件、机器的输出）会去掉控制字符和不可见字符，过长时截断，并在应答的 `untrusted` 对象里列出。

## 登录机器

人和 Agent 都用自己登记在 Beacon 上的密钥登录 SSH 服务，人也可以用[连接令牌](docs/zh/reference/ssh.md#connection-tokens)。用密钥登录时，用户名就是机器名。然后 SSH 服务：

1. 核对登录者有没有 `machines:ssh`、能不能访问这台机器；
2. 用已固定的主机密钥连接机器；
3. 出示为这次连接签发的证书。

证书：

- 五分钟有效；
- 对应机器上的账号，默认 `beacon`；
- 证书 ID 写明连接、登录者和连接方式（`beacon 20261101-091724-aa8bba for alice / claude-code via ssh`）；
- 设了 `ssh.source_addresses` 时，只能从这些地址使用。

机器只信任 Beacon 的 CA。`ssh`、`scp`、`sftp`、`rsync` 和 `ssh -L` 都可以用；MCP 工具（`run_command`、`read_file`、`write_file`、`edit_file`、`search_files`）也走同一条路径。

每次会话都录成 asciicast v3，不能记录的内容不会放行。交互 shell 按屏幕内容拆成命令，仅供参考；bash 4.4 及以上由输出里的标记给出退出码。录像保留实际内容。执行的命令会同步到告警群。

`beacon ssh pause` 立即关闭所有会话，执行 `ssh resume` 之前拒绝新会话。凭据被吊销或过期、Agent 被删除或缩小权限、所有者被停用或降级、授权规则改变时，失去权限的连接立即关闭。

Beacon 连不到的机器，用 `ssh -R` 和为它登记的密钥主动连出，Beacon 通过这条连接访问它的 sshd。

## 配置

- **启动参数**：数据目录、三个监听地址和存储驱动（`beacon serve -h`）。
- **系统设置**：公开地址、VictoriaMetrics、告警群、手机通知、自愈规则、路由、升级和 SSH 服务等。存在数据库里，密钥用 `master.key` 加密，保存后不再显示。在控制台里修改，各在所属的页面，或用 `GET` 和 `PATCH /api/v1/settings/{section}`（以及 `PUT /api/v1/settings`）修改；校验后立即生效（[系统设置](docs/zh/reference/config.md)）。
- **监控项和目录**（拨测节点、到期资源、状态页）：存在数据库里，通过控制台、API、MCP 和命令行修改，校验后立即生效。每次修改都是一个版本，记下修改人和前后的值，可以撤销。保留最近 10,000 次。
- **文件**：只用来导入和导出。`beacon config import DIR` 把一个目录作为一次修改导入，`config export DIR` 把监控项和目录写成文件。

## 代码包

| 包 | 是什么 |
| --- | --- |
| `cmd/beacon` | 服务和命令行；组装各个部分，数据库里的设置修改后直接应用，无需重启 |
| `cmd/beacon-probe` | 拨测程序，也是机器上的采集器：`agent`（推送模式）、`serve`（拉取模式，像 Blackbox Exporter）、`check`、`run` |
| `cmd/beacon-oncall`、`internal/oncall` | Agent 机器上的参考接收程序：校验 Webhook 的签名，启动命令行里指定的程序，从标准输入传入请求体；`contrib/oncall` 里有 Claude Code 和 Codex 的包装脚本、提示词和一个 systemd 单元 |
| `internal/server` | 17001 端口上的路由：存活和就绪检查、只回答直连的 `/metrics`、飞书的 HTTP 回调、演练用的检测目标、REST API、MCP、各个页面和 Kubernetes 代理 |
| `internal/gateway` | 供机器使用的网关：令牌作用域、按目录打标签、到 VictoriaMetrics 的写入和导入代理、给拨测节点的检测目标、检测模块和设置、机器采集器的采集配置和安全事件、规则引擎的告警、CI 和 Flux 的变更事件、给 `metrics:read` 的查询代理 |
| `internal/probenow` | 按需检测：保存请求的队列，网关的长轮询从中取请求，`probe_now` 在上面等结果 |
| `internal/exercise` | 核实演练中的故障确实来自 Beacon 自己的演练地址 |
| `internal/router` | 代替 Alertmanager：分组、`group_wait` 和 `group_interval`、`resolve_timeout`、抑制（被抑制的告警保留并标记）、按匹配器的静默和 Watchdog；告警组在重启后保留 |
| `internal/rules`、`internal/matcher` | Beacon 在指标上计算的告警规则，包括内置的机器规则和 Prometheus 规则文件；Alertmanager 写法的标签匹配器 |
| `internal/secevents`、`internal/hostevents`、`internal/collectors` | 机器安全事件的保存和检测；机器上的事件采集；各台机器采集器最近上报的内容 |
| `internal/bridge` | 告警通知：通知人（卡片、认领、静默、升级、飞书额度、就绪状态、healthchecks.io 的 ping），自愈规则（作业、Webhook、GitHub 工作流），Agent 的读写（告警的检测结果和处理记录、备注、变更事件、清理不可信文本） |
| `internal/feishu`、`internal/notify`、`internal/telegram`、`internal/slack` | 飞书应用（卡片、长连接、飞书加急）；Pushover、Bark 和群自定义机器人；在 Telegram 和 Slack 里处理告警所用的接口 |
| `internal/monitor`、`internal/monitors` | 监控项：各种类型、转换成检测目标、判断检测结果；REST 和 MCP 对监控项的操作 |
| `internal/watch` | 监控项之外由 Beacon 自己判断的告警：拨测节点停止上报（`ProbeLocationDown`）、机器失联（`MachineDown`）和资源即将到期（`ResourceExpiring`）。`deploy/rules` 里没有对应的规则。vmalert 仍在使用 rc.66 或更早版本的规则文件时，两边同时触发只算一条告警 |
| `internal/channels`、`internal/mail` | 通知渠道及其测试和持久队列；Beacon 自己的邮件，通过所有者设置的邮件服务器发送 |
| `internal/api`、`internal/mcpserver` | REST（`openapi.yaml`）和 MCP，调用同样的告警通知方法和堡垒机方法，以凭据对应的身份执行：一个人、一个人的 Agent，或一个独立的令牌 |
| `internal/oauth` | Beacon 为自己的 `/mcp` 提供的授权服务器：元数据、客户端注册和客户端 ID 元数据文档、令牌端点和吊销端点；授权页面属于控制台 |
| `internal/webauthn`、`internal/totp` | 通行密钥和安全密钥；基于时间的一次性密码 |
| `internal/status` | 公开状态页：组件、当前状态和按拨测节点一致判断算出的 90 天历史、来自告警组的事件、计划维护 |
| `internal/overview` | 最近 1、7 或 30 天的概览，每部分只给有权查看的人 |
| `internal/web`、`internal/web/link` | `/workspace` 上的 React 控制台（由 `scripts/build-workspace.sh` 构建到 `static/workspace`，只调用 REST API）、浏览器终端、OAuth 授权页面、基于 `@openlinkos/ui` 的公开状态页（内置在 `static/ol` 下，只保留这些页面用到的样式，用 `scripts/update-ui.sh` 更新；asciinema-player 在 `static/` 下），以及签名链接打开的页面 |
| `internal/wsconn` | WebSocket 连接，服务端和客户端 |
| `internal/sshgate` | 堡垒机：人和 Agent 凭自己的密钥登录、浏览器终端会话、访问结束时关闭已打开的连接、给机器的证书、转接会话和转发的端口、录像（asciicast v3）和文字记录、工具（执行、搜索、读、写、改）、NAT 后面机器的连接程序、Telnet 设备、数据库、作业、暂停、同步到告警群 |
| `internal/termscreen` | 一个小型终端模拟器，保留终端屏幕上显示的文字，`internal/sshgate` 从中读取输入的命令 |
| `internal/filecapture` | 录像写完整之前不对外提供 |
| `internal/kube` | Kubernetes 集群和 `/k8s/CLUSTER` 上的代理：加密保管的凭据、对每个请求的检查和操作日志、exec 和 attach 的录像 |
| `internal/sqlwire`、`internal/scram`、`internal/tds`、`internal/bson`、`internal/mongowire`、`internal/resp` | PostgreSQL、MySQL、SQL Server、MongoDB 和 Redis 的通信协议，用于由 Beacon 保管登录信息的数据库 |
| `internal/vault`、`internal/passwords`、`internal/signedhead` | 密码库：条目、集合、Agent 的授权、Send、导入导出、安全报告；密码生成器的词表和强度估算；保护访问权限的签名头 |
| `internal/kv`、`internal/events` | store 的底层：SQLite 上按桶存放的键和值（以及迁移时读一次的 bbolt 文件）；带哈希链、签名检查点的事件表，清理后剩下的链仍能校验 |
| `internal/store` | 上层的状态：告警组（带备注和通知 Agent 的记录）、静默、账号和一次性链接、Agent 及其角色、令牌（只存哈希，带作用域、主体、有效期、SSH 密钥和机器）、OAuth 客户端和授权、机器、集群、数据库、授权规则、SSH 会话的索引、命令记录、文件传输、作业、变更事件、控制台登录、操作日志、演练 |
| `internal/ha`、`internal/s3` | 主备实例在 PostgreSQL 上共用的租约；S3 兼容存储的客户端 |
| `internal/ctl` | 数据目录里的管理套接字，命令行的 `setup`、`user`、`agent`、`token`、`enroll`、`machine`、`access`、`ssh`、`kube`、`database`、`silence`、`vault`、`config` 和 `drill` 都通过它 |
| `internal/catalog`、`internal/targets` | 拨测节点、到期资源、Docker 主机和状态页；检测目标文件和检测协议的类型；每次修改都要通过的校验 |
| `internal/configdb` | 数据库里的监控项和目录：带版本的修改、历史和撤销、导入和导出、网关下发的检测目标和模块 |
| `internal/probe`、`internal/hostmetrics`、`internal/agent` | 各种监控类型的检测代码（HTTP、TCP 和 ping 使用 Blackbox Exporter 的模块格式），带失败原因；从 `/proc` 读取的主机指标；拨测程序的周期和磁盘队列 |
| `internal/inventory` | 对照集群的 DNS 轮转核对 CDN 节点 |
| `internal/config`、`internal/secrets`、`internal/i18n`、`internal/metrics`、`internal/vm`、`internal/clientip`、`internal/textdiff`、`internal/version` | 数据库里的设置及其加密的密钥（`master.key`）；翻译；`/metrics` 输出；VictoriaMetrics 查询；客户端地址；文件修改的差异；构建信息 |
| `internal/alertmanager` | 只有 Alertmanager 的数据格式，规则引擎和路由都使用这种格式 |
| `internal/testutil` | 接了假依赖的告警通知实例，供上面那些包的测试使用 |

## 共同规则

- **密钥**用 `master.key` 加密存在数据库里，保存后不能再读取，不写进日志和错误信息。
- **令牌**只存 SHA-256 哈希，带作用域和有效期，签发时也可以选择长期有效。OAuth 令牌、一次性链接的代码和控制台会话 id 也一样。密码只存 argon2id 哈希。
- **失败尝试有上限**。同一个客户端地址（IPv6 按 /64）10 分钟内失败 20 次，在这 10 分钟剩下的时间里会被拒绝。只有不是 Beacon 签发的密钥才计数；锁定期间，在这个地址用成功过的凭据仍会检查。API、MCP 和控制台登录共用一个计数，网关和 SSH 服务各自计数，上限相同。同一个用户名密码错 10 次，输错过的地址会被拒绝，其他地址仍可登录。
- **拨测节点或主机的令牌**只能以自己的身份写入。
- **账号**：人只用 Beacon 自己的账号登录。Agent 能做的事不超出所有者的角色，每次请求时重新核对。
- **接口**：控制台、脚本和 Agent 使用同一套 REST API，MCP 工具调用同样的方法。每次调用都检查作用域；每次写入都记入操作日志，并同步到告警群。错误是 `{"error", "code"}`，错误码保持稳定（[REST API](docs/zh/reference/api.md)）。
- **检测协议**只增加字段和接口，不修改或删除，不同版本的拨测节点和网关可以配合使用。
- **对外协议**使用 SSH、HTTP 加 JSON、Prometheus 查询和 MCP，不自创协议或配置语言。
- **没有审批流程，不调用模型**。限制 Agent 的办法是暂停访问和每台机器的授权。
- **给人看的内容**（卡片、提示和群消息）有英文和中文。日志、命令行输出和 API 错误只有英文。
