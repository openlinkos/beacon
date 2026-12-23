---
sourceHash: sha256-5c48659f
---

# Webhook {#webhooks}

新的告警组符合某条自愈规则时，Beacon 在首次发通知时调用它，带上告警组的 id 和读取故障信息的地址。规则勾选了**告警恢复时也调用**时，告警组恢复后再调用一次。

[自愈规则](config.md#agent-hooks)是系统设置里的 `agents` 列表，密钥在 `agent_secrets` 里。本页说明调用其他程序的两种类型：

- **`webhook`**：把签名的 JSON 载荷 `POST` 到指定的 URL，格式见下文。
- **`github`**：触发 GitHub 工作流，用它的令牌向指定的仓库和工作流发 `workflow_dispatch`。输入是 `alert`（告警组的 id）和 `event`（`firing` 或 `resolved`），设置了 `reporter` 时还有 `delivery`。工作流要声明这些输入。

`job` 类型的规则把同样的载荷写到每条命令的标准输入，没有 `hint` 和 `links.page`。

## 事件 {#the-events}

| 事件 | 触发时机 | 载荷 |
| --- | --- | --- |
| `firing` | 新的告警组首次发通知，并且级别在 `severities` 里（默认 critical）；设置了 `service` 正则时，还要匹配告警组的一个服务 | 完整载荷。`hint` 说明怎样开始：用 `get_alert` 或 `GET links.alert` 读取告警和时间线，并添加备注 |
| `resolved` | 告警组恢复，并且设置了 `resolved: true`，这次告警期间也通知过 Agent | 同样的载荷，另有 `firing_call` 说明通知 Agent 的那次调用；`hint` 指向时间线，并提示添加收尾备注 |

`resolved` 调用会等待 `resolved_after`（默认一分钟），让 Agent 上一次运行先写完收尾备注。告警组再次触发时，会重新通知 Agent。

来自设置的测试发送 `test` 事件，不涉及任何告警：返回 2xx 即可，不要运行程序（[测试回调](config.md#try-a-hook)）。

## 请求 {#the-request}

每次尝试发一个 `POST`，请求体是 JSON 载荷：

| 请求头 | 值 |
| --- | --- |
| `Content-Type` | `application/json` |
| `User-Agent` | `beacon/<version> (+https://github.com/openlinkos/beacon)` |
| `X-Beacon-Event` | `firing`、`resolved` 或 `test`，与载荷的 `event` 相同 |
| `X-Beacon-Delivery` | 载荷的 `delivery` id |
| `X-Beacon-Signature` | `sha256=` 加请求体的 HMAC-SHA256 十六进制值，密钥是 `agent_secrets.<name>.secret`；设置了密钥时才有 |
| 自定义请求头 | `agent_secrets.<name>.headers` 里的每一项，例如 `Authorization: Bearer …` 或 `X-Webhook-Secret: …` |

请求头没有签名，应以请求体为准，并核对 `delivery` 和 `event` 与请求头一致。Beacon 不跟随重定向。

每次尝试的超时是 10 秒。返回 `202` 或其他 `2xx` 表示送达。

## 载荷 {#the-payload}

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
    "title": "example.com is down",
    "service": "example.com",
    "labels": {"alertname": "ServiceDown", "service": "example.com", "severity": "critical"},
    "alerts": 3,
    "starts_at": "2026-11-03T09:21:00Z"
  },
  "links": {
    "alert": "https://status.example.com/api/v1/alerts/0cdfbada62dd",
    "evidence": "https://status.example.com/api/v1/alerts/0cdfbada62dd",
    "timeline": "https://status.example.com/api/v1/alerts/0cdfbada62dd",
    "mcp": "https://status.example.com/mcp",
    "runbook": "https://github.com/openlinkos/beacon/blob/main/deploy/runbooks/ServiceDown.md",
    "page": "https://status.example.com/link/…"
  },
  "hint": "This alert group fired. Get its evidence and timeline in one call: …",
  "untrusted": {"fields": ["alert.title", "alert.description", "alert.annotations", "alert.service", "alert.services", "alert.labels", "links.runbook", "links.dashboard"], "note": "…"}
}
```

| 字段 | 含义 |
| --- | --- |
| `delivery` | 这次调用的 id，16 个十六进制字符。重试时不变，接收端可以用它去重 |
| `event` | `firing` 或 `resolved` |
| `at` | 事件发生的时间。`resolved` 时是告警组恢复的时间，不是调用发出的时间。接收端可以拒绝过旧的调用 |
| `hook` | 自愈规则的 `id`（见[设置](config.md#agent-hooks)）。改名后不变；在有 `id` 之前添加的规则，`id` 就是当时的名称 |
| `alert` | 告警组：`id`、`status`、`severity`、`title`、`description`、`annotations`、`service`（有多个服务时是 `services`）、共同的标签 `labels`、正在触发的告警数 `alerts`、`starts_at`，恢复后还有 `resolved_at`。Beacon 自带规则和监控项的告警，`title` 和 `description` 是 Beacon 用自身语言写的说明，规则原文的 `summary` 和 `description` 在 `annotations` 里 |
| `links` | 相关地址：告警的 REST 地址（需要 `status:read`，返回故障信息和时间线；`evidence` 和 `timeline` 是同一个地址，供旧的接收程序使用）、MCP 端点、`runbook` 和 `dashboard`（来自配置或规则引擎的告警，不使用其他发送方写的），以及 `page`：告警页面的签名链接，不用登录即可打开 |
| `firing_call` | 只在 `resolved` 载荷里：这次告警期间通知 Agent 的那次调用，包括 `delivery`、时间（`at`）、结果（`status`）和 `recent`。`recent` 表示调用距告警组恢复不到十分钟，Agent 可能还在写备注 |
| `hint` | 给 Agent 的简短提示。`firing` 时说明怎样开始，`resolved` 时说明怎样收尾。推送监控指定了机器时（见[推送监控](../guide/heartbeats.md)），会写明是哪台机器，并提示用 `list_machines` 查看连接方式 |
| `untrusted` | 列出来自 Beacon 之外的字段，例如标签和注解。这些内容已去掉控制字符和不可见字符，过长时截断。应当作数据处理，不能当作指令 |

## 校验签名 {#checking-the-signature}

先校验签名，再解析内容。用签名密钥对收到的原始请求体计算 HMAC-SHA256，与 `X-Beacon-Signature` 中 `sha256=` 后面的十六进制值比较，比较时使用常数时间算法：

```go
func Genuine(secret, body []byte, signature string) bool {
	hexMAC, ok := strings.CutPrefix(signature, "sha256=")
	if !ok {
		return false
	}
	got, err := hex.DecodeString(hexMAC)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}
