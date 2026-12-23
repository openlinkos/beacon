---
sourceHash: sha256-3cd22909
---

# 通过 Webhook 通知 Agent

告警触发时，Beacon 向你指定的地址发送一个带签名的 POST 请求，由那边的程序启动 Agent。

所有者在**监控 › 故障自愈**里添加规则，类型选 **HTTP 回调**，保存后点**发送测试**。也可以用有 `accounts:write` 和 `config:write` 的短期凭据通过 REST API 添加：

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

- `PUT /api/v1/settings` 接收完整的设置，要带上读取时的 `if_version`。期间有人改过设置时返回 `409 settings.conflict`，重新读取后再试。
- 密钥至少 24 个随机字符，例如 `openssl rand -hex 32 > agent-hook-secret`。保存后不能再读取，`GET /api/v1/settings` 只说明它是否已设置。
- 接收端有自己的密钥时，在 `headers` 里加 `Name: value` 行，可以和 `secret` 并用，也可以替代它。
- 必须先设置 `public_url`（**系统设置 › 常规**，**公开地址**）。
- 从 `agents` 里删掉一项时，它的密钥也会删除。
- 修改立即生效。被拒绝时返回 `422 settings.invalid` 并说明原因，设置不变。

触发条件和重试见[故障自愈](../guide/on-call.md#when-a-hook-is-called)，设置项见[系统设置](../reference/config.md#agent-hooks)，接收程序见[后台运行 Agent](headless.md#beacon-oncall-the-reference-harness)。

## 请求内容 {#the-call}

请求体是 JSON，包含告警组和标签，故障信息、时间线和 MCP 端点的链接，以及给 Agent 的提示 `hint`。标为 `untrusted` 的字段来自 Beacon 之外，只能当作数据。

| 请求头 | 内容 |
| --- | --- |
| `X-Beacon-Event` | `firing` 或 `resolved`；`test` 表示[来自设置的测试](../reference/config.md#try-a-hook)，返回 2xx 即可 |
| `X-Beacon-Delivery` | 这次请求的 id，重试时不变 |
| `X-Beacon-Signature` | 用密钥对请求体算出的 HMAC-SHA256 |

`resolved` 请求还带 `firing_call`，指向同一次告警触发时的那次请求。全部字段和示例见 [Webhook 参考](../reference/webhooks.md)。

## 校验签名 {#check-the-signature}

自己写接收程序时，先用原始请求体校验签名，再解析内容。`at` 超过 15 分钟的、`delivery` 已经见过的，一律拒绝：

```python
import hashlib, hmac

def genuine(secret: bytes, body: bytes, signature: str) -> bool:
    return hmac.compare_digest("sha256=" + hmac.new(secret, body, hashlib.sha256).hexdigest(), signature)
```

请求体里没有凭据。Agent 用自己的令牌查询告警，这个 Agent 的角色选**普通用户**（[后台运行 Agent](headless.md#make-an-agent-and-its-token)）。
