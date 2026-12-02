---
sourceHash: sha256-edf88811
---

# 架构

这一页讲 Beacon 的哪个部分做什么。告警没送到、Agent 上不了机器的时候，它告诉你该去看哪里。它写给运行 Beacon 的人，也写给参与开发的人。

内容按事情发生的顺序展开：

- 什么程序跑在哪里；
- 状态存在哪里；
- 一条告警怎样从检测点走到人和 Agent 那里；
- Agent 怎样拿到证据、怎样上机器；
- 配置放在哪里；
- 每个代码包负责什么；
- 所有部分都遵守的规则。

Beacon 为什么这样设计，见[目标](goals.md)。改代码的规则在仓库的 `AGENTS.md` 里。

## 全貌 {#the-whole-picture}

```
beacon-probe 检测程序 ──推送（文本格式，gzip）──▶ 网关 ──▶ VictoriaMetrics ◀── vmalert（规则）
  ▲ 检测目标、检测模块、设置 ◀── 网关                                              │ 告警（Alertmanager API v2）
                                                                                  ▼
人 ◀── 飞书卡片、Pushover ◀── 桥 ◀── 路由（分组、抑制、静默）◀── 网关 ◀── CI、Flux（变更事件）
Agent ◀── webhook、workflow 触发 ◀── 桥（新告警叫醒它们）
Agent ──▶ REST /api/v1、MCP /mcp ──▶ 桥（证据、时间线、备注）、存储、SSH 通道
Agent ──▶ ssh、scp、sftp、rsync（17002 端口）──▶ SSH 通道 ──▶ 机器（五分钟有效的证书；每次会话都录像）
```

图里有三股流向：

- **结果往上走**。每个检测点推送给网关，网关写进 VictoriaMetrics，并把每条结果交给 Beacon 自己对监控的判断。
- **告警往回走**。Beacon 判断每个监控，把触发的告警交给路由，就像 vmalert 经网关送来其他规则的告警一样。路由把它们分组，桥通知人、通知渠道和 Agent。
- **Agent 从外面进来**：通过 REST 和 MCP 取证据、写备注，通过 SSH 通道上机器。

## 什么跑在哪里 {#what-runs-where}

三个程序，都用 Go 写，不依赖 cgo：

| 程序 | 跑在哪里 | 做什么 |
| --- | --- | --- |
| `beacon` | 中心（运行 Beacon 的机器），和 VictoriaMetrics、vmalert 在一起 | 服务本身（`serve`）和它的命令行：`config`、`setup`、`user`、`agent`、`token`、`enroll`、`machine`、`access`、`ssh`、`silence`、`vault`、`audit`、`storage`、`drill`、`healthcheck`、`version` |
| `beacon-probe` | 每个检测点：边缘节点，或者用户所在地的小 VPS | `agent` 把结果推给网关；`serve` 像 Blackbox Exporter 一样等别人来抓取；`check` 校验检测模块文件；`run` 检测一次 |
| `beacon-oncall` | Agent 所在的机器 | 参考实现的接收程序：核对钩子的签名，启动你指定的 Agent 程序，把载荷交给它的标准输入 |

参考部署（`deploy/`）在中心上跑四个容器：

| 容器 | 内存上限 |
| --- | --- |
| Beacon | 256 MB |
| VictoriaMetrics | 1 GB |
| vmalert | 256 MB |
| Caddy，在前面做 TLS | 128 MB |

整套空闲时约占 200 MB 内存。每台检测机器跑一个 `beacon-probe`，常驻内存 15 到 20 MB，systemd 给它的上限是 64 MB。

## 一个进程，三个端口 {#one-process-three-ports}

`beacon serve` 是一个进程，里面有网关、路由、桥、REST API、MCP server、控制台和公开页面，以及 SSH 通道。它监听三个端口：

| 端口 | 给谁 | 谁来回答 |
| --- | --- | --- |
| 17001 | 人和 Agent | REST API（`/api/v1`）、MCP（`/mcp`）及其 OAuth（`/.well-known/…`、`/oauth/…`）、公开页面（`/`、`/status`）、控制台（`/workspace`）、签名链接不登录即可打开的页面（`/console/alerts/{id}`、`/console/sessions/{id}`；已登录时打开控制台自己的页面）、`/healthz`、`/livez`、`/readyz`、`/metrics`（只回答直连）和演练用的检测目标 |
| 17002 | Agent，以及 NAT 后面的机器 | SSH 通道：普通的 SSH，直接对外开放，不走 HTTP 代理 |
| 17006 | 机器 | 网关：检测点、主机、心跳、规则引擎的告警、变更事件、指标查询 |

