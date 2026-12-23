# Configuration

Beacon keeps all runtime configuration and encrypted secrets in its database. There is no `config.yaml` file. The configuration is in two parts:

- **System settings and secrets**: the public address, trusted proxies, alert routing, the VictoriaMetrics connection, the SSH channel, the Feishu app and group bot, phone notifications, escalation and healing rules. Encrypted under `<data-dir>/master.key`. Edit them in the console, a section at a time with `GET` and `PATCH /api/v1/settings/{section}`, or all at once with `GET` and `PUT /api/v1/settings`.
- **Monitors and the catalogue**: what is checked and from where, and the status pages. Kept with their versions. Edit them in **Monitors** (`/workspace/monitors`), **Status pages** (`/workspace/status-pages`) and **Monitoring › Probe locations**, or through REST, MCP or `beacon config`. See [Monitor a service](../guide/monitoring.md).

The examples assume the reference deployment from [On a server](install.md).

## Startup flags {#startup-flags-and-seed-variables}

`beacon serve` needs only:

- its data directory (`-data-dir`, default `/var/lib/beacon`);
- its network listener flags (`-listen`, `-gateway-listen`, `-ssh-listen`);
- on PostgreSQL, `-storage postgres -postgres-dsn-file FILE` ([Run on PostgreSQL](postgres.md)).

Each flag has an environment variable: `BEACON_DATA_DIR`, `BEACON_LISTEN`, `BEACON_GATEWAY_LISTEN`, `BEACON_SSH_LISTEN`, `BEACON_STORAGE_DRIVER`, `BEACON_POSTGRES_DSN_FILE`, and for [a primary and a standby](postgres.md#a-primary-and-a-standby) `BEACON_HA`, `BEACON_HA_NAME` and `BEACON_HA_ID`.

On the very first start of an empty database, `compose.yaml` passes seed environment variables (`BEACON_PUBLIC_URL`, `BEACON_SSH_PUBLIC_ADDRESS`, `BEACON_VM_URL`, `BEACON_TRUSTED_PROXIES`, `BEACON_LANGUAGE`, `BEACON_TIMEZONE`, and `BEACON_BUILTIN_PROBE: "off"`, which leaves [Beacon's own location](probes.md#beacons-own-location) off). They seed an empty database only: make later changes in the settings, as editing `compose.yaml` changes nothing.

Each section of the API has its page in the console. The forms show the settings people change most; the others in the same section are changed through the API. [System settings](../reference/config.md) lists every field.

| In the console | API section | Settings |
| --- | --- | --- |
| **System settings › General** | `general` | `public_url`, `trusted_proxies`, `language` (`zh` or `en`), `timezone`, `branding`, `pages.link_ttl`; through the API only, `links` and `oauth.client_id_documents` |
| **System settings › Security** | `security` | `security` (`require_two_factor`, `session_lifetime`, `recent_sign_in`) |
| **Bastion › SSH access** | `ssh` | `ssh` (`public_address`, `source_addresses`, `keep`, `connectivity_check`, `connectivity_accounts`, `recordings`, `recordings_s3`), with the S3 keys as secrets |
| **System settings › Storage** | `storage` | `storage.audit.retention`, `storage.incident_retention`, `victoriametrics` (with its password as a secret); through the API only, `storage.audit.checkpoint_interval` and `gateway.exercise_target` |
| **Monitoring › Probe locations**, `beacon` | `probe` | `builtin_probe` |
| **Monitoring › Notification rules**, **Notification channels** and **Self-healing**; healthchecks.io in **System settings › General** | `alerting` | The recipients (`feishu.on_call`), `escalation.critical` and `ack_ttl`; the Feishu app (`feishu.domain`, `feishu.chat_id`, its ID and secret) and group bot, Pushover and Bark; the healing rules (`agents`); healthchecks.io; through the API only, `routing`, `escalation` for `warning` and `info`, the rest of `feishu` (`callback`, `monthly_budget`, `webhook_keyword`, the callback's secrets), `changes.keep`, and the older `notification_webhook` and `slack` settings, which [notification channels](../guide/monitoring.md#channels) replace |
| **Vault › Settings**, for owners | `vault` | `credentials` (`allowed_hosts`, `exposed_password_check`, `two_factor_directory_check`, `admins`, `attachment_max_mib`, `attachment_vault_max_mib`, `send_file_max_mib`), with the Have I Been Pwned API key as a secret |
| **System settings › Email** | `email` | `email` (`host`, `port`, `security`, `username`, `from`, `from_name`), with the mail server's password as a secret ([Email](../guide/people.md#email)) |

The other notification channels and maintenance are not sections of the settings: they have pages of their own (**Monitoring › Notification channels**, **Monitoring › Maintenance**) and routes of their own (`/api/v1/notification-channels`, `/api/v1/maintenance`).

## Encrypted secrets in the database

On first start Beacon generates `<data-dir>/master.key` (mode `0600`), its SSH channel host key, its SSH certificate authority key and the rule engine's bearer token, encrypting them inside the database.

- **`install.sh` exports `secrets/rules-token`** from `beacon config rules-token` (owner `65532`, mode `0400`) so `vmalert` can authenticate to the gateway.
- **Chat and phone credentials** are entered in **Monitoring › Notification channels**, or sent in the `secrets` object of `PATCH /api/v1/settings/alerting`. Healing rules and their secrets are entered under **Monitoring › Self-healing**, or sent as `settings.agents` and `secrets.agent_secrets` of the same `PATCH` ([Self-healing](../guide/on-call.md)).
- **The other channels' secrets** are encrypted with the same key when a channel is saved, and not shown again.

Secrets are write-only: their values appear in no log, no error message, no `GET /api/v1/settings` and no section's `GET`; `configured_secrets` says only whether each is set. `""` clears a secret, and leaving it out keeps it.

## Applying a change

A change takes effect as soon as it is saved, without a restart.

1. **Open the section's page**, signed in as an owner, or read it and its `version` with `GET /api/v1/settings/{section}`.
2. **Change the setting** and save, or send `PATCH /api/v1/settings/{section}` with `if_version`, the changed keys under `settings` (a JSON merge patch) and any secrets under `secrets`. Beacon validates every field, and refuses the change with `settings.conflict` when someone saved a newer version first. `PUT /api/v1/settings` replaces the whole `settings` object, so start it from what `GET /api/v1/settings` returned.
3. **Check it**: the audit log records `settings.update`, and the alert chat is told.

If you rotate the rule engine's bearer token (`POST /api/v1/settings/rules-token` or `beacon config rules-token -rotate`), re-run `sudo ./install.sh` so `vmalert` picks up the new `secrets/rules-token`.

## Configuration files {#importing-and-exporting-configuration-files}

The starter probe locations, resources and status page in `catalog/` and the starter monitors in `monitors/monitors.yaml` are imported once on initial installation (`beacon config import /etc/beacon`, after a dry run). An import of the layout from before monitors (`targets/*.yaml`, `targets/modules.yml`, heartbeats in the catalogue) turns it into monitors. From then on the database is what counts:

- **`beacon config import DIR`** imports a directory as one versioned change (`-dry-run` previews what would change).
- **`beacon config export DIR`** writes the active catalogue and monitors to files (`catalog/*.yaml`, `monitors/monitors.yaml`) so you can commit snapshots to git.
- **`beacon config history`** and **`beacon config revert VERSION`** inspect and undo changes.

[Monitor a service](../guide/monitoring.md#files-import-and-export) explains how full-directory imports treat omitted items.
