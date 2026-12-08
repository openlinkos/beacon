---
sourceHash: sha256-c96accaa
---

# 还原发生了什么

出了问题时，人或 Agent 从 Beacon 的记录里查明原因。Beacon 不拦着任何人做事，它记下做了什么。每个会话都有录像，每条命令、SQL 语句、文件传输和 Kubernetes 请求都有记录，审计日志用哈希链保存每一项变更。

本页把这些记录拼回去：

- 任意时间范围的一条时间线；
- 每条命令的输出；
- 每个文件变成了什么；
- 哪次 Agent 运行做了什么，以及为什么；
- 一个可以交给不在场的人的事件包。

需要什么：要看告警、变更和审计日志，凭据需有 `status:read`；要看机器上做了什么，需有 `sessions:read` 或 `machines:ssh`。每个读者看到的，与这些记录各自的页面给他看的一样，不多也不少。

## 时间线 {#timeline}

时间线按时间排列一段时间内 Beacon 记录的一切：

- 告警组以及对它做过的事：怎样通知了人、确认、备注、静默、唤醒的 Agent 和它们的运行、按需复测；
- 变更事件（部署、Flux）和监控状态的变化；
- 机器上和 Pod 里的会话、每条命令和 SQL 语句、每次文件传输；
- 每个 Kubernetes 集群请求、每次保险库使用、登录，以及审计日志上的其他每一项变更（机器、访问规则、监控、设置）。

在控制台里，它是**审计 › 时间线**。选一个时间范围（默认最近一小时，最长 7 天），再按机器、集群、某人或某个 Agent、Agent 运行、告警或类别缩小范围。

事件按小时分组。每个事件写明谁做了什么、怎么做的、在什么上，以及操作者说明了的话，是为哪次 Agent 运行、为什么。

- 审计日志的条目按它记录的事命名，比如*已创建初始化链接*、*登录了控制台*或*已登记到网关*，鼠标悬停可见它的动作（`setup_link`、`console_sign_in`、`enroll`）。API 把动作作为事件的 `type` 给出。
- 会话或命令有**回放**，在该命令处打开会话录像。
- 命令有**输出**，写入的文件有**差异**：都在原处展开。

脚本和 Agent 用 `GET /api/v1/timeline`，通过 MCP 用 `get_timeline`：

```bash
curl -fsS -H "Authorization: Bearer $TOKEN" \
  "https://status.example.com/api/v1/timeline?machine=web-1&from=2026-12-04T01:00:00Z&to=2026-12-04T03:00:00Z"
```

每个事件有 `kind`、`at`、`by`、`via`、`run`、`reason`、`machine` 或 `target`、一行 `summary`，以及进一步读取用的 ID：`session`（带 `replay`）、`command`、`transfer` 和 `audit`。每页默认 100 个事件；`next` 是下一页的 `cursor`。可以缩小到的类别有 `alert`、`note`、`change`、`monitor`、`session`、`command`、`sql`、`file`、`kube`、`secret`、`sign_in` 和 `config`。来自机器和 Beacon 之外的文本列在 `untrusted` 下：当作数据读。

命令按其记录写入的时间排列，即它结束的时候。仍在进行的会话有记录，但还没有输出。

## 一个告警的经过 {#an-alert}

告警页面和 `get_alert` 显示它的时间线：从它开始前 30 分钟到现在，或到它恢复后 30 分钟。其中有：

- 它的监控项的状态变化（分组监控还有其成员的，每条用 `member_of` 说明所在的分组）；
- 它周围的变更；
- 它的机器上以及处理过它的 Agent 的会话，和这些 shell 的命令；
- 它的心跳。

这就是缩小到这个告警（`alert=ID`）的同一条时间线，分页读取：`get_alert` 里的 `timeline.next` 是读更多的游标。带 `alert` 时，`GET /api/v1/timeline` 和 `get_timeline` 还会加上告警机器上的文件传输、SQL 语句和设置变更。

## 一条命令的输出 {#output}

每条命令记录的输出都可以单独读取，去掉终端控制码，分页返回：

```bash
curl -fsS -H "Authorization: Bearer $TOKEN" \
  "https://status.example.com/api/v1/commands/4182/output?limit=30000"
```

它来自会话已经保留的内容，不另外复制：