在参考部署里，Caddy 把 17001 端口放在 `https://status.example.com`，把 17006 端口放在 `https://metrics.example.com`。17002 端口原样对外开放。

## 状态存在哪里 {#where-state-lives}

- **一个 SQLite 数据库**：数据目录（`-data-dir`，即 `/var/lib/beacon`）里的 `beacon.db`。它以 WAL 模式写入，所以旁边有它的 `-wal` 和 `-shm` 文件。用 `-storage postgres` 时，改由 PostgreSQL 保存同样的内容（[跑在 PostgreSQL 上](../self-hosting/postgres.md)）。跑过早先版本的中心，首次启动时把 bbolt 文件 `status.db` 迁进来，旧文件保留为 `status.db.pre-sql`。数据库里有：
  - 按原来的桶存成键和值的：告警组及其备注和唤醒 Agent 的记录、静默、成员的账号（密码只存 argon2id 哈希）、他们的 Agent、令牌和 OAuth 登录（只存 SHA-256 哈希）、机器、SSH 会话的索引、变更事件、监控和目录及其历史、系统设置及其密钥和 SSH 通道的密钥（加密）、密码库、控制台的登录；
  - 审计日志：一张带哈希链和签名检查点的事件表。
- **`master.key`**：在它旁边，首次启动时生成（权限 0600）。设置里的密钥、SSH 通道的密钥和密码库都用它加密。备份数据库时一起备份。
- **SSH 会话的录像**：放在它旁边的 `recordings/YYYY/MM/DD/` 下（`ssh.recordings: s3` 时放在 S3 兼容的存储桶里），保留 `ssh.keep` 这么久（默认 180 天）。
- **管理套接字**：同一目录下的 `ctl.sock`，权限 0600。命令行通过它连到运行中的服务，所以 `setup`、`user`、`agent`、`token`、`enroll`、`machine`、`access`、`ssh`、`silence`、`vault`、`config` 和 `drill` 既不需要网络，也不需要令牌。只有服务自己的用户和 root 能连上。机器的令牌在这里创建，创建第一个账号用的初始化链接也从这里来。
- **指标和规则不归 Beacon 管**：检测结果由 VictoriaMetrics 存储和查询（参考部署保留 400 天），监控以外的规则由 vmalert 计算。每个监控的状态、最近的检测、事件和可用率计数由 Beacon 自己保存。

## 一条告警走过的路 {#an-alerts-path}

从服务出故障，到人和 Agent 知道这件事。下面按参考规则和默认设置来讲：

1. **检测点推送**。`beacon-probe agent` 每分钟检测一遍网关下发的检测目标，把样本按 Prometheus 文本格式推上来；断网时先存进磁盘队列。它的令牌写明了它是哪个检测点。网关按目录给它写入的所有数据打上检测点、地区、网络和主机标签，再按令牌的种类打上 `job="probe"`。所以一个检测点冒充不了另一个，主机或心跳也冒充不了检测点，机器已经到期的检测点根本写不进来（`location.inactive`）。
2. **Beacon 判断**。检测结果一到就判断每个监控，之后每 10 秒再判断一次。
   - 某个检测点对一个监控连续失败的次数超过监控的重试次数，才算这个检测点失败。
   - 至少两个检测点失败，并且不少于有数据的检测点的一半（或者只有一个检测点有数据），监控才算故障。
   - `ServiceDown` 立即触发，像规则引擎的告警一样交给路由。送达时间还受检测周期和告警路由影响。vmalert 仍然计算其他规则，用规则令牌把触发的告警发到网关的 `POST /api/v2/alerts`。
3. **路由分组**。Alertmanager 的活由 Beacon 自己做：
   - 告警按 `alertname` 和 `service` 分组，路由规则另有规定的除外。
   - 新的告警组先等 `group_wait`（30 秒），看还有没有别的告警进来，再发出去。之后最多每 `group_interval`（2 分钟）更新一次。
   - 抑制和静默会压住它们匹配的告警。
   - 一条告警一直触发到规则引擎给它的 `endsAt` 为止。告警恢复时，vmalert 会把 `endsAt` 设成过去的时间。没带 `endsAt` 的告警，在最后一次收到它 `resolve_timeout`（5 分钟）之后恢复。
   - 告警组在重启后依然保留。
   - 名为 `Watchdog` 的告警一直在触发，用来证明整条链路正常，从不展示。
