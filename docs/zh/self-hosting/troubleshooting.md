---
sourceHash: sha256-45cecc84
---

# 常见问题

命令以参考部署为准，在中心的 `/opt/beacon` 下执行。其他部署方式去掉 `docker exec beacon`，直接运行 `beacon`。

排查时先看这几处：

- **日志**：`docker compose logs beacon`（每行一个 JSON）和 `docker compose logs vmalert`。拨测节点上是 `journalctl -u beacon-probe -n 50`。
- **监控项的详情**，或 `GET /api/v1/monitors/{id}`（MCP 工具 `get_monitor`）：Beacon 的判定结果，以及每个拨测节点最近的结果和原因。
- **`GET /api/v1/monitors` 里的 `alerting`**，或 MCP 工具 `list_monitors`：告警现在能不能送到人，不能的话是什么原因。在中心上也可以执行 `curl http://127.0.0.1:17001/readyz`，不用令牌。参考部署没有通过 Caddy 开放 `/readyz`。
- **VictoriaMetrics 的界面**，中心上的 `http://127.0.0.1:8428/vmui`：拨测节点实际发来的数据。

## 安装 {#installing}

### install.sh 中途停下 {#installsh-stops-with-a-message}

`install.sh` 遇到第一个问题就停下，输出 `install.sh: …` 和原因。按提示改好，再运行一次。常见的有：

- **缺了什么或填错了什么**：`run it as root`、`Docker is not installed`、`Docker Compose v2 is missing`、`Let's Encrypt refuses example.com addresses; use a real one`、`the two host names must differ: Caddy routes by name`。
- **文件没有通过校验**：会写明是哪个文件，并给出查看原因的命令，比如 `the rules do not validate: docker compose run --rm --no-deps vmalert -dryRun -rule='/etc/vmalert/rules/*.yml'`，或者首次启动时的 `the starter catalogue and monitors do not validate: docker exec beacon beacon config import /etc/beacon -dry-run`。
- **`not every container is healthy after 3 minutes`**：四个容器里有一个没起来。用 `docker compose ps` 看是哪个，用 `docker compose logs <name>` 看原因。
- **`the rule engine's alerts have not reached the gateway in 2 minutes`**：看 `docker compose logs vmalert`。

### 第一张证书没有签下来 {#the-first-certificate-is-not-issued}

`curl https://status.example.com/healthz` 报 TLS 错误。启动后第一张证书最多要等一分钟。过了一分钟还不行，就检查：

- 两个域名是否都解析到中心（`dig +short status.example.com`）；
- 80 和 443 端口是否能从公网访问；
- Let's Encrypt 的回复：`docker compose logs caddy`。

### beacon 命令连不上正在运行的服务 {#a-beacon-command-cannot-reach-the-running-service}

`beacon token list` 之类的命令失败，提示 `cannot reach the running service at /var/lib/beacon/ctl.sock: …` 和 `(run this inside the container: docker exec beacon beacon …; or set BEACON_DATA_DIR to the -data-dir beacon serve was started with)`。命令行通过数据目录里的管理套接字和服务通信，所以要在服务运行的地方执行。

- 参考部署里服务在容器内，执行 `docker exec beacon beacon token list`。
- 其他部署方式下，用服务自己的用户或 root 运行，其他用户没有权限。数据目录不是 `/var/lib/beacon` 时，设置 `BEACON_DATA_DIR`。

### 改了设置却没有生效 {#a-setting-does-not-take-effect}

在控制台对应的页面里改（各项设置在哪一页，见[配置](configuration.md)），或者调用 `PATCH /api/v1/settings/{section}` 或 `PUT /api/v1/settings`。`compose.yaml` 里的 `BEACON_*` 变量只在数据库为空时作为初始值，之后再改不起作用。

没通过校验的保存会整个被拒绝：

- `settings.invalid`（422）写明是哪个字段；
- `settings.conflict`（409）说明有人先保存了更新的版本，重新读取后再改。

