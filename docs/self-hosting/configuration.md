# Configuration

Beacon keeps all runtime configuration and encrypted secrets in its database. There is no local `config.yaml` file to edit or restart for:

- **System settings and secrets**: public URLs, trusted proxies, alert routing, VictoriaMetrics connection, SSH channel options, the Feishu app and group bot, phone escalation, escalation policies and Agent wake hooks. Stored in Beacon's database, encrypted under `<data-dir>/master.key`, and edited live in the console's **Settings** (`/workspace/settings`, one page per section), a section at a time with `GET` and `PATCH /api/v1/settings/{section}`, or all at once with `GET` and `PUT /api/v1/settings`.
- **Monitors and the catalogue**: what is checked and from where, notification channels, maintenance and status pages. Stored in Beacon's database as versioned items and edited in **Monitors** (`/workspace/monitors`), **Status pages** (`/workspace/status-pages`), REST, MCP or `beacon config`. [Monitor a service](../guide/monitoring.md) covers them in detail.

The examples assume the reference deployment from [On a server](install.md).

## Startup flags and seed variables

`beacon serve` needs only:

- its data directory (`-data-dir`, default `/var/lib/beacon`);
- its network listener flags (`-listen`, `-gateway-listen`, `-ssh-listen`);
- on PostgreSQL, `-storage postgres -postgres-dsn-file FILE` ([Run on PostgreSQL](postgres.md)).

Each flag has an environment variable: `BEACON_DATA_DIR`, `BEACON_LISTEN`, `BEACON_GATEWAY_LISTEN`, `BEACON_SSH_LISTEN`, `BEACON_STORAGE_DRIVER`, `BEACON_POSTGRES_DSN_FILE`.

On the very first start of an empty database, `compose.yaml` passes seed environment variables (`BEACON_PUBLIC_URL`, `BEACON_SSH_PUBLIC_ADDRESS`, `BEACON_VM_URL`, `BEACON_TRUSTED_PROXIES`, `BEACON_LANGUAGE`, `BEACON_TIMEZONE`, and `BEACON_BUILTIN_PROBE: "off"`, as its probes run beside the centre) so the deployment comes up ready behind Caddy. They seed an empty database only: later changes are made in the settings, and editing `compose.yaml` changes nothing.

The [System settings reference](../reference/config.md) lists every runtime field and secret key.

Each section of the console's **Settings** is a section of the API. The forms show the settings people change most; the others in the same section are changed through the API.

| In the console | API section | What it decides |
| --- | --- | --- |
| **Settings › General** | `general` | `public_url`, `trusted_proxies`, `language` (`zh` or `en`), `timezone`, `branding`, `pages.link_ttl`; through the API only, `links` and `oauth.client_id_documents` |
| **Settings › Security** | `security` | `security` (`require_two_factor`, `session_lifetime`, `recent_sign_in`) |
| **Settings › SSH channel** | `ssh` | `ssh` (`public_address`, `source_addresses`, `keep`, `connectivity_check`, `connectivity_accounts`, `recordings`, `recordings_s3`), with the S3 keys as secrets |
| **Settings › Storage** | `storage` | `storage.audit.retention`, `storage.incident_retention`, `victoriametrics` (with its password as a secret); through the API only, `storage.audit.checkpoint_interval` and `gateway.exercise_target` |
| **Settings › Alerting** | `alerting` | The Feishu app (`feishu.domain`, `feishu.chat_id`, its ID and secret, the people on call `feishu.on_call`) and group bot, `escalation.critical`, `ack_ttl`, Pushover, Bark, healthchecks.io and the `agents` wake hooks; through the API only, `routing`, `escalation` for `warning` and `info`, the rest of `feishu` (`callback`, `monthly_budget`, `webhook_keyword`, the callback's secrets), `changes.keep`, and the older `notification_webhook` and `slack` settings, which [notification channels](../guide/monitoring.md#channels) replace |
| **Vault › Tools**, for owners | `vault` | `credentials` (`allowed_hosts`, `exposed_password_check`, the attachment limits) |
| **Settings › Email** | `email` | `email` (`host`, `port`, `security`, `username`, `from`, `from_name`), with the mail server's password as a secret ([Email](../guide/people.md#email)) |

Notification channels are not a section of the settings: they have their own page (**Notification channels**, also linked from **Settings**) and their own routes (`/api/v1/notification-channels`).

## Encrypted secrets in the database

On first start Beacon generates `<data-dir>/master.key` (mode `0600`), its SSH channel host key, its SSH certificate authority key and the rule engine's bearer token, encrypting them inside the database.

- **`install.sh` exports `secrets/rules-token`** from `beacon config rules-token` (owner `65532`, mode `0400`) so `vmalert` can authenticate to the gateway.
- **Chat and phone credentials** are entered in **Settings › Alerting**, or sent in the `secrets` object of `PATCH /api/v1/settings/alerting`. Agents' hooks and their secrets are entered under **Agent hooks** on the same page, or sent as `settings.agents` and `secrets.agent_secrets` of the same `PATCH` ([Wake an agent](../guide/on-call.md#wake-an-agent)).
- **Notification channels' secrets** are sealed with the same key when a channel is saved (**Notification channels**, `/api/v1/notification-channels`), and never shown again.
- **Secrets are write-only**: Beacon never logs them and never returns their values in `GET /api/v1/settings`, a section's `GET` or error messages; `configured_secrets` says only whether each is set. `""` clears a secret, and leaving it out keeps it.

## Applying a change

Changes saved in **Settings**, `PATCH /api/v1/settings/{section}` or `PUT /api/v1/settings` take effect immediately without restarting the container:

1. **Open the section under `/workspace/settings`** signed in as an owner, or read it and its `version` with `GET /api/v1/settings/{section}`.
2. **Change the setting** and save, or send `PATCH /api/v1/settings/{section}` with `if_version`, the changed keys under `settings` (a JSON merge patch) and any secrets under `secrets`. Beacon validates every field, and refuses the change with `settings.conflict` when someone saved a newer version first. `PUT /api/v1/settings` replaces the whole `settings` object, so start it from what `GET /api/v1/settings` returned.
3. **Verify live status**: the audit log records `settings.update`, the alert chat is told, and any Feishu long connection or notification sender reloads in place.

If you rotate the rule engine's bearer token (`POST /api/v1/settings/rules-token` or `beacon config rules-token -rotate`), re-run `sudo ./install.sh` so `vmalert` picks up the new `secrets/rules-token`.

## Importing and exporting configuration files

The starter probe locations, resources and status page in `catalog/` and the starter monitors in `monitors/monitors.yaml` are imported once on initial installation (`beacon config import /etc/beacon`, after a dry run). An import of the layout from before monitors (`targets/*.yaml`, `targets/modules.yml`, heartbeats in the catalogue) turns it into monitors. From then on the database is the source of truth:

- **`beacon config import DIR`** imports a directory as one versioned change (`-dry-run` previews what would change).
- **`beacon config export DIR`** writes the active catalogue and monitors to files (`catalog/*.yaml`, `monitors/monitors.yaml`) so you can commit snapshots to git.
- **`beacon config history`** and **`beacon config revert VERSION`** inspect and undo changes.

[Files, import and export](../guide/monitoring.md#files-import-and-export) explains how full-directory imports treat omitted items.