- 单条命令（`ssh web-1 'df -h'`、`run_command`、作业里的命令）：它封存的文字记录，默认 `stdout`，错误输出用 `stream=stderr`；
- bash 的 shell 集成切分出的 shell 命令，或在 Telnet 设备上输入的一行：文字记录里这条命令及其输出；
- 其他 shell 命令：录像中从这条命令开始到会话下一条命令开始之间显示的内容，包括下一个提示符。

`offset` 和 `limit` 分页（默认 30,000 个字符）；`next_offset` 说明下一页从哪里开始。经转发发出的 SQL 语句没有记录输出：Beacon 保留语句，不保留数据库的应答，回复里会写明。通过 MCP 用带 `command` 的 `get_session`。能查看会话详情，就能读取其中命令的输出。

## 文件变成了什么 {#files}

通过工具（`write_file`、`edit_file`、控制台的文件管理器）写入，或经 SFTP、`scp` 上传的文件，其文件传输记录保留：

- `sha256_before` 和 `sha256_after`：在 Beacon 能知道时，文件修改前后内容的 SHA-256；
- 原先没有文件时的 `new_file`；
- 不超过 256 KiB 的文本文件，还有一份统一格式的差异，封存在会话录像旁边，与会话保留同样长的时间。

工具在写入前会先读文件。对 SFTP 上传，在客户端的打开请求继续之前，Beacon 会通过同一连接上的第二个 SFTP 通道读取不超过 256 KiB 的文件，并在客户端写入时跟踪写了什么。`diff_omitted` 说明写入的文件为什么没有差异：`binary`、`too_large`、`unknown`（Beacon 无法知道原先是什么，或写了什么），或 `secret`。

文件名表明存放密钥的文件，Beacon 从不保留其内容。它的传输记录只保留哈希，差异里写着“contents not kept”（内容不保留）。这些文件名是：

- `.env` 和 `.env.*`；
- `id_rsa`、`id_dsa`、`id_ecdsa` 和 `id_ed25519`，以及它们的 `_sk` 形式；
- `*.key`、`*.pem`、`*.p12`、`*.pfx`、`*.jks` 和 `*.keystore`；
- `.netrc`、`.pgpass`、`.htpasswd`、`shadow`、`gshadow` 和 `credentials`。

会话录像仍然保存经过它的内容，所有会话都一样。用 `GET /api/v1/file-transfers/{id}/diff` 或带 `transfer` 的 `get_session` 读取差异。

## Agent 运行及其原因 {#run}

Agent 可以说明它的工作是为哪次运行、为什么。钩子的唤醒给出了它的运行 `ALERT/DELIVERY`：告警组的 ID 和投递 ID。自行工作的 Agent 用自己的 ID。它在做的每件事上把运行交回：

