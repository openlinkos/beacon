# Notification channel types

How to add a channel is in [Monitor a service](../guide/monitoring.md#channels).

## Types {#channel-types}

| Type | What it needs |
| --- | --- |
| `webhook` | A URL and a signing secret: signed JSON like the [notification webhook](../integrations/notification-webhook.md)'s, at `version` 2, with `title`, `text` and the alert's `monitor`, `service`, `reason`, `seen` and `expected` ([Reasons of failure](monitors.md#reasons)) |
| `slack` | The incoming webhook URL; or, with actions from the chat on, a bot token, the channel's ID and an app-level token ([Act on alerts from the chat](../guide/monitoring.md#chat-actions)) |
| `discord`, `teams`, `google_chat`, `rocket_chat`, `flock`, `wecom` | The incoming webhook URL |
| `stackfield` | The URL of a room's Chat Message webhook |
| `bitrix24` | An inbound webhook's URL with the `im` scope, such as `https://example.bitrix24.com/rest/1/abc123/`, and the chat: `chat` and a group chat's number, such as `chat42`, or a user's number for a personal chat |
| `mattermost` | The incoming webhook URL, and a channel and a username to post as when you want others than the webhook's (the username only when the server lets integrations override it) |
| `zulip` | The Zulip site, a bot's email address and API key, and either a channel and a topic (each monitor's own topic when none is given) or the recipients of a direct message: users' email addresses, comma-separated |
| `webex` | A bot's access token and the id of a space the bot is in |
| `feishu`, `dingtalk` | The group bot's webhook URL, and its signing secret when set. A Lark custom bot's webhook (`open.larksuite.com`) works as `feishu` |
| `kook` | A bot token and the id of a text channel the bot may post in |
| `telegram` | A bot token and a chat id; with actions from the chat on, its messages carry buttons ([Act on alerts from the chat](../guide/monitoring.md#chat-actions)) |
| `email` | An SMTP host, port, security (`starttls`, `tls` or `none`), username, password, sender and recipients |
| `mailgun` | An API key (or the domain's sending key), the sending domain, a sender, the recipients (comma-separated) and the region (`us` or `eu`) |
| `sendgrid` | An API key, a verified sender, the recipients and the region (`us`, or `eu` for a subuser in the European region) |
| `resend` | An API key, a sender on a verified domain and up to 50 recipients |
| `brevo` | An API key, a verified sender and the recipients |
| `serverchan` | A ServerChan Turbo SendKey (`SCT…`); ServerChan³ keys (`sctp…`) are refused |
| `pushplus` | A PushPlus token |
| `pushdeer` | A push key, and the server when you run your own (`https://api2.pushdeer.com` by default) |
| `pushover` | A user key, an application token and a priority |
| `pushbullet` | An access token; the push goes to all your devices |
| `pushsafer` | A private or alias key, and the device: a device id, a device group id (`gs…`), or `a` for all your devices (the default) |
| `bark` | The device URL |
| `ntfy` | A server (`https://ntfy.sh` by default), a topic, a token when needed and a priority |
| `gotify` | A server, an application token and a priority |
| `gorush` | A [gorush](https://github.com/appleboy/gorush) server, the device tokens (comma-separated), the platform (`ios` or `android`) and, for iOS, the app's bundle id when your server needs it |
| `techulus_push` | An account or team API key, and a channel when you want another than the feed |
| `apprise_api` | An [Apprise API](https://github.com/caronc/apprise-api) server, and either the key of a configuration saved there or Apprise URLs; tags to choose among the configuration's URLs, and a user and password when the server asks for them |
| `home_assistant` | The Home Assistant server, a long-lived access token and the notify action, such as `mobile_app_my_phone` |
| `matrix` | A homeserver, a room id and an access token |
| `signal` | A [signal-cli-rest-api](https://github.com/bbernhard/signal-cli-rest-api) server, the number it sends from and the recipients: phone numbers or group ids, comma-separated |
| `threema` | A Threema Gateway ID in basic mode (`*…`), its API secret and the recipient's Threema ID |
| `line` | A LINE Messaging API channel access token and the user, group or room id to push to |
| `onebot` | A [OneBot v11](https://github.com/botuniverse/onebot-11) server's HTTP address, its access token when it has one, and a QQ user's or group's number (`message_type` `private` or `group`) |
| `whapi` | A [Whapi.Cloud](https://whapi.cloud) channel's API token and the recipient: a phone number without `+`, or a chat id ending in `@s.whatsapp.net` or `@g.us` |
| `waha` | A [WAHA](https://waha.devlike.pro) server, its API key, the session (`default` by default) and a chat id, such as `15551234567@c.us`, or a group's ending in `@g.us` |
| `pagerduty` | The integration key of an Events API v2 integration, and the region (`us` or `eu`) |
| `opsgenie` | The key of an API integration, and the region (`us` or `eu`) |
| `splunk_oncall` | The REST endpoint URL, with the routing key at its end |
| `grafana_oncall` | The URL of a Formatted Webhook integration in Grafana OnCall or Grafana IRM |
| `goalert` | The URL of a Generic API integration key, with its token |
| `pagertree` | The URL of a Webhook integration |
| `signl4` | The team's webhook URL, with the team secret at its end |
| `squadcast` | The webhook URL of an Incident Webhook alert source |
| `alerta` | The API's address, such as `https://alerta.example.com/api`, an API key and the environment (`Production` by default) |
| `keep` | Keep's API (`https://api.keephq.dev` by default, or your own Keep backend) and an API key with the `write:alert` scope |
| `twilio` | An account SID, an auth token, the Twilio number to send from and the number to send to: a text message |
| `sevenio` | A seven.io API key, the recipients (comma-separated) and a sender name or number when you want another than the account's |
| `46elks` | The API username and password, a sender (a name of 3 to 11 letters and digits, or a number) and the number to send to |
| `octopush` | The account's email address and API key, the recipients, a sender name where the operator allows one, and the type (`sms_premium` or `sms_low_cost`) |
| `smsc` | The SMSC login and password, the recipients, a registered sender name if you want one, and the site (`https://smsc.ru` by default, or your country's, such as `https://smsc.kz`) |
| `smseagle` | An [SMSEagle](https://www.smseagle.eu) device's address, an API access token allowed to send SMS (API v2) and the recipients |

- **Email services** send the title as the subject and the message, with its link, as plain text, from the sender to every recipient.
- **SMS gateways** send the title, the message and the link as one text message. Give phone numbers in international format, such as `+15551234567`.

## Incident tools {#incident-tools}

Firing opens an incident with the key `beacon-<alert>-<episode>`. An added alert, a rise in severity and the end of a silence or of an acknowledgement each open another, with `-2`, `-3` and so on after the key, so that the tool calls people again when somebody has acknowledged the first. Recovery closes them all. The alert's next episode has keys of its own:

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

- **Reminders** go to the newest incident, and call nobody who has acknowledged it. PagerTree, SIGNL4 and Squadcast get none while theirs is open. The notification record says so.
- **Alerta** gets a rise in severity on the alert it has, which opens it again when it was acknowledged. It gets a new alert when it was told of that severity before.
- **How many**: a group's added alerts and rises in severity are told at most once every `routing.group_interval`.
- **Grouping in the tool**, such as PagerDuty's Alert Grouping, can still join these incidents into one, and the tool may then call nobody again. Turn it off for Beacon's service.
- **Severity**: critical is PagerDuty's, Alerta's and Keep's `critical` and Opsgenie's and Squadcast's `P1`; a warning is `warning` and `P3`.
- **Tests**: **Send a test** opens an incident that you close in the tool: PagerDuty's and Keep's at severity `info`, Opsgenie's and Squadcast's at `P5`, Alerta's at `informational`. In Splunk On-Call it is an `INFO` message on the timeline, which opens nothing.

## Message templates {#message-templates}

To word a channel's messages yourself, fill in a **Title** and a **Message body** under **Message templates** in its form (`title_template` and `body_template` through the API). They are used for every message about an alert; left empty, the channel sends Beacon's own message. A template with an error cannot be saved.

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
