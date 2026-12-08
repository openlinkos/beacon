---
sourceHash: sha256-98e3cdee
---

# 常见问题

这一页按现象来排：哪里不对劲、为什么、该怎么办。每一条的标题就是你看到的现象。

Beacon 的提示会说明出了什么问题，通常也会说明怎么解决。下面引用的就是这些提示的原文，也就是命令行、日志、API 和 Agent 的 ssh 打印出来的样子（它们都是英文）。

命令以参考部署为准，在中心的 `/opt/beacon` 下执行。其他部署方式去掉 `docker exec beacon`，直接运行 `beacon`。

大多数问题，看这四个地方就能找到答案：

- **日志**。`docker compose logs beacon`（服务日志，每行一个 JSON）和 `docker compose logs vmalert`。检测点机器上是 `journalctl -u beacon-probe -n 50`。
- **监控的页面**，控制台上或 `GET /api/v1/monitors/{id}`（MCP 工具 `get_monitor`）：Beacon 判定了什么，以及每个检测点最近的结果和原因。
- **`GET /api/v1/monitors` 里的 `alerting`**，或者 MCP 工具 `list_monitors`：告警现在能不能送到人，不能的话为什么。在中心上，`curl http://127.0.0.1:17001/readyz` 不用令牌也能看到同样的原因。参考部署没有通过 Caddy 开放 `/readyz`。
- **VictoriaMetrics 的界面**，中心上的 `http://127.0.0.1:8428/vmui`：检测点实际发来了什么。

## 安装 {#installing}

### install.sh 中途停下 {#installsh-stops-with-a-message}

`install.sh` 在启动任何东西之前先检查需要的条件。遇到第一个问题就停下，输出 `install.sh: …` 和原因：

- **缺了什么或填错了什么**：`run it as root`、`Docker is not installed`、`Docker Compose v2 is missing`、`Let's Encrypt refuses example.com addresses; use a real one`、`the two host names must differ: Caddy routes by name`。
- **文件没有通过校验**：它会写明是哪个文件，并给出查看原因的命令，比如 `the rules do not validate: docker compose run --rm --no-deps vmalert -dryRun -rule='/etc/vmalert/rules/*.yml'`，或者首次启动时的 `the starter catalogue and monitors do not validate: docker exec beacon beacon config import /etc/beacon -dry-run`。

按提示改好，再运行一次。这个脚本重复运行多少次都没关系。

另外两条提示：

- **`not every container is healthy after 3 minutes`**：四个容器里有一个没起来。`docker compose ps` 看是哪个，`docker compose logs <name>` 看原因。
- **`the rule engine's alerts have not reached the gateway in 2 minutes`** 指向 vmalert：看 `docker compose logs vmalert`。

### 第一张证书没有签下来 {#the-first-certificate-is-not-issued}

`curl https://status.example.com/healthz` 报 TLS 错误。

**原因**。启动后第一张证书最多要等一分钟。

**怎么办**。过了一分钟还不行，就检查：

- 两个域名是否都解析到中心（`dig +short status.example.com`）；
- 80 和 443 端口是否能从公网访问；
- Let's Encrypt 回复了什么：`docker compose logs caddy`。

### beacon 命令连不上正在运行的服务 {#a-beacon-command-cannot-reach-the-running-service}

`beacon token list` 之类的命令失败，提示 `cannot reach the running service at /var/lib/beacon/ctl.sock: …` 和 `(run this inside the container: docker exec beacon beacon …; or set BEACON_DATA_DIR to the -data-dir beacon serve was started with)`。

**原因**。命令行通过数据目录里的管理套接字和服务通信。这个套接字只在服务运行的地方才有。

**怎么办。**

- 参考部署里服务在容器内，所以要执行 `docker exec beacon beacon token list`。
- 其他部署方式下，用服务自己的用户或 root 运行；套接字拒绝其他用户。数据目录不是 `/var/lib/beacon` 时，设置 `BEACON_DATA_DIR`。

### 改了设置却没有生效 {#a-setting-does-not-take-effect}

