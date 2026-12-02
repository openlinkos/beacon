---
sourceHash: sha256-8357f07b
---

# 通过通知 Webhook 发送告警

Beacon 将带签名的通知发给你运行的接收端，它是一个类型为 `webhook` 的[通知渠道](../guide/monitoring.md#channels)。接收端可以记录通知，也可以转发到团队的聊天群。值班人登录 Beacon 后，可以认领、备注或查看证据。唤醒 Agent 使用[单独的接入方式](webhooks.md)。

## 配置接收端 {#configure-a-receiver}

先使用专用的测试接收端，例如 `https://notifications.example.com/beacon-test`，并准备一份共享随机密钥。接收端使用同一份密钥。请求经过你无法控制的网络时使用 HTTPS。接收端和 Beacon 在同一台机器时，只要 Beacon 能从自己的网络访问它，也可使用回环地址上的 HTTP。

在控制台打开**通知渠道**，选择**添加渠道**。选择 **Webhook（签名 JSON）**，填写 **URL** 和**签名密钥**。勾选**默认：新监控项使用此渠道**，这样没有指定渠道的监控项的告警、以及不属于任何监控项的告警都会发到这里；或者把渠道加到需要它的监控项上。保存后点**发送测试**。设置 `public_url`（**设置 › 常规**，**公开地址**），通知里才有指向事件的链接。

用 REST API 时，由有 `config:write` 的人或独立凭据添加同样的渠道并测试：

```bash
curl -fsS -X POST https://status.example.com/api/v1/notification-channels \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name": "Team relay", "type": "webhook", "default": true,
       "secrets": {"url": "https://notifications.example.com/beacon-test", "signing_secret": "…"}}'
curl -fsS -X POST -H "Authorization: Bearer $BEACON_TOKEN" \
  https://status.example.com/api/v1/notification-channels/team-relay/test
```

URL 和签名密钥都是密钥：Beacon 将它们加密保存，渠道只说明它们已设置（`secrets_set`）。测试会立即发送一个带签名的 `test` 事件，返回 `ok`，或者一个说明接收端应答的 `error`。渠道和值班人员的通知并行：卡片、事件群和[手机升级](../reference/config.md#escalation-and-acknowledgements)都不受影响。

### 旧的通知 Webhook 设置 {#the-older-notification-webhook-setting}

有通知渠道之前，通知 Webhook 是单独的设置：告警分区里的密钥 `notification_webhook_url` 和 `notification_webhook_secret`，由 `escalation.<severity>.channel: notification_webhook` 指定为通知值班人员的路径。它仍然可用，只能通过 REST API（`PATCH /api/v1/settings/alerting`）设置，发送的是 `version` 1：字段相同，但没有 `title`、`text`、`alert.monitor`、`alert.service` 和 `alert.reason`，标题在 `alert.title` 里。带通知渠道的版本首次启动时，会用它生成一个默认的 `webhook` 渠道。旧设置生效期间，这个渠道不发送。要让渠道接手，在渠道上点**清除旧设置**，或用 `PATCH /api/v1/settings/alerting` 把两个密钥都设为 `""`。

## 验签并接收通知 {#verify-and-accept-a-notification}

Beacon 以 `application/json` 发送 POST 请求，并带有 `X-Beacon-Signature` 请求头。请求头是 `sha256=` 加上对请求体原始字节计算出的十六进制 HMAC-SHA256。先以常量时间校验签名，再解析 JSON。按文本读取共享密钥，并去掉首尾空白。每次尝试最多等待 15 秒，重定向视为提交失败。

```python
import hmac

def valid_signature(secret: bytes, raw_body: bytes, signature: str) -> bool:
    expected = "sha256=" + hmac.digest(secret, raw_body, "sha256").hex()
    return signature.isascii() and hmac.compare_digest(expected, signature)
```

```json
{
  "version": 2,
  "delivery": "4ba9a1c23fd8e017",
  "event": "firing",
  "at": "2026-11-03T09:24:00Z",
  "title": "[Firing] drill is down",
  "text": "Critical · http_status",
  "alert": {
    "id": "0cdfbada62dd",
    "episode": "57ee04bfe414d211",
    "severity": "critical",
    "monitor": "drill",
    "service": "drill",
    "reason": "http_status",
    "url": "https://status.example.com/workspace/sign-in?next=%2Fconsole%2Falerts%2F0cdfbada62dd%2Fepisodes%2F57ee04bfe414d211"
  }
}
```

- `event` 为 `firing`、`resolved`、`reminder`（监控项要求提醒时，在它持续故障期间发送）或 `test`（来自**发送测试**，`alert` 的字段为空）。`at` 是 RFC 3339 时间戳。`severity` 为 `critical`、`warning` 或 `info`。`title` 和 `text` 按配置的语言写给人看，请作为不可信的纯文本显示。
- 每个事件有一个不透明的 `delivery` ID，也在 `X-Beacon-Delivery` 请求头里发送。重试沿用同一个 ID 和同一个请求体。将它用作持久化存储的唯一键，并在同一个事务内记录通知或放入转发队列。在重试期间保留此键。如果已有记录，直接返回成功，避免重复处理。
- `alert.id` 标识告警组，`alert.episode` 标识一次告警过程。Beacon 按顺序把同组的通知投递到一个渠道，所以同一次告警的 `firing` 先于 `resolved`。同组告警再次触发时会获得新的 `episode`。配置了 `public_url` 时，`alert.url` 会在登录后打开同一条告警。账号仍需具备查看或处理告警的权限。
- 记录通知或写入持久队列后，返回任意 `2xx`。提交失败一分钟后重试，之后间隔逐次翻倍，最长一小时。待发送通知在 Beacon 重启后也会保留，最长保留至入队后一天。放弃的投递记在审计日志中（`channel_give_up`），渠道上也会显示最近一次错误。`2xx` 证明接收端受理，人工收件须到目标群或设备核验。

## 演练送达 {#rehearse-delivery}

1. 接入测试接收端，或从代码仓库根目录用支持通知渠道的本机 Beacon 二进制文件运行隔离验收。脚本只监听回环地址，使用临时凭据。脚本添加一个带签名的 Webhook 渠道，先拒绝第一次带签名的请求，再重启 Beacon，核对重试 ID、恢复顺序、签名、去重处理、告警链接和渠道测试。

   ```bash
   python3 deploy/smoke-notification-webhook.py /path/to/beacon
   ```

2. 测试 Beacon 上至少有两个检测点上报后，[运行一次演练](../guide/drills.md)。演练的告警属于监控项 `drill`，所以渠道要么是默认渠道，要么被这个监控项指定。检查带签名的 `firing` 通知，再用测试值班账号打开告警链接。结束演练后，确认收到 `resolved`，其 `episode` 相同，`delivery` ID 不同。