4. **桥通知人**。新的告警组通过飞书应用变成告警群里的一张卡片。
   - 严重告警没人认领时，10 分钟后在飞书应用里加急，15 分钟后发 Pushover 紧急通知。认领之后，升级暂停 `ack_ttl` 这么久（4 小时）。
   - `info` 级别的告警交给群里的自定义机器人发，不占 API 调用额度。应用的月度额度用掉 70% 以后，只有严重告警还走应用。
   - 只要 Watchdog 一直送达、告警发得出去，桥就每分钟 ping 一次 healthchecks.io。中心或链路上任何一环停了，ping 也就停了，由 healthchecks.io 从外面报警。
5. **桥叫醒 Agent**。设置里的钩子（带签名的 webhook，或者触发一次 GitHub workflow）在告警组第一次发出通知时调用一次。钩子要求的话（`resolved`），告警恢复时再调用一次，默认在恢复 1 分钟后。这些调用和通知各走各的，通知从不等它们。失败时分别在 5 秒、20 秒、1 分钟和 3 分钟后重试。

## Agent 走过的路 {#an-agents-path}

Agent 代表一个人行事，这个人是它的所有者。它能做的事绝不超出所有者的角色，每次请求都重新读取。不管是被钩子叫醒，还是被人叫来，它只登录一次：通过浏览器用 MCP 的 OAuth，或者用令牌。这个身份进得了每一扇门：

- **REST 和 MCP** 调用同样的桥方法。`add_note`、`ack_alert` 和 `silence_alert` 是写操作，每次写操作都记入审计日志，并回显到告警群。`get_alert` 一次给全以下内容，时间窗口从告警开始前 30 分钟算起：
  - 每个检测点的结果和失败原因（来自 VictoriaMetrics）；
  - 同一故障域里的其他告警；
  - 故障前刚发生的变更事件；
  - 人和 Agent 已经做过的事。
- **按需重测**。`probe_now` 往内存里的一块请求板上放一个请求。每个检测点都通过网关长轮询这块板，每次最长 55 秒。检测这个目标的检测点立刻检测，像平时一样推送样本，再交回结果。这次调用在等待时间内把结果返回：默认 45 秒，最长 90 秒。
- **机器**通过 SSH 通道到达，见下一节。
- **它的凭据自己照看自己**。令牌在到期前自己续期（`POST /api/v1/tokens/{name}/renew`，每天最多一次）。OAuth 客户端自己刷新访问令牌。所以没人需要给 Agent 发长期令牌。

来自 Beacon 之外的文本（标签、被检测服务的应答、变更事件、机器打印出来的内容）会去掉控制字符和不可见字符，太长的截断。每个带有这类文本的应答，都用一个 `untrusted` 对象列出这些字段。

## 怎样上一台机器 {#reaching-a-machine}

Agent 用在 Beacon 上登记的自己的密钥登录 SSH 通道。登录用的用户名就是它要去的机器。然后通道：

1. 核对这个 Agent 能不能用 `machines:ssh`、能不能到达这台机器；
2. 用固定下来的主机密钥连上机器；
3. 出示一张专为这次连接签发的证书。

这张证书：

- 五分钟有效；
- 账户是机器上的账户（默认 `beacon`）；
- 证书 ID 写明这次连接、Agent 和进来的途径（`beacon 20261101-091724-aa8bba for alice / claude-code via ssh`）；
- 设了 `ssh.source_addresses` 时只能从这些地址使用。

机器只信任 Beacon 的 CA。Agent 的 `ssh`、`scp`、`sftp`、`rsync` 和 `ssh -L` 原样可用。MCP 工具（`run_command`、`read_file`、`write_file`、`edit_file`、`search_files`）走的也是这条路。

每次会话都录成 asciicast v3，可以回放，没有记录的内容一律不放行。交互 shell 借助 shell 集成标记，拆成一条条命令和退出码，只作参考；录像保留了实际经过的内容。告警群也会收到执行了什么。