**原因**。设置存在 Beacon 的数据库里，保存即生效（见[配置](configuration.md)）。`compose.yaml` 里的 `BEACON_*` 变量只用来初始化空数据库，之后再改它们不起作用。没通过校验的保存会整个被拒绝：

- `settings.invalid`（422）写明是哪个字段；
- `settings.conflict`（409）说明有人先保存了更新的版本。

**怎么办**。在控制台**设置**里存放它的那个分区改：常规、安全、SSH 通道、存储或告警。或者基于你读到的版本调用 `PATCH /api/v1/settings/{section}` 或 `PUT /api/v1/settings`（哪个分区存放什么，见[配置](configuration.md)）。轮换规则引擎的令牌之后，运行 `sudo ./install.sh`，让 `vmalert` 读到新令牌。

## 检测点 {#probes}

### 检测点没有数据 {#a-probe-location-shows-no-data}

vmui 里这个检测点没有 `probe_success` 序列，或者控制台里某个监控的页面显示有结果的检测点少于应有的数目（`2 个检测点中 1 个有结果`）。也可能是 `ProbeLocationDown` 触发了：检测点 10 分钟没有发来任何数据。

在检测点机器上运行 `journalctl -u beacon-probe -n 50`，日志会说明原因：

| 日志里看到 | 原因 | 怎么办 |
| --- | --- | --- |
| `401`、`auth.invalid` | 令牌文件不是 `beacon enroll probe` 打印的那个，或者已经被 `-rotate` 换掉 | 用 `-rotate` 重新登记，再用新令牌运行 `probe/install.sh -token-file FILE` |
| `403`、`location.inactive`、`location edge-2 is not in the catalogue` | 目录里没有这个检测点的 id，或者导入的文件里没有它，它被删掉了 | 把它加进目录再导入，或者通过 API 添加（见[检测一个服务](../guide/monitoring.md)） |
| `403`、`the machine of location edge-2 has expired` | 有一个和检测点同名、类型为 `vps` 的资源，日期已经过了 | 给这个资源续一个新日期 |
| `cannot fetch from the gateway; using the cached copy` 加连接错误 | 这台机器连不上 `metrics.example.com` 的 443 端口（或网关自己的端口） | 检查 DNS、防火墙，以及 `/etc/beacon-probe/agent.env` 里的地址 |
| `502`、`upstream`、`VictoriaMetrics did not answer Beacon's gateway` | Beacon 连不上 VictoriaMetrics，存不了结果 | 启动 VictoriaMetrics，或在**设置 › 存储**里设好它的地址；Beacon 的日志写着它试过的地址 |

**登记失败**。登记时也会检查目录。目录里还没有 `edge-2` 时，`beacon enroll probe edge-2` 会报 `location edge-2 is not in the catalogue`。第二次登记会报 `probe-edge-2 is enrolled already; enroll it with -rotate to replace its token`。

