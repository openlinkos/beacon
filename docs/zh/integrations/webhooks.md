---
sourceHash: sha256-d4604e91
---

# 被 webhook 唤醒的 Agent

`kind: webhook` 的钩子是一次带签名的 POST，发到你指定的地址。另一头有程序运行 Agent。钩子属于设置：告警分区里的 `agents` 列表，每个钩子的密钥加密保存在 `agent_secrets` 里（[系统设置](../reference/config.md#agent-hooks)）。所有者可以在**设置 › 告警**的 **Agent 钩子**下添加，再用**发送测试**试一下；也可以通过 REST API 添加，这里用的是有 `accounts:write` 和 `config:write` 的短期凭据：

```sh
(
  set -eu
  admin=$(docker exec beacon beacon token create hook-settings -scopes accounts:write,config:write -expires 1h)
  current=$(curl -fsS -H "Authorization: Bearer $admin" https://status.example.com/api/v1/settings)
  jq -nc --argjson cur "$current" --arg secret "$(cat agent-hook-secret)" '
    {if_version: $cur.version,
     settings: ($cur.settings | .agents += [{name: "claude-oncall", kind: "webhook",
       url: "https://agents.example.com/hooks/beacon"}]),
     secrets: {agent_secrets: {"claude-oncall": {secret: $secret}}}}' |
    curl -fsS -X PUT -H "Authorization: Bearer $admin" -H 'Content-Type: application/json' --data @- \
      https://status.example.com/api/v1/settings >/dev/null
  docker exec beacon beacon token revoke hook-settings
)
```

- `PUT /api/v1/settings` 接收完整的设置，所以示例先读出设置，加上钩子，再连同 `if_version` 写回。期间有人改过设置时，请求会被拒绝（`409 settings.conflict`）。
- 密钥至少 24 个随机字符，比如 `openssl rand -hex 32 > agent-hook-secret`。它只写不读：`GET /api/v1/settings` 只说明它是否已设置。接收端要校验自己的密钥时，`headers` 接收若干行 `Name: value`，可以和 `secret` 并用，也可以替代它。
- 钩子需要 `public_url`（**设置 › 常规**，**公开地址**）：调用要告诉 Agent 证据在哪里。
- 密钥随钩子存在。从 `agents` 里删掉钩子，它的密钥也随之删除。

Beacon 校验修改后立即生效，无需重启。被拒绝的修改（`422 settings.invalid`）会说明哪里不对，什么也不改。

[让 Agent 值班](../guide/on-call.md#wake-an-agent)讲了钩子什么时候被调用、各字段是什么含义、怎样重试、每次调用的结果记在哪里。另一头的 `beacon-oncall` 接收 webhook、校验签名、启动 Agent（[无头 Agent 与 CI](headless.md#beacon-oncall-the-reference-harness)）。

## 调用 {#the-call}

Beacon 把一段 JSON POST 到钩子的 `url`。请求体里有：

- 告警组和它的标签；
- 指向证据、时间线和 MCP 端点的链接；
- 一句告诉 Agent 从哪里开始的 `hint`。

随之有三个请求头：

| 请求头 | 内容 |
| --- | --- |
| `X-Beacon-Event` | `firing` 或 `resolved`；`test` 表示[来自设置的测试](../reference/config.md#try-a-hook)，不涉及任何告警，接收端返回 2xx 即可，不做别的处理 |
| `X-Beacon-Delivery` | 这次调用的 id，每次重试都一样 |
| `X-Beacon-Signature` | 用密钥对请求体算出的 HMAC-SHA256 |

`resolved` 调用还带 `firing_call`：这一轮里叫醒 Agent 的那次调用。有了它，就能认出还在写备注的那次运行。每个请求头和字段，以及一份完整的载荷，见 [Webhook 参考](../reference/webhooks.md)。

## 校验签名 {#check-the-signature}

自己写接收程序的话，先用原始请求体校验签名，再解析内容。`at` 超过 15 分钟的、`delivery` 已经见过的，一律拒绝：

```python
import hashlib, hmac

def genuine(secret: bytes, body: bytes, signature: str) -> bool:
    return hmac.compare_digest("sha256=" + hmac.new(secret, body, hashlib.sha256).hexdigest(), signature)
```

载荷里没有任何凭据。Agent 用自己的令牌查询证据：这个令牌属于一个预设为**值班**的 Agent，能读证据、认领告警、写备注（[无头 Agent 与 CI](headless.md#make-an-agent-and-its-token)）。

## 信任边界 {#trust}

接收程序只校验签名、启动程序。它决定的就这么多。

- **有边界**。Agent 之后能做什么，取决于它的预设、它所有者的角色，以及它能连哪些机器。
- **有记录**。每次调用、每条命令、每次会话都经过 Beacon。Beacon 把它们记下来，在卡片和告警群里给人看；暂停开关能让它停下。
- **载荷里没有凭据**。接收程序和包装脚本只从文件读取密钥，既不记录密钥，也不记录载荷。
- **外来的文字只是数据**。提示词要求 Agent 把来自 Beacon 之外的内容当作数据，Beacon 也把这些字段标为 `untrusted`。
