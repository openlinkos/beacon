# System settings

Every runtime setting and secret key stored in Beacon's database. Beacon uses no local `config.yaml` file: `beacon serve` opens its database (`-data-dir`, default `/var/lib/beacon`), generates or loads `<data-dir>/master.key`, and reads all operational settings and AES-256-GCM encrypted secrets from the database.

Settings are edited live in the console's **Settings** page (`/workspace/settings`), one section at a time with `GET` and `PATCH /api/v1/settings/{section}`, or all at once with `GET` and `PUT /api/v1/settings` ([Configuration](../self-hosting/configuration.md)). Both need an owner, or a standalone credential with `accounts:write` and `config:write`; a delegated agent cannot read or change them. An update validates all fields, commits an audit entry, is echoed to the alert chat and hot-reloads the running service without a restart. With `if_version`, an update made after someone else's is refused with `409 settings.conflict`.

| Section | In the console | Keys | Secrets |
| --- | --- | --- | --- |
| `general` | **Settings › General** | `public_url`, `trusted_proxies`, `language`, `timezone`, `branding`, `links`, `pages`, `oauth` | — |
| `security` | **Settings › Security** | `security` | — |
| `ssh` | **Settings › SSH channel** | `ssh` | `s3_access_key_id`, `s3_secret_access_key` |
| `storage` | **Settings › Storage** | `storage`, `victoriametrics`, `gateway` | `victoriametrics_password` |
| `probe` | **Settings › Checks from Beacon** | `builtin_probe` | — |
| `alerting` | **Settings › Alerting** | `routing`, `escalation`, `ack_ttl`, `feishu`, `pushover`, `bark`, `healthchecks`, `agents`, `changes`, `notification_webhook`, `slack` | The Feishu, Pushover, Bark, healthchecks.io, notification webhook and Slack secrets, and the hooks' `agent_secrets` |
| `vault` | **Vault › Tools**, under **Vault settings** (owners) | `credentials` | `hibp_api_key` |
| `email` | **Settings › Email** | `email` | `email_password` |

A section's form in the console shows the keys most deployments change; the sections below say which. Any other key of the section is set with its `PATCH`, a [JSON merge patch](https://www.rfc-editor.org/rfc/rfc7386) of the section's keys:

```bash
curl -X PATCH https://status.example.com/api/v1/settings/alerting \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
  -d '{"if_version": 42, "settings": {"feishu": {"monthly_budget": 20000}}}'
```

