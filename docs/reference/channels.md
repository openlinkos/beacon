# Notification channel types

To add a channel, see [Notifications](../guide/notifications.md).

## Types {#channel-types}

The names are as in the list **Type** of the console, the second column is `type` in the API. `GET /api/v1/notification-channels` answers every type's fields in `providers`.

### Team chat {#team-chat}

| Channel | `type` | What to fill in |
| --- | --- | --- |
| Slack | `slack` | The incoming webhook's URL. For buttons: a bot token, a channel ID and an app-level token ([steps](#slack)) |
| Discord | `discord` | The webhook's URL: the channel's settings › Integrations › Webhooks |
| Microsoft Teams | `teams` | The webhook's URL |
| Google Chat | `google_chat` | The webhook's URL: the space › Apps & integrations |
| Mattermost | `mattermost` | The incoming webhook's URL. Optional: another channel, and a username if the server allows it |
| Rocket.Chat | `rocket_chat` | The incoming webhook's URL |
| Zulip | `zulip` | The site, a bot's email address and API key. A channel and a topic (each monitor's own when empty), or recipients: email addresses, comma-separated |
| Webex | `webex` | A bot's access token, and the ID of a space the bot is in |
| Flock | `flock` | The incoming webhook's URL |
| Stackfield | `stackfield` | The URL of a room's Chat Message webhook |
| Bitrix24 | `bitrix24` | An inbound webhook's URL with the `im` scope, such as `https://example.bitrix24.com/rest/1/abc123/`. The chat: `chat42` for a group, a user's number for one person |
| Matrix | `matrix` | A homeserver, a room ID and an access token |
| Feishu group bot | `feishu` | The bot's webhook URL, and its signing secret when it has one. A Lark bot works too. To act on alerts in the chat, use the [Feishu app](#feishu-app) |
| DingTalk | `dingtalk` | The group bot's webhook URL, and its signing secret when it has one |
| WeCom | `wecom` | The group bot's webhook URL |

### Messengers {#messengers}

