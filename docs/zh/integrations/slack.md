---
sourceHash: sha256-55b361d1
---

# 将告警发送到 Slack

Beacon 通过传入 Webhook 把告警触发和恢复消息发到 Slack 频道。这是一种类型为 `slack` 的[通知渠道](../guide/monitoring.md#channels)。

## 设置频道 {#set-up-the-channel}

1. 在 Slack 应用中[启用传入 Webhook](https://docs.slack.dev/messaging/sending-messages-using-incoming-webhooks/)，并为接收告警的频道授权。第一次先用测试频道。Webhook URL 内含凭据，不要放进版本控制或聊天。
2. 把 `public_url`（**系统设置 › 常规**，**公开地址**）设为收件人登录控制台的地址，消息里才有告警链接。
3. 在控制台打开**监控 › 通知渠道**，点**添加渠道**，类型选 **Slack**，粘贴 Webhook URL。
4. 勾选**新监控项默认使用**，没有指定渠道的监控项的告警和不属于任何监控项的告警就会发到这里；也可以只在需要的监控项上选择这个渠道，或点**添加到所有监控项**。
5. 点**发送测试**，收到后点**添加渠道**。

也可以用有 `config:write` 的凭据通过 REST API 添加并测试：

```bash
curl -fsS -X POST https://status.example.com/api/v1/notification-channels \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name": "Slack alerts", "type": "slack", "default": true,
       "secrets": {"webhook_url": "https://hooks.slack.com/services/…"}}'
curl -fsS -X POST -H "Authorization: Bearer $BEACON_TOKEN" \
  https://status.example.com/api/v1/notification-channels/slack-alerts/test
```

渠道的 `id` 在第一个请求的返回里。Webhook URL 加密保存，只能看到是否已设置（`secrets_set`）。测试返回 `ok`，或说明失败原因的 `error`，例如 Slack 返回的 HTTP 状态码。通知渠道不影响发给接收人的卡片和[手机通知](../reference/config.md#escalation-and-acknowledgements)。

主备部署要先升级两个中心，再添加渠道。

### 旧的 Slack 设置 {#the-older-slack-setting}

旧版本用密钥 `slack_webhook_url` 配置，并由 `escalation.<severity>.channel: slack` 指定。旧设置仍然可用，只能通过 `PATCH /api/v1/settings/alerting` 修改。

升级后，Beacon 会用旧设置生成一个默认的 `slack` 渠道，旧设置清除前这个渠道不发送。要改用渠道，在渠道上点**清除旧设置**，或用 `PATCH /api/v1/settings/alerting` 发送 `"secrets": {"slack_webhook_url": ""}`。

## Slack 里的按钮 {#buttons}

开启**聊天内操作**后，告警消息改由你的应用的机器人发送，带有**认领**和**静默**按钮。只有在**监控 › 通知规则**里填了 Slack 成员 ID 的接收人能用。

应用需要：

- 开启 Socket Mode，并有应用级令牌（`connections:write`），Beacon 不需要公网地址；
- 打开交互；
- 带 `chat:write` 的机器人令牌，机器人已加入告警频道。

步骤见[在聊天里处理告警](../guide/monitoring.md#chat-actions)。

## 验证送达 {#verify-delivery-and-handover}

1. 运行一次[演练](../guide/drills.md)，确认测试频道收到触发和恢复消息。演练的告警属于监控项 `drill`，所以渠道要是默认渠道，或已在这个监控项上选择。
2. 从消息打开告警，用普通用户角色的账号登录，认领并写一条备注，再让另一个人确认能看到。
3. 没收到时，在**监控 › 通知渠道**里查看等待中的消息和最近一次错误（`GET /api/v1/notification-channels/{id}` 里的 `pending` 和 `last_error`）。

失败的消息一分钟后重试，间隔逐次翻倍，最长一小时，一天后放弃并记入操作日志（`channel_give_up`）。同一条告警的触发消息先于恢复消息，重启后也是。Slack 已接收而 Beacon 没收到应答时，重试可能让同一条消息显示两次。