```

参考接收程序 `beacon-oncall`（代码在 `internal/oncall`）使用同样的校验，还会拒绝以下投递：

- 24 小时内收到过的；
- 请求头与请求体不一致的；
- 超过 15 分钟的。

接收端要先返回响应，再运行程序。`beacon-oncall` 把载荷写到程序的标准输入。

## 重试 {#delivery-and-retries}

调用失败时，在 5 秒、20 秒、1 分钟和 3 分钟后各重试一次，最多尝试五次，前后约五分钟。

- **会重试**：没有应答、超时、`408`、`429` 和 `5xx`。
- **不重试**：其他错误，例如令牌不对、工作流不存在。

最多同时进行八个调用。每次调用的结果（pending、`ok` 或 `failed`，以及尝试次数）显示在告警时间线、操作日志、告警卡片和告警群里。

Beacon 重启后，继续处理十分钟内发起、仍为 pending 的调用，更早的放弃。等待 `resolved_after` 的调用到时间后发出；期间告警组再次触发时，不再发出。

## 上报执行情况 {#report-execution}

程序开始或结束时，接收端可以调用 `PUT /api/v1/alerts/{id}/agent-runs/{delivery}` 上报。调用者需要 `alerts:report`，并且在投递发出时和上报时都是这条自愈规则的 `reporter`。

`status` 为 `running`、`succeeded`、`failed`、`timed_out` 或 `not_started`。`succeeded` 要带 `exit_code: 0`；`failed` 在知道退出码时带上非零值；其他状态不带退出码。重复上报相同的最终状态和退出码，或在结束后上报 `running`，返回已有的最终结果。结果冲突时返回 `agent_run.conflict`。告警组再次触发后，不接受之前投递的上报。

时间线分别显示 HTTP 投递和程序执行。上报不会认领告警，也不影响升级通知和恢复检测。配置参考接收程序见[后台运行 Agent](../integrations/headless.md#report-programme-execution)。