`beacon ssh pause` 立刻关掉所有会话，在 `ssh resume` 之前拒绝新会话。某个 Agent 的访问一结束，它打开着的一切立即关闭。访问结束指的是：凭据被吊销或过期、Agent 被删除或收窄、它的所有者被停用或降级。

Beacon 连不到的机器，用普通的 `ssh -R` 和为它登记的密钥自己连出来。Beacon 再顺着这条连接，回头连到它的 sshd。

## 配置 {#configuration}

- **启动参数**只写进程打开数据库之前需要的：数据目录、三个监听地址和存储驱动（`beacon serve -h`）。
- **系统设置**写明其他一切：公开地址、VictoriaMetrics、告警群和手机、钩子、路由和升级、SSH 通道。它们存在数据库里，密钥用 `master.key` 加密，保存后不再显示。在控制台的**设置**里修改，或用 `GET` 和 `PATCH /api/v1/settings/{section}`（以及 `PUT /api/v1/settings`）修改；保存前校验，立即生效，无需重启（[系统设置](../reference/config.md)）。
- **Beacon 监控什么**存在数据库里：监控和目录（检测点、到期资源、状态页）。监控编译成检测点读取的检测目标和模块。它们通过控制台、API、MCP 和命令行修改。每次修改都像以前校验文件一样校验，立即生效。每次修改都是一个版本，记下谁改的、改前改后的值，可以撤销。保留最近 10,000 次修改。
- **文件只用来导入和导出**。`beacon config import DIR` 把一个目录作为一次修改导入（参考部署的 `install.sh` 在安装时导入一次），`config export DIR` 把监控和目录写回成文件。

## 代码包 {#packages}

| 包 | 是什么 |
| --- | --- |
| `cmd/beacon` | 服务和它的命令行；把各部分接起来，数据库里的设置改了就直接应用，无需重启 |
| `cmd/beacon-probe` | 检测程序：`agent`（推送模式）、`serve`（拉取模式，像 Blackbox Exporter）、`check`、`run` |
| `cmd/beacon-oncall`、`internal/oncall` | Agent 机器上的参考接收程序：核对钩子的签名，启动命令行里指定的程序，把载荷交给它的标准输入；`contrib/oncall` 里有 Claude Code 和 Codex 的封装脚本、提示词和一个 systemd 单元 |
| `internal/server` | 17001 端口上的路由：存活和就绪检查、只回答直连的 `/metrics`、飞书的 HTTP 回调、演练用的检测目标、REST API、MCP 和各个页面 |
| `internal/gateway` | 机器的入口：令牌作用域、按目录打标签、到 VictoriaMetrics 的写入和导入代理、给检测点的检测目标、检测模块和设置、规则引擎的告警、CI 和 Flux 的变更事件、给 `metrics:read` 的查询代理 |
| `internal/probenow` | 按需重测：网关的长轮询从中取请求、`probe_now` 在上面等结果的那块请求板 |
| `internal/router` | Alertmanager 的活：分组、`group_wait` 和 `group_interval`、`resolve_timeout`、抑制、静默和 Watchdog；告警组在重启后保留 |
| `internal/bridge` | 告警组到人（卡片、认领、静默、升级、飞书额度、就绪状态、healthchecks.io 的 ping），以及到 Agent（叫醒它们的钩子、证据、时间线、备注、变更事件、清理不可信文本） |
| `internal/feishu`、`internal/notify` | 飞书应用（卡片、长连接、加急）；Pushover、Bark 和群里的自定义机器人 |
| `internal/api`、`internal/mcpserver` | REST（`openapi.yaml`）和 MCP，调用同样的桥方法和 SSH 通道方法，以凭据解析出的身份执行：一个人、一个人的 Agent，或一个独立的令牌 |
| `internal/oauth` | Beacon 作为它自己的 `/mcp` 的授权服务器：元数据、客户端注册和客户端 ID 元数据文档、令牌端点和吊销端点；授权页面属于控制台 |
| `internal/status` | 公开状态页：组件、组件现在的状态和根据检测点一致判断算出的 90 天历史、来自告警组的事件、维护窗口 |
| `internal/web`、`internal/web/link` | `/workspace` 上的 React 控制台（由 `scripts/build-workspace.sh` 构建到 `static/workspace`，只调用 REST API）、浏览器终端、OAuth 授权页面、基于 `@openlinkos/ui` 的公开状态页（内置在 `static/ol` 下，用 `scripts/update-ui.sh` 更新；asciinema-player 在 `static/` 下），以及签名链接打开的页面 |
| `internal/sshgate` | SSH 通道：人和 Agent 凭自己的密钥登录、浏览器终端会话、访问结束时关闭打开着的一切、给机器的证书、转接会话和转发的端口、录像（asciicast v3）和文字记录、工具（执行、搜索、读、写、改）、NAT 后面机器的连接器、暂停、回显到告警群 |
| `internal/kv`、`internal/events` | store 的底层：SQLite 上按桶存放的键和值（以及迁移时读一次的 bbolt 文件）；带哈希链、签名检查点的事件表，清理后剩下的链仍能校验 |
| `internal/store` | 在它们之上的状态：告警组（带备注和唤醒记录）、静默、账号和一次性链接、Agent 及其预设、令牌（只存哈希，带作用域、主体、有效期、SSH 密钥和机器）、OAuth 客户端和授权、机器、SSH 会话的索引、变更事件、控制台登录、审计日志、演练 |
| `internal/ctl` | 数据目录里的管理套接字，命令行的 `setup`、`user`、`agent`、`token`、`enroll`、`machine`、`ssh`、`silence`、`config` 和 `drill` 都通过它 |
| `internal/catalog`、`internal/targets` | 检测点、心跳、到期资源和状态页；检测目标文件和检测协议的类型；每次修改都要通过的校验 |
| `internal/configdb` | 数据库里的监控和目录：带版本的修改、历史和撤销、导入和导出、网关下发的检测目标和模块 |
| `internal/probe`、`internal/hostmetrics`、`internal/agent` | 各种检测器（兼容 Blackbox，另有镜像仓库、HTTP 上的 Git 和 RDAP），带失败原因；从 `/proc` 读取的主机指标；检测程序的周期和磁盘队列 |
| `internal/inventory` | 对照集群的 DNS 轮转核对 CDN 节点 |
| `internal/config`、`internal/secrets`、`internal/i18n`、`internal/metrics`、`internal/vm`、`internal/clientip`、`internal/version` | 数据库里的设置及其加密的密钥（`master.key`）；翻译；`/metrics` 输出；VictoriaMetrics 查询；客户端地址；构建信息 |
| `internal/alertmanager` | 只有 Alertmanager 的数据格式：规则引擎发的是这种格式，路由也认这种格式 |
| `internal/testutil` | 一个接了假依赖的桥，给上面那些包的测试用 |

