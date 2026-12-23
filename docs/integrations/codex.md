# Codex

```bash
codex mcp add beacon --url https://status.example.com/mcp
codex mcp login beacon
```

The browser opens Beacon's consent page: [Allow it on Beacon's consent page](claude-code.md#allow-it-on-beacons-consent-page) says how to fill it in, and [What a sign-in may do](../guide/people.md#what-a-sign-in-may-do) what it gives.

Codex's client ID metadata document is `https://chatgpt.com/oauth/codex/client.json`. It listens on `http://127.0.0.1:<port>/callback`.

## Without the internet

Beacon fetches the metadata documents of Claude Code and Codex from the internet (`https://claude.ai/…`, `https://chatgpt.com/…`). For a Beacon that cannot reach the internet, set `oauth.client_id_documents` (`true` by default) to `false`. The console's **System settings › General** does not show it, so an owner sets it with a credential that has `accounts:write` and `config:write`:

```bash
curl -fsS -X PATCH https://status.example.com/api/v1/settings/general \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
  -d '{"if_version": 12, "settings": {"oauth": {"client_id_documents": false}}}'
```

`if_version` is the `version` that `GET /api/v1/settings/general` answers. The change applies at once.

Beacon then says `client_id_metadata_document_supported: false` in its metadata and refuses a `client_id` that is a URL, so clients register themselves. For Codex, run `codex mcp login beacon --oauth-client-registration dcr`.
