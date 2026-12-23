---
sourceHash: sha256-c56b1dc0
---

# 通过 Webhook 接收告警

Beacon 把带签名的通知发到你运行的接收端，由它记录或转发。这是一种类型为 `webhook` 的[通知渠道](../guide/monitoring.md#channels)。要通知 Agent，见[通过 Webhook 通知 Agent](webhooks.md)。

## 配置接收端 {#configure-a-receiver}

1. 准备一个接收地址和一份随机的签名密钥。先用专门的测试接收端，例如 `https://notifications.example.com/beacon-test`。请求经过你无法控制的网络时使用 HTTPS。接收端和 Beacon 在同一台机器上时，可以用回环地址上的 HTTP，但 Beacon 要能从自己的网络访问它。
2. 在控制台打开**监控 › 通知渠道**，点**添加渠道**，类型选 **Webhook（签名 JSON）**，填写 **URL** 和**签名密钥**。
3. 勾选**新监控项默认使用**，没有指定渠道的监控项的告警和不属于任何监控项的告警就会发到这里；也可以只在需要的监控项上选择这个渠道。
4. 点**发送测试**，收到后点**添加渠道**。
5. 设置 `public_url`（**系统设置 › 常规**，**公开地址**），通知里才有告警链接。

也可以用有 `config:write` 的凭据通过 REST API 添加并测试：

```bash
curl -fsS -X POST https://status.example.com/api/v1/notification-channels \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name": "Team relay", "type": "webhook", "default": true,
       "secrets": {"url": "https://notifications.example.com/beacon-test", "signing_secret": "…"}}'
curl -fsS -X POST -H "Authorization: Bearer $BEACON_TOKEN" \
  https://status.example.com/api/v1/notification-channels/team-relay/test
```

URL 和签名密钥都加密保存，只能看到是否已设置（`secrets_set`）。测试返回 `ok`，或说明失败原因的 `error`，例如接收端返回的 HTTP 状态码。通知渠道不影响发给接收人的卡片和[手机通知](../reference/config.md#escalation-and-acknowledgements)。

### 旧的通知 Webhook 设置 {#the-older-notification-webhook-setting}

旧版本用密钥 `notification_webhook_url` 和 `notification_webhook_secret` 配置，并由 `escalation.<severity>.channel: notification_webhook` 指定。旧设置仍然可用，只能通过 `PATCH /api/v1/settings/alerting` 修改，发送的是 `version` 1：没有 `title`、`text`、`alert.monitor`、`alert.service` 和 `alert.reason`，标题在 `alert.title` 里。

升级后，Beacon 会用旧设置生成一个默认的 `webhook` 渠道，旧设置清除前这个渠道不发送。要改用渠道，在渠道上点**清除旧设置**，或用 `PATCH /api/v1/settings/alerting` 把两个密钥都设为 `""`。

## 接收通知 {#verify-and-accept-a-notification}

Beacon 以 `application/json` 发送 POST 请求。请求头 `X-Beacon-Signature` 是 `sha256=` 加上对请求体原始字节计算的十六进制 HMAC-SHA256。先以常量时间校验签名，再解析 JSON。密钥按文本读取，并去掉首尾空白。每次最多等待 15 秒，重定向算作失败。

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

- `event` 为 `firing`、`severity_raised`（级别升高，`alert.previous_severity` 是原来的级别）、`alert_added`（告警组里新增了告警，`text` 写明是哪些）、`silence_ended`（静默结束，告警仍在触发）、`ack_ended`（认领到期，告警仍在触发）、`reminder`（监控项开启重复提醒时）、`resolved` 或 `test`（`alert` 的字段为空）。以后可能增加新的值，遇到不认识的值，按仍在触发的告警处理。`at` 是 RFC 3339 时间戳。`severity` 为 `critical`、`warning` 或 `info`。`title` 和 `text` 要作为不可信的纯文本显示。
- `delivery` 是每个事件的 ID，也在 `X-Beacon-Delivery` 请求头里，重试时 ID 和请求体都不变。把它用作持久化存储的唯一键，在同一个事务里记录通知或放入转发队列，重试期间不要删除。已有记录时直接返回成功。
- `alert.id` 标识告警，`alert.episode` 标识其中一次故障。同一次故障的 `firing` 先于 `resolved`；告警再次触发时，`episode` 会变。配置了 `public_url` 时，`alert.url` 登录后打开这条告警，账号要有查看或处理告警的权限。
- 记录通知或写入持久队列后，返回任意 `2xx`。失败时一分钟后重试，间隔逐次翻倍，最长一小时，一天后放弃；Beacon 重启后继续重试。放弃的投递记入操作日志（`channel_give_up`），渠道上显示最近一次错误。`2xx` 只表示接收端已收到，请到目标群或设备上确认人能看到。

## 测试送达 {#rehearse-delivery}

1. 接入测试接收端；或在代码仓库根目录，用支持通知渠道的 Beacon 二进制文件运行自动检查。检查只监听回环地址，使用临时凭据：

   ```bash
   python3 deploy/smoke-notification-webhook.py /path/to/beacon
   ```

2. 在有拨测节点上报的测试 Beacon 上[运行一次演练](../guide/drills.md)。演练的告警属于监控项 `drill`，所以渠道要是默认渠道，或已在这个监控项上选择。
3. 核对 `firing` 通知的签名，用普通用户角色的测试账号打开告警链接。结束演练后，确认收到 `resolved`：`episode` 相同，`delivery` 不同。
