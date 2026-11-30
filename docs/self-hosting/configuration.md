# Configuration

Beacon keeps all runtime configuration and encrypted secrets in its database. There is no local `config.yaml` file to edit or restart for:

- **System settings and secrets**: public URLs, trusted proxies, alert routing, VictoriaMetrics connection, SSH channel options, Feishu/Slack/webhook/phone notification channels, escalation policies and Agent wake hooks. Stored in Beacon's database, encrypted under `<data-dir>/master.key`, and edited live in the console's **System Settings** page (`/workspace/settings`), through `GET /api/v1/settings` and `PUT /api/v1/settings`, or a section at a time with `PATCH /api/v1/settings/{section}`.
- **Monitors and the catalogue**: what is checked and from where, notification channels, maintenance and status pages. Stored in Beacon's database as versioned items and edited in **Monitors** (`/workspace/monitors`), **Status pages** (`/workspace/status-pages`), REST, MCP or `beacon config`. [Monitor a service](../guide/monitoring.md) covers them in detail.

The examples assume the reference deployment from [On a server](install.md).

## Startup flags and seed variables

`beacon serve` needs only its data directory (`-data-dir`, default `/var/lib/beacon`) and network listener flags (`-listen`, `-gateway-listen`, `-ssh-listen`). On the very first start of an empty database, `compose.yaml` passes seed environment variables (`BEACON_PUBLIC_URL`, `BEACON_SSH_PUBLIC_ADDRESS`, `BEACON_VM_URL`, `BEACON_TRUSTED_PROXIES`) so the deployment comes up ready behind Caddy.

The [System settings reference](../reference/config.md) lists every runtime field and secret key.

| Area | What it decides |
| --- | --- |
| General & URLs | `public_url`, `trusted_proxies`, `language` (`zh` or `en`), `timezone`, `links`, `pages.link_ttl`, `branding`, `oauth.client_id_documents` |
| Routing & Escalation | `routing` (`group_by`, `group_wait`, `group_interval`, `resolve_timeout`, `routes`, `inhibit`), `escalation` per severity, `ack_ttl` |
| Notifications & Wake Hooks | Feishu app and group bot, Slack, signed notification webhook, Pushover, Bark, healthchecks.io, and `agents` wake hooks |
| Infrastructure & Storage | `victoriametrics`, `gateway.exercise_target`, `ssh` (`public_address`, `source_addresses`, `keep`, `recordings`), `credentials.allowed_hosts`, `storage`, `changes.keep` |

## Encrypted secrets in the database

On first start Beacon generates `<data-dir>/master.key` (mode `0600`), its SSH channel host key, its SSH certificate authority key and the rule engine's bearer token, encrypting them inside the database.

- **`install.sh` exports `secrets/rules-token`** from `beacon config rules-token` (owner `65532`, mode `0400`) so `vmalert` can authenticate to the gateway.
- **Notification credentials and hook secrets** are entered in **System Settings** (`/workspace/settings`) or sent in the `secrets` object of `PUT /api/v1/settings`.
- **Secrets are write-only**: Beacon never logs them and never returns their values in `GET /api/v1/settings` or error messages.

## Applying a change

Changes saved in **System Settings**, `PUT /api/v1/settings` or `PATCH /api/v1/settings/{section}` take effect immediately without restarting the container:

1. **Open `/workspace/settings`** signed in as an owner, or read the current version with `GET /api/v1/settings`.
2. **Update the channel, routing rule or hook** and save. Beacon validates every field against the current `if_version` before writing.
3. **Verify live status**: the audit log records `settings_update`, and any Feishu long connection or notification sender reloads in place.

If you rotate the rule engine's bearer token (`POST /api/v1/settings/rules-token` or `beacon config rules-token -rotate`), re-run `sudo ./install.sh` so `vmalert` picks up the new `secrets/rules-token`.

## Importing and exporting catalogue files

Starter probe locations, monitors and status pages in `deploy/catalog` and `deploy/targets` are imported once on initial installation (`beacon config import /etc/beacon`); target sets and modules in the layout from before monitors become monitors. From then on the database is the source of truth:

- **`beacon config import DIR`** imports a directory as one versioned change (`-dry-run` previews what would change).
- **`beacon config export DIR`** writes the active catalogue and monitors to files (`catalog/*.yaml`, `monitors/monitors.yaml`) so you can commit snapshots to git.
- **`beacon config history`** and **`beacon config revert VERSION`** inspect and undo changes.

[Files, import and export](../guide/monitoring.md#files-import-and-export) explains how full-directory imports treat omitted items.