| Channel | `type` | What to fill in |
| --- | --- | --- |
| Telegram | `telegram` | A bot token and a chat ID ([steps](#telegram)) |
| Signal | `signal` | A [signal-cli-rest-api](https://github.com/bbernhard/signal-cli-rest-api) server, the number it sends from, and the recipients: phone numbers or group IDs, comma-separated |
| LINE | `line` | A Messaging API channel access token, and the ID of a user, group or room |
| Threema | `threema` | A Gateway ID in basic mode (`*…`), its API secret and the recipient's Threema ID |
| KOOK | `kook` | A bot token, and the ID of a text channel the bot may post in |
| OneBot (QQ) | `onebot` | A [OneBot v11](https://github.com/botuniverse/onebot-11) server's HTTP address, its access token when it has one, and the number of a QQ user or group |
| Whapi.Cloud (WhatsApp) | `whapi` | An API token, and a phone number without `+` or a chat ID ending in `@s.whatsapp.net` or `@g.us` |
| WAHA (WhatsApp HTTP API) | `waha` | A [WAHA](https://waha.devlike.pro) server, its API key, the session (`default`) and a chat ID such as `15551234567@c.us`, or `…@g.us` for a group |

### Push notifications {#push-notifications}

| Channel | `type` | What to fill in |
| --- | --- | --- |
| Pushover | `pushover` | A user key, an application token and a priority |
| Bark | `bark` | The device URL the app shows |
| ntfy | `ntfy` | A server (`https://ntfy.sh`), a topic, a token when needed and a priority |
| Gotify | `gotify` | A server, an application token and a priority |
| Pushbullet | `pushbullet` | An access token; it reaches all your devices |
| Pushsafer | `pushsafer` | A private or alias key, and a device ID, a group ID (`gs…`) or `a` for all |
| ServerChan | `serverchan` | A Turbo SendKey (`SCT…`); keys that begin with `sctp` are refused |
| PushPlus | `pushplus` | A token |
| PushDeer | `pushdeer` | A push key, and the server when you run your own |
| gorush | `gorush` | A [gorush](https://github.com/appleboy/gorush) server, device tokens (comma-separated), the platform and, for iOS, the bundle ID |
| Techulus Push | `techulus_push` | An API key, and a channel when not the feed |
| Apprise API | `apprise_api` | An [Apprise API](https://github.com/caronc/apprise-api) server, and the key of a configuration kept there or Apprise URLs. Optional: tags, a username and a password |
| Home Assistant | `home_assistant` | The server, a long-lived access token and the notify action, such as `mobile_app_my_phone` |

### Email {#email}

| Channel | `type` | What to fill in |
| --- | --- | --- |
| E-mail (SMTP) | `email` | The server, port, security (`starttls`, `tls` or `none`), username, password, sender and recipients |
| Mailgun | `mailgun` | An API key or the domain's sending key, the domain, a sender, the recipients and the region |
| SendGrid | `sendgrid` | An API key, a verified sender, the recipients and the region |
| Resend | `resend` | An API key, a sender on a verified domain, and at most 50 recipients |
| Brevo | `brevo` | An API key, a verified sender and the recipients |

The title is the subject, the message plain text. Separate recipients with commas. The region is `us` or `eu`.

### SMS {#sms}

| Channel | `type` | What to fill in |
| --- | --- | --- |
| Twilio SMS | `twilio` | An account SID, an auth token, your Twilio number and the recipient's number |
| seven.io SMS | `sevenio` | An API key, the recipients and, if you like, a sender |
| 46elks SMS | `46elks` | The API username and password, a sender (3 to 11 letters and digits, or a number) and one recipient |
| Octopush SMS | `octopush` | The account's email address and API key, the recipients, a sender where the operator allows one, and the type (`sms_premium` or `sms_low_cost`) |
| SMSC | `smsc` | The login and password, the recipients, a registered sender if you like, and the site (`https://smsc.ru`) |
| SMSEagle | `smseagle` | The device's address, an API v2 access token that may send SMS, and the recipients |

Give numbers in international format, such as `+15551234567`.

### Incident management {#incident-management}

| Channel | `type` | What to fill in |
| --- | --- | --- |
| PagerDuty | `pagerduty` | The integration key of an Events API v2 integration, and the region |
| Opsgenie | `opsgenie` | The key of an API integration, and the region |
| Splunk On-Call (VictorOps) | `splunk_oncall` | The REST endpoint URL with the routing key at its end |
| Grafana OnCall | `grafana_oncall` | The URL of a Formatted Webhook integration |
| GoAlert | `goalert` | The URL of a Generic API integration key |
| PagerTree | `pagertree` | The URL of a Webhook integration |
| SIGNL4 | `signl4` | The team's webhook URL with the team secret at its end |
| Squadcast | `squadcast` | The webhook URL of an Incident Webhook alert source |
| Alerta | `alerta` | The API's address, such as `https://alerta.example.com/api`, an API key and the environment (`Production`) |
| Keep | `keep` | Keep's API address and an API key with the `write:alert` scope |

[Incident tools](#incident-tools) says how firing and recovery arrive there.

### Webhook {#webhook}

| Channel | `type` | What to fill in |
| --- | --- | --- |
| Webhook (signed JSON) | `webhook` | A URL, a signing secret and the payload version, `2` or `1`. The format is in [Webhooks](webhooks.md#notifications) |

## Common settings {#common}

| Field | API | What it does |
| --- | --- | --- |
| **Severities** | `severities` | The alerts it takes: critical, warning, info. None chosen is all |
| **Hours** | `hours` | When it takes them: weekdays with a start and an end, at most 20 entries, in the time zone of **System settings › General**. None is always |
| **Used for: All monitors** | `every_monitor` | It receives the alerts of every monitor, also of those that name other channels, and alerts of no monitor |
| **Used for: Monitors without a channel** | `default` | It receives the alerts of the monitors that name no channel, and alerts of no monitor. A new monitor's form has it chosen |
| **Used for: Monitors that name it** | None of the two | It receives the alerts of the monitors whose form names it |
| **Used for: Notification rules** | A [notification rule channel](#rule-channels) | Offered for a Feishu group bot, Pushover and Bark |
|  | `apply_to_all` | Names it in the existing monitors. API only |
| **Message templates** | `title_template`, `body_template` | [Your own words](#message-templates) |

- An alert still firing when a channel's hours begin is sent then, unless someone has acknowledged or silenced it.
- A recovery goes to every channel that received the alert, at any hour.
- A change that would leave critical alerts with nobody to reach at some hour cannot be saved, and the message names the hours.
- Secrets are not shown again once saved. If you change the host, the port or the region, enter them again.
- A secret can come from a [vault item](vault.md#links), so that you change it only there: choose **Use vault item** at its field. A password brings the item's username with it. With the API, name the item in `vault_secrets`, such as `{"app_token": {"vault_item": "ITEM_ID", "destination": "https://gotify.example.com"}}`, beside the ones you enter in `secrets`. The `destination` is in the channel's `destinations`, and a new channel needs none.
- The bot token of a Telegram channel that has buttons and an API address of its own is entered by hand.

**Delivery.** A message that fails is sent again after a minute, then after pauses that double up to an hour, and given up after a day. A channel sends at most this many messages a minute:

| DingTalk, WeCom, Telegram | Discord | Slack | Feishu | Others |
| --- | --- | --- | --- | --- |
| 20 | 30 | 60 | 100 | 90 |

A channel made from the webhook or Slack address in an earlier version's settings tries a failed message for seven days, with pauses of at most ten minutes, and sends new alerts first. It sends no reminders. While a message waits to be sent again, `/readyz` answers `503`.

## Slack {#slack}

Messages only:

1. In a [Slack app](https://api.slack.com/apps), turn on **Incoming Webhooks** and add one for the channel.
2. Copy its URL (`https://hooks.slack.com/services/…`) into **Webhook URL**.

With **Acknowledge** and **Silence** buttons (no webhook needed):

1. [Create a Slack app](https://api.slack.com/apps) from scratch, for Beacon alone.
2. **Socket Mode**: turn it on, and make an app-level token with `connections:write` (`xapp-…`).
3. **Interactivity & Shortcuts**: turn it on.
4. **OAuth & Permissions**: add the bot token scope `chat:write`, install the app, and copy the bot token (`xoxb-…`).
5. In Slack, invite the app to the channel (`/invite @your-app`), and copy the channel's ID from its details (`C…`).
6. In Beacon, set **Actions from the chat** to **On** and fill in the two tokens and the channel ID.
7. Add each person under **Monitoring › Notification rules** with their Slack member ID: in their profile, **⋮** › **Copy member ID** (`U…`).

## Telegram {#telegram}

1. Send `/newbot` to [@BotFather](https://t.me/BotFather) and keep the token. Use this bot for Beacon alone.
2. Add the bot to the group, or to a channel as an administrator that can post.
3. Find the chat ID: a group's begins with `-`, a supergroup's or channel's with `-100`. A public chat can be `@name`.
4. For buttons, set **Actions from the chat** to **On**, and add each person under **Monitoring › Notification rules** with their Telegram user ID, a number that @userinfobot tells them.

If **Send a test** says the bot has a webhook, delete it (`deleteWebhook`) or make another bot.

## Feishu app {#feishu-app}

Alerts arrive as cards you can act on, in a group or in each recipient's own chat with the app. The same card changes when someone acts on it and when the alert ends.

A card shows when the alert started, what it is about, who is handling it and how self-healing jobs went, and a description while the alert fires. Notes in full and the rest of the record are on the alert's page: click **View details**. The page opens without a sign-in while the alert fires, and for 7 days after it resolves unless it fires again. The link also ends after the time set under **Shared links last**, 30 days by default. From then on, only people who are signed in can open the page.

To act on an alert, open **Handle** on its card and choose **Acknowledge** or a silence, which lasts 1, 4 or 24 hours or until the alert resolves. The choice takes effect at once, and the list keeps only what is still to be done.

**Silence until resolved** suits an outage you already know about. It ends with the alert, so you are notified if the alert fires again. If the alert never resolves, the silence ends after 30 days.

### Create by scanning {#feishu-scan}

An owner can have Feishu create the app and connect it, without copying anything.

1. Open **Monitoring › Notification channels**, click **Add channel** and choose the type **Feishu app**. Leave **App** at **One-click creation**.
2. Choose the edition, enter as **Recipient** the name of the person who will scan, and click **Create app**.
3. Scan the QR code with Feishu, or click **Open in browser** where you are signed in to Feishu, and confirm. Feishu's page lists the permissions the app gets. Under the QR code you see what Feishu last answered and when. If the dialog still waits a minute after you confirmed, click **Stop creation** and create the app again.
4. The dialog shows that the app is connected, and a test card arrives. If it lists steps that are not done, follow the link beside each, then click **Check again**:

   | Step | When it is listed |
   | --- | --- |
   | Have a Feishu administrator approve the app | Your organisation reviews new apps. Cards arrive once it is approved |
   | Give the app a permission | Feishu created the app without it. Add it and publish a version |
   | Add the app to the alert group | **Alert chat ID** names a group the new app is not in |
   | Enter new open IDs | Recipients still have those of the app you replaced |

The new app reaches only the person who created it. Before you add other recipients, widen its **availability** in the Feishu open platform and publish a version, then find their open IDs as in step 3 of [Create by hand](#feishu-manual). If choosing from **Handle** on a card does nothing, check the callback in steps 6 and 7 there.

An agent with the owner role can start this for you: `POST /api/v1/settings/alerting/feishu-app` answers the link for you to confirm, and `GET` on the same address shows the result or, until you confirm, Feishu's last answer (`last_answer`).

::: warning
**Replace app**, on the channel of an app that is connected, switches to a new one. Cards already sent no longer change, nobody can act on them, and every other recipient needs a new open ID.
:::

### Create by hand {#feishu-manual}

1. In the [Feishu open platform](https://open.feishu.cn/app) (for Lark, [its own](https://open.larksuite.com/app)), create a custom app for Beacon alone and add the feature **Bot**.
2. Give it these permissions, publish a version whose availability includes every recipient, and wait for its approval:

   | Permission | For |
   | --- | --- |
   | `im:message:send_as_bot` | Sending cards |
   | `im:message` or `im:message:update` | Changing a card |
   | `im:message.urgent` | Buzzing people |
   | `im:chat:readonly` | Looking up a group, when the cards go to one |

3. Find each recipient's open ID (`ou_…`) in the platform's API explorer, [as Feishu describes](https://open.feishu.cn/document/faq/trouble-shooting/how-to-obtain-openid), with this app selected: a person's open ID is different in every app. To send the cards to a group, also add the app to it and find its `chat_id` (`oc_…`) with [`GET /im/v1/chats`](https://open.feishu.cn/document/server-docs/group/chat/list).
4. In Beacon, open **Monitoring › Notification channels** and add **Feishu app** with **App** set to **Existing app**: the edition, the app ID and the app secret, and the first recipient with their open ID. Enter the group's ID as **Alert chat ID**, or leave it empty to send the cards to each recipient directly.
5. Add everyone else who handles alerts under **Monitoring › Notification rules**, with their open IDs.
6. In the platform, under **Events & callbacks › Callback configuration**, choose **Receive callbacks through a persistent connection**. Feishu saves this only while Beacon is connected.
7. Add the callback **Card action** (`card.action.trigger`), and publish again.

### Quota {#feishu-quota}

Feishu's free plan gives all of an organisation's custom apps 10,000 API calls a month. A card, a change to it and a buzz each cost one, and without a group one for each recipient. The card someone acts on changes for free. If your quota is different, set it as `feishu.monthly_budget` ([System settings](config.md#feishu)). From 70 % only critical alerts use the app, from 90 % cards change only when a recipient acts and when the alert ends, and at 100 % the app is quiet until the month ends. Add the group bot as well, and it sends what the app does not.

### Cards without a group {#feishu-direct}

Each recipient has a card of their own, and when one of them acknowledges or silences the alert, everyone's card shows it. When a card does not reach someone, the others still get theirs. The alert's **Notification record** names that person and the reason, and after two failures in a row they are listed under **To handle** on the overview. Messages about sessions, changes and requests come only from the [group bot](#rule-channels), with or without an alert chat.

To receive what people choose on cards over HTTP instead, see `feishu.callback` in [System settings](config.md#feishu).

## Actions from the chat {#chat-actions}

- Only the recipients under **Monitoring › Notification rules** can act on an alert. Beacon recognises each by their ID in that chat, and anyone else who tries gets a message saying so.
- **Acknowledge** stops the escalation. **Silence** lasts 1, 4 or 24 hours, or until the alert resolves, 30 days at most. Both are recorded under the name of the person who acted.
- A message about an earlier failure, or one after the recovery, can no longer be acted on.
- Receiving the clicks needs no public address. For a Telegram channel with an API address of its own, only an owner can turn the buttons on. When it cannot receive the clicks, the channel's form says why.

## Notification rule channels {#rule-channels}

The Feishu app, and the three types whose **Used for** is set to **Notification rules**, are channels of the notification rules. You can add only one of each. They receive the alerts of every monitor, and [escalation](config.md#escalation-and-acknowledgements) uses them.

| Channel | What to fill in | Used for |
| --- | --- | --- |
| Feishu app | [Steps](#feishu-app) | Cards you can act on, and the buzz |
| Feishu group bot | The webhook URL and the signing secret. A keyword must be `Beacon`, or as in `feishu.webhook_keyword` | What the app does not send |
| Pushover | The user key and an application token. How often the alarm repeats (at least 30 seconds) and when it stops (at most 3 hours) | The phone, until someone acknowledges |
| Bark | The device URL | The phone, ringing through silent mode |

## Incident tools {#incident-tools}

Firing opens an incident with the key `beacon-<alert>-<episode>`. An added alert, a rise in severity and the end of a silence or of an acknowledgement each open another, with `-2`, `-3` and so on after the key, so that the tool notifies people again even if somebody has acknowledged the first. Recovery closes them all. The alert's next episode has keys of its own:

| Tool | Firing | Recovery | The key, as |
| --- | --- | --- | --- |
| `pagerduty` | `trigger` | `resolve` | `dedup_key` |
| `opsgenie` | A new alert | Closing the alert | `alias` |
| `splunk_oncall` | `CRITICAL` | `RECOVERY` | `entity_id` |
| `grafana_oncall` | `state` `alerting` | `state` `ok` | `alert_uid` |
| `goalert` | A new alert | `action` `close` | `dedup` |
| `pagertree` | `create` | `resolve` | `Id` |
| `signl4` | `X-S4-Status` `new` | `X-S4-Status` `resolved` | `X-S4-ExternalID` |
| `squadcast` | `trigger` | `resolve` | `event_id` |
| `alerta` | A new alert, with the monitor as its `resource` | Severity `normal` and status `closed` | `event` |
| `keep` | `status` `firing` | `status` `resolved` | `fingerprint` |

- **Reminders** go to the newest incident, and notify nobody who has acknowledged it. PagerTree, SIGNL4 and Squadcast get none while theirs is open. The notification record says so.
- **Alerta** gets a rise in severity on the alert it has, which opens it again when it was acknowledged. It gets a new alert when it was told of that severity before.
- **How many**: a group's added alerts and rises in severity are sent at most once every `routing.group_interval`.
- **Grouping in the tool**, such as PagerDuty's Alert Grouping, can still join these incidents into one, and the tool may then notify nobody again. Turn it off for Beacon's service.
- **Severity**: critical is PagerDuty's, Alerta's and Keep's `critical` and Opsgenie's and Squadcast's `P1`; a warning is `warning` and `P3`.
- **Tests**: **Send a test** opens an incident that you close in the tool: PagerDuty's and Keep's at severity `info`, Opsgenie's and Squadcast's at `P5`, Alerta's at `informational`. In Splunk On-Call it is an `INFO` message on the timeline, which opens nothing.

## Message templates {#message-templates}

To word a channel's messages yourself, fill in a **Title** and a **Message body** under **Message templates** in its form (`title_template` and `body_template` through the API). They are used for every message about an alert; left empty, the channel sends Beacon's own message. A message about a [raised alert](metrics.md#raised-alerts) begins with who raised it, whatever the template says. A template with an error cannot be saved.

A placeholder in braces is replaced by its value:

| Placeholder | What it holds |
| --- | --- |
| `{monitor}` | The monitor's name; for an alert of no monitor, the alert's title |
| `{status}` | Firing, Severity raised, Alert added, Still firing or Resolved, in the configured language |
| `{event}` | `firing`, `severity_raised`, `alert_added`, `silence_ended`, `ack_ended`, `reminder` or `resolved`, for conditions |
| `{reason}` | Why it fails, such as `http_status` ([Reasons of failure](monitors.md#reasons)) |
| `{locations}` | The probe locations failing it, by name |
| `{url}` | The alert's page, which asks for a sign-in |
| `{time}` | When it fired, recovered or was told of again, such as `2026-12-02 15:04 UTC` |
| `{severity}` | Critical, Warning or Info |
| `{title}` | Beacon's own title, such as `[Firing] Shop is down` |

::: v-pre
Both are Go templates ([`text/template`](https://pkg.go.dev/text/template)), so `{monitor}` can also be written `{{.Monitor}}` (and `{url}` `{{.URL}}`). A template can choose with `if`, `else` and `with`, compare with `eq`, `ne`, `lt`, `le`, `gt`, `ge`, `and`, `or`, `not` and `len`, and change a value with `upper`, `lower`, `trim` and `default`:
:::

```
{{if eq .Event "resolved"}}✅ {monitor} is back{{else}}🔥 {monitor} is down: {{default "no reason" .Reason}}{{end}}
From: {locations}
{url}
```

- **Nothing else is allowed**: no `range`, no other templates, no `printf`, `call` or other functions.
- **Lengths**: the title is one line of at most 300 characters and makes at most 250; the body is at most 4000 characters and makes at most 4000.
- **The link**: put `{url}` in the body where it should go; Beacon adds none of its own to a plain-text message. Links outside the text stay, such as Slack's button, PagerDuty's `client_url` and the signed webhook's `alert.url`.
- **A failing template**: the channel sends Beacon's own message, and the failure is logged.
