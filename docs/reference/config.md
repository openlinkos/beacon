---
description: "Every setting of Beacon by the console page where it is changed: name, key, default, values."
pageClass: rf-page rf-fields-page
---

<script setup>
import "../.vitepress/reference/ref.css"
</script>

# System settings

An owner can change these settings, and so can their agent with the role [Owner](permissions.md#presets). A change takes effect immediately. Durations are written as `30s`, `5m`, `4h` or `720h`; the console takes days too (`30d`).

## System settings › General {#general}

| Setting | Default | Values | What it does |
| --- | --- | --- | --- |
| **Public address**<br>`public_url` |  | A URL | Where people open Beacon. Links and MCP sign-in use it |
| **Address for machines**<br>`gateway.public_url` | The public address | A URL | Where probe locations and scheduled jobs reach Beacon |
| **Trusted proxies**<br>`trusted_proxies` |  | Addresses, ranges, `docker` | Reverse proxies whose forwarded client address Beacon accepts. `docker` is the networks of Beacon's container |
| **Language**<br>`language` | The first owner's | `zh`, `en` | The language of cards, email and new accounts |
| **Time zone**<br>`timezone` | The first owner's | `Asia/Shanghai` | Times on cards, hours of channels, days of status pages |
| **Name**<br>`branding.title` | Beacon | Up to 80 characters | The name on the page at `/` when there is no status page |
| **Shared links last**<br>`pages.link_ttl` | `720h` | `1h`–366 days | How long a shared link to an alert or a session works |
| **Say "Powered by Beacon"**<br>`branding.powered_by` | `true` |  | The line at the foot of public pages |
| **Ping URL**<br>`secrets.healthchecks_bridge_url` |  | A URL | healthchecks.io: pinged every minute while alerts can be delivered, `/fail` otherwise |

## System settings › Security {#security}

| Setting | Default | Values | What it does |
| --- | --- | --- | --- |
| **A sign-in lasts**<br>`security.session_lifetime` | `12h` | `1h`–`720h` | How long a sign-in to the console lasts |
| **Recent sign-in for sensitive actions**<br>`security.recent_sign_in` | `10m` | `1m`–`12h` | How long after a sign-in no password is asked for changes to passkeys, email, clients, kubectl and agents' tokens and SSH keys |
| **Require two-factor sign-in of everyone**<br>`security.require_two_factor` | `false` |  | Someone without a second step sets one up at the next sign-in |

## System settings › Storage {#storage}

| Setting | Default | Values | What it does |
| --- | --- | --- | --- |
| **Keep logs for**<br>`storage.audit.retention` | `8760h` | At least `24h` | Audit log and sign-ins |
| **Keep incident history for**<br>`storage.incident_retention` | `4320h` |  | Outcomes of alerts that ended |
| **Address**<br>`victoriametrics.url` | `http://127.0.0.1:8428` | A URL | VictoriaMetrics |
| **Username**<br>`victoriametrics.username` |  |  | The VictoriaMetrics username. Enter it together with the password |
| **Password**<br>`secrets.victoriametrics_password` |  |  | The VictoriaMetrics password |
| **Warn when its Watchdog stops**<br>`rule_engine.expected` | `false` |  | [vmalert](deployment.md#vmalert): turns itself on with its first Watchdog |

## System settings › Email {#email}

| Setting | Default | Values | What it does |
| --- | --- | --- | --- |
| **Server address**<br>`email.host` |  | A host, no port | The mail server. Empty: Beacon sends no email. Needs the public address |
| **Port**<br>`email.port` | `587` | 1–65535 | 587 for STARTTLS, 465 for TLS |
| **Connection**<br>`email.security` | `starttls` | `starttls`, `tls`, `none` | `none` is for a relay on the same host or network |
| **Username**<br>`email.username` |  | Up to 256 characters | Sent only over TLS, or to the same host |
| **Password**<br>`secrets.email_password` |  |  |  |
| **From address**<br>`email.from` |  | An address | Without a name, such as `beacon@example.com` |
| **From name**<br>`email.from_name` | The name in General | Up to 80 characters | The name people see |

A message the server refuses is sent again for a day, first after a minute, then at growing intervals. At most 500 messages wait in the queue. The page shows how many wait and why the last one failed.

## Bastion › SSH access {#the-ssh-channel}

| Setting | Default | Values | What it does |
| --- | --- | --- | --- |
| **Public address**<br>`ssh.public_address` |  | `host:port` | Where people and agents connect with SSH |
| **Addresses machines see**<br>`ssh.source_addresses` |  | Ranges | When set, Beacon's certificates work only from these addresses |
| **Interval**<br>`ssh.connectivity_check` | `5m` | `5m`, `15m`, `1h`, `off` | How often Beacon signs in to each machine to see that it can |
| **Accounts to check**<br>`ssh.connectivity_accounts` | `default` | `default`, `all` | As the default account, or as each |
| **Keep sessions for**<br>`ssh.keep` | `4320h` | At least `24h` | Sessions, recordings, command records, file transfers, job runs |
| **Recordings go to**<br>`ssh.recordings` | `dir` | `dir`, `s3` | The data directory, or S3-compatible storage |
| **S3 endpoint**<br>`ssh.recordings_s3.endpoint` |  | A URL | Such as `https://s3.example.com` |
| **S3 bucket**<br>`ssh.recordings_s3.bucket` |  |  |  |
| **S3 region**<br>`ssh.recordings_s3.region` | us-east-1 |  |  |
| **S3 access key ID**<br>`secrets.s3_access_key_id` |  |  |  |
| **S3 secret access key**<br>`secrets.s3_secret_access_key` |  |  |  |

A check opens a sign-in in the machine's log. With `off`, machines are checked only when someone clicks **Check SSH**.

## Monitoring › Notification rules {#escalation-and-acknowledgements}

| Setting | Default | Values | What it does |
| --- | --- | --- | --- |
| **Recipient**<br>`feishu.on_call.name` |  |  | The name on cards. Only recipients can act on alerts in the chat, so only an owner changes the recipients, or `beacon config recipients` on Beacon's host |
| **Feishu open ID**<br>`feishu.on_call.open_id` |  | `ou_…` | One recipient needs it for the Feishu app, and it is asked for once there is one |
| **Telegram user ID**<br>`feishu.on_call.telegram_id` |  | A number | Asked for once there is a Telegram channel |
| **Slack member ID**<br>`feishu.on_call.slack_id` |  | `U…`, `W…` | Asked for once there is a Slack channel |
| **Critical alerts go to**<br>`escalation.critical.channel` | The first one set up | `app`, `webhook`, `none` | The Feishu app, the group bot, or only the channels of the monitor |
| **Buzz recipients in Feishu after**<br>`escalation.critical.buzz` | `10m` with the app | `0s`: never | When nobody has acknowledged by then. The same for the two below |
| **Send to Pushover after**<br>`escalation.critical.pushover` | `15m` with Pushover | `0s`: never |  |
| **Send to Bark after**<br>`escalation.critical.bark` | Never | `0s`: never |  |
| **An acknowledgement holds for**<br>`ack_ttl` | `4h` | At least `10m` | Then, if the alert still fires, everything starts over. An agent's acknowledgement works like a person's. One made with a token from `beacon token create` does not pause notifications |

When Pushover is the only channel, critical alerts go there immediately.

## Monitoring › Notification channels {#notification-channels}

| Setting | Default | Values | What it does |
| --- | --- | --- | --- |
| **App ID**<br>`secrets.feishu_app_id` |  |  | [Feishu app](channels.md#feishu-app) |
| **App secret**<br>`secrets.feishu_app_secret` |  |  |  |
| **Feishu edition**<br>`feishu.domain` | `feishu` | `feishu`, `lark` |  |
| **Alert chat ID**<br>`feishu.chat_id` |  | `oc_…` | The group the cards go to. Empty sends them to each recipient directly |
| **Webhook URL**<br>`secrets.feishu_webhook_url` |  | A URL | Feishu group bot |
| **Signing secret**<br>`secrets.feishu_webhook_secret` |  |  |  |
| **User key**<br>`secrets.pushover_user_key` |  |  | Pushover |
| **Application token**<br>`secrets.pushover_token` |  |  |  |
| **Repeats every**<br>`pushover.retry` | `60s` | At least `30s` | How often an emergency push repeats |
| **Stops after**<br>`pushover.expire` | `3h` | At most `3h` |  |
| **Device URL**<br>`secrets.bark_url` |  | A URL | Bark, such as `https://api.day.app/KEY` |

## Monitoring › Self-healing {#agent-hooks}

| Setting | Default | Values | What it does |
| --- | --- | --- | --- |
| **Name**<br>`agents.name` |  | Up to 150 characters |  |
| **Severity**<br>`agents.severities` | `[critical]` | `critical`, `warning`, `info` | The alerts it acts on |
| **Services**<br>`agents.service` | Any | A regular expression | Matched against the whole `service` label |
| **Kind**<br>`agents.kind` |  | `job`, `webhook`, `github` | A job, an HTTP callback, a GitHub workflow |
| **Job**<br>`agents.job` |  |  | The saved job's ID |
| **Machines**<br>`agents.machines` | `job` | `job`, `alert` | The job's machines, or the alert's |
| **Also run for external alerts**<br>`agents.external` | `false` |  | Whoever has an `alerts:send` token, or may [raise alerts](metrics.md#raised-alerts), can then start the rule, whatever its kind |
| **URL**<br>`agents.url` |  | A URL | Takes the [signed request](webhooks.md#callback) |
| **Signing secret**<br>`secrets.agent_secrets.ID.secret` |  | At least 24 characters |  |
| **Headers**<br>`secrets.agent_secrets.ID.headers` |  | `Name: value` | One a line |
| **Repository**<br>`agents.repository` |  | `owner/name` |  |
| **Workflow**<br>`agents.workflow` |  | A file name or ID |  |
| **Branch**<br>`agents.ref` | `main` |  |  |
| **GitHub token**<br>`secrets.agent_secrets.ID.secret` |  |  | May start the workflow |
| **Also call it when the alert resolves**<br>`agents.resolved` | `false` |  |  |
| **Wait before the recovery call**<br>`agents.resolved_after` | `1m` | `0s`–`5m` |  |
| **Reporter**<br>`agents.reporter` |  | `token:NAME`, `agent:NAME` | Who may [report how the run went](webhooks.md#report-execution). Needs `alerts:report` |
| **Enabled**<br>`agents.enabled` | `true` |  |  |

A rule that runs a job is added and changed by whoever saved the job, or by their agent, with `machines:ssh`. **Send a test** calls the address once; a GitHub rule only checks its token.

## Monitoring › Probe locations › Checks from Beacon {#beacons-own-probe-location}

| Setting | Default | Values | What it does |
| --- | --- | --- | --- |
| **Check from Beacon’s own server**<br>`builtin_probe.enabled` | `true` |  | Off is refused while a monitor uses the location `beacon` |
| **Public name**<br>`builtin_probe.name` | `Beacon` | Up to 80 characters | Shown on status pages and cards |
| **Region**<br>`builtin_probe.region` | `overseas` | `overseas`, `mainland` | Outside or in mainland China |

## Vault › Settings {#vault}

| Setting | Default | Values | What it does |
| --- | --- | --- | --- |
| **Check passwords against known breaches (Have I Been Pwned)**<br>`credentials.exposed_password_check` | `false` |  | Sends five digits of each password's SHA-1 |
| **Check sites for two-step login (2fa.directory)**<br>`credentials.two_factor_directory_check` | `false` |  | Fetches the public list once a day |
| **Have I Been Pwned API key**<br>`secrets.hibp_api_key` |  |  | For the report of breaches by account |
| **Largest attachment (MiB)**<br>`credentials.attachment_max_mib` | 100 | 1–4096 |  |
| **Largest file Send (MiB)**<br>`credentials.send_file_max_mib` | 100 | 1–4096 |  |
| **Attachments per vault (MiB)**<br>`credentials.attachment_vault_max_mib` | No limit | 0–1048576 | For each personal vault, and for all collections together. `0`: no limit |
| **Allowed API hosts**<br>`credentials.allowed_hosts` | Any public host | Host names | Where a request with a secret may go. With hosts listed, all others are refused. A host in your own network has to be listed |
| **Vault admins**<br>`credentials.admins` |  | `alice`, `group:NAME` | Manage every collection, as owners do |

## Only through the API {#api-only}

These have no form. Send them with `PATCH /api/v1/settings/SECTION`, which takes only what changes. SECTION is `alerting`, unless the table says another.

```bash
curl -X PATCH https://beacon.example.com/api/v1/settings/alerting \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
  -d '{"settings": {"feishu": {"monthly_budget": 20000}}}'
```

The token needs `config:write` and `accounts:write`. An agent's, without the role **Owner**, changes the sections `alerting` and `probe` only. A list, such as `agents` or `routing.routes`, is replaced as a whole. Send `if_version` with the `version` that `GET` returned, and the change is refused if someone else has made one in between (`settings.conflict`).

### Feishu {#feishu}

| Setting | Default | Values | What it does |
| --- | --- | --- | --- |
| `feishu.callback` | `websocket` | `websocket`, `http` | How what people choose on cards arrives: Feishu's connection, or `POST /hooks/feishu` |
| `secrets.feishu_verification_token` |  |  | Needed with `http` |
| `secrets.feishu_encrypt_key` |  |  | Needed with `http` |
| `feishu.monthly_budget` | 10000 | At least 100 | Calls to Feishu's API a month |
| `feishu.webhook_keyword` | `Beacon` |  | The group bot's keyword, when it has one |

### Other severities {#other-severities}

| Setting | Default | Values | What it does |
| --- | --- | --- | --- |
| `escalation.warning.channel` | The first one set up | `app`, `webhook`, `none` | As for critical alerts |
| `escalation.warning.buzz` | `0s` |  |  |
| `escalation.warning.pushover` | `0s` |  |  |
| `escalation.warning.bark` | `0s` |  |  |
| `escalation.info.channel` | The group bot, then the first one set up | `app`, `webhook`, `none` |  |
| `escalation.info.buzz` | `0s` |  |  |
| `escalation.info.pushover` | `0s` |  |  |
| `escalation.info.bark` | `0s` |  |  |

### Grouping {#rules-and-routing}

| Setting | Default | Values | What it does |
| --- | --- | --- | --- |
| `routing.group_by` | `[alertname, service, machine]` | Labels | Alerts with the same values make one |
| `routing.group_wait` | `30s` |  | Wait for more before the first notification |
| `routing.group_interval` | `2m` |  | The least time between two notifications of a group |
| `routing.resolve_timeout` | `5m` |  | An alert that is not sent again resolves after this |
| `routing.routes.match` |  | Labels: regular expressions | The first route that matches sets the two below |
| `routing.routes.group_by` |  | Labels |  |
| `routing.routes.group_wait` | `routing.group_wait` |  |  |
| `routing.inhibit.id`, `routing.inhibit.name` |  |  | An [inhibit rule](alert-handling.md#inhibit-rules), as `/inhibit-rules` lists it |
| `routing.inhibit.source`, `routing.inhibit.source_matchers` |  | Labels: regular expressions, and [matchers](alert-handling.md#matchers) | While such an alert fires… |
| `routing.inhibit.target`, `routing.inhibit.target_matchers` |  | The same | …these are inhibited |
| `routing.inhibit.equal` |  | Labels | The labels both must share |

### Notification rules {#notification-rule-settings}

The fields and their bounds are under [notification rules](alert-handling.md#notification-rules). `/notification-rules` changes one rule at a time.

| Setting | Default | Values | What it does |
| --- | --- | --- | --- |
| `notification_rules.id`, `notification_rules.name` |  |  | A rule. The list's order is the order they are asked in |
| `notification_rules.disabled` | `false` |  | The rule is passed over |
| `notification_rules.severities` | All |  | The severities it applies to |
| `notification_rules.labels` |  | Matchers | The labels it applies to |
| `notification_rules.times.days`, `notification_rules.times.from`, `notification_rules.times.to` | Always |  | The times of the week it applies in |
| `notification_rules.timezone` | `timezone` |  | The time zone of its times |
| `notification_rules.recipients` | All |  | The recipients it notifies |
| `notification_rules.repeat_interval`, `notification_rules.max_notifications` | `0s`, `0` | `1m`–`168h`, up to `1000` | Its repeats |
| `notification_default.repeat_interval` | `0s` | `1m`–`168h` | The default rule's repeats |
| `notification_default.max_notifications` | `0` | Up to `1000` | The most notifications of one incident. `0` is no limit |

### Others {#others}

| Setting | Default | Values | What it does |
| --- | --- | --- | --- |
| `upgrades` | `1` | Set by Beacon | How many once-only changes of an upgrade these settings have had. A value sent is ignored |
| `own_alerts_off` | `[]` | `OwnerRoleGiven`, `SignInFailures`, `SecretReadsUnusual`, `SecretReflected`, `UnexpectedLogin`, `LoginBruteForce`, `SuspiciousProcess`, `ListeningPortOpened`, `WatchedFileChanged` | The [security alerts](metrics.md#security-alerts) and the [alerts of machines' security events](security-events.md#alerts) that are turned off. Also under **Notification rules** |
| `security.trusted_sources` | `[]` | Addresses and CIDR ranges | `security`. Where logins to machines may come from besides Beacon: [security events](security-events.md#settings) |
| `security.ignore_processes` | `[]` | Names and path patterns | `security`. Processes `SuspiciousProcess` leaves out |
| `security.allowed_ports` | `{}` | By machine: `tcp/8080`, `udp/53`, `tcp/8000-8100` | `security`. Listening ports `ListeningPortOpened` leaves out |
| `storage.security_event_retention` | `720h` | `24h`–`8760h` | `storage`. How long machines' security events are kept |
| `oauth.client_id_documents` | `true` |  | `general`. `false` where Beacon cannot reach the internet: MCP clients then register themselves |
| `storage.audit.checkpoint_interval` | `24h` | At least `1m` | `storage`. How often the audit log is signed |
| `gateway.exercise_target` |  | The drill's URL | `storage`. `PUBLIC_URL/drill/healthz`, to prove that locations see a drill |
| `changes.keep` | `720h` | At least `24h` | How long change events are kept |
| `pushover.api` | `https://api.pushover.net` | A URL | For a proxy |
| `agents.id` | Made from the name | Up to 63 of `a-z0-9._-` | A healing rule's key in the API |
| `agents.api` | `https://api.github.com` | A URL | For GitHub Enterprise |
| `agents.saved_by` |  | `user:NAME`, `agent:NAME` | Who saved the rule, set by Beacon. A job runs with their rights, within the agent's sign-in when it came through the browser. An agent's rule stops while the agent is disabled, and once its access has ended |

## Secrets {#secrets}

Keys that begin with `secrets.` are sent in `secrets`, beside `settings`. They are kept encrypted with `master.key` and not shown again once saved. `configured_secrets` lists which are set. `""` clears one.

A secret goes only to the server it was given for. When one of these changes, give the secret again in the same request:

| Setting | Secrets |
| --- | --- |
| `victoriametrics.url` | `victoriametrics_password` |
| `email.host`, `email.port`, `email.security` to `none` | `email_password` |
| `ssh.recordings_s3.endpoint` | `s3_access_key_id`, `s3_secret_access_key` |
| `feishu.domain` | `feishu_app_id`, `feishu_app_secret` |
| `pushover.api` | `pushover_user_key`, `pushover_token` |
| `agents.url`, `agents.api`, `agents.kind` | The rule's headers or token |

The rule engine's token, `secrets.rules_token`, is read with `beacon config rules-token`.

### From a vault item {#vault-secrets}

A secret can come from a [vault item](vault.md#links), so that you change it only there. With the API, name the item in `vault_secrets`, with where the secret is sent as `destination`. You read that in `destinations`, in the answer to a `GET` of the section:

```bash
curl -X PATCH https://beacon.example.com/api/v1/settings/email \
  -H "Authorization: Bearer $BEACON_TOKEN" -H "Content-Type: application/json" \
  -d '{"vault_secrets": {"email_password": {"vault_item": "ITEM_ID", "destination": "smtp.example.com:587"}}}'
```

| Secret | Item | Also taken from the item |
| --- | --- | --- |
| `email_password`, `victoriametrics_password` | A login | The username |
| `s3_secret_access_key` | A login or an API credential | `s3_access_key_id`, from a login's username |
| `feishu_app_secret` | A login or an API credential | `feishu_app_id`, from a login's username |
| `feishu_webhook_url`, `feishu_webhook_secret`, `pushover_user_key`, `pushover_token`, `bark_url`, `healthchecks_bridge_url`, `hibp_api_key` | An API credential |  |
| `agent_secrets/ID`, a self-healing rule's signing secret or GitHub token | An API credential |  |

- One request can enter some secrets in `secrets` and take others from items, but the same one only from one of them.
- A username or an ID you enter in the same request is kept, and the item's is left out.
- Entering the secret, or changing where it is sent, ends the link. Changing a username or an ID that came from the item does too.
- Whoever gives a self-healing rule its secret, typed or from an item, becomes its `agents.saved_by`.
- `links` in the answer names the item of each secret, and says whether its latest value has arrived.
- `feishu_verification_token`, `feishu_encrypt_key` and a self-healing rule's headers are entered by hand.
