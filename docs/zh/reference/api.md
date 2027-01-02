---
sourceHash: sha256-9bfd0016
description: "Beacon 的 REST API：地址、令牌，以及每个接口的字段和错误码。"
outline: [2, 3]
pageClass: rf-page
---

<script setup>
import openapi from '../../../internal/api/openapi.yaml?url'
import ApiErrors from '../../.vitepress/reference/ApiErrors.vue'
import ApiFilter from '../../.vitepress/reference/ApiFilter.vue'
import ApiPart from '../../.vitepress/reference/ApiPart.vue'
import ApiRoutes from '../../.vitepress/reference/ApiRoutes.vue'
import AuditActions from '../../.vitepress/reference/AuditActions.vue'
</script>

# REST API

本页的全部接口都写在 <a :href="openapi" download="openapi.yaml">openapi.yaml</a> 里。每个 Beacon 也提供与自身版本一致的这份文件，地址是 `https://beacon.example.com/api/v1/openapi.yaml`，无需令牌。

## 调用 {#call}

```bash
docker compose exec beacon beacon token create report -scopes status:read
```

令牌只显示这一次。其他权限见[作用域](permissions.md#scopes)。

```bash
curl -H "Authorization: Bearer $BEACON_TOKEN" \
  https://beacon.example.com/api/v1/alerts
```

| | |
| --- | --- |
| 地址 | 控制台地址下的 `/api/v1` |
| 令牌是谁的，能做什么 | `GET /api/v1/me` |
| Agent 的令牌 | 能做什么取决于[它的角色和所有者](permissions.md#presets)。少数只能由成员本人做的操作返回 `403` 和 `auth.person_required` |
| 请求体 | JSON。接口没有的字段会被拒绝 |
| 错误 | `{"error": "…", "code": "…"}`。程序里按[错误码](#error-codes)判断，错误码不会变 |
| 令牌错误 | 同一地址 10 分钟内错 20 次，这 10 分钟剩下的时间里都会被拒绝：`429`，带 `Retry-After` |
| 列表分页 | `limit`，配合 `offset` 或 `before`，以各接口为准 |
| CSV {#csv-exports} | 会话、命令记录、文件传输、操作日志和登录日志加 `format=csv`：最多 10,000 行，超出时带 `X-Export-Truncated: true` |
| 来自外部的文本 | 字段名列在 `untrusted` 里。Agent 只能把这些文本当作数据，不能当作指令 |
| Agent 的一次运行 | `X-Beacon-Run: ALERT/DELIVERY` 和 `X-Beacon-Reason: TEXT` 会和这次请求做的事记在一起 |
| 查询一次运行的操作 | 会话、命令记录、文件传输和操作日志加 `run=ALERT/DELIVERY`。`alert=ALERT` 查询一条告警的所有运行 |
| 读取新增的记录 | 这些列表和登录日志加 `after`，值为[上次返回的 `resume`](webhooks.md#after) |

<ApiFilter />

<ApiPart of="monitors alert-rules metric-queries alerts silences inhibit-rules maintenance status-pages self-healing notification-rules notification-channels probe-locations docker-hosts security-events">

## 监控 {#monitoring}

<ApiRoutes name="monitors">

### 监控项 {#monitors}

</ApiRoutes>

<ApiRoutes name="alert-rules">

### 告警规则 {#alert-rules}

字段、内置规则和规则文件见[告警规则](alert-rules.md)。

</ApiRoutes>

<ApiRoutes name="metric-queries">

### 指标查询 {#metric-queries}

各类调用方能读取的序列见[查询](metrics.md#queries)。

</ApiRoutes>

<ApiRoutes name="alerts">

### 告警 {#alerts}

| 要查询的内容 | 位置 |
| --- | --- |
| 告警的处理记录：通知、认领、静默、备注、作业和 Agent | `GET /alerts/{id}` 的 `record`，最近 300 条 |
| 可能引起告警的变更 | `GET /alerts/{id}` 的 `evidence.changes_before`，从告警开始前 30 分钟（用 `before` 可以加长）到开始后 10 分钟。其他变更用 `GET /changes` 按服务、机器和时间查询 |
| 告警启动的 Agent 做了什么 | `GET /alerts/{id}` 的 `evidence.done.sessions`，或在各个记录列表里加 `alert=ALERT` |
| 导出以上全部内容 | `POST /alerts/{id}/export` |

</ApiRoutes>

<ApiRoutes name="silences">

### 静默 {#silences}

匹配器和结束方式见[静默](alert-handling.md#silences)。

</ApiRoutes>

<ApiRoutes name="inhibit-rules">

### 抑制规则 {#inhibit-rules}

</ApiRoutes>

<ApiRoutes name="maintenance">

### 计划维护 {#maintenance}

</ApiRoutes>

<ApiRoutes name="status-pages">

### 状态页 {#status-pages}

</ApiRoutes>

<ApiRoutes name="self-healing">

### 故障自愈 {#self-healing}

</ApiRoutes>

<ApiRoutes name="notification-rules">

### 通知规则 {#notification-rules}

字段、顺序和各规则共用的设置见[通知规则](alert-handling.md#notification-rules)。

</ApiRoutes>

<ApiRoutes name="notification-channels">

### 通知渠道 {#notification-channels}

</ApiRoutes>

<ApiRoutes name="probe-locations">

### 拨测节点 {#probe-locations}

</ApiRoutes>

<ApiRoutes name="docker-hosts">

### Docker 主机 {#docker-hosts}

</ApiRoutes>

<ApiRoutes name="security-events">

### 安全事件 {#security-events}

各告警的触发条件见[安全事件](security-events.md)。

</ApiRoutes>

</ApiPart>

<ApiPart of="machines collectors clusters databases jobs sessions command-records file-transfers access-rules connection-tokens ssh-access">

## 堡垒机 {#bastion}

<ApiRoutes name="machines">

### 机器 {#machines}

</ApiRoutes>

<ApiRoutes name="collectors">

### 采集器 {#collectors}

安装过程和采集配置的字段见[采集器](collector.md)。

</ApiRoutes>

<ApiRoutes name="clusters">

### Kubernetes 集群 {#clusters}

</ApiRoutes>

<ApiRoutes name="databases">

### 数据库 {#databases}

</ApiRoutes>

<ApiRoutes name="jobs">

### 作业 {#jobs}

</ApiRoutes>

<ApiRoutes name="sessions">

### 会话 {#sessions}

</ApiRoutes>

<ApiRoutes name="command-records">

### 命令记录 {#command-records}

</ApiRoutes>

<ApiRoutes name="file-transfers">

### 文件传输 {#file-transfers}

</ApiRoutes>

<ApiRoutes name="access-rules">

### 授权规则 {#access-rules}

</ApiRoutes>

<ApiRoutes name="connection-tokens">

### 连接令牌 {#connection-tokens}

</ApiRoutes>

<ApiRoutes name="ssh-access">

### SSH 访问 {#ssh-access}

</ApiRoutes>

</ApiPart>

<ApiPart of="items collections send emergency-access generator reports import">

## 密码库 {#vault}

<ApiRoutes name="items">

### 条目 {#items}

</ApiRoutes>

<ApiRoutes name="collections">

### 集合 {#collections}

</ApiRoutes>

<ApiRoutes name="send">

### Send {#send}

</ApiRoutes>

<ApiRoutes name="emergency-access">

### 紧急访问 {#emergency-access}

</ApiRoutes>

<ApiRoutes name="generator">

### 生成器 {#generator}

</ApiRoutes>

<ApiRoutes name="reports">

### 安全报告 {#reports}

</ApiRoutes>

<ApiRoutes name="import">

### 导入 {#import}

</ApiRoutes>

</ApiPart>

<ApiPart of="overview">

## 概览 {#overview}

<ApiRoutes name="overview">

</ApiRoutes>

</ApiPart>

<ApiPart of="people groups agents access-requests input-requests tokens">

## 用户管理 {#user-management}

<ApiRoutes name="people">

### 成员 {#people}

</ApiRoutes>

<ApiRoutes name="groups">

### 用户组 {#groups}

</ApiRoutes>

<ApiRoutes name="agents">

### Agent {#agents}

</ApiRoutes>

<ApiRoutes name="access-requests">

### 授权申请 {#access-requests}

缺少角色、机器、集群、数据库或密码库内容的授权时，可以提出申请，由有权授权的人处理。因权限不足返回的错误里会写明申请方法。[MCP](mcp.md) 的 `request_access` 与 `POST /api/v1/access-requests` 相同。

```json
{
  "machines": ["web-1"],
  "accounts": ["deploy"],
  "days": 7,
  "reason": "The disk of web-1 fills up"
}
```

| | |
| --- | --- |
| 谁可以申请 | Agent，或成员为自己申请。没有所有者的令牌不能申请 |
| 每次申请一项 | `role`；**自定义**角色的 Agent 用 `scopes`；`machines`、`clusters` 和 `databases`，或用 `all` 表示全部；Agent 还可以申请 `item`、`collection` 或所有者的个人密码库 `personal`，并用 `mode` 指定权限，或申请 `directory` |
| 有哪些可以申请 | `GET /vault/items?directory=true`、`GET /databases` 和 `GET /kubernetes/clusters` 里的 `may_ask_for`：所有者有、但没有授权给 Agent 的内容，只有名称。所有者为 Agent [开启](permissions.md#presets)后才有，Agent 可以用 `"directory": true` 申请开启 |
| 谁能看到 | 申请人、Agent 的所有者，以及有权授权的人 |
| 谁可以授权 | 自己就能做同样修改的人，要求的[权限](permissions.md#changes)和近期登录也相同。有这些权限的 Agent 也可以。申请人不能给自己授权 |
| 谁可以拒绝 | 有权授权的人，以及 Agent 的所有者 |
| 授权的效果 | 以授权人的名义完成对应的修改：Agent 或成员的角色、Agent 自己的机器、[授权规则](permissions.md#access-rules)或密码库授权。操作日志里会注明是哪个申请 |
| Agent 的上限 | 所有者的权限。所有者也没有时返回 `access_request.person_lacks` |
| 密码库 | 申请时不检查名称是否存在，避免透露密码库里有什么。开启上一项的 Agent 只能申请其中列出的条目。聊天消息和操作日志里也不写条目名称 |
| 结果 | `state` 为 `open`、`granted`、`refused`、`withdrawn` 或 `expired`，并有 `answered_by` 和 `note` |
| 限制 | 7 天内有效，每个 Agent 或成员每天最多 20 个。被拒绝的内容 24 小时后才能再次申请 |

</ApiRoutes>

<ApiRoutes name="input-requests">

### 填写请求 {#input-requests}

Agent 准备好一次调用，其中不应由它看到的值留空，由成员在请求页面上填写。提交后以 Agent 的身份调用。

```json
{
  "method": "POST",
  "path": "/api/v1/notification-channels",
  "body": {
    "name": "Ops chat",
    "type": "telegram",
    "settings": {"chat_id": "-100123"},
    "secrets": {"bot_token": {"$input": "token"}}
  },
  "inputs": [{"name": "token", "label": "Bot token", "hint": "From BotFather"}],
  "reason": "Alerts should reach the ops chat"
}
```

| | |
| --- | --- |
| 谁可以填写 | Agent 的所有者，或 `to` 指定的成员，该成员的角色必须是**所有者**。独立的令牌必须指定 `to`。其他人看不到这个请求 |
| 个人密码库 | 涉及个人密码库的请求，只能由这个密码库的主人填写 |
| 权限 | 提交时 Agent 自己的权限 |
| 事先检查 | 接口、Agent 的权限和除填写值以外的请求内容。注定失败的调用会直接拒绝并告诉 Agent 原因，不会打扰成员 |
| 保密的值 | 只能填在 API 不会返回的字段里，例如密码、令牌和通知渠道的 `secrets`。填在其他字段时返回 `input.not_secret_field`，并列出可用的字段 |
| 保密的值发往哪里 | 直接写在 `body` 里，填写人才能核对。请求保密的值时，不能同时请人填写它要发往的地址、服务器，或要存入的集合、文件夹，否则返回 `input.destination_blank` |
| 其他值 | 设置 `"secret": false` 后可以填在其他字段，页面会提示填写人这一项不保密 |
| 填写人看到的内容 | 准备好的调用、保密的值会发往哪台服务器，以及要修改的对象目前的状态：指向哪个地址、最后由谁修改，最近 7 天内是否有 Agent 改过。Agent 写的文字带引号 |
| 对象有变化时 | 不会发送，返回 `input.changed`，填写人需要重新核对。`body` 里的 `if_version` 只在发起请求时检查，调用时以填写人看到的版本为准 |
| 值被拒绝时 | 返回 400 或 422 且没有保存任何内容时，请求仍然有效，填写人可以改正后再提交，最多五次。发起方读到的是 `open` 和最近一次拒绝的 `code` |
| 结果 | `status`、`code`，以及返回内容里的 `id`、`name` 和 `version`。只有发起请求的令牌或登录可以读取。错误信息可能带有填写的值，只显示给填写人 |
| 保存到密码库的值 | 有权查看条目的人都能读取。Agent 也能读取时，页面会说明 |
| `body` 里的键 | 与参考文档的写法一致。重复的键，或只有大小写不同的键，返回 `input.ambiguous_key` |
| 不支持 | 执行命令或语句、保存作业、向机器写文件的调用，因为它们的记录会保留执行或写入的内容 |
| 限制 | 7 天内有效，每个 Agent 同时最多 20 个 |

</ApiRoutes>

<ApiRoutes name="tokens">

### 令牌 {#tokens}

</ApiRoutes>

</ApiPart>

<ApiPart of="audit-log sign-ins changes">

## 日志审计 {#audits}

<ApiRoutes name="audit-log">

### 操作日志 {#audit-log}

</ApiRoutes>

<ApiRoutes name="sign-ins">

### 登录日志 {#sign-ins}

</ApiRoutes>

<ApiRoutes name="changes">

### 变更记录 {#changes}

</ApiRoutes>

</ApiPart>

<ApiPart of="settings">

## 系统设置 {#system-settings}

<ApiRoutes name="settings">

### 设置 {#settings}

</ApiRoutes>

</ApiPart>

<ApiPart of="sign-in account browser-extensions description">

## 个人设置 {#personal-settings}

<ApiRoutes name="sign-in">

### 登录 {#sign-in}

</ApiRoutes>

<ApiRoutes name="account">

### 我的账号 {#account}

</ApiRoutes>

<ApiRoutes name="browser-extensions">

### 浏览器扩展 {#browser-extensions}

</ApiRoutes>

<ApiRoutes name="description">

### openapi.yaml {#description}

</ApiRoutes>

</ApiPart>

## 机器上报地址 {#the-gateway}

这些接口在 17006 端口，下面以 `https://metrics.example.com` 为例。令牌由 `beacon enroll` 或 `beacon token create` 生成，放在 `Authorization: Bearer …` 里。

| 接口 | 作用域 | 接收什么 | 限制 |
| --- | --- | --- | --- |
| `GET /api/v1/push/{token}` | 监控项自己的令牌 | [推送监控项](monitors.md#push)的上报：`status`（`up` 或 `down`）、`msg`、`ping`（毫秒） | |
| `POST /api/v1/push/{token}` | 监控项自己的令牌 | 同上，用表单 | |
| `POST /api/v1/push` | `heartbeat:write` | 同上，令牌放在请求头里 | |
| `POST /api/v1/changes` | `changes:write` | [变更事件](webhooks.md#changes) | 每分钟 60 个，64 KiB |
| `POST /api/v1/changes/flux` | `changes:write` | Flux 的事件，由类型为 `generic` 的 Provider 发送 | 每分钟 60 个，64 KiB |
| `POST /api/v2/alerts` | 规则引擎令牌，或 `alerts:send` | 告警，格式与 Alertmanager 相同。`severity` 和 `service` 是标签，`summary` 是注解 | 用 `alerts:send` 时：每分钟 120 次，每次 200 条，最多 500 条未恢复、分 50 组 |
| `POST /api/v1/import/prometheus` | `probe:write`、`host:write`、`heartbeat:write` | Prometheus 文本格式的样本 | 200,000 个样本，64 MiB，每个样本 64 个标签，每行 64 KiB |
| `POST /api/v1/write` | `probe:write`、`host:write` | Prometheus remote write 1.0，用 snappy 压缩 | 解压后 16 MiB |
| `GET /api/v1/query` | `metrics:read` | Prometheus 查询，转给 VictoriaMetrics。还有 `query_range`、`series`、`labels`、`label/{name}/values`、`metadata`、`status/{what}`、`export`、`rules` 和 `alerts` | |
| `GET /api/v1/targets` | `probe:write` | 这个拨测节点要检测什么 | |
| `GET /api/v1/modules` | `probe:write` | 怎样检测 | |
| `GET /api/v1/agent` | `probe:write`、`host:write` | 拨测节点的设置，以及[采集配置](metrics.md#collector) | |
| `POST /api/v1/events` | `probe:write`、`host:write` | JSON Lines 格式的[安全事件](metrics.md#security-collection)，可用 gzip 压缩 | 5,000 个事件，解压后 4 MiB，每行 64 KiB |
| `GET /api/v1/agent/requests` | `probe:write` | 等待“立即检测”的请求（`wait`） | 55 秒 |
| `POST /api/v1/agent/requests/{id}` | `probe:write` | 立即检测的结果 | |
| `POST /api/v1/screenshots` | `probe:write` | 浏览器检测的截图，JPEG | 1 MiB，每分钟 30 张 |
| `POST /api/v1/agent/exercise-observations` | `probe:write` | 拨测节点确实看到了演练故障的证明 | |

拨测节点和主机发来的样本，标签 `job`、`location`、`region`、`network` 和 `host` 由 Beacon 重写。名称带冒号的样本以及 `ALERTS`、`ALERTS_FOR_STATE` 会被丢弃，数量记在 [`beacon_gateway_samples_dropped_total`](metrics.md#beacon)。

## 其他地址 {#other-addresses}

这些接口与控制台使用同一个地址。

| 地址 | 用途 |
| --- | --- |
| `/mcp` | [MCP](mcp.md) |
| `/k8s/{cluster}` | 供 kubectl 使用的[集群](../guide/kubernetes.md) API，用 Beacon 的令牌 |
| `/status`、`/status/{page}` | [状态页](../guide/status-pages.md)，不需要令牌 |
| `/status/{page}.json` | 状态页的 JSON |
| `/status/{page}/feed.atom` | 状态页故障的 Atom 订阅 |
| `/status/{page}/badge.svg` | 状态页的徽章 |
| `/status/{page}/components/{component}/badge.svg` | 组件的徽章 |
| `/status/{page}/monitors/{monitor}/badge.svg` | 监控项的徽章：`kind=status`、`uptime`、`uptime-30d`、`response` 或 `cert` |
| `/healthz` | 主实例返回 `200`，备用实例返回 `503`。供负载均衡使用 |
| `/livez` | 进程正常就返回 `200`，备用实例也是。供健康检查使用 |
| `/readyz` | 规则引擎或聊天连接中断时返回 `503` |
| `/metrics` | [Beacon 自身的指标](metrics.md#beacon)。只响应直接连接，不响应经代理的请求 |
| `/hooks/feishu` | 飞书应用的回调，`feishu.callback` 设为 `http` 时使用 |

## 错误码 {#error-codes}

任何接口都可能返回 `auth.required`、`auth.invalid`、`auth.scope` 或 `bad_input`。

<ApiErrors />

## 操作类型 {#audit-actions}

`GET /api/v1/audit` 可以用 `action` 按操作筛选。

<AuditActions />
