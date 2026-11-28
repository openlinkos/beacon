# Use a team credential

Keep passwords, API keys, service tokens, SSH keys, database credentials and secure notes encrypted in Beacon so owners can manage them in one audited vault and delegate scoped access to agents. Every reveal, HTTPS execution and agent read is committed to the audit log before Beacon returns or sends the secret.

## Built-in encryption and approved hosts {#enable-the-store}

Credential Custody is enabled automatically on every single-centre Beacon deployment, encrypted at rest under `<data-dir>/master.key` with an independent rollback anchor in `<data-dir>/team-credentials/epochs`. Follow [Backup and restore](../self-hosting/backup.md#restore) so backups keep the epoch anchor alongside the database.

For credentials that send fixed outbound HTTPS requests (`use_team_credential`), add the exact destination host names (including any explicit port) to `credentials.allowed_hosts` in **System Settings** (`/workspace/settings`).

## Store, reveal and test credentials {#store-and-use-a-token}

1. Sign in with an owner account and open **Credential Custody** (`/workspace/credentials`).
2. Create an item, choosing its vault, kind (`password`, `api`, `token`, `ssh`, `database` or `note`), agent policy (`never`, `use` or `read`) and secret fields. Items that use outbound HTTPS requests also take a fixed HTTPS endpoint without query parameters, URL credentials or fragments.
3. Use **Reveal** on an item when an owner needs to inspect or copy secret fields in the browser; Beacon records an audited reveal event under your account. For items with an approved HTTPS endpoint, **Test** sends an authenticated request and reports the upstream HTTP status code.
4. Rotate or update secret values in place at any time; the item's revision advances and existing grants stay bound to the policy you set.

## Delegate and revoke {#delegate-and-revoke}

1. Give an agent owned by an owner the `secrets:use` scope and issue it a credential.
2. Open **Grants** on the credential item, choose the agent, select the grant mode permitted by the item's policy (`use` for blind HTTPS execution, or `read` to read secret fields), and set a duration. Shorten or revoke any grant from the same dialog.
3. The agent calls `list_team_credentials` (`GET /api/v1/team-credentials`), `use_team_credential` (`POST /api/v1/team-credentials/{id}/use`) or `read_team_credential` (`POST /api/v1/team-credentials/{id}/read`). Expiry, revocation, a stricter item policy or a change to the agent owner's role stops new access immediately.
