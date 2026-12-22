---
sourceHash: sha256-837e7c82
---

# Codex

```bash
codex mcp add beacon --url https://status.example.com/mcp
codex mcp login beacon
```

浏览器会打开 Beacon 的授权页面，填写方法见[授权页面](claude-code.md#allow-it-on-beacons-consent-page)，权限见[OAuth 登录的权限](../guide/people.md#what-a-sign-in-may-do)。

Codex 的客户端 ID 元数据文档是 `https://chatgpt.com/oauth/codex/client.json`，回调地址是 `http://127.0.0.1:<port>/callback`。

## 无法访问互联网时 {#without-the-internet}

Beacon 要从互联网获取 Claude Code 和 Codex 的元数据文档（`https://claude.ai/…`、`https://chatgpt.com/…`）。Beacon 无法访问互联网时，把 `oauth.client_id_documents`（默认 `true`）设为 `false`。控制台的**系统设置 › 常规**里没有这一项，由所有者用有 `accounts:write` 和 `config:write` 的凭据设置：

```bash
curl -fsS -X PATCH https://status.example.com/api/v1/settings/general \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
  -d '{"if_version": 12, "settings": {"oauth": {"client_id_documents": false}}}'
```

`if_version` 是 `GET /api/v1/settings/general` 返回的 `version`。修改立即生效。

之后 Beacon 的元数据里是 `client_id_metadata_document_supported: false`，URL 形式的 `client_id` 会被拒绝，客户端要自己注册。Codex 用 `codex mcp login beacon --oauth-client-registration dcr`。
