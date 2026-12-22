---
sourceHash: sha256-c9f7259e
---

# 配置飞书应用

告警以卡片发到飞书（或 Lark）群里，接收人在卡片上认领和静默。

开始前需要：

- 在飞书或 Lark 组织里创建自建应用、把应用加入群的权限，以及能审批应用发布的管理员；
- 一个运行中的 Beacon 中心。第 6 步的演练还需要一个正在上报的拨测节点。

已有正式应用时，请另建应用和群做测试。飞书每次只把回调交给一个连接，共用应用时，测试实例可能收到正式告警的卡片操作。

群自定义机器人是可选的，不能代替应用：它的消息没有按钮，也不能更新。配置后，它发送 `info` 级别的告警、应用额度快用完后的告警，以及成员和 Agent 的操作消息，都不占 API 额度。

告警恢复后，应用把原卡片更新为绿色，占用应用额度；自定义机器人在原群另发一条消息。恢复消息发送失败时，七天内会向原渠道重试。无法确认原渠道时，应用仍按消息 ID 更新卡片，自定义机器人不发恢复通知。

| 设置项 | 在哪里设置 |
| --- | --- |
| `feishu.domain`（`feishu` 或 `lark`）、`feishu.chat_id` | **监控 › 通知渠道**的**飞书应用**：**飞书版本**、**告警群 ID** |
| 密钥 `feishu_app_id`、`feishu_app_secret` | 同上：**应用 ID**、**应用密钥** |
| 密钥 `feishu_webhook_url`、`feishu_webhook_secret`（可选的群自定义机器人） | **监控 › 通知渠道**的**飞书群机器人**：**Webhook URL**、**签名密钥** |
| `feishu.on_call`，即接收人（只有他们能操作卡片，飞书加急也只发给他们） | **监控 › 通知规则**：**添加接收人** |
| `feishu.callback`、`feishu.monthly_budget`、`feishu.webhook_keyword`，以及密钥 `feishu_verification_token`、`feishu_encrypt_key` | 只能用 `PATCH /api/v1/settings/alerting` |

