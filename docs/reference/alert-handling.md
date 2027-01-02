---
description: "How Beacon groups alerts, and how silences, inhibit rules and notification rules decide who is notified."
pageClass: rf-page
---

# Alert handling

Every alert takes the same way, whether a monitor, an [alert rule](alert-rules.md), a [security event](security-events.md) or a person raised it.

| What decides | Result |
| --- | --- |
| [Grouping](#grouping) | Alerts with the same labels make one alert in the list |
| [Inhibit rules](#inhibit-rules) | An alert another firing alert explains is kept as inhibited |
| [Silences](#silences) | An alert a silence covers is kept as silenced |
| [Notification rules](#notification-rules) | Who is notified of the rest, and how often |

The routes are under [Silences](api.md#silences), [Inhibit rules](api.md#inhibit-rules) and [Notification rules](api.md#notification-rules) in the REST API.

## Matchers {#matchers}

Silences, inhibit rules and notification rules select alerts by their labels, with matchers as Alertmanager writes them.

| Matcher | Matches an alert whose label |
| --- | --- |
| `service="shop"` | Equals the value |
| `severity!="info"` | Does not equal it |
| `machine=~"web-.*"` | Matches the regular expression as a whole |
| `env!~"test\|dev"` | Does not match it |

A label an alert does not have counts as the empty value. The quotes may be left out. A value or regular expression has at most 512 bytes.

## Grouping {#grouping}

| Setting | Default | What it does |
| --- | --- | --- |
| `routing.group_by` | `[alertname, service, machine]` | Alerts with the same values of these labels are one alert |
| `routing.group_wait` | `30s` | How long a new alert waits for others of its group before the first notification |
| `routing.group_interval` | `2m` | The least time between two notifications of a group |
| `routing.routes` | | Other labels or another wait for the alerts a route matches |

An alert about a machine carries the label `machine`, so each machine has an alert of its own. A [self-healing rule](webhooks.md#callback) therefore runs once for each machine's alert.

Some alerts are notified at once, without `routing.group_wait`.

| Alert | Why |
| --- | --- |
| An alert rule with `notify_at_once` | The rule says so. Among the built-in rules: `HostOomKillDetected` and `HostProcessNotRunning` |
| `MachineDown` | A machine stopped reporting |
| `UnexpectedLogin`, `LoginBruteForce`, `SuspiciousProcess`, `ListeningPortOpened`, `WatchedFileChanged` | A security event is reported as it happens |

Only Beacon's own alerts can skip the wait. Alerts that vmalert or an `alerts:send` token posts always wait.

The alert list counts its alerts by service and by alert name (`by_service` and `by_name` in `GET /alerts`), and `service` and `name` filter by them.

## Silences {#silences}

A silence covers the alerts that match all of its matchers: those that fire now, and those that begin to fire while it lasts.

| Field of `POST /silences` | Values | What it does |
| --- | --- | --- |
| `matchers` | 1–20 | At least one must not match the empty value, so that no silence covers every alert |
| `comment` | At most 1,000 bytes | Why. Shown with the silence and in the alert chat |
| `starts_at` | Within 366 days | When it starts. Now when left out |
| `duration` | Such as `2h` or `720h` | How long it lasts from its start |
| `ends_at` | A time | When it ends |
| `until_ended` | `true` | It lasts until somebody ends it with `DELETE /silences/{id}` |

Give exactly one of `duration`, `ends_at` and `until_ended`.

| About | Detail |
| --- | --- |
| Preview | `POST /silences/preview` answers the firing alerts the matchers cover, at most 200, and changes nothing |
| Coverage | Each silence in `GET /silences` has `covers`: how many firing alerts it covers now |
| State | `pending` before it starts, `active`, then `expired`. An ended silence stays listed for seven days |
| A covered alert | Is marked silenced and acknowledged when every alert of its group is covered |
| One alert | `POST /alerts/{id}/silence` silences one alert for at most 24 hours, or with `resolved` until it resolves, at most 30 days |
| A standalone token | Its silence is recorded and shown, starts now and lasts at most 24 hours. People are still notified |
| The command line | `beacon silence create -matchers 'service=shop,severity!=info' -duration 2h -comment TEXT` |

## Inhibit rules {#inhibit-rules}

While an alert that matches `source` fires, the alerts that match `target` and share the values of the `equal` labels are inhibited. An inhibited alert stays in the alert list in the state `inhibited`, with the alert that inhibits it in `inhibited_by`, and nobody is notified of it.

| Field | Values | What it does |
| --- | --- | --- |
| `name` | One line, at most 64 bytes | |
| `source` | 1–20 matchers | The alert that inhibits |
| `target` | 1–20 matchers | The alerts it inhibits |
| `equal` | At most 20 label names | Labels both alerts must share. A label neither has counts as shared |

| Default rule | Source | Target | Equal |
| --- | --- | --- | --- |
| A monitor that is down mutes its degradation | `alertname=~"ServiceDown"` | `alertname=~"ServiceDegraded\|MainlandPathDegraded"` | `service` |
| A critical alert mutes the warning of the same thing | `severity=~"critical"` | `severity=~"warning"` | `alertname`, `service`, `machine`, `host`, `instance` |

There are at most 100 rules. They are the setting `routing.inhibit`, so each change is a version of the settings, and it is in force at once. When a rule is removed, the alerts it inhibited notify as new alerts. Changing one needs `accounts:write` and `config:write`.

## Notification rules {#notification-rules}

The rules are asked in their order. The first rule that is on and applies to an alert decides who is notified of it and how often. An alert no rule applies to takes the default rule: every recipient.

| Field | Values | What it does |
| --- | --- | --- |
| `name` | One line, at most 64 bytes, each its own | |
| `disabled` | | The rule is passed over |
| `severities` | `critical`, `warning`, `info` | The severities it applies to. None is all |
| `labels` | At most 20 matchers | All must match the labels the alerts of the group share |
| `times` | `days` (`mon`–`sun`), `from`, `to` as `HH:MM` | The times of the week it applies in. A `to` not after `from` ends on the next day |
| `timezone` | An IANA name | The time zone of `times`. The settings' `timezone` when empty |
| `recipients` | Names of recipients | Who gets the card in their own chat and the urgent message. None is every recipient |
| `repeat_interval` | `0s`, or `1m`–`168h` | Notify again this long after the last notification. `0s` is not again |
| `max_notifications` | `0`–`1000` | The most notifications of one incident, the first one counted. `0` is no limit |
| `position` | From `0` | Where the rule stands. A new rule goes to the end |

Repeats go on while the alert fires and stop when somebody acknowledges it, a silence covers it, another alert inhibits it, or it ends.

There are at most 50 rules. They are the settings `notification_rules` and `notification_default`, and changing one needs `accounts:write` and `config:write`.

### The same under every rule {#global}

| What | Where it is set |
| --- | --- |
| Who the recipients are | `feishu.on_call`, which an owner changes |
| Who may act on an alert in the chat | Every recipient |
| How an alert goes out by severity | `escalation` in the alerting settings |
| How long an acknowledgement holds | `ack_ttl` in the alerting settings |

The default rule takes `repeat_interval` and `max_notifications` only, and cannot be removed.
