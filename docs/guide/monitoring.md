# Monitor a service

For jobs that report in and things that expire, see [Push monitors](heartbeats.md).

**You need:**

- At least one probe location reporting. A new install checks from itself, except the reference and trial deployments, whose own location is off ([Beacon's own location](../self-hosting/probes.md#beacons-own-location)). To add more, see [Probe locations](../self-hosting/probes.md).
- A console account or credential with `config:write`. Reads take `status:read`.

The reference deployment runs commands as `docker exec beacon beacon …`.

## Add a monitor {#add-an-http-monitor}

1. **Open Monitoring › Monitors** in the console and choose **Add monitor**.
2. **Choose the [type](../reference/monitors.md), a target and a name.** Left empty, the name is the URL's host, or the target.
3. **Choose where and how often**: the probe locations, the interval, and how many failures in a row count as down.
4. **Save.** It takes effect at once.

Through the API, with a `config:write` credential:

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  "https://status.example.com/api/v1/monitors?note=the+shop" \
  -d '{"name": "Shop", "type": "http", "target": "https://shop.example.com/healthz",
       "interval": 60, "retries": 2, "http": {"keyword": "ok"}}'
```

The change is echoed to the alert chat. Without an `id`, Beacon makes one from the name (`shop`). The id is the `service` label of the monitor's results, alerts, status page components and silences. An agent uses the MCP tool `save_monitor`.

**The monitor's page** shows its uptime over 24 hours, 30 days and a year, each location's response times, latest result and reason, and the changes of state. **Check now** checks it at once (`alerts:write`); push, group and paused monitors do not have it.

- **Uptime is a share of time.** Each check stands for the time since the one before it from the same location (or the push before it), at most an interval.
- **Clone** makes a paused copy to start from, without its machine.
- **Several monitors at once**: tick them in the list, then choose **Pause**, **Resume** or **Remove**.
- **Clear statistics** (the **…** menu, `config:write`) clears the uptime, the latest checks and their response times, and the changes of state.

Clearing keeps the state now, each location's latest result, the alerts and what the probes wrote to VictoriaMetrics. It cannot be undone.

Clearing is recorded in the audit log (`monitor_clear_stats`) and echoed to the alert chat; it is refused with `audit.not_recorded` when the audit log cannot be written. Through the API it is `DELETE /api/v1/monitors/{id}/stats`. There is no MCP tool.

**Machine.** Choose the enrolled machine that runs what the monitor checks, for a push monitor the one its job runs on. A group and a domain expiry have none. It takes `machines:write` and access to that machine. In the API and the [files](#files-import-and-export) it is `machine`, with the `name` and `registration` that `GET /api/v1/machines` gives. After the machine is removed or added again, choose it again. A new `ServiceDown` alert then links to it. SSH still takes the operator's own account and key.

## When a monitor is down {#evaluation}

Beacon judges every monitor itself, from the results the probes push:

- **A location fails** a monitor once it has failed more times in a row than the monitor's `retries`. After a failure, the location checks again after `retry_interval` (the interval by default). Meanwhile the monitor is `pending`.
- **The monitor is down** when the locations failing are at least two and at least half of those reporting, or the only one reporting.
- **It is degraded** when some locations fail it, but too few to call it down.
- **It is up again** on the first success that breaks that. A location that fails within its retries meanwhile makes it `pending`, which does not end an outage: the alert goes on, and the recovery is recorded once the monitor is up, with how long it was down.
- **A location that has stopped reporting** is not counted: one that has reported nothing for three times its `retry_interval`, or for its `interval` plus two minutes if that is longer.
- **A push monitor** is down once its job has missed more intervals than its `retries`, or has reported `down` more times in a row than that. Each interval missed is a beat, which its heartbeat bar and uptime count.
- **A group** takes the worst state of its monitors; a degraded member makes the group down. It checks nothing itself: at each change, and every interval besides, it records a beat of that state, which its heartbeat bar and uptime count.

The states are `up`, `down`, `pending`, `degraded`, `maintenance`, `paused` and `unknown` (no result yet).

| Alert | When | Severity |
| --- | --- | --- |
| `ServiceDown` | The monitor is down | The monitor's |
| `ServiceDegraded` | At least two locations fail it, fewer than half, for 5 minutes | `warning` |
| `MainlandPathDegraded` | Every mainland location fails it while the overseas ones succeed and the monitor is not down, for 5 minutes. The path is the likely cause, not the service | `warning` |
| `CertificateExpiring` | The certificate expires within `cert_expiry_days` | `warning`, `critical` within 7 days |
| `DomainExpiring` | An `rdap` monitor's domain expires within `cert_expiry_days` | `warning`, `critical` within 7 days |

The alerts go to the recipients and the [notification channels](#channels), run the [healing rules](on-call.md), and resolve when the monitor recovers. Each carries the reason and the failing locations; [the evidence](on-call.md#the-evidence) shows each location's result.

**A group's alert** names its failing monitors with why (`Shop is down: Shop API (Connection failed), Shop web (HTTP 502, expected 2xx).`). Its annotation `members` lists them by id with the reason (`shop-api: connect, shop-web: http_status`), `members_http` those with an HTTP status (`shop-web: 502`), and its `reason` is its worst monitor's. Its timeline shows its members' changes of state beside its own, each marked `member_of` the group.

- **Upside-down** (`upside_down: true`) turns each check round: failing counts as up, passing as down. Use it for something that must stay unreachable.
  - The evidence keeps each check as made: it reads `ok: true` with `upside_down: true`, beside the alert's reason `upside_down`.
  - A group cannot be upside down: set it on its monitors. A change that sets it on a group is refused with `config.invalid`.
- **Paused** monitors are not checked, and their alerts resolve.
- **Maintenance** a person planned keeps its monitors in the `maintenance` state and quiet ([Maintenance](#maintenance)).
- **Reminders**: with `resend_interval` set, the notification channels are told again after that many checks while the monitor stays down, then after pauses that double, up to a day. None go out while a person holds the alert, by an acknowledgement or a silence. They go on when that ends. A channel that has just had its first message, because its hours began, waits a full pause for its first reminder.

The rule engine keeps `ProbeLocationDown` (a probe location stops reporting) and `ResourceExpiring` ([expiring resources](heartbeats.md#watch-things-that-expire)), and any rules of your own.

## Where it is checked from {#targets}

- **`locations`** names probe locations by id.
- **`regions`** names regions, `overseas` or `mainland`: every location in them.
- With neither, every location checks the monitor.

A push or group monitor is not probed. The probes pick up a change on their next fetch, within a minute, and check each monitor at its own interval.

A probe skips the monitors it cannot check, and reports nothing for them. Each probe protocol checks what the one before it did, and adds:

| Probe protocol | Adds |
| --- | --- |
| 1 | The `http`, `tcp`, `registry`, `git` and `rdap` monitors it can describe, at the probe's own interval rather than the monitor's |
| 2 | `ping` and `dns`; keywords and JSON queries, request bodies, authentication and TLS options |
| 3 | `postgres`, `mysql`, `mongodb`, `redis`, `mqtt` and `smtp` |
| 4 | `grpc` and `docker` |
| 5 | `dns` with a `CAA` or `SOA` record; HTTP with a proxy, a client certificate, a `ca_file` or `server_name`, OAuth 2 or NTLM; `sqlserver`, `rabbitmq`, `kafka`, `snmp`, `radius` and `game`; MQTT with a `topic`; MongoDB with a `username`, `command` or `json_query` |
| 6 | `browser` |
| 7 | `docker` on a Docker host; `tailscale`; `game` with `bedrock`, `quake3` or `fivem` |

Upgrade `beacon-probe` on a location to have it check them all.

## Add a probe location {#locations}

A location is one machine running `beacon-probe agent`. Add it to the catalogue first, then install the probe there; enrolling an id the catalogue lacks fails. Beacon's own location, `beacon`, runs in Beacon and is not added this way: open `beacon` in **Monitoring › Probe locations** to turn it off or name it. While it is off, turn it on with **Checks from Beacon** in the page's **…** menu ([Beacon's own location](../self-hosting/probes.md#beacons-own-location)).

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  "https://status.example.com/api/v1/config/locations/edge-2?note=new+node" \
  -d '{"name": "Germany - Frankfurt", "region": "overseas", "network": "BGP", "probe": {"timeout": "30s"}}'
```

In the console, **Add location** in **Monitoring › Probe locations** does the same; a location's form changes or removes it. With `machines:write` as well, the form's **Probe token** section offers **Issue token**, or **Make a new token** once it has one: after you confirm, the probe can no longer push with the old one. The secret is shown once.

The gateway labels everything a probe writes with `location`, `region`, `network` and `host` from the catalogue, and `job="probe"`, in place of anything the probe says about itself.

- `region` (`overseas` or `mainland`) lets Beacon tell a path problem from an outage.
- `name` is public, shown on the [status pages](status-pages.md). Name locations by place and network, never by vendor.

Every field of the entry is in the catalogue reference: [The catalogue](../reference/catalogue.md).

## Notification channels {#channels}

Alerts go out through notification channels. In the console, open **Monitoring › Notification channels** and choose **Add channel**. **Send a test** sends a message at once with what the form says, before you save it. A saved channel's secrets go only where it was saved to send them: when you change its host, port or region, or turn TLS off, give its secrets again to test or save it. A new path asks for nothing, and a signing secret, which never leaves Beacon, stays. What each type needs is in [Notification channel types](../reference/channels.md).

For every channel:

- **Secrets** (URLs with tokens in them, passwords, bot tokens) are sealed with the master key and never shown again; the console shows only which are set. A change that leaves a secret out keeps it.
- **Which channels hear of an alert**: the monitor's `channels`. An alert of a monitor that names none, or of no monitor, goes to the default channels, those marked **Default for new monitors**; a new monitor gets them unless it names its own. **Add to every monitor** adds a channel to every monitor on save, and **Disabled** switches a channel off.
- **Severities** (`severities`): the alerts the channel takes, critical, warning or info. With none chosen it takes all.
- **Hours** (`hours`): when it takes them, as weekdays with a start and an end, at most 20. An end no later than the start is on the next day. With none, it takes alerts at any hour. The time zone is **Time zone** in **System settings › General**. An alert that still fires when the hours begin is sent then, unless a person holds it.
- **What they say**: firing, a rise in severity, another alert in the group, the end of a silence or an acknowledgement while the alert still fires, recovery and, when the monitor asks, reminders, in the configured language. A recovery goes to every channel that was told of the alert, at any hour. Each names the monitor, the reason and the failing locations, with a link to the alert. A group's names its failing monitors with why. A channel can use its own words ([Message templates](../reference/channels.md#message-templates)).
- **Delivery**: a failed message is tried again after a minute, then after doubling pauses up to an hour, and given up after a day. Channels do not wait for each other, and each sends its messages in order: at most 20 a minute for DingTalk, WeCom and Telegram, 30 for Discord, 60 for Slack, 100 for Feishu and 90 for the others. When a service answers `429`, the channel pauses for as long as it asks. The channel's form shows the last error until a message or a test arrives. After two failures in a row, the list and **To handle** on the overview say **Keeps failing**. The alert's page has each message with its result under **Notification record** ([The alert's page](console.md#the-alerts-page)).
- **Refused changes**: a change to a channel, a monitor or the notification rules that would leave critical alerts with no channel and no recipient at some hour. The error names the hours, such as `critical alerts would reach nobody from Friday 18:00 to Monday 09:00`. Let a channel take them then, or add a recipient.
- **The last channel** for critical alerts can be removed or disabled when no recipient gets them either. The console asks first, and the API answers with a `warning`. For as long as critical alerts reach nobody, **Notification channels** and **To handle** on the overview say so.

Channels are changed by a person, or a standalone credential, with `config:write`. An agent cannot change them. The REST routes are in [Notification channels](../reference/api.md#notification-channels).

**Settings from before channels.** On the first start, the older notification webhook and Slack settings become default channels of their type, with the same address and secret. While an older setting is in force, Beacon sends through it and its channel stays quiet. To let the channel take over, choose **Clear old setting** in its form, or send `PATCH /api/v1/settings/alerting` with its secret as `""`.

### Act on alerts from the chat {#chat-actions}

A `telegram` or `slack` channel can carry a Feishu card's buttons. Set **Actions from the chat** to **On** in its form (`"actions": "on"` in its `settings`; `off` by default). Its firing messages and reminders then carry **Acknowledge**, **Silence 1h**, **Silence 4h** and **Silence 24h**, for the recipients to press in the chat.

- **Who may act**: only the recipients in **Monitoring › Notification rules** (`feishu.on_call`). Telegram knows each by their user ID (`telegram_id`), Slack by their member ID (`slack_id`).
- **What a press does**: what the card's button does, as that person. An acknowledgement stops escalation and takes the alert over; a silence mutes the alert's group until it ends. Each is audited with the person and `via` `telegram` or `slack`, shown on the Feishu card when there is one, and told to the alert chat.
- **Buttons that do nothing**: those on an earlier firing's message, or a recovered alert's.
- **How the presses arrive**: without a public address, by long polling (`getUpdates`) for Telegram and Socket Mode for Slack. Only the leading instance receives them. When Beacon cannot receive them, the channel's form says why (`actions_state` and `actions_error` in `GET /api/v1/notification-channels/{id}`), and **Send a test** fails.
- **What is left out**: the card's **Acknowledge with note**. Add the note on the alert's page in the console.

#### Telegram

1. **Make a bot** with [@BotFather](https://t.me/BotFather) (`/newbot`) and keep its token. Give Beacon a bot of its own: Telegram hands a bot's updates to one reader, and a bot with a webhook gives none to long polling. Beacon never removes a webhook: delete it yourself (`deleteWebhook`), or make another bot.
2. **Add the bot** to the group that receives alerts, or to the channel as an administrator that may post. The chat's ID is a number: a group's begins with `-`, a supergroup's or a channel's with `-100`. A public chat may be named `@name` instead.
3. **Enter each recipient's Telegram user ID**, a number that bots such as @userinfobot tell anyone, in **Monitoring › Notification rules**.
4. **Add the channel**: in **Monitoring › Notification channels**, of the type **Telegram**, with the bot token, the chat ID and **Actions from the chat** set to **On**. **Send a test**; it fails, saying why, when the bot has a webhook.
5. **Run a [drill](drills.md).** Press **Acknowledge** as someone who is no recipient, then as a recipient.

#### Slack

1. **[Create a Slack app](https://api.slack.com/apps)** from scratch, in your workspace.
2. **In Socket Mode**, turn it on and make an app-level token with the `connections:write` scope (`xapp-…`).
3. **In Interactivity & Shortcuts**, turn interactivity on.
4. **In OAuth & Permissions**, add the bot token scope `chat:write`. Install the app to the workspace and copy its **Bot User OAuth Token** (`xoxb-…`).
5. **Invite the app** to the alert channel (`/invite @your-app`), and copy the channel's ID from its details (`C…`).
6. **Enter each recipient's member ID** (in their Slack profile, **⋮** › **Copy member ID**, `U…`) as their **Slack member ID** in **Monitoring › Notification rules**.
7. **Add the channel**: in **Monitoring › Notification channels**, of the type **Slack**, with **Actions from the chat** set to **On**, the bot token, the channel ID and the app-level token. No incoming webhook is needed. **Send a test**.
8. **Run a drill.** Press **Acknowledge** as someone who is no recipient (Slack shows them alone **Only recipients can act on alerts**), then as a recipient.

Give Beacon a Slack app of its own too: Slack spreads an app's presses over all its Socket Mode connections, and Beacon keeps one.

The same channels through the REST API:

```bash
curl -fsS -X POST https://status.example.com/api/v1/notification-channels \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name": "Ops in Telegram", "type": "telegram", "default": true,
       "settings": {"chat_id": "-1001234567890", "actions": "on"},
       "secrets": {"bot_token": "123456:…"}}'
curl -fsS -X POST https://status.example.com/api/v1/notification-channels \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name": "Ops in Slack", "type": "slack", "default": true,
       "settings": {"channel_id": "C0123ABCD", "actions": "on"},
       "secrets": {"bot_token": "xoxb-…", "app_token": "xapp-…"}}'
```

## Maintenance {#maintenance}

In the console, open **Monitoring › Maintenance** and choose **Add maintenance**. Give a title and the monitors, and choose under **Repeats** when it is in force:

| Strategy | When it is in force |
| --- | --- |
| **Once** (`once`) | One window, at most 7 days long, starting within 90 days |
| **Until ended** (`manual`) | From its start (now, when none is given) until someone ends it, a year at most |
| **Every few days** (`interval`) | Every so many days (`interval_days`, 1 to 365), counted from the day it starts, from a time of day, for so many minutes |
| **Weekly** (`weekly`) | On the chosen weekdays, from a time of day, for so many minutes |
| **Monthly** (`monthly`) | On the chosen days of the month (or the last day), from a time of day, for so many minutes |
| **Cron** (`cron`) | At the times a cron expression of five fields gives, for so many minutes |

Each time lasts at most 7 days (10,080 minutes). Recurring maintenance takes a time zone (UTC by default in the API) and an end date, a year on at most and by default. One maintenance covers up to 50 monitors. Through the API, with `maintenance:write`:

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  https://status.example.com/api/v1/maintenance \
  -d '{"services": ["shop"], "title": "Weekly database backup", "description": "The shop is read-only for a few minutes.",
       "schedule": {"strategy": "weekly", "weekdays": [0], "start_time": "02:00", "minutes": 30, "timezone": "Europe/Berlin"}}'
```

- **While it is in force**, its monitors are in the `maintenance` state and raise no alerts. The [status pages](status-pages.md#maintenance) announce it ahead of time and show it.
- **Ending it**, or calling it off before it begins, brings the alerts back. Planning, changing and ending are recorded in the audit log and echoed to the alert chat.
- **Only a person's maintenance keeps monitors quiet.** Maintenance an agent or a standalone token plans is announced, but people are still notified of what breaks meanwhile.

### Change maintenance {#change-maintenance}

Click the maintenance and choose **Edit**. Through the API, `PUT /api/v1/maintenance/{id}` takes all of it as it should be. A change holds at once, and maintenance that has ended cannot be changed. For maintenance in force:

- **Its start** stays. With a later start it leaves force until then, and its monitors alert meanwhile.
- **A monitor taken out** alerts again. **A monitor added** is quiet from now on.
- **The status pages** keep what was covered until the change, by the schedule it had, as maintenance. An added monitor's outage before the change stays an outage.

Maintenance an agent or a standalone token planned becomes yours when you save it: it keeps its monitors quiet from then on. An agent or a standalone token cannot change a person's (`maintenance.by_person`), only end it. If someone else changed it after you opened it, your change is refused (`maintenance.changed`): open it again.

## Badges {#badges}

A monitor that a public status page shows has badges for a README or a wiki:

```
https://status.example.com/status/public/monitors/shop/badge.svg?kind=uptime
```

- **`kind`**: `status` (the default), `uptime` (24 hours), `uptime-7d`, `uptime-30d`, `uptime-1y`, `response` (the latest check's milliseconds), `avg-response` (the average over 24 hours), `cert` (days the certificate has left) or `domain` (days the domain has left).
- **`duration`** gives `uptime` and `avg-response` a window of your own, up to a year: a number of hours (`720`), or hours or days with their unit (`72h`, `14d`). A window longer than two days counts whole days, today's included.
- **`lang=zh`** gives the words in Chinese.

A monitor no public page shows has none. In the console, open a component's **…** menu in the status page's editor and choose **Badges** to set the look and copy the Markdown. The menu has it for a component of one monitor, once the page's changes are published.

The address also sets the badge's look:

| Parameter | What it sets |
| --- | --- |
| `style` | `flat` (the default), `flat-square`, `plastic` or `for-the-badge` |
| `label` | The text on the left, in place of the monitor's name; empty (`label=`) for none. At most 40 characters |
| `labelColor` | The left side's colour |
| `color` | The value's colour, in place of the state's |

A colour is hexadecimal (`dfb317`, `#dfb317` or `#abc`) or one of shields.io's names: `brightgreen`, `green`, `yellowgreen`, `yellow`, `orange`, `red`, `blue`, `grey`, `lightgrey`, `success`, `important`, `critical`, `informational` and `inactive`. A value that cannot be read is ignored:

```
https://status.example.com/status/public/monitors/shop/badge.svg?kind=uptime&style=for-the-badge&label=shop&color=blue
```

The page's and its components' badges (`/status/public/badge.svg`, [Other formats](status-pages.md#json-feed-and-badges)) take the same parameters.

## Avoid overwriting someone's change {#change-it-without-stepping-on-anyone}

Every change is checked with the whole configuration. One that would not pass is refused with `config.invalid`, and nothing changes. Changes take `config:write`: give it only to those you would let edit what Beacon monitors ([Scopes](../reference/api.md#scopes)).

1. **Say which version you are changing.** When you read first and write later, pass `if_version`, so that you do not overwrite what someone changed meanwhile. An agent should pass it too:

   ```bash
   curl -X PATCH -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
     "https://status.example.com/api/v1/monitors/shop?if_version=12" \
     -d '{"retries": 3}'
   ```

   If a later version is in force, the change is refused with `config.conflict`. Read it again, then decide what to change.

2. **Read the history, revert a change.** Every change is a version, with who made it, through what, and the note. The latest 10,000 are kept. In the console they are in **Audits › Changes › Monitoring configuration**: click a version to see what it changed and to choose **Revert**. On the command line:

   ```bash
   docker exec beacon beacon config history
   docker exec beacon beacon config revert 12
   ```

   A revert is refused with `config.conflict` when a later change touched one of the same items. Revert that one first.

## Configuration files {#files-import-and-export}

The configuration also exists as files, for import and export: `catalog/*.yaml` (probe locations, resources and status pages) and `monitors/*.yaml` (monitors and tags, under the keys `monitors` and `tags`). An export writes `monitors/monitors.yaml`.

An import makes the files the whole configuration. **Items the files do not hold are removed**, so always look first:

```bash
docker exec beacon beacon config import /etc/beacon -dry-run
docker exec beacon beacon config import /etc/beacon -note "ops repository at 4f2c1e0"
```

`config export DIR` writes what is in force back into a directory.

**The layout from before monitors** imports too: target sets (`targets/*.yaml`), the module file (`targets/modules.yml`) and heartbeats in the catalogue.

Each target becomes a monitor of its module's type, checked from the locations its set's name gives, and each heartbeat a push monitor. A service with one target keeps its name as the monitor's id, so status pages, silences and alert history still find it; one with several targets gets a monitor for each, and status page components follow.

The installer imports the starter files once, on the first install. After that Beacon does not read the files by itself: a file you edit takes effect when you import it ([Configuration](../self-hosting/configuration.md#importing-and-exporting-configuration-files)).

## Check it

A minute after adding a monitor, open its page. Each location you chose shows a result, and the monitor is **Up**. Or ask the API:

```bash
curl -H "Authorization: Bearer $TOKEN" "https://status.example.com/api/v1/monitors/shop?beats=5"
```

You will see `"status": "up"` in `state`, and one entry per location in `location_results`.

To see the alert side work, point a monitor at a URL that answers 503, or use [Rehearse an outage](drills.md).

When it does not work:

- [A probe location shows no data](../self-hosting/troubleshooting.md#a-probe-location-shows-no-data)
- [A target always fails](../self-hosting/troubleshooting.md#a-target-always-fails)
- [An import did not change the configuration](../self-hosting/troubleshooting.md#an-import-or-sighup-did-not-change-the-configuration)
- [A change is refused with config.conflict or config.invalid](../self-hosting/troubleshooting.md#a-change-is-refused-with-configconflict-or-configinvalid)

## Next

- [Push monitors](heartbeats.md)
- [Publish a status page](status-pages.md)
- [Let an agent handle alerts](on-call.md)
