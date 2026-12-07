---
sourceHash: sha256-6a35ec18
---

# 将告警发送到 Slack

Beacon 通过传入 Webhook 将告警触发和恢复消息发送到 Slack 频道，它是一个类型为 `slack` 的[通知渠道](../guide/monitoring.md#channels)。设置 `public_url` 后，用户从消息登录控制台即可打开同一事件。值班人员可以用自己的 Beacon 账号认领、查看证据和交接。

## 设置频道 {#set-up-the-channel}

1. 在 Slack 应用中[启用传入 Webhook](https://docs.slack.dev/messaging/sending-messages-using-incoming-webhooks/)，并为接收告警的频道授权。首次演练用测试频道。Webhook URL 内含凭据，不要放进版本控制或聊天。
2. 把 `public_url` 设为收件人登录控制台时使用的地址：**设置 › 常规**，**公开地址**。
3. 在控制台打开**通知渠道**，选择**添加渠道**。选择 **Slack**，粘贴 Webhook URL。勾选**默认：新监控项使用此渠道**，这样没有指定渠道的监控项的告警、以及不属于任何监控项的告警都会发到这里；或者把渠道加到需要它的监控项上（**现在加到所有监控项**会加到全部监控项）。保存后点**发送测试**。

用 REST API 时，由有 `config:write` 的人或独立凭据添加同样的渠道并测试：

```bash
curl -fsS -X POST https://status.example.com/api/v1/notification-channels \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name": "Slack alerts", "type": "slack", "default": true,
       "secrets": {"webhook_url": "https://hooks.slack.com/services/…"}}'
curl -fsS -X POST -H "Authorization: Bearer $BEACON_TOKEN" \
  https://status.example.com/api/v1/notification-channels/slack-alerts/test
```

第一个请求的返回里有渠道的 `id`。Webhook URL 是密钥：Beacon 将它加密保存，渠道只说明它已设置（`secrets_set`）。测试返回 `ok`，或者一个说明 Slack 应答的 `error`。渠道和值班人员的通知并行：卡片、事件群和[手机升级](../reference/config.md#escalation-and-acknowledgements)都不受影响。

在 HA 部署中，先升级两个中心再添加渠道。

### 旧的 Slack 设置 {#the-older-slack-setting}

有通知渠道之前，Slack 是单独的设置：告警分区里的密钥 `slack_webhook_url`，由 `escalation.<severity>.channel: slack` 指定为通知值班人员的路径。它仍然可用，只能通过 REST API（`PATCH /api/v1/settings/alerting`）设置。带通知渠道的版本首次启动时，会用它生成一个默认的 `slack` 渠道。旧设置生效期间，这个渠道不发送。要让渠道接手，在渠道上点**清除旧设置**，或用 `PATCH /api/v1/settings/alerting` 发送 `"secrets": {"slack_webhook_url": ""}`。

## 值班人员用的按钮 {#buttons}

开启**聊天内操作**后，渠道改由你的应用的机器人发消息，不再经过 Webhook，告警消息带上**认领**和**静默**按钮。值班人员直接在 Slack 里点，Beacon 按**设置 › 告警**里**值班人员**的 Slack 成员 ID 认人；别人点了，会被告知只有值班的人可以处理告警，什么也不会发生。按钮操作通过 Socket Mode 传回，所以 Beacon 不需要公网地址。应用需要开启 Socket Mode 并有应用级令牌（`connections:write`），打开交互，还要有一个在告警频道里、带 `chat:write` 的机器人令牌。具体步骤见[在聊天里处理告警](../guide/monitoring.md#chat-actions)。

## 验证送达与交接 {#verify-delivery-and-handover}

运行一次[演练](../guide/drills.md)，确认测试频道收到触发与恢复消息。演练的告警属于监控项 `drill`，所以渠道要么是默认渠道，要么被这个监控项指定。从消息打开告警，用值班账号登录，并让接班人在同一事件确认看到交接。**通知渠道**页上这个渠道的一行显示还在等待的消息和最近一次错误（`GET /api/v1/notification-channels/{id}` 里的 `pending` 和 `last_error`）。实际送达需要在收件人的 Slack 中核对。

Beacon 将消息排队保存在数据库中，提交失败时重试。同一事件同一渠道的触发消息先于恢复提交，重启后也按此顺序。失败的消息一分钟后重试，之后间隔逐次翻倍，最长一小时，一天后放弃，审计日志会记录（`channel_give_up`）。Slack 传入 Webhook 没有用于去重的投递编号。如果 Slack 已接收消息而 Beacon 未收到应答，重试可能显示两条消息，两条都会指向同一事件。