| 在哪里 | 怎么做 |
| --- | --- |
| MCP | 在会动手的工具上传 `run` 和 `reason`，或带 `X-Beacon-Run` 和 `X-Beacon-Reason` 请求头（[指明 Agent 运行](../reference/mcp.md#run)） |
| REST | `X-Beacon-Run` 和 `X-Beacon-Reason` 请求头 |
| 它自己的 `ssh`、`scp`、`sftp`、`rsync` | 环境里的 `BEACON_RUN` 和 `BEACON_REASON`，由 Beacon 的 `ssh_config` 配置段中的 `SendEnv` 一行发送；或 `-o SetEnv=BEACON_RUN=… -o SetEnv="BEACON_REASON=…"`（[指明 Agent 运行](machines.md#run)） |
| 它自己的 `ansible-playbook` | 环境里的 `BEACON_RUN` 和 `BEACON_REASON`，由 Beacon 给出的 Ansible 清单中的 `SendEnv` 随每个任务发送（[通过 Beacon 运行 Ansible](machines.md#ansible)） |
| `kubectl` | `X-Beacon-Run` 请求头，或在服务器地址里加 `/run/ALERT/DELIVERY`（[Kubernetes 集群](kubernetes.md#kubectl)） |

原因是一行，最多 500 个字符，按来自 Beacon 之外的文本清理。Beacon 把两者原样记在这些调用产生的会话、命令记录、文件传输、Kubernetes 请求、备注、确认和审计条目上，不核实：运行 ID 是 Agent 自己的说法。之后在时间线上用 `run=ALERT/DELIVERY`，就能列出这次运行在它的告警时间范围内做过的一切及原因：唤醒、Agent 的回报、它的备注，以及期间的每个会话、命令、文件和请求。

## 一个 Agent 的调查 {#an-agent-investigates}

事后被问到 `web-1` 为什么停止服务的 Agent，用四次调用查明。

1. **告警。** 用告警 ID 调用 `get_alert`，得到证据和时间线的第一页。其中一个 `command` 事件是 `alice / claude ran systemctl restart nginx on web-1 (exit 1) (why: restart the stuck proxy)`，带 `command: 4182`、`session` 和 `run`。
2. **时间范围。** 用 `machines: ["web-1"]`、`from` 设为告警前一小时调用 `get_timeline`，列出那里还发生了什么：01:52 有一个 `file` 事件，带 `transfer: 977` 和 `diff: true`（`/etc/nginx/nginx.conf`，由 `deploy-bot` 写入），还有一个 `config` 事件（某条访问规则改了）。
3. **输出。** 用 `command: 4182` 调用 `get_session`，得到 `command_output`：`nginx: [emerg] unknown directive "proxy_pas"`。如果更长，`next_offset` 会接着读。
4. **差异。** 用 `transfer: 977` 调用 `get_session`，得到 `file_diff`：`sha256_before`、`sha256_after` 和差异，`proxy_pass` 少了最后一个字母。

它的备注写明经过：01:52 的一次部署弄坏了配置；02:03 的重启因此失败。带 `run` 的 `get_timeline` 列出它这次运行做过的一切，供读备注的人查看。

## 导出事件包 {#export}

时间线（以及告警页面）上的**导出**会下载当前筛选所选内容的事件包；`POST /api/v1/timeline/export` 以 JSON 接受同样的筛选：

```bash
curl -fsS -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"alert": "0cdfbada62dd"}' -o incident.zip https://status.example.com/api/v1/timeline/export
```

zip 包含：

- `timeline.json`：事件；
- 其中每个会话的 `sessions/ID/recording.cast`、`transcript.json` 和 `commands/SEQ.txt`（以及 `SEQ.stderr.txt`）；
- 每个有差异的文件变更的 `diffs/SEQ.diff`；
- `audit/entries.json`：哈希链保存的审计条目，带序号和哈希；`audit/chain.json`：从第一个条目到最近的签名检查点（或从检查点到最后一个条目）之间每条记录的哈希；`audit/checkpoint.json`：那个检查点；
- `MANIFEST.json`：谁在何时导出、筛选条件、每个文件的 SHA-256，以及核对方法。

核对事件包：

1. **把每个文件的 SHA-256 与清单比较。**
2. **重新计算每个审计条目的哈希**：按清单所说（版本标记、序号和时间，以及带长度的各字段，取 SHA-256），与 `hash` 比较。含有你无权看到字段的条目标为 `redacted`：它的哈希只能跟随，不能重新计算。
3. **沿着 `prev_hash` 跟下去**：经过 `audit/chain.json`，一路跟到检查点的 `head`。

检查点的签名是只有 Beacon 持有密钥的 HMAC：在主机上用 `beacon audit verify` 核对整条链和每个签名。

事件包最多包含 20,000 个事件和 256 MiB 的文件。放不下的会被省略，清单会写明（`cut`、`cut_reasons`、`omitted`）。它只包含你能看到的内容，与时间线相同。导出在文件发出之前记入审计日志（`timeline_export`）并发到告警群；无法记录时就不导出（`audit.not_recorded`）。

## 谁能看到什么 {#who-sees-what}

时间线给每个读者看的，与这些记录各自的路由给他看的一样：

- 告警、变更、监控和审计日志需要 `status:read`；审计日志里会话的命令和集群请求的正文，只给能看到那些会话和那个集群的人看，与 `GET /api/v1/audit` 相同；
- 会话按读者的机器访问范围；会话的命令、输出、回放和差异需要 `sessions:read` 或 `machines:ssh`；
- 命令记录和文件传输限于读者当前覆盖的机器和集群；
- 登录记录：管理员看全部，成员看自己的，Agent 和令牌看不到。

Agent 看到的不超过它的主人，也不超过它自己的访问范围。事件包遵循同样的规则。

## 下一步 {#next}

- [REST API：发生了什么](../reference/api.md#what-happened)列出每个路由和字段。
- [MCP 工具](../reference/mcp.md#what-happened)介绍 `get_timeline` 和 `run` 参数。
- [让 Agent 值班](on-call.md#pass-the-run-back)：给出运行 ID 的钩子。