轮换规则引擎的令牌之后，运行 `sudo ./install.sh`，让 `vmalert` 读到新令牌。

## 拨测节点 {#probes}

### 拨测节点没有数据 {#a-probe-location-shows-no-data}

vmui 里这个拨测节点没有 `probe_success` 序列，或者监控项的详情里显示有结果的拨测节点少于应有的数目（`2 个拨测节点中 1 个有结果`），或者触发了 `ProbeLocationDown`（拨测节点 10 分钟没有发来任何数据）。

在拨测节点上运行 `journalctl -u beacon-probe -n 50`：

| 日志里看到 | 原因 | 怎么办 |
| --- | --- | --- |
| `401`、`auth.invalid` | 令牌文件不是 `beacon enroll probe` 打印的那个，或者已经被 `-rotate` 换掉 | 用 `-rotate` 重新登记，再用新令牌运行 `probe/install.sh -token-file FILE` |
| `403`、`location.inactive`、`location edge-2 is not in the catalogue` | 目录里没有这个拨测节点的 id，或者导入的文件里没有它，它被删掉了 | 把它加进目录再导入，或者通过 API 添加（[监控服务](../guide/monitoring.md)） |
| `403`、`the machine of location edge-2 has expired` | 有一个和拨测节点同名、类型为 `vps` 的资源，日期已经过了 | 给这个资源续一个新日期 |
| `cannot fetch from the gateway; using the cached copy` 加连接错误 | 这台机器连不上 `metrics.example.com` 的 443 端口（或网关自己的端口） | 检查 DNS、防火墙，以及 `/etc/beacon-probe/agent.env` 里的地址 |
| `502`、`upstream`、`VictoriaMetrics did not answer Beacon's gateway` | Beacon 连不上 VictoriaMetrics，存不了结果 | 启动 VictoriaMetrics，或在**系统设置 › 存储**里设好它的地址；Beacon 的日志写着它试过的地址 |

**登记失败**。目录里还没有 `edge-2` 时，`beacon enroll probe edge-2` 会报 `location edge-2 is not in the catalogue`。第二次登记会报 `probe-edge-2 is enrolled already; enroll it with -rotate to replace its token`。

