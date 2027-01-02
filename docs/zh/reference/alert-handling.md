---
sourceHash: sha256-2aeeabba
description: "Beacon 怎样给告警分组，静默、抑制规则和通知规则怎样决定通知谁。"
pageClass: rf-page
---

# 告警处理

告警无论来自监控项、[告警规则](alert-rules.md)、[安全事件](security-events.md)，还是由成员发出，处理方式都相同。

| 环节 | 结果 |
| --- | --- |
| [分组](#grouping) | 标签相同的告警在列表里合为一条 |
| [抑制规则](#inhibit-rules) | 已被另一条触发中的告警说明的告警，保留并标为已抑制 |
| [静默](#silences) | 静默覆盖的告警，保留并标为已静默 |
| [通知规则](#notification-rules) | 其余告警通知谁、多久重复一次 |

接口在 REST API 的[静默](api.md#silences)、[抑制规则](api.md#inhibit-rules)和[通知规则](api.md#notification-rules)下。

## 匹配器 {#matchers}

静默、抑制规则和通知规则都按标签选择告警，匹配器的写法与 Alertmanager 相同。

| 匹配器 | 匹配的告警 |
| --- | --- |
| `service="shop"` | 标签等于该值 |
| `severity!="info"` | 标签不等于该值 |
| `machine=~"web-.*"` | 标签完整匹配正则表达式 |
| `env!~"test\|dev"` | 标签不匹配正则表达式 |

告警没有的标签按空值处理。引号可以省略。值或正则表达式最长 512 字节。

## 分组 {#grouping}

| 设置 | 默认值 | 作用 |
| --- | --- | --- |
| `routing.group_by` | `[alertname, service, machine]` | 这些标签的值都相同的告警合为一条 |
| `routing.group_wait` | `30s` | 新告警在首次通知前，等待同组其他告警的时间 |
| `routing.group_interval` | `2m` | 同一组两次通知的最短间隔 |
| `routing.routes` | | 为匹配的告警另设分组标签或等待时间 |

关于机器的告警带有 `machine` 标签，所以每台机器各有一条告警，[自愈规则](webhooks.md#callback)也为每台机器的告警各执行一次。

以下告警立即通知，不等待 `routing.group_wait`。

| 告警 | 原因 |
| --- | --- |
| 设置了 `notify_at_once` 的告警规则 | 由规则指定。内置规则中有 `HostOomKillDetected` 和 `HostProcessNotRunning` |
| `MachineDown` | 机器失联 |
| `UnexpectedLogin`、`LoginBruteForce`、`SuspiciousProcess`、`ListeningPortOpened`、`WatchedFileChanged` | 安全事件在发生时上报 |

只有 Beacon 自己判断的告警可以跳过等待。vmalert 和 `alerts:send` 令牌发来的告警始终等待。

告警列表按服务和告警名称统计数量（`GET /alerts` 的 `by_service` 和 `by_name`），并可用 `service` 和 `name` 筛选。

## 静默 {#silences}

静默覆盖与它的全部匹配器相符的告警，包括正在触发的，以及在静默期间开始触发的。

| `POST /silences` 的字段 | 取值 | 作用 |
| --- | --- | --- |
| `matchers` | 1–20 个 | 至少一个匹配器不能匹配空值，以免静默覆盖所有告警 |
| `comment` | 最长 1,000 字节 | 原因。随静默显示，并发到告警群 |
| `starts_at` | 366 天以内 | 开始时间。不填为立即开始 |
| `duration` | 例如 `2h` 或 `720h` | 从开始时间算起的时长 |
| `ends_at` | 时间 | 结束时间 |
| `until_ended` | `true` | 一直持续到有人用 `DELETE /silences/{id}` 结束 |

`duration`、`ends_at` 和 `until_ended` 必须且只能填一个。

| 事项 | 说明 |
| --- | --- |
| 预览 | `POST /silences/preview` 返回匹配器覆盖的触发中告警，最多 200 条，不做任何改动 |
| 覆盖数量 | `GET /silences` 里每条静默的 `covers` 是它当前覆盖的触发中告警数 |
| 状态 | 开始前为 `pending`，生效时为 `active`，结束后为 `expired`。已结束的静默在列表里保留七天 |
| 被覆盖的告警 | 一组告警全部被覆盖时，标为已静默和已认领 |
| 单条告警 | `POST /alerts/{id}/silence` 静默一条告警，最长 24 小时；填 `resolved` 则持续到告警恢复，最长 30 天 |
| 独立令牌 | 它创建的静默会记录和显示，立即开始，最长 24 小时，但仍会通知成员 |
| 命令行 | `beacon silence create -matchers 'service=shop,severity!=info' -duration 2h -comment TEXT` |

## 抑制规则 {#inhibit-rules}

与 `source` 相符的告警触发期间，与 `target` 相符、且 `equal` 里各标签的值相同的告警被抑制。已抑制的告警仍在告警列表里，状态为 `inhibited`，`inhibited_by` 是抑制它的告警，不通知任何人。

| 字段 | 取值 | 作用 |
| --- | --- | --- |
| `name` | 一行，最长 64 字节 | |
| `source` | 1–20 个匹配器 | 起抑制作用的告警 |
| `target` | 1–20 个匹配器 | 被抑制的告警 |
| `equal` | 最多 20 个标签名 | 两条告警必须相同的标签。双方都没有的标签视为相同 |

| 默认规则 | Source | Target | Equal |
| --- | --- | --- | --- |
| 监控项不可用时，抑制它的降级告警 | `alertname=~"ServiceDown"` | `alertname=~"ServiceDegraded\|MainlandPathDegraded"` | `service` |
| `critical` 告警抑制同一对象的 `warning` | `severity=~"critical"` | `severity=~"warning"` | `alertname`、`service`、`machine`、`host`、`instance` |

最多 100 条规则。抑制规则保存在设置 `routing.inhibit` 里，每次修改都是设置的一个版本，立即生效。删除规则后，原先被它抑制的告警按新告警通知。修改需要 `accounts:write` 和 `config:write`。

## 通知规则 {#notification-rules}

通知规则按顺序匹配。第一条已启用且适用的规则，决定这条告警通知谁、多久重复一次。没有规则适用的告警使用默认规则：通知全部接收人。

| 字段 | 取值 | 作用 |
| --- | --- | --- |
| `name` | 一行，最长 64 字节，不能重名 | |
| `disabled` | | 跳过这条规则 |
| `severities` | `critical`、`warning`、`info` | 适用级别。不填为全部 |
| `labels` | 最多 20 个匹配器 | 适用标签。必须全部匹配这组告警共有的标签 |
| `times` | `days`（`mon`–`sun`）、`from`、`to`，格式 `HH:MM` | 适用时段。`to` 不晚于 `from` 表示到次日结束 |
| `timezone` | IANA 时区名 | `times` 的时区。不填使用设置里的 `timezone` |
| `recipients` | 接收人的名称 | 谁会在自己的会话里收到卡片和加急消息。不填为全部接收人 |
| `repeat_interval` | `0s`，或 `1m`–`168h` | 重复通知间隔：距上次通知这么久后再次通知。`0s` 为不重复 |
| `max_notifications` | `0`–`1000` | 最大发送次数：一次故障最多通知几次，首次通知计算在内。`0` 为不限 |
| `position` | 从 `0` 起 | 规则的位置。新规则排在最后 |

告警触发期间持续重复通知，有人认领、被静默覆盖、被其他告警抑制或告警结束时停止。

最多 50 条规则。通知规则保存在设置 `notification_rules` 和 `notification_default` 里，修改需要 `accounts:write` 和 `config:write`。

### 各规则共用的设置 {#global}

| 内容 | 设置位置 |
| --- | --- |
| 接收人名单 | `feishu.on_call`，由所有者修改 |
| 谁可以在聊天里处理告警 | 全部接收人 |
| 各级别告警的发送方式 | 告警设置里的 `escalation` |
| 认领的有效期 | 告警设置里的 `ack_ttl` |

默认规则只能设置 `repeat_interval` 和 `max_notifications`，不能删除。