各项的含义见[系统设置](../reference/config.md#feishu)。

## 1. 创建应用 {#1-create-the-app}

1. 在[飞书开放平台](https://open.feishu.cn/app)创建**企业自建应用**。用 Lark 时在 [Lark 开放平台](https://open.larksuite.com/app)创建，并设置 `feishu.domain: lark`。
2. 在「添加应用能力」里添加「机器人」。
3. 在「凭证与基础信息」里记下 **App ID** 和 **App Secret**，第 5 步要用。

## 2. 权限 {#2-permissions}

在「权限管理」里开通：

| 权限 | 用途 |
| --- | --- |
| 以应用身份发消息（`im:message:send_as_bot`） | 向告警群发卡片 |
| 获取与更新应用发送的消息（`im:message` 或 `im:message:update`） | 更新卡片 |
| 发送应用内加急消息（`im:message.urgent`） | 给接收人发飞书加急 |
| 获取群组信息（`im:chat:readonly`） | 配置时查找测试群和群成员 |

权限名称不一样时，找接口「发送消息」「更新应用发送的消息卡片」「发送应用内加急」对应的权限。

## 3. 发布应用 {#3-publish}

发布一个包含机器人能力和上述权限的版本，把测试群成员纳入应用的可用范围。审批通过后再把应用加入群。

## 4. 准备测试群 {#4-prepare-the-test-group}

1. 创建测试群，拉入会认领测试告警的成员。
2. 在群设置中打开**群机器人 → 添加机器人**，选择刚发布的应用。
3. 在开放平台的 API 调试台，用**同一个应用**的 `tenant_access_token` 调用[获取用户或机器人所在的群列表](https://open.feishu.cn/document/server-docs/group/chat/list)（`GET /im/v1/chats`），复制测试群的 `chat_id`（`oc_…`）。
4. 仍用这个应用，调用[获取群成员列表](https://open.feishu.cn/document/server-docs/group/chat-member/get)（`GET /im/v1/chats/{chat_id}/members`），把 `member_id_type` 设为 `open_id`，记下每个接收人的 `member_id`（`ou_…`），填入 `feishu.on_call`。同一个人在不同应用里的 ID 不同。
5. 需要自定义机器人时，在同一个群添加**自定义机器人**，关键词设为 `Beacon`，或与 `feishu.webhook_keyword` 一致。webhook 地址写入密钥 `feishu_webhook_url`；启用签名校验时，签名密钥写入 `feishu_webhook_secret`。

## 5. 启动 Beacon 并订阅回调 {#5-configure-callbacks}

以所有者身份打开**监控 › 通知规则**，点**添加接收人**，填写每个人的姓名和 open ID（`ou_…`）。再打开**监控 › 通知渠道**，点**添加渠道**，选**飞书应用**，填写**飞书版本**、**告警群 ID**、**应用 ID** 和**应用密钥**并保存。没有告警群，或没有填了 open ID 的接收人时，Beacon 会拒绝。

也可以用一个 REST 请求完成。`$BEACON_TOKEN` 是有 `accounts:write` 和 `config:write` 的凭据，例如 `docker exec beacon beacon token create feishu-settings -scopes accounts:write,config:write -expires 1h` 创建的短期令牌，用完后执行 `beacon token revoke feishu-settings` 吊销：

```bash
curl -fsS -X PATCH https://status.example.com/api/v1/settings/alerting \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' -d '{
    "if_version": 12,
    "settings": {"feishu": {"domain": "feishu", "callback": "websocket",
      "chat_id": "oc_xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx",
      "on_call": [{"open_id": "ou_xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx", "name": "Alex"}],
      "monthly_budget": 10000}},
    "secrets": {"feishu_app_id": "cli_xxxxxxxxxxxxxxxx", "feishu_app_secret": "…"}
  }'
```

- `if_version` 是 `GET /api/v1/settings/alerting` 返回的 `version`。期间有人改过设置时返回 `409 settings.conflict`，重新读取后再试。
- 使用 Lark 时写 `"domain": "lark"`。
- 要配自定义机器人，在 `secrets` 里加上 `feishu_webhook_url`（启用签名时再加 `feishu_webhook_secret`）；关键词不是 `Beacon` 时，在 `feishu` 下加上 `webhook_keyword`。
- 密钥保存后不能再读取，`configured_secrets` 只说明是否已设置。
- 修改立即生效。被拒绝时返回 `422 settings.invalid` 并说明原因，设置不变。

回调方式通过 REST API 设置，默认是长连接：

- **长连接（推荐）**。设置 `"callback": "websocket"`，并允许中心访问飞书或 Lark 开放平台。
- **HTTP**。设置 `"callback": "http"`，并为应用的回调开启加密。把应用的 **Verification Token** 写入密钥 `feishu_verification_token`，**Encrypt Key** 写入 `feishu_encrypt_key`，两者缺一不可。飞书要能访问 `https://status.example.com/hooks/feishu`。每个回调只接受一次，签名时间戳与中心时钟相差不能超过 5 分钟，所以要保持时钟同步。

然后打开开发者后台的**事件与回调 → 回调配置**。

1. **长连接**。在 `docker compose logs beacon` 中看到 `feishu long connection ready` 后，选择**使用长连接接收回调**并保存。客户端不在线时，飞书不允许保存。[飞书长连接配置指南](https://open.feishu.cn/document/event-subscription-guide/callback-subscription/step-1-choose-a-subscription-mode/configure-callback-request-address)
2. **HTTP**。选择将回调发送到开发者服务器，保存上面的回调地址。Beacon 必须在运行，才能通过飞书的地址校验。
3. 添加**卡片回传交互**（`card.action.trigger`）。发布新版并等审批通过，再测试卡片操作。[飞书回调订阅指南](https://open.feishu.cn/document/event-subscription-guide/callback-subscription/callback-overview)

## 6. 检查 {#6-check-it}

在中心上检查就绪状态：

```bash
curl -sS -i http://127.0.0.1:17001/readyz
```

返回 HTTP 200 且拨测节点正在上报后，启动演练：

```bash
docker exec beacon beacon drill fail 15m
```

1. 三到四分钟后，**测试群**会收到 `drill` 的严重 `ServiceDown` 卡片。点**查看时间线**，确认页面显示的是同一条告警。告警触发期间，这个链接不用登录就能打开；恢复后打开需要登录。
2. 用接收人的飞书账号，在卡片上选择**认领并备注**。确认时间线上出现备注和认领人的名字。
3. 执行 `docker exec beacon beacon drill off`，确认同一张卡片变绿。

手机通知和自定义机器人的测试见[两人演练](../guide/drills.md#verify-phone-delivery-and-handover)。

出现问题时：

- **长连接一直没就绪**：检查 App ID、App Secret、域名和出站网络。HTTP 回调方式不会打印长连接日志。
- **`/readyz` 返回 503**：查看 `not_ready` 列出的原因，可能是长连接、飞书 API 调用失败、每月额度，或没有收到规则引擎的 Watchdog。有 `status:read` 的令牌也可以在 `GET /api/v1/monitors` 或 MCP 的 `list_monitors` 返回的 `alerting` 里查看原因和 API 用量。
- **收到卡片但认领失败**：检查已发布的回调订阅是否包含 `card.action.trigger`，接收人的 `ou_…` 是否由这个应用查到，以及是否有另一个实例在用同一个应用。

## 额度 {#quota}

免费版下，一个组织的所有自建应用共用每月的 API 调用额度。目前是 1 万次，以后台显示为准。

发卡片、通过 API 更新卡片、飞书加急各算一次。点击按钮后的卡片更新不算。

把 `feishu.monthly_budget` 设成你的额度（`PATCH /api/v1/settings/alerting`）。月份按 `timezone` 设置（**系统设置 › 常规**，**时区**）计算。

- 达到 70%：只有严重告警通过应用发，其余由自定义机器人发。
- 达到 90%：告警恢复时才通过 API 更新卡片。
- 达到 100%：这个月内不再通过应用发送，`/readyz` 会报告。

严重告警没人认领时，默认 10 分钟后发飞书加急；配置了 Pushover 时，15 分钟后以 Pushover 的紧急级别发送手机通知（`escalation.critical`）。时间在**监控 › 通知规则**里修改：**多久未认领发送飞书加急**、**多久未认领发送 Pushover**。Beacon 只用应用内加急，不用电话和短信加急。