**拨测节点在上报，但没有检测你的某个监控项**。检查监控项的 `locations` 和 `regions`；两者都不写，就由所有拨测节点检测（[从哪里检测](../guide/monitoring.md#targets)）。旧版本的拨测程序会跳过 ping、DNS 和较新的 HTTP 选项，需要升级。改动在一分钟内生效。

**数据来得晚，或者一阵一阵地来**。检查拨测节点的时钟是否与 NTP 同步。

### 某个目标一直失败 {#a-target-always-fails}

浏览器里能打开的目标，`probe_success` 却一直是 0。

原因显示在监控项的详情、`probe_failure_info{reason}` 和告警的故障信息里（[失败原因](../reference/monitors.md#reasons)）。拨测程序的日志里也有 `probe failed`，带上模块（`monitor-<id>`）、目标、原因和细节。

在拨测节点上手动检测一次：

```bash
sudo -u beacon-probe /opt/beacon-probe/bin/beacon-probe run -modules /var/lib/beacon-probe/state/modules.yml monitor-shop https://shop.example.com/healthz
```

它打印检测结果的指标；失败时还会打印 `failed: <reason>: <detail>`。

常见原因：

- 监控项不接受服务返回的状态码，或不允许重定向（`http_status`、`redirects`；看 `accepted_status` 和 `max_redirects`）；
- 服务不接受这个请求方法；
- 监控项用了 `password_file`，拨测程序的密钥目录里却没有这个文件（`config`）；
- 这个拨测节点连不上代理，或代理拒绝了它（`proxy`），或者令牌端点没有给它令牌（`oauth2`；拨测程序的日志里写着令牌端点的应答）；
- 只有从这个拨测节点出发的线路慢（`timeout`；看拨测节点的 `probe.timeout` 和 `probe.retries`）。

## 告警 {#alerts}

### 一直没有告警 {#an-alert-never-arrives}

`GET /api/v1/alerts`（或 `list_alerts`）里没有你预期的告警。依次检查：

1. **失败的拨测节点够不够**？至少两个拨测节点失败，并且失败的不少于有数据的节点的一半，才算监控项故障；只有一个节点有数据时，它失败就算（[监控项什么时候算故障](../guide/monitoring.md#evaluation)）。监控项的详情里有每个拨测节点最近的结果。
2. **失败的时间够不够长**？拨测节点连续失败的次数超过监控项的 `retries`，才算这个节点失败，每次失败后隔 `retry_interval` 再检测；在此之前监控项处于 `pending`。`ServiceDegraded`（至少两个但不到一半的拨测节点失败）和 `MainlandPathDegraded` 要等 5 分钟。要让所有拨测节点立即检测一次，在监控项的详情里点**立即检测**，或调用 `probe_now`。
3. **是不是暂停了或在维护中**？暂停的监控项不检测，它的告警会恢复。计划维护期间，监控项处于 `maintenance`，不会告警。
4. **是不是被静默或抑制了**？用 `beacon silence list` 查看静默。另一条告警触发时，抑制规则也会让这一条不发通知：参考部署里，同一服务的 `ServiceDown` 会抑制 `ServiceDegraded` 和 `MainlandPathDegraded`。
5. **规则引擎的告警**（`ProbeLocationDown`、`ResourceExpiring` 和自己写的规则）：vmalert 连得上 Beacon 吗？连不上时，`GET /api/v1/monitors` 里的 `alerting` 会显示 `no Watchdog from the rule engine since start` 或 `the Watchdog from the rule engine stopped`。

   查看 `docker compose logs vmalert`。它的 notifier 必须指向网关（`-notifier.url=http://beacon:17006`），并带上 `install.sh` 导出到 `secrets/rules-token` 的规则令牌。用带 `alerts:send` 的令牌不行，它发来的 Watchdog 不算数。

**演练期间**，`curl -i https://status.example.com/drill/healthz` 应该返回 `503` 和 `drill`。`beacon drill status` 显示演练到什么时候结束。参考部署的 `drill` 监控项连续四次检测失败才算故障，也就是 `beacon drill fail` 之后三到四分钟。

### 有告警，但没人收到通知 {#nobody-is-told-of-an-alert}

`list_alerts` 里有这条告警，但没有收到卡片、消息和手机通知。告警详情的**通知记录**列出通知了谁，以及没有送达的原因。

- **没有配置通知**。在**监控 › 通知渠道**里添加一个[通知渠道](../guide/monitoring.md#channels)并点**发送测试**，或者在那里[配置飞书应用](../integrations/feishu.md)。告警发给监控项的渠道；监控项没有指定渠道时，发给默认渠道。
- **通知渠道出错了**。渠道的详情里显示**上次发送失败**（连续两次起为**连续发送失败**）和错误（比如 `webhook: HTTP 401`），以及有多少条待发（API 里是 `last_error` 和 `pending`），日志里有 `a notification channel did not take a notice; trying again`。Beacon 会在一天之内以逐渐拉长的间隔重试。
- **磁盘满了**。`GET /api/v1/monitors` 的 `alerting` 和 `/readyz` 里有 `the database takes no writes, its disk may be full`。告警照常发送，记录暂存在内存里，最多 64 MB；认领等修改会被拒绝。腾出空间后，Beacon 在一分钟内写入暂存的记录。如果在此之前重启，仍在触发的告警会再通知一次。
- **渠道不接收这条告警**。通知记录里显示**未发送**，原因是**不在适用时段**或**不在适用级别**。在渠道的表单里修改**适用时段**或**适用级别**。
- **飞书应用出错了**。日志里有 `feishu card failed; falling back`。`GET /api/v1/monitors` 里的 `alerting` 会列出 `the Feishu long connection is down`、`a Feishu API call failed in the last 10 minutes` 或 `the Feishu API budget for this month is used up`。
- **发给了自定义机器人**。`info` 级别的告警以纯文本消息发给群里的自定义机器人，不是卡片。应用用掉 `feishu.monthly_budget` 的 70% 之后，警告级别的告警也是这样。
- **还没到升级的时间**。按参考配置，严重告警没有被人认领且没有静默时：
  - 10 分钟后发送飞书加急，15 分钟后发送 Pushover 紧急通知；
  - 发送失败时每分钟重试；
  - 告警时间线记录服务方的 API 何时接收了请求，设备上的认领另记一条。

  人认领后，升级暂停 `ack_ttl`（默认 4 小时）。

### Agent 没有收到通知 {#the-agent-is-not-woken}

告警触发了，Agent 却什么也没做。先看 `get_alert` 里的 `agents`，它列出每次通知的状态、HTTP 状态码、尝试次数和错误。在控制台里，告警的时间线列出每次通知。

- **一次通知都没有**。只有满足以下条件才会通知 Agent：
  - 告警级别在自愈规则的**严重级别**里（默认 `[critical]`）；
  - 设了 `service` 时，正则表达式匹配整个 `service` 标签；
  - 告警组是第一次通知。添加规则之前就已经触发的告警组不会通知。

  在**监控 › 故障自愈**里检查这些条件，或查看 `GET /api/v1/settings` 里的 `agents`。
- **`beacon-oncall` 返回 401**。它的日志里有 `refused`，`reason` 是：
  - `bad signature`：接收程序的 `-secret-file` 和自愈规则的密钥（设置里的 `agent_secrets`）不一致；
  - `no signature`：请求没有签名；
  - `stale delivery`：载荷里的 `at` 比接收程序的时钟早了 15 分钟以上。检查两边的时钟。
- **404 或连接错误**。自愈规则的 `url` 连不到接收程序。检查它前面的反向代理，以及 `-listen`（默认 `:17007`）。在接收程序所在的机器上，它运行时 `curl http://127.0.0.1:17007/healthz` 会返回 `ok`。
- **返回了 202，还是没有动静**。接收程序已经收下通知。查看 `-log-dir` 下这次运行的日志，每次通知一个文件，最后一行是程序的退出状态。常见原因是程序启动不了，或者 Agent 没有以服务用户的身份登录。

## Agent {#agents-and-machines}

### Agent 连不上机器 {#the-agent-cannot-reach-a-machine}

ssh 上会显示一行以 `beacon:` 开头的提示，退出状态为 1；MCP 和 API 返回错误码。

| Agent 看到 | 原因 | 怎么办 |
| --- | --- | --- |
| `Permission denied (publickey)` | ssh 出示的密钥不属于任何此刻能登录的 Agent 或令牌：没有登记过、Agent 没有还能用的凭据、它的角色没有 `machines:ssh`，或者它的所有者已停用 | 在 Agent 的详情里点**添加 SSH 公钥**，或让 Agent 用 `POST /api/v1/ssh-keys` 登记；再在详情里确认它的凭据和角色 |
| `beacon: you may not reach the machine: access requires the machines:ssh scope`（`machine.forbidden`） | Agent 的角色或所有者的角色没有 `machines:ssh` | 在 Agent 的详情里把角色改为**普通用户**或**操作员**（不能超出所有者的角色）；独立令牌则新建一个带这个作用域的 |
| `beacon: no such machine called "edge-3"; machines you reach: edge-1, edge-2`（`machine.not_found`） | 用户名不是任何一台机器的名字 | 看 `beacon machine list`；ssh 的用户名就是机器名 |
| `beacon: you may not reach the machine edge-2; machines you reach: edge-1`（`machine.forbidden`） | 没有授权规则允许 Agent（以及它的所有者）访问这台机器，或者它所用的 OAuth 登录只限其他机器 | 加一条授权规则，写明这台机器、它的分组或它的标签（控制台的**授权规则**，或 `beacon access add`）；OAuth 登录则从客户端重新登录并勾选它。机器详情里的**授权用户**列出起作用的规则 |
| `beacon: access to machines is paused since …`（`ssh.paused`） | 有人暂停了 SSH 访问 | 和暂停它的人确认后，在**堡垒机 › SSH 访问**里点**恢复 SSH 访问**，或执行 `beacon ssh resume` |
| `beacon: the machine cannot be reached: edge-1: dial tcp …`（`machine.unreachable`） | Beacon 连不上机器的 SSH 端口 | 检查机器是否宕机，以及它的防火墙是否允许中心连接 |
| `beacon: the machine refused the account's certificate: edge-1 did not accept it for beacon; …`（`machine.auth_refused`） | 机器上没有这个账号，或者它的 sshd 没有为这个账号信任 Beacon 的 CA | 执行 `machine add` 打印的那几行：`/etc/ssh/beacon_ca.pub`、为机器账号写 `TrustedUserCAKeys` 的 `Match User` 段、`beacon` 账号、`systemctl reload ssh`。在 Beacon 里改过账号的机器，要为新账号写 `Match User` 那一行 |
| `… ssh: handshake failed: ssh: host key mismatch`（`machine.unreachable`） | 机器的主机密钥和 Beacon 固定的不一样，比如重装过系统 | 先查清变化的原因，再执行 `beacon machine add NAME HOST -replace` |
| `… its host keys could not be learned: another machine has this address or host key: machine edge-1 has …`（`machine.unreachable`） | NAT 后面机器的连接程序转发的是 Beacon 已有的某台机器的 SSH 服务，或者一个带着那台机器某把主机密钥的服务 | 查清连接程序转发的是什么。从另一台机器的镜像克隆出来的机器需要自己的主机密钥（`rm /etc/ssh/ssh_host_*; ssh-keygen -A`，再重新加载 sshd） |
| `… its host keys could not be learned: the machine offers no Ed25519 host key through its connector …`（`machine.unreachable`） | NAT 后面的机器没有 Ed25519 主机密钥。通过连接程序取得主机密钥时，Beacon 不固定其他类型的密钥 | 给出它的主机密钥，即机器上 `/etc/ssh/ssh_host_ecdsa_key.pub` 的内容：在主机上执行 `beacon machine add NAME connector -replace -host-key "ecdsa-sha2-nistp256 AAAA…"`，或者由人在控制台重新添加 |
| `beacon: the machine's connector is not connected; …`（`machine.disconnected`） | 机器离线：NAT 后面的机器没有连到 Beacon | 在机器上看 `systemctl status beacon-connector`；`beacon machine list` 会显示 `disconnected` |
| `beacon: the machine is a Telnet device, where only a shell and commands work: …`（`machine.telnet`） | 这台机器是通过 Telnet 访问的网络设备，只有 shell，没有文件：带命令的 `ssh`、`scp`、`sftp`、转发和文件工具都用不了 | 打开它的 shell（控制台的**终端**，或不带命令的 `ssh`），或者用 `run_command`（[Telnet 设备](../guide/machines.md#telnet-devices)） |
| `Beacon could not sign in to the Telnet device: …`（`machine.telnet_sign_in`） | 设备拒绝了 Beacon 保存的登录信息、没有要求登录，或没有及时显示 shell 提示符；或者设备要求登录，而 Beacon 没有为这个账号保存登录信息 | 在设备详情的**账号**里检查登录信息和提示符，并查看录像里设备打印的内容（[Telnet 设备](../guide/machines.md#telnet-devices)） |
| `beacon: the SSH channel is not configured`（`ssh.disabled`） | `beacon serve` 启动时带了 `-ssh-listen off`（或 `BEACON_SSH_LISTEN=off`），SSH 服务没有开启 | 把 `-ssh-listen` 设成一个地址再启动，参考部署里是 `:17002`（[打开 SSH 服务](../guide/machines.md#turn-it-on)） |
| `beacon: machine settings changed; reload the current version and try again`（`machine.changed`） | 连接打开以后，机器被重新添加，或者它的账号、密钥变了 | 重新连接；用多路复用连接（`ControlMaster`）时，先关掉主连接（`ssh -O exit`） |
| `beacon: the session reached its recording limit and Beacon closed it (16 MiB)`（`ssh.recording_limit`） | 会话的录像达到 16 MiB 上限 | 更大的文件用 `scp` 或 `sftp` 复制，SFTP 会话不受这个上限限制；长输出用 `head`、`tail` 或 `grep` 截短 |
| `beacon: the session's recording could not be written, and Beacon closed it`（`ssh.evidence_unavailable`） | 会话进行中写录像失败：磁盘满了，或者录像目录不可写 | 腾出 `<data-dir>/recordings/` 的空间或修正它的权限；Beacon 的日志里有会话和错误 |

还有两种情况：

- **所有 Agent 同时连不上同一台机器**，此前连续失败过几次。可能是 OpenSSH（9.8 及以后的版本）的连接失败惩罚限制了中心的地址。在机器的 `beacon.conf` 里加上带中心地址的 `PerSourcePenaltyExemptList`（[添加机器](../guide/machines.md#add-a-machine)）。
- **连接没有应答，直接被关闭**。以下情况，Beacon 会直接关闭来自一个地址的连接：
  - 这个地址 10 分钟内握手失败 20 次后，这 10 分钟剩下的时间里；
  - 尚未登录的连接达到 64 个，或者来自这个地址的达到 10 个时。

  IPv6 地址按 /64 计。`beacon_ssh_connections_refused_total` 按原因统计这类连接。

### Agent 的凭据被拒绝 {#the-agents-credential-is-refused}

API 或 MCP 返回 401 或 403，或者 MCP 客户端提示连不上、要求重新登录。

- **`auth.invalid`，`the token is unknown or has expired`**。令牌过期了、被吊销了，或者输错了。也可能是 Agent 被删除了，或者它的所有者被停用了。
  - `beacon token list` 能看到每个令牌的到期时间和上次续期时间，Agent 的详情里能看到它的各个凭据。
  - 在 Agent 详情的**凭据**里点**新令牌**新建一个（独立令牌用 `beacon token create`）。
  - 让 Agent 能自己续期（[自动续期的令牌](../integrations/headless.md#tokens-that-renew-themselves)）。
- **OAuth 客户端要求重新登录**。它的登录被吊销了，或者授权页面上允许的期限到了。从客户端重新登录（Claude Code 里用 `/mcp`，Codex 用 `codex mcp login beacon`）。
- **授权页面显示*登录已中止***。Beacon 不认识这个客户端，下面一行写着原因。Claude Code 用 `claude.ai` 上的一份文档说明自己，由 Beacon 去取：
  - `could not be fetched` 表示 Beacon 连不上它；
  - `… is not a public address` 表示中心上的代理用它自己的地址回答 DNS（fake-IP 模式）。

  让 Beacon 直连这个主机，或者把 `oauth.client_id_documents` 设为 `false`（`PATCH /api/v1/settings/general`），让客户端自行注册。Claude Code 和 Codex 都支持。
- **令牌续期了，客户端用的还是旧的**。像 `claude mcp add --header` 这样写死请求头的客户端，会一直用旧令牌，而旧令牌在续期十分钟后失效。用新令牌重新添加一次。`contrib/oncall` 里的包装脚本每次连接都会重新读取令牌文件。
- **`auth.scope`**。凭据没有接口或工具需要的作用域。提示里写明了是哪个：独立令牌是 `the token lacks the … scope`，Agent 则还会说明它的角色在所有者角色范围内允许什么。在 Agent 的详情里修改角色，或者请所有者给一个允许这样做的角色（[作用域](../reference/api.md#scopes)）。
- **`auth.too_many_failures`**。同一个地址（IPv6 按 /64）10 分钟内失败 20 次，这 10 分钟剩下的时间里都会被拦住。常见原因是客户端用错误的令牌，或者过期、吊销超过 7 天的令牌不停重试。

  凭据已经在同一地址用成功过的客户端不受影响，OAuth 客户端用它在这里拿到的 refresh token 也能刷新。没用过的凭据要等锁定结束。Beacon 重启后，这些成功记录会清空。

  网关和 API、MCP、控制台分开计数。返回的内容不同：
  - REST API 和网关返回 `auth.too_many_failures`，消息里写明还要等多久，响应带 `Retry-After`；
  - `POST /oauth/token` 返回 429 `too_many_requests`，`error_description` 里写明还要等多久，响应带 `Retry-After`；
  - MCP 返回 401，正文里写明还要等多久，响应带 `Retry-After`。
- **续期时返回 `token.too_soon`（429）**。令牌不到 24 小时前刚续过期，仍然有效。

### probe_now 报告有拨测节点缺席 {#probe_now-names-locations-as-missing}

`probe_now` 返回的 `missing` 里有拨测节点，或者 `complete` 为 false。

- **拨测节点缺席**：它在 `wait` 时间内没有回答。拨测程序停止了（[拨测节点没有数据](#a-probe-location-shows-no-data)），或者 `beacon-probe` 版本太旧，不支持按需检测。
- **`probe.busy`（429）**：这个目标不到 15 秒前刚按需检测过，或者这个令牌已经有三个请求在进行。等一会儿再试。
- **`probe.not_found`（404）**：没有在用的拨测节点检测这个目标。检查目标有没有拼错，以及它的监控项的拨测节点和地区。

## 页面 {#the-console-and-status-pages}

### 登录控制台失败 {#signing-in-to-the-console-fails}

登录页 `/workspace/sign-in` 会显示原因：

- `Wrong username or password.`（「用户名或密码不对。」）：忘了密码时，请所有者给一个重设链接（**成员**页，或 `beacon user reset NAME`）。
- `This account is disabled. Ask an owner to enable it.`（「这个账号已停用，请找所有者启用。」）：所有者在**成员**页启用它，或者执行 `beacon user enable NAME`。
- `Too many failed sign-ins. Try again in a few minutes.`（「登录失败次数太多，请几分钟后再试。」）：达到了两个限制之一：
  - 这个用户名 10 分钟内密码错了 10 次，不论来自哪里，其中 3 次来自你的地址；
  - 你的地址 10 分钟内失败了 20 次。

  没有输错过这个用户名的其他地址仍然可以登录。应答里的 `Retry-After` 说明还要等多久。初始化、邀请和重设链接的表单也有同样的限制。
- **登录后又回到登录页**：浏览器没有保存会话的 cookie。控制台的 cookie 带 `Secure`，必须通过 HTTPS（或 `localhost`）打开。请用 `public_url` 访问。

令牌不能登录控制台，只能用账号登录。

**还没有任何账号**？运行 `beacon setup` 打印一个初始化链接。首次启动的日志里也有（`Beacon has no accounts yet: open this one-time link …`）。见[第一个所有者](../guide/people.md#the-first-owner)。

**初始化、邀请或重设链接打不开：**

- `This link has expired. Run beacon setup to make a new one.`（「这个链接已过期。请运行 beacon setup 生成一个新的。」）：初始化链接的有效期是 30 分钟。再运行一次 `beacon setup`。
- `This link has expired. Ask an owner for a new one.`（「链接已过期，请找所有者要一个新的。」）：邀请链接的有效期是 24 小时，重设链接是 30 分钟。请所有者重新给一个。
- `This link does not work: it was used already, or it is wrong. Ask an owner for a new one.`（「这个链接不能用：已用过或者不正确。请找所有者要一个新的。」）：链接已经用掉，或者抄错了。过期超过 7 天的链接被清理后，也显示这一句（[控制台](../guide/console.md#signing-in)）。

### 打开旧链接，控制台显示 404 {#the-console-says-404-on-an-old-link}

签名链接无论因为什么失败，都显示同样的 404。常见原因：

- **链接过期了**。链接的有效期是 `pages.link_ttl`，默认 30 天。登录后在 `/workspace/alerts` 里找到这个告警，或者在 `/workspace/sessions` 里找到这次会话。
- **告警已经不在了**。告警组恢复 7 天后就会删除，登录后也看不到。它的会话保留 `ssh.keep` 这么久，备注在操作日志里，状态页上的事件保留 91 天。
- **链接被截断了**。签名是链接末尾的 `?s=…` 部分，复制时漏了或链接被缩短，都会失败。
- **在状态页自己的域名上打开**。那个域名上只有状态页，控制台在 `public_url` 上。
- **数据库换过了**。签名用的密钥存在数据库里，换了新数据库，之前的链接都会失效。

0.3.0 之前的链接（站点根路径下的 `/alerts/{id}` 或 `/sessions/{id}`）在过期之前仍然能用，会转到（`308`）`/console` 下的同一个页面（[签名链接](../guide/console.md#signed-links)）。

### 状态页显示无数据 {#a-status-page-shows-no-data}

某个组件或整个页面显示**暂无数据**，历史条上是灰色的日子，表示这个组件的服务没有任何检测结果：

- **组件写了一个不存在的监控项**。添加这个页面的那次修改会给出警告：`status page "public": component "website" names monitor "example.com", which does not exist; it shows no data until it does`。名字必须和监控项的 id 完全一致。
- **组件写的 `page` 标签只出现在内部监控项上**。标为 `visibility: internal` 的监控项不能通过 `page` 用于组件。警告是 `… which no public monitor carries …`。
- **没有拨测节点在上报**。见[拨测节点没有数据](#a-probe-location-shows-no-data)。
- **VictoriaMetrics 没有应答**。日志里会有 `status pages: reading the probes failed`。
- **推送监控或分组还没有判定结果**。它的任务还没推送过，或者它已暂停。VictoriaMetrics 拒绝 Beacon 的写入时，日志里会有 `the monitors' state could not be written to VictoriaMetrics`。

拨测节点开始上报之前的日子会一直是灰色。线路中断期间暂存的结果补发后，过去一天的状态会在它结束后的六小时内重新计算。规则见[发布状态页](../guide/status-pages.md)。

## 配置 {#configuration}

### 导入之后配置没变 {#an-import-or-sighup-did-not-change-the-configuration}

- **改了文件，但没有导入**。首次启动之后，Beacon 不会自动读取文件。先执行 `docker exec beacon beacon config import /etc/beacon -dry-run`，再去掉 `-dry-run` 执行一次。导入会让配置和文件一致，文件里没有的修改会丢失。要保留它们，先用 `beacon config export DIR` 导出。
- **文件没有通过校验**。这时什么都不会改，提示会说明原因。

`nothing to change: version N holds this already` 表示文件和数据库已经一致。

### 配置修改被拒绝 {#a-change-is-refused-with-configconflict-or-configinvalid}

- **`config.conflict`（409）**。这次修改基于一个旧版本（`if_version`），或者要撤销的修改所涉及的条目，后来又被改过。重新读取（`GET /api/v1/config`、`get_monitor`）后再改。
- **`config.invalid`（422）**。这次修改没有通过校验，提示会写明哪一条，配置没有改变。常见的一种：还有监控项指定了某个拨测节点时，这个拨测节点不能删除。

规则见[监控服务](../guide/monitoring.md)。