**检测点在上报，但你的某个监控不在其中**。由谁检测，取决于监控的 `locations` 和 `regions`；两者都不写，就是所有检测点（见[从哪里检测](../guide/monitoring.md#targets)）。比监控所在版本更旧的检测点会跳过 ping、DNS 和较新的 HTTP 选项；请升级它。改动在一分钟内生效。

**数据来得晚，或者一阵一阵地来**。检查检测点机器的时钟。检测结果带时间戳，时钟没有和 NTP 同步时，`probe/install.sh` 会给出警告。

### 某个目标一直失败 {#a-target-always-fails}

浏览器里能打开的目标，`probe_success` 却一直是 0。

**原因**。原因在监控的页面、`probe_failure_info{reason}` 和证据里（见[检测为什么失败](../guide/monitoring.md#reasons)）。检测程序每次失败也会记一条 `probe failed` 日志，带上模块（`monitor-<id>`）、目标、原因和细节。

**亲眼看看**。在检测点机器上，用它拿到的模块文件手动检测一次：

```bash
sudo -u beacon-probe /opt/beacon-probe/bin/beacon-probe run -modules /var/lib/beacon-probe/state/modules.yml monitor-shop https://shop.example.com/healthz
```

它打印检测结果的指标；失败时还会打印 `failed: <reason>: <detail>`。

**常见原因：**

- 监控不接受服务返回的状态码，或不允许重定向（`http_status`、`redirects`；看 `accepted_status` 和 `max_redirects`）；
- 服务不接受这个请求方法；
- 监控用了 `password_file`，检测程序的密钥目录里却没有这个文件（`config`）；
- 这个检测点连不上代理，或代理拒绝了它（`proxy`），或者令牌端点没有给它令牌（`oauth2`；检测点日志里写着令牌端点的应答）；
- 只有从这个检测点出发的线路慢（`timeout`；看检测点的 `probe.timeout` 和 `probe.retries`）。

## 告警 {#alerts}

### 一直没有告警 {#an-alert-never-arrives}

你以为该有告警，`GET /api/v1/alerts`（或 `list_alerts`）里却没有。顺着告警的路径查：

1. **失败的检测点够不够**？Beacon 自己判定每个监控（见[监控什么时候算宕机](../guide/monitoring.md#evaluation)）。至少两个检测点失败，并且失败的至少占有数据的检测点的一半，或者只有一个检测点上报而它失败，才算监控宕机。多个检测点里只有一个失败，不会触发 `ServiceDown`，这是有意设计的。监控的页面显示每个检测点最近的结果。
2. **失败的时间够不够长**？检测点连续失败的次数超过监控的 `retries`，才算这个检测点失败，每次失败后隔 `retry_interval` 再检测；在此之前监控处于 `pending`。`ServiceDegraded`（至少两个但不到一半的检测点失败）和 `MainlandPathDegraded` 要等 5 分钟。`probe_now`，或者在监控页面上发起检测，会让每个检测点立即检测一次。
3. **是不是暂停了或在维护中**？暂停的监控不检测，它的告警会恢复。人安排的维护窗口让对应监控处于 `maintenance`，保持安静。
4. **是不是被压下去了**？匹配这条告警的静默会让它不发通知：看 `beacon silence list`。抑制规则会在另一条告警触发时压住这一条。参考部署里，同一服务的 `ServiceDown` 会压住 `ServiceDegraded` 和 `MainlandPathDegraded`。
5. **规则引擎的告警**（`ProbeLocationDown`、`ResourceExpiring` 和你自己的规则）：vmalert 连得上 Beacon 吗？收不到它的告警时，`GET /api/v1/monitors` 里的 `alerting` 会显示 `no Watchdog from the rule engine since start` 或 `the Watchdog from the rule engine stopped`。

   然后看 `docker compose logs vmalert`。它的 notifier 必须指向网关（`-notifier.url=http://beacon:17006`），并带上 `install.sh` 导出到 `secrets/rules-token` 的规则令牌。有 `alerts:send` 的令牌发的是它自己的告警，它的 Watchdog 不算数。

**演练期间**，`curl -i https://status.example.com/drill/healthz` 应该返回 `503` 和 `drill`。`beacon drill status` 显示演练到什么时候结束。参考部署的 `drill` 监控连续四次检测失败才判定宕机，也就是 `beacon drill fail` 之后三到四分钟。

### 有告警，但没人收到通知 {#nobody-is-told-of-an-alert}

`list_alerts` 里有这条告警，但没有卡片、没有消息、手机也没响。

- **没有地方可通知**。没有[通知渠道](../guide/monitoring.md#channels)、飞书应用或手机升级通知时，告警只记录、只显示。在**通知渠道**里添加一个渠道并点**测试**，或者在**设置 › 告警**里[配置飞书应用](../integrations/feishu.md)。告警发给它所属监控的渠道；监控没有指定渠道时，发给默认渠道。
- **通知渠道出错了**。渠道页面会显示仍在 `pending` 的通知和 `last_error`（比如 `webhook: HTTP 401`），日志里有 `a notification channel did not take a notice; trying again`。Beacon 会在一天之内以逐渐拉长的间隔重试。
- **飞书应用出错了**。日志里有 `feishu card failed; falling back`。`GET /api/v1/monitors` 里的 `alerting` 会列出 `the Feishu long connection is down`、`a Feishu API call failed in the last 10 minutes` 或 `the Feishu API budget for this month is used up`。
- **发给了自定义机器人**。`info` 级别的告警发给群里的自定义机器人，是纯文本消息，不是卡片。应用用掉 `feishu.monthly_budget` 的 70% 之后，警告级别的告警也是这样。
- **还未收到紧急通知**。按参考配置，严重告警没有被人认领且没有静默时，会逐级升级：
  - 10 分钟后向飞书提交加急通知，15 分钟后向 Pushover 提交紧急通知；
  - 符合升级条件期间，提交失败会每分钟重试；
  - 告警时间线会记录渠道 API 何时接收请求；设备上的认领是单独的事件。

  人认领后，升级通知暂停 `ack_ttl`（默认 4 小时）。

### Agent 没有被叫醒 {#the-agent-is-not-woken}

告警触发了，钩子对应的 Agent 却什么也没做。先看这个告警的调用记录：`get_alert` 里的 `agents` 列出每次调用的状态、HTTP 状态码、尝试次数和错误。在控制台里，告警的时间线把每次调用显示为**已叫醒 Agent**。

- **一次调用都没有**。钩子只在这些时候调用：
  - 告警级别是它列出的级别（默认 `[critical]`）；
  - 设了 `service` 的话，正则表达式匹配整个 `service` 标签；
  - 新告警组第一次发出通知时，所以你加钩子之前就已经在触发的告警组，不会叫醒它。

  钩子是设置项（`GET /api/v1/settings` 里的 `agents`），控制台里没有它的页面：保存即生效。
- **`beacon-oncall` 返回 401**。它的日志里有 `refused`，`reason` 是：
  - `bad signature`：接收程序的 `-secret-file` 和钩子的密钥（设置里的 `agent_secrets`）不一致；
  - `no signature`；
  - `stale delivery`：载荷里的 `at` 比接收程序的时钟早了 15 分钟以上。检查两边的时钟。
- **404 或连接错误**。钩子的 `url` 到不了接收程序。检查它前面的反向代理，以及 `-listen`（默认 `:17007`）。在接收程序所在的机器上，它运行时 `curl http://127.0.0.1:17007/healthz` 会返回 `ok`。
- **返回了 202，还是没有动静**。接收程序已经收下调用。之后发生了什么，看 `-log-dir` 下这次运行的日志，每次调用一个文件，最后一行是程序的退出状态。程序启动不了，或者 Agent 没有以服务用户的身份登录，都会写在那里。

## Agent 与机器 {#agents-and-machines}

### Agent 连不上机器 {#the-agent-cannot-reach-a-machine}

Agent 的 ssh 失败，或者 `run_command` 之类的工具返回错误。通道会说明原因。ssh 上是一行以 `beacon:` 开头的提示，退出状态为 1。MCP 和 API 上是一个错误码。

| Agent 看到 | 原因 | 怎么办 |
| --- | --- | --- |
| `Permission denied (publickey)` | ssh 出示的密钥不属于任何此刻能用通道的 Agent 或令牌：从没登记过、Agent 没有还能用的凭据、它的预设不给 `machines:ssh`，或者它的所有者已停用 | 让 Agent 用 `POST /api/v1/ssh-keys` 登记，或者在 Agent 页面上加上（**添加 SSH 公钥**）；再在 Agent 页面上确认它有能用的凭据，以及它的预设 |
| `beacon: you may not reach the machine: the agent lacks the machines:ssh scope`（`machine.forbidden`） | Agent 的预设或所有者的角色不给 `machines:ssh` | 在 Agent 页面上把预设改为**值班**或**操作员**（不能超出所有者的角色）；独立令牌则新建一个带这个作用域的 |
| `beacon: no such machine called "edge-3"; machines you reach: edge-1, edge-2`（`machine.not_found`） | 用户名不是任何一台机器的名字 | 看 `beacon machine list`；ssh 的用户名就是机器名 |
| `beacon: you may not reach the machine edge-2; machines you reach: edge-1`（`machine.forbidden`） | 没有授权规则把这台机器给 Agent（对 Agent 来说，还要给它的所有者），或者它所用的 OAuth 登录只限其他机器 | 加一条写明这台机器、它的分组或它带的标签的授权规则（控制台的**授权规则**，或 `beacon access add`）；OAuth 登录则从客户端重新登录并勾选它。机器的**谁能访问它**列出起作用的规则 |
| `beacon: access to machines is paused since …`（`ssh.paused`） | 有人暂停了通道 | 和暂停它的人确认后，执行 `beacon ssh resume` |
| `beacon: the machine cannot be reached: edge-1: dial tcp …`（`machine.unreachable`） | Beacon 连不上机器的 SSH 端口 | 机器宕了，或者它的防火墙不让中心连进来 |
| `… ssh: handshake failed: ssh: unable to authenticate …`（`machine.unreachable`） | 机器的 sshd 不接受 Beacon 的证书 | 执行 `machine add` 打印的那几行：`/etc/ssh/beacon_ca.pub`、为机器账户写 `TrustedUserCAKeys` 的 `Match User` 段、`beacon` 账户、`systemctl reload ssh`。在 Beacon 里改过账户的机器，要为新账户写 `Match User` 那一行 |
| `… ssh: handshake failed: ssh: host key mismatch`（`machine.unreachable`） | 机器的主机密钥和 Beacon 固定的不一样，比如重装过系统 | 先弄清楚为什么变了，再执行 `beacon machine add NAME HOST -replace` |
| `… its host keys could not be learned: another machine has this address or host key: machine edge-1 has …`（`machine.unreachable`） | NAT 后面机器的连接器转发的是 Beacon 已有的某台机器的 SSH 服务，或者一个带着那台机器某把主机密钥的服务 | 查清连接器转发的是什么。从另一台机器的镜像克隆出来的机器需要自己的主机密钥（`rm /etc/ssh/ssh_host_*; ssh-keygen -A`，再重新加载 sshd） |
| `… its host keys could not be learned: the machine offers no Ed25519 host key through its connector …`（`machine.unreachable`） | NAT 后面的机器没有 Ed25519 主机密钥，而经连接器学到的其他类型密钥 Beacon 一律不固定 | 给出它的主机密钥，即机器上 `/etc/ssh/ssh_host_ecdsa_key.pub` 的内容：在主机上执行 `beacon machine add NAME connector -replace -host-key "ecdsa-sha2-nistp256 AAAA…"`，或者由人在控制台重新添加 |
| `beacon: the machine's connector is not connected; …`（`machine.disconnected`） | NAT 后面的机器没有连到通道上 | 在机器上看 `systemctl status beacon-connector`；`beacon machine list` 会显示 `disconnected` |
| `beacon: the machine is a Telnet device, where only a shell and commands work: …`（`machine.telnet`） | 这台机器是通过 Telnet 访问的网络设备，只有 shell，没有文件：带命令的 `ssh`、`scp`、`sftp`、转发和文件工具都用不了 | 打开它的 shell（控制台的**终端**，或不带命令的 `ssh`），或者用 `run_command`（[Telnet 设备](../guide/machines.md#telnet-devices)） |
| `Beacon could not sign in to the Telnet device: …`（`machine.telnet_sign_in`） | 设备拒绝了 Beacon 保存的登录信息、没有要求登录，或没有及时显示 shell 提示符；或者设备要求登录，而 Beacon 没有为这个账号保存登录信息 | 在设备抽屉的**设备登录信息**里检查登录信息和提示符，并查看它的录像，里面有设备打印的内容（[Telnet 设备](../guide/machines.md#telnet-devices)） |
| `beacon: the SSH channel is not configured`（`ssh.disabled`） | `beacon serve` 启动时带了 `-ssh-listen off`（或 `BEACON_SSH_LISTEN=off`），通道是关着的。它的密钥不需要设置：Beacon 在数据库里自己生成 | 把 `-ssh-listen` 设成一个地址再启动，参考部署里是 `:17002`（见[打开通道](../guide/machines.md#turn-it-on)） |
| `beacon: machine settings changed; reload the current version and try again`（`machine.changed`） | 连接打开以后，机器被重新添加，或者它的账号、密钥变了 | 重新连接；用多路复用连接（`ControlMaster`）时，先关掉主连接（`ssh -O exit`） |
| `beacon: the session reached its recording limit and Beacon closed it (16 MiB)`（`ssh.recording_limit`） | 会话的输入和输出达到录像的 16 MiB 上限，按实际经过的字节计 | 更大的文件用 `scp` 或 `sftp` 复制，这个上限不管 SFTP 会话；长输出用 `head`、`tail` 或 `grep` 截短 |
| `beacon: the session's recording could not be written, and Beacon closed it`（`ssh.evidence_unavailable`） | 会话进行中写录像失败：磁盘满了，或者录像目录不可写 | 腾出 `data_dir/recordings/` 的空间或修正它的权限；Beacon 的日志里有会话和错误 |

还有两种情况：

- **所有 Agent 同时连不上同一台机器**，此前连续失败过几次。可能是 OpenSSH 的惩罚机制（9.8 及以后的版本）限制了中心的地址，而所有 Agent 都从这个地址连过来。在机器的 `beacon.conf` 里加上带中心地址的 `PerSourcePenaltyExemptList`（见[添加机器](../guide/machines.md#add-a-machine)）。
- **连接不应答，直接被关闭**。通道在这些时候对一个地址的连接一律不应答、直接关闭：
  - 这个地址 10 分钟内握手失败 20 次后，这 10 分钟剩下的时间里；
  - 尚未登录的连接达到 64 个，或者来自这个地址的达到 10 个时。

  IPv6 地址按 /64 计。`beacon_ssh_connections_refused_total` 按原因统计这类连接。

### Agent 的凭据被拒绝 {#the-agents-credential-is-refused}

API 或 MCP 返回 401 或 403。或者 MCP 客户端说连不上，或者要求重新登录。

- **`auth.invalid`，`the token is unknown or has expired`**。令牌过期了、被吊销了，或者输错了。也可能是 Agent 被删除了，或者它的所有者被停用了。
  - `beacon token list` 能看到每个令牌的到期时间和上次续期时间，Agent 页面上能看到它的各个凭据。
  - 在 Agent 页面上点**新令牌**新建一个（独立令牌用 `beacon token create`）。
  - 让 Agent 能自己续期（见[自动续期的令牌](../integrations/headless.md#tokens-that-renew-themselves)）。
- **OAuth 客户端要求重新登录**。它的登录被吊销了，或者授权页面上允许的期限到了。从客户端重新登录（Claude Code 里用 `/mcp`，Codex 用 `codex mcp login beacon`）。
- **授权页面说*这次登录无法继续*，Beacon 不认识这个客户端**。下面一行写着原因。Claude Code 用 `claude.ai` 上的一份文档说明自己，由 Beacon 去取：
  - `could not be fetched` 表示 Beacon 连不上它；
  - `… is not a public address` 表示中心上的代理用它自己的地址回答 DNS（fake-IP 模式）。

  让 Beacon 直连这个主机，或者把 `oauth.client_id_documents` 设为 `false`（`PATCH /api/v1/settings/general`）。客户端就会自行注册，Claude Code 和 Codex 都会这样做。
- **令牌续期了，客户端手里还是旧的**。像 `claude mcp add --header` 这样把请求头写死的客户端，会一直用旧密钥。旧密钥在续期十分钟后失效：用新密钥重新添加一次。`contrib/oncall` 里的包装脚本则是每次连接都重新读取令牌文件。
- **`auth.scope`**。接口或工具需要凭据没有的作用域。提示里写明了是哪个：独立令牌是 `the token lacks the … scope`，Agent 则还会说明它的预设在所有者角色范围内允许什么。在 Agent 页面上修改预设，或者请所有者给你一个允许这样做的角色（见[作用域](../reference/api.md#scopes)）。
- **`auth.too_many_failures`**。同一个地址（IPv6 按 /64）10 分钟内失败 20 次，这 10 分钟剩下的时间里都会被拦住。常见于客户端拿着打错的令牌、或者过期或撤销超过 7 天的令牌不停重试。

  同一地址上凭据已经在这里用成功过的客户端照常工作，OAuth 客户端用它在这里拿到的 refresh token 刷新也照常。在这个地址上没用过的凭据要等锁定结束。重启会忘掉哪些凭据在哪里用成功过。

  网关和 API、MCP、控制台分开计数。各处回答这次锁定的方式不同：
  - REST API 和网关回答 `auth.too_many_failures`。消息里写明还要等多久，响应带 `Retry-After`；
  - `POST /oauth/token` 回答 429 `too_many_requests`（OAuth 自己的错误码），`error_description` 里是同一段等待，响应同样带 `Retry-After`；
  - MCP 回答 401，因为它用的库没有 429。正文里写明要等多久，响应也带 `Retry-After`。
- **续期时返回 `token.too_soon`（429）**。令牌不到 24 小时前刚续过期，仍然有效。

### probe_now 报告有检测点缺席 {#probe_now-names-locations-as-missing}

`probe_now` 返回的 `missing` 里有检测点，或者 `complete` 为 false。

- **检测点缺席**，是因为它在 `wait` 时间内没有回答。它的检测程序挂了（见[检测点没有数据](#a-probe-location-shows-no-data)），或者它的 `beacon-probe` 版本太旧，还不支持按需重测。
- **`probe.busy`（429）**：这个目标不到 15 秒前刚按需重测过，或者这个令牌已经有三个请求在进行。等一会儿再试。
- **`probe.not_found`（404）**：没有在用的检测点检测这个目标。检查目标有没有拼错，以及它的监控的检测点和地区。

## 控制台与状态页 {#the-console-and-status-pages}

### 登录控制台失败 {#signing-in-to-the-console-fails}

`/workspace/sign-in` 的登录页会说明原因（括号里是界面语言为中文时的提示）：

- `Wrong username or password.`（「用户名或密码不对。」）：两者有一个不对，提示对两种情况都一样。忘了密码，请所有者给一个重设链接（**成员**页面，或 `beacon user reset NAME`）。
- `This account is disabled; an owner can enable it.`（「这个账号已停用；所有者可以重新启用。」）：所有者在**成员**页面上启用它，或者执行 `beacon user enable NAME`。
- `Too many failed sign-ins; try again in a few minutes.`（「登录失败的次数太多，请过几分钟再试。」）：触到了两个限制之一：
  - 这个用户名 10 分钟内密码错了 10 次，不论来自哪里，其中 3 次来自你的地址；
  - 你的地址 10 分钟内失败了 20 次。

  没有输错过这个用户名的其他地址仍然可以登录，所以本人从自己的地址可以登录。回答里的 `Retry-After` 说明还要等多久。一次性链接的表单（初始化、邀请、重设）也是这一句。
- **登录看似成功，却又回到登录页**：浏览器没有保存会话的 cookie。控制台的 cookie 带 `Secure`，必须通过 HTTPS（或 `localhost`）打开；用普通 HTTP 打开，登录永远留不住。请通过 `public_url` 上的 TLS 代理访问。

人只能用自己的账号登录；令牌打不开控制台。

**还没有人有账号**？初始化链接在 Beacon 的日志里（`Beacon has no accounts yet: open this one-time link …`），`beacon setup` 能再打印一个（见[第一位所有者](../guide/people.md#the-first-owner)）。

**初始化、邀请或重设链接打不开：**

- `This link has expired. Run beacon setup to make a new one.`（「这个链接已过期。请运行 beacon setup 生成一个新的。」）：初始化链接的 30 分钟到了。再运行一次 `beacon setup`。这时还没有所有者可以找。
- `This link has expired; ask an owner for a new one.`（「这个链接已过期；请找所有者要一个新的。」）：邀请或重设链接的时间到了（邀请 24 小时，重设 30 分钟）。请所有者重新给一个。
- `This link does not work: it was used already, or it is wrong. Ask an owner for a new one.`（「这个链接不能用：已用过或者不正确。请找所有者要一个新的。」）：链接已经用掉，或者抄错了。

过期的链接自过期起保留 7 天。只有再生成一个新链接、并且这 7 天已经过去时，它才会被删掉。在那之前，旧页面仍说明它已过期；删掉之后再打开，会显示已用过或不正确。详见[控制台](../guide/console.md#signing-in)。

### 打开旧链接，控制台显示 404 {#the-console-says-404-on-an-old-link}

告警群、卡片或 Agent 备注里的链接，打开后显示找不到页面。签名链接无论因为什么失败，都是同样的 404，这样错误的链接不会泄露任何信息。常见原因：

- **链接过期了**。链接的有效期是 `pages.link_ttl`，默认 30 天。登录后在 `/workspace/alerts` 里找到这个告警，或者在 `/workspace/sessions` 里找到这次会话。
- **告警已经不在了**。告警组恢复 7 天后，Beacon 就不再保留它。之后它的页面也就没有了，登录了也一样。它的会话保留 `ssh.keep` 这么久，备注都在审计日志里，状态页上的事件保留 91 天。
- **链接被截断了**。签名是链接末尾的 `?s=…` 部分。复制时漏了这部分，或者链接被缩短了，都会失败。
- **在状态页自己的域名上打开**。那个域名上只有状态页。控制台在 `public_url` 上。
- **数据库换过了**。链接用 Beacon 存在数据库里的一把密钥签名。换了新数据库，就是一把新密钥，之前的链接都会失败。

0.3.0 之前的链接指向站点根路径下的 `/alerts/{id}` 或 `/sessions/{id}`，在过期之前仍然能用。它们会被转到（`308`）`/console` 下的同一个页面（见[签名链接](../guide/console.md#signed-links)）。

### 状态页显示无数据 {#a-status-page-shows-no-data}

某个组件或整个页面显示 **No data yet**（中文界面为「暂无数据」），历史条上是灰色的日子。状态页显示的是检测点每分钟的一致判断。所以无数据就是这个组件的服务没有任何检测结果：

- **组件写了一个不存在的监控**。添加这个页面的那次修改会给出警告：`status page "public": component "website" names monitor "example.com", which does not exist; it shows no data until it does`。名字必须和监控的 id 完全一致。
- **组件写的 `page` 标签只出现在内部监控上**。标为 `visibility: internal` 的监控，永远不会通过 `page` 支撑一个组件。警告是 `… which no public monitor carries …`。
- **没有检测点在上报**。检测程序挂了，或者连不上网关：见[检测点没有数据](#a-probe-location-shows-no-data)。
- **VictoriaMetrics 没有应答**。日志里会有 `status pages: reading the probes failed`。
- **推送监控或分组还没有判定结果**。Beacon 开始判定它以来，它的任务还没推送过，或者它已暂停。若 VictoriaMetrics 拒绝 Beacon 自己的写入，日志里会有 `the monitors' state could not be written to VictoriaMetrics`。

检测点开始上报之前的日子会一直是灰色。过去的某一天，在它结束后的六小时内还会重新计算，好把线路中断期间检测点暂存的结果算进去。规则详见[状态页](../guide/status-pages.md)。

## 配置 {#configuration}

### 导入之后配置没变 {#an-import-or-sighup-did-not-change-the-configuration}

你改了目录或监控的文件，改动却没有生效。

- **文件不会被自动读取**。首次启动之后，配置存在 Beacon 的数据库里。要导入文件：先 `docker exec beacon beacon config import /etc/beacon -dry-run`，再去掉 `-dry-run` 执行一次。导入会让配置变成文件里的样子：人和 Agent 后来改过、而文件里没有的东西会被去掉。要保留它们，先用 `beacon config export DIR` 导出。
- **文件没有通过校验**。这时什么都不会改，提示会说明原因。试运行用同样的方式检查文件。

`nothing to change: version N holds this already` 表示文件和数据库已经一致。

### 修改被拒绝：config.conflict 或 config.invalid {#a-change-is-refused-with-configconflict-or-configinvalid}

- **`config.conflict`（409）**。这次修改基于一个旧版本（`if_version`），而现在生效的是更新的版本。或者要撤销的修改所涉及的条目，后来又被别的修改动过。重新读一遍（`GET /api/v1/config`、`get_monitor`），再重新决定。
- **`config.invalid`（422）**。这次修改通不过校验，提示会写明哪一条，配置没有任何改变。常见的一种：只要还有监控指定了某个检测点，这个检测点就不能删除。

规则详见[检测一个服务](../guide/monitoring.md)。
