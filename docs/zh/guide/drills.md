---
sourceHash: sha256-5230c2f6
---

# 故障演练

你需要：

- 至少一个拨测节点在上报；要让演练[通过验证](#recognise-a-verified-exercise)，至少两个。
- 要验证 Agent 处理告警，先完成[授权 Agent 处理告警](on-call.md)，并启动接收程序。
- 要验证通知送达，准备测试用的 [Slack 频道](../integrations/slack.md)、[通知接收端](../integrations/notification-webhook.md)或[飞书群](../integrations/feishu.md)。没有配置时，在控制台查看告警。

还没有部署时，按[装在服务器上](../self-hosting/install.md)的第 1 到 4 步操作，或者[在本机试一试](quickstart.md)。命令在中心上执行，参考部署里是 `docker exec beacon beacon …`。

## 演练服务 {#the-drill-service}

演练使用 Beacon 自带的服务 `/drill/healthz`，平时返回 200，演练期间返回 503。每个拨测节点都通过级别为 critical 的监控项 `drill` 检测它；参考部署的 `deploy/monitors/monitors.yaml` 里有这个监控项，首次安装时会导入。不要把 `drill` 放进用户能访问的状态页。

## 开始演练 {#break-it}

```bash
docker exec beacon beacon drill fail 15m
```

命令会输出 `drill until …: /drill/healthz answers 503`。

- 演练时长为 1 秒到 2 小时。
- `beacon drill status` 查看演练状态。
- `beacon drill off` 结束演练。

三到四分钟后，可以在**监控 › 告警**、`GET /api/v1/alerts` 或 MCP 的 `list_alerts` 里看到 `ServiceDown`。手机通知（Pushover 或 Bark）按设置的延时发送。开始和结束演练都记为变更事件。

### 查看已验证的演练 {#recognise-a-verified-exercise}

要在历史事件中标记演练，把 `gateway.exercise_target` 设为 `drill` 监控项所用的 HTTPS 地址，即 Beacon 自身的 `/drill/healthz`。控制台里没有这一项，由所有者用 `PATCH /api/v1/settings/storage` 设置，带上 `GET /api/v1/settings/storage` 返回的 `if_version` 和 `{"settings": {"gateway": {"exercise_target": "https://status.example.com/drill/healthz"}}}`。

还需要：

- 至少两个拨测节点检测该地址，它们的 `beacon-probe` 都支持发送演练凭据；
- 演练开始时，`drill` 没有正在触发的 `ServiceDown` 告警。

核实通过后，这次故障的结果带有 `origin: exercise` 和演练编号（`exercise_run`），可以在 `GET /api/v1/alerts/{id}` 和 `GET /api/v1/alerts?state=resolved` 的历史部分看到。`beacon drill status` 列出已核实演练响应的拨测节点。

普通的端点故障、旧版拨测程序、样本不匹配或数据缺失，都会使来源无法确认。来源只针对首次判定为故障时的检测。之后的失败和恢复经过，请看这条告警的时间线。

## 让 Agent 处理演练告警 {#walk-the-loop}

还没有调用它的自愈规则时，可以直接让 Agent 处理：*「现在有告警吗？查看检测结果，检查机器，告诉我你打算怎么做。」*

然后逐项验证：

- **`add_note`** 把 Agent 的发现记到时间线和飞书卡片。认领和静默由人操作，请在控制台或卡片上自己验证一次；认领有效期间，通知不会升级。
- **在机器上执行命令。** 让 Agent 在一台[已登记的机器](machines.md)上运行 `hostname`，然后在**堡垒机 › 会话**里回放。
- **`probe_now`** 让每个拨测节点立即重新检测。演练期间结果仍是 503。

## 结束演练 {#end-it-and-watch-it-recover}

```bash
docker exec beacon beacon drill off
```

拨测节点通常在一分钟内检测成功，随后告警恢复。Slack 和签名的通知 Webhook 会另发一条恢复消息，飞书应用的卡片会在原消息上更新。告警连同时间线和会话在控制台里保留 7 天。

## 验证聊天通知送达 {#verify-chat-delivery}

参考[第一次演练](../self-hosting/install.md#5-the-first-drill)，准备测试用的 Slack 频道、飞书群或[通知接收端](../integrations/notification-webhook.md)。开始前，确认拨测节点正在上报，演练端点返回 HTTP 200。然后核对渠道：**监控 › 通知规则**的**严重告警发往**显示严重告警发到哪里，`GET /api/v1/settings/alerting` 返回当前生效的 `escalation`；Slack 或 Webhook 渠道可以在**监控 › 通知渠道**里点**发送测试**。

1. 运行 `docker exec beacon beacon drill fail 15m`，检查测试渠道是否收到 `drill` 的 `ServiceDown` 通知。使用签名 Webhook 时，确认接收端已接受请求；如果接收端会转发到聊天里，也要在那里核对消息。
2. 从通知里的链接打开告警并登录，核对告警 ID 和开始时间与**告警**列表里的一致。时间线会记录服务商的响应。某个渠道发送失败时，**概览**会显示**告警可能送不到人**和原因。
3. 运行 `docker exec beacon beacon drill off`，确认告警已恢复，测试渠道收到恢复消息或飞书卡片已更新。

手机通知和由另一人接手的演练见[两人演练](#verify-phone-delivery-and-handover)。

## 两人演练 {#verify-phone-delivery-and-handover}

由所有者准备一个独立的 Beacon 测试实例，有两个拨测节点在上报，测试手机能访问 `public_url`。然后：

- 只使用测试用的接收端和凭据。
- [邀请](people.md#invite-people)两个人，角色为**普通用户**（`oncall`）。
- 给测试用的 HTTP 回调设置 `service: '^drill$'`，只在演练告警时发送。
- 只验证手机通知时，在**监控 › 通知规则**里把**严重告警发往**设为**仅监控项的通知渠道**（`escalation.critical.channel: none`）。在**监控 › 通知渠道**里添加**通知规则**一组下的 Pushover 或 Bark，再到**通知规则**里设置延时。

下例把测试用的 [Bark 接收端](../reference/config.md#pushover-bark-and-healthchecksio)填在 **Bark** 渠道的**设备 URL** 里，**多久未认领发送 Bark** 设为 1 分钟。用 REST API 设置，需要所有者身份：

```bash
curl -X PATCH https://status.example.com/api/v1/settings/alerting \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d '{
    "if_version": 12,
    "settings": {"escalation": {"critical": {"channel": "none", "bark": "1m"}}},
    "secrets": {"bark_url": "https://bark.example.com/test-device-key"}
  }'
```

`if_version` 是 `GET /api/v1/settings/alerting` 返回的版本号。修改立即生效，不用重启。在**监控 › 通知规则**，或 `GET /api/v1/settings/alerting` 返回的 `escalation` 里，核对首发渠道和手机通知的延时。

1. **找到告警。** 先确认演练服务正常，并让测试 Webhook 接收请求（例如返回 HTTP 202）但不执行操作。演练时长要超过判定故障所需的时间和最长的手机通知延时：例如延时为 15 分钟时，运行 `docker exec beacon beacon drill fail 30m`。

   三到四分钟内，在**告警**里找到 `drill` 的严重 `ServiceDown`，或从测试群的通知打开。记录告警 ID 和开始时间，并在时间线确认 Webhook 已接收。

   要验证 Webhook 已接收但程序执行失败的情况，请启用[执行结果上报](../integrations/headless.md#report-programme-execution)，让测试程序以非零状态退出，再核对已接收和执行失败两条记录。
2. **等待手机通知。** 收到预期的手机通知之前，让告警保持触发，不要静默或认领。在时间线记录服务商接收的时间；用手机验证时，再记录通知出现在手机上的时间。

   从 Pushover 或 Bark 的链接登录，核对告警 ID 和开始时间。测试接收端返回 `2xx` 只能证明 Beacon 已发出通知、告警链接有效；告警仍在触发时，手机上显示了通知，才算送达。
3. **接手并验证恢复。** 第一个人认领告警（告警详情里的**认领**，或飞书卡片上的**认领并备注**），并添加备注，写明看到的情况和待检查的事项。

   第二个人用自己的账号登录，打开同一告警，核对前一个人的备注和失败的拨测节点，再点**接手告警**并填写**备注**。时间线应显示两人的名字和备注，第二次认领应写明是从第一个人手中接手。

   运行 `docker exec beacon beacon drill off`，点**重新检测**，确认检测和告警都已恢复。配置了聊天渠道时，也在那里核对。

### 验证飞书备用渠道 {#verify-feishu-fallback}

另做一轮演练，配置测试用的[飞书应用和自定义群机器人](../integrations/feishu.md)。

1. **把应用移出群。** 告警恢复后，把测试应用移出测试群，保留自定义机器人。确认严重告警渠道仍为 `app`，再次开始演练。
2. **核对备用渠道。** 确认时间线里有应用提交失败的记录，群里收到了备用消息。如果失败后立即提交了 Pushover，那也是备用通知，时间线会单独记录。
3. **打开机器人消息链接**，登录并核对告警开始时间是否属于这一轮。
4. **结束演练**并恢复测试应用。

要验证 Webhook 拒绝请求的情况，另做一轮：保留测试应用，让测试 Webhook 返回 HTTP 503，检查失败记录，并确认有人收到通知。

## 检查一下 {#check-it}

演练期间和恢复之后，核对：

- **在中心的 VictoriaMetrics**（`http://127.0.0.1:8428/vmui`）里，`probe_success{service="drill"}` 每个拨测节点有一条序列，演练期间都是 0。
- **演练服务**对 `curl -i https://status.example.com/drill/healthz` 返回 `503`。
- **在控制台**，告警的详情显示失败的原因和拨测节点、备注和已设的静默；通过 SSH 执行的检查可以在**堡垒机 › 会话**里回放（[控制台](console.md)）。
- **6 分钟后还没有告警时**，确认拨测节点都在上报，`/drill/healthz` 返回 503。更多原因见[一直没有告警](../self-hosting/troubleshooting.md#an-alert-never-arrives)。

## 下一步 {#next}

- [授权 Agent 处理告警](on-call.md)
- [监控服务](monitoring.md)
- [发布状态页](status-pages.md)