## 所有部分都遵守的规则 {#rules-every-part-keeps}

- **密钥加密存在数据库里**，用 `master.key` 加密，保存后只写不读，从不写进日志，也不写进错误信息。
- **令牌只存 SHA-256 哈希**，带作用域和有效期。OAuth 令牌、一次性链接的代码和控制台会话 id 也一样。密码只存 argon2id 哈希。
- **失败尝试有上限**。同一个客户端地址（IPv6 按 /64）10 分钟内失败 20 次，这 10 分钟剩下的时间里就会被挡住。只有不是 Beacon 发出的密钥才计数；锁定期间，已经在这个地址用成功过的凭据照常检查。API、MCP 和控制台登录共用一个计数。网关和 SSH 通道各自计数，上限相同。同一个用户名密码错 10 次，输错过它的地址也会被挡住。其他地址，包括这个人自己的，仍然可以登录。
- **检测点或主机的令牌只能以它自己的身份写入。**
- **人只用 Beacon 自己的账号登录，Agent 能做的事绝不超出它的所有者的角色**，每次请求都重新读取。
- **每个操作既是 REST 接口，也是 MCP 工具**，走同一个方法，都有作用域检查、审计记录和到告警群的回显。错误是 `{"error", "code"}`，错误码保持稳定（[REST API](../reference/api.md)）。
- **检测协议只增不改**：只加字段和接口，从不修改或删除，所以不同版本的检测点和网关始终能配合。
- **贴近 Agent 的习惯**：用 SSH、shell、HTTP 加 JSON、Prometheus 查询和 MCP，不自创协议或配置语言。
- **没有审批流程，也不调用模型**：Beacon 记录并展示 Agent 做了什么。拿主意的是 Agent，暂停开关和每台机器的权限是仅有的刹车。
- **给人看的内容都有翻译**：卡片、提示和群消息有英文和中文。日志、命令行输出和 API 错误保持英文。