`GET /api/v1/settings/{section}` returns the `version` to pass as `if_version`. A key or secret of another section is refused with `400 settings.not_in_section`. One secret belongs to no section: the rule engine's token (`beacon config rules-token`, or `POST /api/v1/settings/rules-token`). The hooks' secrets (`agent_secrets`) are in the `alerting` section ([Agent hooks](#agent-hooks)).

Two rules hold the settings contract together:

- **No unknown keys.** `PUT /api/v1/settings` refuses an unknown field with `400 bad_input`, and a section's `PATCH` refuses a key of another section with `400 settings.not_in_section`. An invalid value, such as a duration or a regular expression that does not parse, is refused with `422 settings.invalid`. Nothing changes.
- **Secrets stay write-only.** Secret fields live in the `secrets` update object (never in `settings`), are encrypted at rest under `master.key`, and are never returned by `GET /api/v1/settings` or a section (`configured_secrets` reports booleans only). Passing `""` clears a secret; omitting a field leaves the stored secret unchanged.

Durations are written as Go writes them: `30s`, `5m`, `4h`, `720h`. The console's **Settings** shows one of a day or more in days (`4320h` as `180d`, `36h` as `1d12h`) and takes days too (`180d`, `1d12h`), which it sends in hours.

## The service

Process listeners and database driver are startup flags on `beacon serve` (`-data-dir`, `-listen`, `-gateway-listen`, `-ssh-listen`, `-storage`, `-postgres-dsn-file`, `-ha`, `-ha-name`, `-ha-id`; see [Command line](cli.md)). On the very first start of an empty database, optional `BEACON_*` seed environment variables (`BEACON_PUBLIC_URL`, `BEACON_SSH_PUBLIC_ADDRESS`, `BEACON_VM_URL`, `BEACON_TRUSTED_PROXIES`, `BEACON_LANGUAGE`, `BEACON_TIMEZONE`, `BEACON_BUILTIN_PROBE`: `off` where probes of the deployment's own run beside the centre, as the reference and try deployments' do) populate initial values. Where `BEACON_LANGUAGE` and `BEACON_TIMEZONE` are not given, the first owner's browser gives them, when they set Beacon up with the one-time link; Beacon's own defaults stand where it gives neither, or someone changed them first.

**Settings › General** (section `general`) shows `public_url`, `trusted_proxies`, `language` and `timezone`. **Settings › Storage** (section `storage`) shows the two retentions; `storage.audit.checkpoint_interval` is set with `PATCH /api/v1/settings/storage`.

| Key | Type | Default | What it is |
| --- | --- | --- | --- |
| `public_url` | URL | — | Beacon's external address behind the proxy: the links it hands out (the console, one-time links) and the issuer MCP clients sign in with. Agents' hooks need it |
| `trusted_proxies` | list of addresses or CIDR ranges | — | The reverse proxy in front, as the service sees it, so the API knows real client addresses |
| `language` | `zh` or `en` | the first owner's browser's, else `zh` | Default language of cards, chat messages and the console |
| `timezone` | time zone | the first owner's browser's, else `Asia/Shanghai` | Times on cards; the days of the status pages' history begin at midnight here |
| `storage.audit.checkpoint_interval` | duration | `24h` | How often the audit log's hash chain gets a signed checkpoint |
| `storage.audit.retention` | duration | `8760h` | How long audit entries are kept (365 days); the chain stays verifiable after pruning |
| `storage.incident_retention` | duration | `4320h` | How long private incident outcomes are kept from resolution (180 days). The full resolved alert group stays for up to seven days |

## Rules and routing

The rule engine's token belongs to no section, and routing is in the `alerting` section, which the console's form does not show: set it with `PATCH /api/v1/settings/alerting`.

| Secret key | Type | Default | What it is |
| --- | --- | --- | --- |
| `secrets.rules_token` | secret | auto-generated | The bearer token the rule engine (`vmalert` or Prometheus) authenticates with when posting alerts to `/api/v2/alerts`. Read with `beacon config rules-token` or rotate with `POST /api/v1/settings/rules-token`. At least 24 characters |

Routing is what Alertmanager's `route` and `inhibit_rules` did. Label values in `match`, `source` and `target` are regular expressions over the whole value. Alerts from an `alerts:send` token carry `sender`, the token's name, and are grouped apart from the rule engine's, as if every `group_by` listed `sender`. A source alert inhibits only when it is the rule engine's, or comes from the same sender as the target.

| Key | Type | Default | What it is |
| --- | --- | --- | --- |
| `routing.group_by` | list of label names | `[alertname, service]` | The labels an alert group shares |
| `routing.group_wait` | duration | `30s` | After a group's first alert, wait for more before the card |
| `routing.group_interval` | duration | `2m` | Then update the card at most this often |
| `routing.resolve_timeout` | duration | `5m` | An alert the rule engine stops sending resolves after this |
| `routing.routes.match` | map of label to regular expression | — | The first matching route supplies any grouping and initial wait overrides |
| `routing.routes.group_by` | list of label names | — | That route's own grouping, one card for many services |
| `routing.routes.group_wait` | duration | `routing.group_wait` | Initial wait for matching alerts. Use `0s` to send at the next router tick. A wait-only route keeps the group key. The shortest wait among firing, unmuted members applies |
| `routing.inhibit.source` | map of label to regular expression | — | While a source alert fires |
| `routing.inhibit.target` | map of label to regular expression | — | target alerts with the same `equal` labels are muted |
| `routing.inhibit.equal` | list of label names | — | The labels whose values must match |

## The gateway

The machines' door ([REST API](api.md#the-gateway)):

- probes and hosts write with tokens from `beacon enroll`, and fetch what to check;
- jobs push heartbeats;
- the rule engine posts alerts, and deployments and Flux post change events;
- `metrics:read` tokens read.

These keys are in the `storage` section. **Settings › Storage** shows VictoriaMetrics' address, username and password; `gateway.exercise_target` is set with `PATCH /api/v1/settings/storage`.

| Key | Type | Default | What it is |
| --- | --- | --- | --- |
| `gateway.exercise_target` | HTTPS URL | empty | Collect verified responses from the built-in `/drill/healthz` target at `public_url`, when that exact target is assigned to a location. The centre and probe must both support the observation protocol. `beacon drill status` lists the locations whose deliberate responses were verified |
| `victoriametrics.url` | URL | `http://127.0.0.1:8428` | Where the probes' results are: the gateway writes there, and cards show each location's result from it. No credentials in the URL |
| `victoriametrics.username`, `secrets.victoriametrics_password` | text, secret | none | Basic auth sent with every VictoriaMetrics query and gateway write/read when VictoriaMetrics runs with HTTP authentication |

## Beacon's own probe location

Beacon checks the monitors from its own server as a probe location of its own, `beacon`, with the probe's own code run in its process ([Probe locations](../self-hosting/probes.md#beacons-own-location)). It needs the gateway (`-gateway-listen`). The location is in the catalogue while this is on, though not stored, exported or imported with the files, and it takes no token. **Settings › Checks from Beacon** (section `probe`) shows every key below.

| Key | Type | Default | What it is |
| --- | --- | --- | --- |
| `builtin_probe.enabled` | boolean | `true` on a new install, unless `BEACON_BUILTIN_PROBE=off` seeded it; `false` on one from before it | Whether Beacon checks from itself. Turn it off where a probe already runs on the centre's host as a location of its own. Turning it off is refused while a monitor names the location `beacon`, and turning it on while a stored location has that id |
| `builtin_probe.name` | text | `Beacon` | The location's public name, as status pages and cards show it: a place and a network, never a vendor. One line of at most 80 characters |
| `builtin_probe.region` | `overseas` or `mainland` | `overseas` | The location's region: `mainland` where the centre is in mainland China |

## The SSH channel

Beacon automatically generates and encrypts distinct Ed25519 host and certificate authority keys in its database on first start ([Give agents a machine](../guide/machines.md)); pass `-ssh-listen off` to `beacon serve` to disable the listener. **Settings › SSH channel** (section `ssh`) shows every key below.

| Key | Type | Default | What it is |
| --- | --- | --- | --- |
| `ssh.public_address` | host:port | — | Where people and agents connect from outside, for the ssh configuration Beacon hands out |
| `ssh.source_addresses` | list of CIDR ranges | — | When set, the certificates work only from these addresses (and loopback, for a machine behind NAT). A machine behind a gateway sees Beacon's connections come from the gateway, at an address in its own network, so its certificates carry no source addresses; the gateway's own certificates do |
| `ssh.keep` | duration | `4320h` (180 days) | How long sessions and their recordings are kept. At least `24h` |
| `ssh.connectivity_check` | string | `5m` | How often Beacon checks every machine's SSH on its own, as **Check SSH** does: `5m`, `15m`, `1h`, or `off` (only when someone checks). Each check is a certificate sign-in in the machine's sshd log |
| `ssh.connectivity_accounts` | `default` or `all` | `default` | As which accounts those checks sign in: each machine's default account, or each of its accounts, one after another (a sign-in for each in the machine's sshd log at every check). Each account keeps its last outcome and its history |
| `ssh.recordings` | `dir` or `s3` | `dir` | Where sessions are recorded: the recordings directory under `data_dir`, or an S3-compatible bucket (`ssh.recordings_s3` names it) |
| `ssh.recordings_s3.endpoint` | URL | — | The bucket's address, such as `https://s3.example.com`, or `http://10.0.0.5:9000` for MinIO on a private network. Addresses are path-style |
| `ssh.recordings_s3.region` | string | `us-east-1` | The region the bucket signs with |
| `ssh.recordings_s3.bucket` | string | — | The bucket's name |
| `secrets.s3_access_key_id`, `secrets.s3_secret_access_key` | secret | required with `s3` | Access key ID and secret access key for `ssh.recordings: s3` |

## Links, pages and branding

In the `general` section. **Settings › General** shows `pages.link_ttl` and `branding`; `links` and `oauth` are set with `PATCH /api/v1/settings/general`.

| Key | Type | Default | What it is |
| --- | --- | --- | --- |
| `links.grafana_service` | URL template | — | The dashboard an alert's card links to; `{service}` is filled in, and the `dashboard` annotation of the rule engine's alert wins |
| `links.runbook` | URL template | — | The runbook; `{alertname}` is filled in, and the `runbook` annotation of the rule engine's alert wins |
| `pages.link_ttl` | duration | `720h` (30 days) | How long the signed links to the console's pages (an alert's timeline, a session's replay) are valid. Between `1h` and 366 days |
| `branding.title` | string | `Beacon` | The deployment's name on the page at `/` when there is no status page. One line, at most 80 characters |
| `branding.powered_by` | bool | `true` | `false` leaves "Powered by Beacon, open source" out of the public pages' footer |
| `oauth.client_id_documents` | bool | `true` | Take MCP clients by the metadata document their `client_id` names (Claude Code's and Codex's do), which Beacon fetches from the internet. `false` when Beacon cannot reach the internet: clients then register themselves |

## Signing in {#signing-in}

How people sign in to the console ([Two-factor sign-in](../guide/people.md#two-factor-sign-in)). A new password has at least 10 characters, is not the username and is not one of the commonest; there are no settings for it. **Settings › Security** (section `security`) shows every key below.

| Key | Type | Default | What it is |
| --- | --- | --- | --- |
| `security.require_two_factor` | bool | `false` | Every person signs in with a second factor too: an authenticator app, a passkey or security key, or email codes. Someone without one sets up an authenticator app at their next sign-in, before the console opens; nobody can remove their last second factor while this holds. Sessions already open run to their end |
| `security.session_lifetime` | duration | `12h` | How long a sign-in to the console lasts. Between `1h` and 30 days (`720h`) |
| `security.recent_sign_in` | duration | `10m` | How long a sign-in, or entering the password again, counts as recent for sensitive actions such as revealing a secret or exporting. Between `1m` and `12h` |

## Email {#email}

Beacon's own email ([Email](../guide/people.md#email)): the invitations and password reset links an owner chooses to send, the links that confirm people's addresses, and security notices. **Settings › Email** (section `email`) shows every key below, and **Send a test email** sends one at once to your own address. Without `email.host` Beacon sends no email, and everything else works as before.

| Key | Type | Default | What it is |
| --- | --- | --- | --- |
| `email.host` | host name or address | — | The mail server, such as `smtp.example.com`, without a port. Needs `email.from`, and `public_url`, where the links Beacon sends point |
| `email.port` | integer | `587` | Its port: 587 for STARTTLS, 465 for TLS |
| `email.security` | `starttls`, `tls` or `none` | `starttls` | How the connection is protected: STARTTLS, refused when the server does not offer it; TLS from the first byte; or none, for a relay on the same host or network |
| `email.username`, `secrets.email_password` | string, secret | — | The sign-in to the mail server (SMTP `AUTH PLAIN`), which is sent only over TLS or to the local host |
| `email.from` | address | — | The address the email comes from, such as `beacon@example.com`, without a name |
| `email.from_name` | string | `branding.title` | The name it comes from |

Messages wait in a small queue in the database, at most 500, sealed with the master key, because the links in them are one-time codes. One the server does not take is tried again after a minute, then after growing pauses up to an hour, and given up after a day (audited as `mail_give_up`). **Settings › Email** shows how many wait and the last failure, which names the step that failed (connecting, STARTTLS, signing in, the sender, a recipient, the message) and never what the server answered. The log says the same, without addresses.

## Vault {#vault}

The [vault](../guide/vault.md) is always on in single-centre deployments, encrypted under `<data-dir>/master.key`. Owners set the keys below in **Vault › Tools**, under **Vault settings** (section `vault`).

| Key | Type | Default | Description |
| --- | --- | --- | --- |
| `credentials.allowed_hosts` | list of strings | — | The exact host names an API credential's requests may go to (with the port when the endpoint writes it). Empty: any public host, never a loopback, private or link-local address |
| `credentials.exposed_password_check` | bool | `false` | Let the vault's reports ask the Have I Been Pwned range API whether passwords appear in known breaches. Only five hexadecimal digits of each password's SHA-1 leave Beacon. Off: Beacon calls nothing outside |
| `credentials.admins` | list of strings | `[]` | The vault's admins besides the owners, as Bitwarden's Admin role: usernames, or `group:NAME`. They manage every collection and export the organisation; the vault's settings stay the owners' ([Personal vault and collections](../guide/vault.md#sharing)) |
| `credentials.two_factor_directory_check` | bool | `false` | Let the vault's reports read [2fa.directory](https://2fa.directory)'s list of sites that offer two-step login with an authenticator app, to find logins without it. The whole list is fetched at most once a day; nothing of the vault leaves Beacon |
| `credentials.attachment_max_mib` | integer | `0` (100) | The most one file attached to a vault item may hold, in MiB: 1 to 4096 |
| `credentials.attachment_vault_max_mib` | integer | `0` | The most the attachments of a vault may hold together, in MiB: each person's own vault with the files of their Sends, and the shared collections together. `0`: no limit beyond the disk |
| `credentials.send_file_max_mib` | integer | `0` (100) | The largest file a Send may share, in MiB: 1 to 4096 |

## Feishu

The self-built app (cards, button callbacks, buzz) and the group's custom bot ([Set up the Feishu app](../integrations/feishu.md)). In the `alerting` section: **Settings › Alerting** shows the domain, the alert chat ID, the app's ID and secret, the people on call (`feishu.on_call`), and the group bot's webhook URL and signing secret. `feishu.callback`, `feishu.monthly_budget`, `feishu.webhook_keyword` and the callback's verification token and encrypt key are set with `PATCH /api/v1/settings/alerting`.

| Key | Type | Default | What it is |
| --- | --- | --- | --- |
| `secrets.feishu_app_id`, `secrets.feishu_app_secret` | secret | — | The app's ID and secret; goes with `feishu.chat_id` |
| `feishu.domain` | `feishu` or `lark` | `feishu` | open.feishu.cn or open.larksuite.com |
| `feishu.callback` | `websocket` or `http` | `websocket` | How the app's button callbacks arrive: Feishu's long connection, or POSTs to `/hooks/feishu` |
| `secrets.feishu_verification_token`, `secrets.feishu_encrypt_key` | secret | — | Verification token and encrypt key; both required when `feishu.callback` is `http` |
| `feishu.chat_id` | string | required with the app | The group the alert cards go to |
| `feishu.on_call` | list | required with the app | The people on call: the only people who may act on alerts from the chat, on cards and on the buttons of Telegram and Slack channels whose actions from the chat are on ([Act on alerts from the chat](../guide/monitoring.md#chat-actions)), and the ones the app buzzes on escalation. Each has a name and at least one of the three ids below; with the app, at least one person has an open id |
| `feishu.on_call.open_id` | string | — | A person's `ou_…` id in the Feishu app |
| `feishu.on_call.telegram_id` | string | — | Their Telegram user id, a number |
| `feishu.on_call.slack_id` | string | — | Their Slack member id (`U…` or `W…`) |
| `feishu.on_call.name` | string | — | Their name, shown on the cards |
| `feishu.monthly_budget` | int | `10000` | The app's API calls per month, Feishu's free-plan limit. At least 100 |
| `secrets.feishu_webhook_url`, `secrets.feishu_webhook_secret` | secret | — | The group's custom bot webhook URL and optional signing secret |
| `feishu.webhook_keyword` | string | `Beacon` | The keyword, when the bot's security setting is one |

## Notification webhook

Send firing and recovery notifications to [a receiver you run](../integrations/notification-webhook.md). Set both secrets to enable the channel. A notification channel of type `webhook` with the same address and secret was made from these on the first start of the release with channels; it stays quiet while these are set, and takes over once they are cleared, with **Clear the older setting** on the channel in **Notification channels** ([Notification channels](../guide/monitoring.md#channels)). These secrets are in the `alerting` section, which the console's form does not show: a new receiver is a notification channel.

| Key | Type | Default | What it is |
| --- | --- | --- | --- |
| `secrets.notification_webhook_url` | secret | — | The absolute HTTP or HTTPS receiver URL, without userinfo or a fragment |
| `secrets.notification_webhook_secret` | secret | — | The shared secret used to sign each request |

## Slack

A notification channel of type `slack` was made from this setting in the same way, and stays quiet while it is set. The secret is in the `alerting` section, which the console's form does not show: a new Slack destination is a notification channel. Buttons the people on call press in Slack, with the bot token and the app-level token they need, are a channel's too, as are Telegram's: its setting `actions` and its secrets `bot_token` and `app_token` ([Act on alerts from the chat](../guide/monitoring.md#chat-actions)).

| Key | Type | Default | What it is |
| --- | --- | --- | --- |
| `secrets.slack_webhook_url` | secret | — | The Slack app's [incoming webhook URL](../integrations/slack.md) |

## Pushover, Bark and healthchecks.io

In the `alerting` section. **Settings › Alerting** shows every key below except `pushover.api`, which is set with `PATCH /api/v1/settings/alerting`.

| Key | Type | Default | What it is |
| --- | --- | --- | --- |
| `secrets.pushover_user_key`, `secrets.pushover_token` | secret | — | Pushover recipient user key and application token |
| `pushover.retry` | duration | `60s` | Emergency alerts repeat this often until acknowledged. At least `30s` |
| `pushover.expire` | duration | `3h` | And stop repeating after this long. At most `3h` |
| `pushover.api` | URL | `https://api.pushover.net` | Pushover's API, for a proxy or a test |
| `secrets.bark_url` | secret | — | An iOS push with a ringing critical level: `https://api.day.app/<key>`, or a self-hosted server |
| `secrets.healthchecks_bridge_url` | secret | — | Pinged every minute when the rules pipeline and any configured Feishu app pass their health checks, `/fail` otherwise. Verify actual receipt separately |

When a responder acknowledges or silences an incident in Beacon, or when the incident resolves, Beacon asks Pushover to stop repeating the specific [emergency receipt](https://pushover.net/api/receipts#cancel). Beacon saves the request and retries a failed submission after one minute on the original route, up to the emergency's original expiry. An older receipt with a verified route but no recorded expiry uses the provider's three-hour maximum. An older receipt with an unverified route is shown as unconfirmed. Acknowledging on the phone stops that receipt's retries through Pushover directly.

## Escalation and acknowledgements

How alerts of each severity reach people. A zero duration turns off that scheduled step. In the `alerting` section: **Settings › Alerting** shows `ack_ttl` and `escalation.critical` (the channel `app`, `webhook` or `none`, and the buzz, Pushover and Bark delays). The other severities, and the channels `notification_webhook` and `slack`, are set with `PATCH /api/v1/settings/alerting`.

When `escalation` is omitted, Beacon picks the first available channel in this order.

1. Feishu app.
2. Feishu group bot.
3. Notification webhook.
4. Slack.
5. `none`. The console, API and MCP show the alert.

Without the section, critical alerts buzz after 10 minutes with the app, and escalate to Pushover after 15 minutes when it is configured. With only Pushover configured, Beacon sends the initial critical alert there immediately. Info alerts go to the group bot when there is one beside the app.

With `channel: none`, only separately configured phone escalation can send a notification. The **Overview** warns when alerts may not reach people, and an alert's timeline records whether each notification was accepted or failed. Confirm receipt on the destination device during a drill.

With `public_url` set, phone pushes, group bot, Slack and notification webhook messages link to the same incident through the console sign-in. A failed initial Pushover submission is eligible for retry after one minute when Pushover is the only automatic route. If Feishu chat delivery fails, Beacon retries after a minute while the incident is firing and awaits a person. Scheduled phone escalation keeps its original deadline.

Use the notification providers' final endpoint URLs. Beacon treats a redirect as a failed submission. A Feishu group bot must return a successful `code` or legacy `StatusCode`. A Bark push requires a JSON result with `code: 200`. These responses confirm provider acceptance.

| Key | Default | What it is |
| --- | --- | --- |
| `escalation.critical.channel` | the best channel configured | `app` (Feishu card), `webhook` (Feishu group bot), `notification_webhook` (signed notifications), `slack` or `none` (no notification when the alert first fires) |
| `escalation.critical.buzz` | `10m` with the app, off without it | Buzz the on-call people after this |
| `escalation.critical.pushover` | `15m` with Pushover, off without it | An emergency push to phones after this |
| `escalation.critical.bark` | off | A Bark push after this |
| `escalation.warning.channel` | the best channel configured | As `escalation.critical.channel` |
| `escalation.warning.buzz` | off | As `escalation.critical.buzz` |
| `escalation.warning.pushover` | off | As `escalation.critical.pushover` |
| `escalation.warning.bark` | off | As `escalation.critical.bark` |
| `escalation.info.channel` | the best channel configured, with the group bot preferred when both Feishu channels are set | As `escalation.critical.channel` |
| `escalation.info.buzz` | off | As `escalation.critical.buzz` |
| `escalation.info.pushover` | off | As `escalation.critical.pushover` |
| `escalation.info.bark` | off | As `escalation.critical.bark` |
| `ack_ttl` | `4h` | An acknowledgement lapses after this, and escalation starts again. At least `10m` |

## Agent hooks

Hooks that wake agents when a new alert group is first notified, telling them where the evidence is ([Agents woken by a webhook](../integrations/webhooks.md)). Beacon calls no model: what to do is the agent's call. Each entry of the list is `kind: webhook` (a signed JSON POST) or `kind: github` (a workflow dispatch).

**Settings › Alerting** lists the hooks under **Agent hooks**. **Add hook** opens a form with the fields below. The signing secret, or a GitHub hook's token, can be set or replaced but never read back. **Generate** fills in 43 random characters and shows them once, for the receiver's secret file. Each hook saves on its own and takes effect at once. **Send a test** on a saved hook makes one call about no alert ([Try a hook](#try-a-hook)). Validation errors appear beside the field they concern.

Through the API, the list is `agents` in the `alerting` section, and the hooks' secrets are `secrets.agent_secrets` in the same `PATCH`. A hook is saved together with its secret, because a webhook without a secret or headers, or a GitHub hook without a token, is refused. `agents` is a list, which a merge patch replaces as a whole, so read the section, add the hook and send the whole list back with the version you read:

```bash
curl -sS https://status.example.com/api/v1/settings/alerting -H "Authorization: Bearer $BEACON_TOKEN" |
  jq --arg secret "$HOOK_SECRET" '{if_version: .version,
      settings: {agents: ((.settings.agents // []) + [{name: "oncall", kind: "webhook", url: "https://agent.example.com/beacon"}])},
      secrets: {agent_secrets: {oncall: {secret: $secret}}}}' |
  curl -sS -X PATCH https://status.example.com/api/v1/settings/alerting -H "Authorization: Bearer $BEACON_TOKEN" \
    -H 'Content-Type: application/json' -d @-
```

`agent_secrets` is merged hook by hook: a hook it leaves out keeps its secret, a field left out keeps its value, and `""` clears one. A secret for a hook that `agents` does not list is refused (`422 settings.invalid`). `PUT /api/v1/settings` takes `agent_secrets` in the same way.

Hooks need `public_url`. A hook removed from `agents` loses its secrets. `configured_agent_secrets` in the section, and `configured_secrets.agent_secrets` in the whole settings, say which hooks have a secret or headers.

| Key | Kind | What it is |
| --- | --- | --- |
| `agents.name` | both | The hook's name: lower case letters, digits, dots, dashes and underscores |
| `agents.kind` | both | `webhook` or `github` |
| `agents.severities` | both | The severities that wake it. Default `[critical]` |
| `agents.service` | both | A regular expression over the whole `service` label; empty matches any service |
| `agents.resolved` | both | Also call when the group resolves |
| `agents.resolved_after` | both | How long the resolved call waits, so the agent's earlier run can leave its closing note first. Default `1m`, at most `5m`; `0` sends it at once |
| `agents.reporter` | both | Optional principal bound to new deliveries for execution reports, `token:NAME` or `agent:NAME`. The credential needs `alerts:report` |
| `agents.url` | webhook | Where the JSON payload is POSTed |
| `secrets.agent_secrets.<name>.secret` | both | For `webhook`, the HMAC-SHA256 signing secret sent as `X-Beacon-Signature` (at least 24 characters); for `github`, a token that may dispatch the workflow |
| `secrets.agent_secrets.<name>.headers` | webhook | Optional `Name: value` lines sent with every call; with custom headers, `secret` is optional |
| `agents.repository` | github | The repository, `owner/name` |
| `agents.workflow` | github | The workflow's file name (such as `oncall.yml`) or id |
| `agents.ref` | github | Default `main` |
| `agents.api` | github | Default `https://api.github.com`; GitHub Enterprise sets its own |

The console's form sets every key above except `headers` and `api`, which only the API sets; saving the form keeps them.

### Try a hook {#try-a-hook}

**Send a test** in a saved hook's form, or `POST /api/v1/agent-hooks/{name}/test` as an owner, makes one call at once and answers how it went (`ok`, the receiver's HTTP `status`, `error`). It is not retried, and the audit log records it as `agent_hook_test`.

- A webhook gets a signed POST whose `event` is `test` (`X-Beacon-Event: test`), with `alert.id` `test` and no alert behind it. A receiver answers it with a 2xx status and wakes nobody. `beacon-oncall` answers `200 test received` and runs nothing. An older `beacon-oncall` answers `400 unknown event`, which it does only after the signature has passed. `401` means the secrets differ.
- A GitHub hook's token reads the workflow (`GET /repos/{owner}/{name}/actions/workflows/{workflow}`) and starts no run.

For the first drill, [`beacon-oncall check -hook NAME`](../self-hosting/install.md#prepare-a-first-wake-on-the-centre) checks the same hook from the receiver's side.

## Change events

In the `alerting` section, set with `PATCH /api/v1/settings/alerting`.

| Key | Type | Default | What it is |
| --- | --- | --- | --- |
| `changes.keep` | duration | `720h` (30 days) | How long the change events (deployments, Flux reconciliations) that senders post to the gateway are kept. At least `24h` |
