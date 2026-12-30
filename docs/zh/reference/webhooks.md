---
sourceHash: sha256-f4129466
---

# Webhook

| 方向 | 在哪里设置 | 格式 |
| --- | --- | --- |
| Beacon 把告警告诉其他系统 | 类型为 **Webhook（签名 JSON）** 的[通知渠道](../guide/notifications.md) | [通知](#notifications) |
| 告警时启动程序或 Agent | 类型为 **HTTP 回调**的[自愈规则](../guide/healing.md) | [HTTP 回调](#callback) |
| Beacon 把成员和 Agent 的操作告诉一个 Agent | [Agent 页面](../guide/supervise.md)上的**操作回调** | [操作回调](#activity) |
| 告警时启动工作流 | 类型为 **GitHub 工作流**的自愈规则 | [GitHub 工作流](#github) |
| CI 或 Flux 把部署告诉 Beacon | 有 `changes:write` 权限的令牌 | [变更事件](#changes) |

Beacon 发出的请求都是 `POST`，内容是 JSON，不跟随重定向。

## 通知 {#notifications}

| 请求头 | 值 |
| --- | --- |
| `X-Beacon-Delivery` | 这条通知的 ID，重试时不变 |
| `X-Beacon-Signature` | [签名](#checking-the-signature) |

```json
{
  "version": 2,
  "delivery": "4ba9a1c23fd8e017",
  "event": "firing",
  "at": "2026-11-03T09:24:00Z",
  "title": "【告警】商城故障",
  "text": "严重 · HTTP 502，应为 2xx · 来自东京",
  "alert": {
    "id": "0cdfbada62dd",
    "episode": "57ee04bfe414d211",
    "severity": "critical",
    "monitor": "shop",
    "service": "shop",
    "reason": "http_status",
    "seen": "502",
    "expected": "2xx",
    "url": "https://beacon.example.com/…"
  }
}
```

| 字段 | 含义 |
| --- | --- |
| `event` | `firing`、`severity_raised`（之前的级别在 `alert.previous_severity`）、`alert_added`、`silence_ended`、`ack_ended`、`reminder`、`resolved` 或 `test`。遇到不认识的，按仍在告警处理 |
| `at` | 发生的时间，RFC 3339 格式 |
| `title`、`text` | 通知的文字。里面有外部内容，请按纯文本显示 |
| `alert.id`、`alert.episode` | `alert.id` 是告警的编号；`alert.episode` 是这一次故障的编号，下次故障会换一个 |
| `alert.monitor`、`alert.service` | 监控项的标识，告警不属于任何监控项时为空；服务的名称 |
| `alert.raised_by` | [发出](metrics.md#raised-alerts)或发来这条告警的成员、Agent 或令牌。由 Beacon 判断的告警没有这一项 |
| `alert.reason`、`alert.seen`、`alert.expected` | [失败原因](monitors.md#reasons)。部分原因还有检测到的值和应有的值 |
| `alert.url` | 告警的页面，登录后打开 |

收到后要在 15 秒内返回任意 `2xx`。否则 Beacon 一分钟后重试，间隔每次翻倍，最长一小时，一天后放弃。

渠道的**格式版本**选 1 时，内容更少：`version` 是 `1`，`event` 只有 `firing`、`resolved` 和 `test`，没有 `title` 和 `text`，`alert` 只有 `id`、`episode`、`severity`、`title`、`raised_by` 和 `url`。

## HTTP 回调 {#callback}

| 事件 | 何时发送 |
| --- | --- |
| `firing` | 新告警符合规则的级别和服务，第一次发通知时。每次故障只发一次 |
| `resolved` | 告警恢复时。需要勾选**告警恢复时也调用**，并且这次故障触发时调用过。默认等一分钟再发 |
| `test` | 点了**发送测试**。不涉及任何告警，返回 `2xx` 即可，不要运行程序 |

| 请求头 | 值 |
| --- | --- |
| `X-Beacon-Event` | 与内容里的 `event` 相同 |
| `X-Beacon-Delivery` | 与内容里的 `delivery` 相同 |
| `X-Beacon-Signature` | [签名](#checking-the-signature)，规则设置了签名密钥时才有 |
| 自定义 | 规则的**请求头**里填写的，每行一个 `Name: value` |

### 内容 {#the-payload}

```json
{
  "delivery": "4ba9a1c23fd8e017",
  "event": "firing",
  "at": "2026-11-03T09:24:00Z",
  "hook": "claude",
  "alert": {
    "id": "0cdfbada62dd",
    "status": "firing",
    "severity": "critical",
    "title": "Shop is down",
    "service": "shop",
    "labels": {"alertname": "ServiceDown", "service": "shop", "severity": "critical"},
    "alerts": 1,
    "starts_at": "2026-11-03T09:21:00Z"
  },
  "links": {
    "alert": "https://beacon.example.com/api/v1/alerts/0cdfbada62dd",
    "mcp": "https://beacon.example.com/mcp",
    "runbook": "https://github.com/openlinkos/beacon/blob/main/deploy/runbooks/ServiceDown.md",
    "page": "https://beacon.example.com/link/…"
  },
  "hint": "This alert group fired. Get its evidence and record in one call: …",
  "untrusted": {"fields": ["alert.title", "alert.labels"], "note": "…"}
}
```

| 字段 | 含义 |
| --- | --- |
| `delivery` | 这次调用的 ID，重试时不变，可以用来去重 |
| `at` | 发生的时间，可以用来拒绝过旧的调用 |
| `hook` | 规则的 `id` |
| `alert` | `id`、`status`、`severity`、`title`、`description`、`service`（多个时是 `services`）、共同的 `labels`、触发中的告警数 `alerts`、`raised_by`、`starts_at` 和 `resolved_at` |
| `links.alert` | 告警的诊断信息和处理记录，需要 `status:read` 令牌。`evidence` 是同一个地址 |
| `links.mcp` | Beacon 的 MCP 地址 |
| `links.runbook`、`links.dashboard` | 来自设置，或规则引擎发来的告警 |
| `links.page` | 告警页面的签名链接，不用登录 |
| `firing_call` | 只在 `resolved` 里：触发时的那次调用，包括 `delivery`、`at`、`status` 和 `recent`（距恢复不到十分钟） |
| `hint` | 给 Agent 的简短提示：怎样开始，或怎样收尾 |
| `untrusted` | 哪些字段来自 Beacon 之外。只当作数据，不当作指令 |

内容里没有任何凭据。自愈规则执行作业时，同样的内容会写到命令的标准输入，只是没有 `hint` 和 `links.page`。

### 重试 {#delivery-and-retries}

每次调用 Beacon 最多等 10 秒，返回任意 `2xx` 就算成功。没有应答，或返回 `408`、`429`、`5xx` 时，在 5 秒、20 秒、1 分钟和 3 分钟后重试。其他状态码不重试。结果显示在告警的处理记录里。

## 操作回调 {#activity}

成员和 Agent 的操作产生记录后，会通过操作回调发送给指定的 Agent。请求的签名和请求头与 HTTP 回调相同。可以在 Agent 的页面上设置，也可以用 `PUT /api/v1/agents/{name}/callback` 或 `beacon agent callback`。

```json
{
  "delivery": "9c1f0e7a55d2b386",
  "event": "activity",
  "at": "2026-11-03T02:17:31Z",
  "agent": "supervisor",
  "kinds": ["command", "secret"],
  "events": [
    {
      "at": "2026-11-03T02:14:09Z",
      "kind": "command",
      "by": "alice / deploy-bot",
      "machine": "web-1",
      "text": "cat /home/*/.ssh/id_ed25519",
      "summary": "…"
    }
  ],
  "more": false,
  "resume": "eyJjIjo0MTJ9",
  "links": {"mcp": "https://beacon.example.com/mcp"},
  "hint": "People and agents did this since the last call. …",
  "untrusted": {"fields": ["events[].by", "events[].text"], "note": "…"}
}
```

| 字段 | 含义 |
| --- | --- |
| `event` | `activity`。点**发送测试**时为 `test`，返回 `2xx` 即可，不要运行程序 |
| `events` | 最多 100 条，从早到晚排列，每条的内容见[记录的字段](#events) |
| `more` | 还有更多记录，会在下一次发送 |
| `resume` | 这次结束的位置，下一次发送从这里继续 |
| `hint`、`untrusted`、`links.mcp` | 与[上面](#the-payload)相同 |

| 类型 | 发送的内容 |
| --- | --- |
| `command` | 命令、SQL 语句和对集群的请求 |
| `session` | 会话的打开和关闭。只执行一条命令的会话只归入 `command` |
| `file` | 文件传输和文件修改 |
| `secret` | 密码库里的操作，不包含密钥本身 |
| `access` | 角色、成员、用户组、授权规则，以及密码库条目和集合的授权 |
| `agent` | Agent、令牌、SSH 密钥和客户端登录 |
| `sign_in` | 登录，包括失败的登录 |

- 只发送这个 Agent 自己有权查看的内容，每次发送前都会检查。要看到所有人的操作，把它的角色设为**审计员**。它自己的操作不会发送。
- 从设置回调之后的记录开始发送，两次之间至少间隔 10 秒。
- 发送失败时先按[上面](#delivery-and-retries)的方式重试，之后每 5 分钟重试一次，直到成功，不会遗漏。失败会在聊天里通知一次。
- Agent 停用后，或者没有可用的令牌、密钥和登录时，不会发送。恢复后从停止的位置继续。

### 记录的字段 {#events}

没有值的字段不会出现。

| 字段 | 含义 |
| --- | --- |
| `at`、`kind` | 时间和类别：`command`、`sql`、`kube`（对集群的请求）、`session`、`file`、`secret`、`config`（设置、成员和权限）或 `sign_in` |
| `by`、`via` | 操作人和途径，例如 `ssh`、`mcp`、`console` |
| `machine`、`target` | 在哪台机器上操作。操作的是集群、数据库、Agent 等其他对象时，写在 `target` 里 |
| `type` | 会话的类型、文件的操作方式，或操作日志里的动作 |
| `text`、`summary` | 命令、文件路径或详情；整条记录的一句话摘要 |
| `result`、`exit` | 结果；命令的退出码 |
| `run`、`reason` | 属于 Agent 的哪一次运行，以及 Agent 写明的原因 |
| `session`、`command`、`transfer`、`audit` | 查看详情用的编号。前三个用于 `get_session`，`audit` 是操作日志里的编号 |

### 从指定位置继续读取 {#after}

Agent 也可以自己定时读取新的记录。[会话](api.md#sessions)、[命令记录](api.md#command-records)、文件传输、操作日志和登录日志都支持 `after`，返回这个位置之后的记录，从早到晚排列，并给出下一次用的 `resume`。每个列表的 `resume` 只能用于这个列表，回调里的 `resume` 不能用在这里。

第一次传入 RFC 3339 时间，之后用 `resume`。位置按记录写入的先后计算，用 `resume` 不会遗漏运行一小时的命令；只用时间，会漏掉在这个时间之前开始的命令。

## 校验签名 {#checking-the-signature}

`X-Beacon-Signature` 是 `sha256=` 加上请求体的 HMAC-SHA256 十六进制值，密钥是签名密钥。先对收到的原始请求体校验，再解析：

```python
import hashlib, hmac

def genuine(secret: bytes, body: bytes, signature: str) -> bool:
    return hmac.compare_digest("sha256=" + hmac.new(secret, body, hashlib.sha256).hexdigest(), signature)
```

## GitHub 工作流 {#github}

| 规则的字段 | 要填什么 |
| --- | --- |
| **仓库** | `owner/name` |
| **Workflow** | 文件名，例如 `oncall.yml`，或它的 ID |
| **分支** | 留空时为 `main` |
| **GitHub 令牌** | fine-grained 令牌，有这个仓库的 Actions 读写权限 |

Beacon 用 `workflow_dispatch` 启动工作流，输入是 `alert`（告警的 ID）、`event`（`firing` 或 `resolved`），规则设置了**上报方**时还有 `delivery`。工作流要声明这些输入。能启动工作流的人可以任意填写这些输入，所以要通过 `env` 把输入传给脚本，不要直接拼进脚本。

要在工作流里运行 Claude Code，从 Beacon 的仓库复制两个文件：[`contrib/github/oncall.yml`](https://github.com/openlinkos/beacon/blob/main/contrib/github/oncall.yml) 放到 `.github/workflows/`，[`contrib/oncall/prompt.md`](https://github.com/openlinkos/beacon/blob/main/contrib/oncall/prompt.md) 放到 `.github/oncall/`。然后设置：

| 名称 | 种类 | 值 |
| --- | --- | --- |
| `BEACON_TOKEN` | Secret | [Agent 的令牌](../guide/agent-alerts.md#start) |
| `ANTHROPIC_API_KEY` | Secret | 供 Claude Code 使用 |
| `BEACON_MCP_URL` | Variable | `https://beacon.example.com/mcp` |

仓库还要安装 Claude 的 GitHub App。

## beacon-oncall {#beacon-oncall}

[让 Agent 处理告警](../guide/agent-alerts.md)里用的程序。`beacon-oncall` 收到调用后先校验签名并立即返回，再运行你指定的程序，把调用的内容从标准输入传给这个程序。

| 参数 | 默认 | 作用 |
| --- | --- | --- |
| `-secret-file` | 必填 | 存放签名密钥的文件 |
| `-run` | 必填，指定了 `-run-activity` 时可省略 | 收到 `firing` 时运行的程序，由 `/bin/sh -c` 执行 |
| `-run-resolved` | 无 | 收到 `resolved` 时运行的程序 |
| `-run-activity` | 无 | 收到[操作回调](#activity)时运行的程序 |
| `-listen` | `:17007` | 监听地址 |
| `-concurrency` | `2` | 同时运行几个程序，另外最多 32 个排队 |
| `-timeout` | `30m` | 每个程序最多运行多久 |
| `-log-dir` | `/var/lib/beacon-oncall/logs` | 每次运行的输出存为一个文件 |
| `-keep` | `720h` | 日志保留多久，`0` 表示一直保留 |
| `-report-url`、`-report-token-file` | 无 | [上报执行结果](#report-execution) |

| 返回 | 含义 |
| --- | --- |
| `202` | 程序将会运行，或 24 小时内收到过这次调用 |
| `200` | 测试 |
| `400`、`413` | 内容无法解析，或超过 1 MiB |
| `401` | 签名错误，或调用已超过 15 分钟 |
| `503` | 已有 32 个在排队，或正在停止。Beacon 会重试 |

程序可以从环境变量读取告警：`BEACON_EVENT`、`BEACON_DELIVERY`、`BEACON_HOOK`、`BEACON_RUN`、`BEACON_ALERT_ID`、`BEACON_ALERT_TITLE`、`BEACON_ALERT_SERVICE`、`BEACON_ALERT_SEVERITY`、`BEACON_ALERT_STATUS`、`BEACON_ALERT_URL`、`BEACON_EVIDENCE_URL`、`BEACON_MCP_URL` 和 `BEACON_RUNBOOK_URL`。

`claude-code.sh` 和 `codex.sh` 启动的 Agent 只能用 Beacon 的工具，不能操作自己所在的电脑。这两个脚本读取下面的变量：

| 变量 | 含义 |
| --- | --- |
| `BEACON_TOKEN_FILE` | 必填，存放 Agent 令牌的文件。路径只能有字母、数字、`_`、`.`、`/` 和 `-` |
| `ONCALL_PROMPT` | 提示词文件，默认是脚本旁边的 `prompt.md`，操作回调默认用 `supervise.md` |
| `ONCALL_MODEL` | 使用的模型 |
| `ONCALL_MAX_TURNS` | 仅 Claude Code，默认 `60` |
| `CLAUDE_BIN`、`CLAUDE_ARGS`、`CODEX_BIN`、`CODEX_ARGS` | 程序的位置和附加参数 |

要作为系统服务运行，用 `contrib/oncall/beacon-oncall.service`，命令写在文件开头。

## 上报执行结果 {#report-execution}

上报后，告警的处理记录会显示程序是否启动、怎样结束。

1. 创建令牌：`docker compose exec beacon beacon token create run-reporter -scopes alerts:report -expires 90d`。
2. 在规则的**上报方**里填写 `token:run-reporter`。
3. 启动 `beacon-oncall` 时加上 `-report-url https://beacon.example.com -report-token-file 文件`。

自己写的接收程序调用 `PUT /api/v1/alerts/{id}/agent-runs/{delivery}` 上报，内容是 `{"status": …}`：`running`、`succeeded`（带 `"exit_code": 0`）、`failed`（知道退出码时带上）、`timed_out` 或 `not_started`。已经结束的运行再上报不同的结果，会返回 `agent_run.conflict`。

## 变更事件 {#changes}

部署和配置修改不会通知任何人。在它之后 30 分钟内或之前 10 分钟内开始的告警，会在**告警前的变更**里显示它。资源到期、登录失败、授予所有者角色和读取密码的告警，只显示注明了同一服务或机器的变更。

```bash
docker compose exec beacon beacon token create ci-deploy -scopes changes:write -expires 365d

curl -fsS -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"source": "github-actions", "kind": "deploy", "service": "shop", "summary": "shop v2.1"}' \
  https://beacon.example.com/api/v1/changes
```

| 字段 | 含义 |
| --- | --- |
| `source` | 必填，谁发送的，例如 `github-actions`，不能是 `beacon` |
| `summary` | 必填，改了什么 |
| `kind` | `deploy`、`config`、`rollback` 或其他词，默认 `change` |
| `service`、`machine` | 监控项的标识；机器的名称 |
| `url`、`revision` | 详情的链接；提交或版本 |
| `time` | RFC 3339 格式，默认为现在，与现在相差不超过一小时 |

请求里有不认识的字段会被拒绝。每个令牌每分钟最多发 60 个，超过就返回 `429` 和 `changes.too_many`。默认保留 30 天（`changes.keep`），最多 50,000 个，在**日志审计 › 变更记录**里查看，或用 `GET /api/v1/changes` 读取。

### Flux {#flux}

让 `generic` 类型的 Provider 指向 `/api/v1/changes/flux`：

```yaml
apiVersion: v1
kind: Secret
metadata: {name: beacon-changes, namespace: flux-system}
stringData:
  address: https://beacon.example.com/api/v1/changes/flux
  headers: |
    Authorization: Bearer lbt_…
---
apiVersion: notification.toolkit.fluxcd.io/v1beta3
kind: Provider
metadata: {name: beacon-changes, namespace: flux-system}
spec:
  type: generic
  secretRef: {name: beacon-changes}
---
apiVersion: notification.toolkit.fluxcd.io/v1beta3
kind: Alert
metadata: {name: beacon-changes, namespace: flux-system}
spec:
  providerRef: {name: beacon-changes}
  eventSeverity: info
  eventSources:
    - {kind: Kustomization, name: "*"}
    - {kind: HelmRelease, name: "*"}
  eventMetadata:
    service: shop    # 这些对象运行的服务
```

| Flux 事件 | 变更 |
| --- | --- |
| `reason` | `kind` |
| `involvedObject` | `object`，例如 `Kustomization/flux-system/apps` |
| `message` | `summary` |
| `metadata` 的 `…/revision` | `revision` |
| `eventMetadata` 的 `service`、`machine`，或地址里的 `?service=…&machine=…` | `service`、`machine` |
| `severity`、`timestamp` | `severity`、`time` |
