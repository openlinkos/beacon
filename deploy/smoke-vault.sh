#!/usr/bin/env bash
# Sourced by smoke.sh. The API credential's endpoint is inside the Beacon container and is never called:
# every check reads the vault's own state, and the grant's end is checked by a refused use.
# shellcheck disable=SC2154 # smoke.sh supplies the URLs, its work directory, the receiver's secret, the owner's session and owner_api.

# An item in the owner's vault, given to an Agent of the owner for use and taken back again.
smoke_vault_grant() {
  local value until body grant
  vault_agent=credential-recovery
  vault_token=$(beacon agent add "$vault_agent" -owner duty-person -scopes secrets:use 2>"$work/vault-agent.log")
  printf '::add-mask::%s\n' "$vault_token"
  value=$(openssl rand -hex 32)
  printf '::add-mask::%s\n' "$value"
  printf '%s' "$value" > "$work/vault-value"
  body=$(jq -nc --arg value "$value" '{type: "api", name: "Reference recovery fixture",
    api: {endpoint: "https://127.0.0.1:1/ready", method: "GET", secret: $value}}')
  owner_api POST /vault/items --data "$body" > "$work/vault-item.json"
  vault_item=$(jq -er '.id | select(length > 0)' "$work/vault-item.json")
  if grep -Fq "$value" "$work/vault-item.json"; then
    echo 'Saving the vault item answered with its secret.' >&2
    return 1
  fi
  curl -fsS -H "Authorization: Bearer $vault_token" "$status_url/api/v1/vault/items" |
    jq -e '.items | length == 0' >/dev/null
  # A grant needs a recent sign-in: the owner enters the password again, as the console asks.
  owner_api POST /vault/verify --data "$(jq -nc --arg password "$password" '{password: $password}')" |
    jq -e '.verified_until | length > 0' >/dev/null
  until=$(python3 -c 'from datetime import datetime, timedelta, timezone; print((datetime.now(timezone.utc) + timedelta(hours=1)).replace(microsecond=0).isoformat())')
  body=$(jq -nc --arg agent "$vault_agent" --arg item "$vault_item" --arg until "$until" \
    '{agent: $agent, item_id: $item, mode: "use", until: $until}')
  grant=$(owner_api POST /vault/grants --data "$body" | jq -er '.id | select(length > 0)')
  curl -fsS -H "Authorization: Bearer $vault_token" "$status_url/api/v1/vault/items" |
    jq -e --arg id "$vault_item" '.items | map(.id) == [$id] and (.[0].grant.mode == "use")' >/dev/null
  if curl -fsS -H "Authorization: Bearer $vault_token" "$status_url/api/v1/vault/items" | grep -Fq "$value"; then
    echo 'The Agent read the secret it may only use.' >&2
    return 1
  fi
  owner_api DELETE "/vault/grants/$grant" >/dev/null
  curl -fsS -H "Authorization: Bearer $vault_token" "$status_url/api/v1/vault/items" |
    jq -e '.items | length == 0' >/dev/null
  owner_api GET /vault/grants | jq -e --arg id "$vault_item" 'all(.grants[]; .item_id != $id)' >/dev/null
  printf 'The owner gave an Agent an API credential for use, without its secret, and took it back.\n'
}

# A database's login and a notification channel's signing secret that come from vault items. No database runs here,
# so what the login has become is read from the database's account and the item's links. The channel signs for the
# private alert receiver, which takes no other secret than its own: only the changed item lets the test through.
smoke_vault_links() {
  local value body collection item goes channel_item channel revision
  value=$(openssl rand -hex 32)
  printf '::add-mask::%s\n' "$value"
  collection=$(owner_api POST /vault/collections --data '{"name": "Reference links"}' | jq -er '.id | select(length > 0)')
  body=$(jq -nc --arg collection "$collection" --arg value "$(openssl rand -hex 32)" \
    '{type: "login", name: "Reference database login", collection_ids: [$collection], login: {username: "app", password: $value}}')
  item=$(owner_api POST /vault/items --data "$body" | jq -er '.id | select(length > 0)')
  revision=$(owner_api GET "/vault/items/$item" | jq -er '.revision')
  owner_api POST /databases --data '{"name": "reference", "engine": "postgres", "address": "192.0.2.1", "accounts": [{"name": "app"}]}' >/dev/null
  goes=$(owner_api GET /databases/reference | jq -er '.destination | select(length > 0)')
  owner_api PUT /databases/reference/accounts/app/login --data "$(jq -nc --arg item "$item" --arg goes "$goes" '{vault_item: $item, destination: $goes}')" |
    jq -e --arg item "$item" '.accounts[0] | .login_set and .link.item_id == $item and .link.state == "current"' >/dev/null
  body=$(jq -nc --arg value "$value" --argjson revision "$revision" '{revision: $revision, login: {password: $value}}')
  revision=$(owner_api PATCH "/vault/items/$item" --data "$body" |
    jq -er 'select(.links | length == 1 and .[0].state == "current") | select(.links[0].revision == .revision) | .revision')
  owner_api GET /databases/reference |
    jq -e --argjson revision "$revision" '.accounts[0] | .login_set and .link.state == "current" and .link.revision == $revision' >/dev/null
  owner_api GET /vault/credentials > "$work/credentials.json"
  jq -e --arg item "$item" 'any(.credentials[]; .kind == "database" and .place == "reference/app" and .link.item_id == $item)' \
    "$work/credentials.json" >/dev/null
  test "$(curl -sS -X DELETE -b "$work/cookies" -H "Origin: $status_url" -H "X-CSRF-Token: $owner_csrf" \
    -o "$work/vault-error.json" -w '%{http_code}' "$status_url/api/v1/vault/items/$item")" = 409
  jq -e '.code == "vault.linked"' "$work/vault-error.json" >/dev/null
  linked_item=$item

  body=$(jq -nc --arg collection "$collection" --arg value "$(openssl rand -hex 32)" \
    '{type: "api", name: "Reference signing secret", collection_ids: [$collection], api: {secret: $value}}')
  channel_item=$(owner_api POST /vault/items --data "$body" | jq -er '.id | select(length > 0)')
  body=$(jq -nc --arg url "http://$host:22301/beacon" --arg item "$channel_item" \
    '{name: "Reference linked webhook", type: "webhook", secrets: {url: $url}, vault_secrets: {signing_secret: {vault_item: $item}}}')
  channel=$(owner_api POST /notification-channels --data "$body" | jq -er '.channel.id // .id | select(length > 0)')
  owner_api POST "/notification-channels/$channel/test" | jq -e '(.ok | not) and (.error | contains("401"))' >/dev/null
  revision=$(owner_api GET "/vault/items/$channel_item" | jq -er '.revision')
  body=$(jq -nc --arg value "$hook_secret_val" --argjson revision "$revision" '{revision: $revision, api: {secret: $value}}')
  owner_api PATCH "/vault/items/$channel_item" --data "$body" |
    jq -e '.links | length == 1 and .[0].state == "current"' >/dev/null
  owner_api POST "/notification-channels/$channel/test" | jq -e '.ok' >/dev/null
  owner_api DELETE "/notification-channels/$channel" >/dev/null
  owner_api GET "/vault/links?item=$channel_item" | jq -e '.links | length == 0' >/dev/null
  owner_api GET '/audit?limit=200' > "$work/links-audit.json"
  if grep -Fq -e "$value" -e "$hook_secret_val" "$work/credentials.json" "$work/links-audit.json"; then
    echo 'The credentials or the operation log hold a linked secret.' >&2
    return 1
  fi
  printf 'A database login and a channel secret followed their vault items; the receiver took only the changed secret.\n'
}

# A restore without the independent rollback anchor keeps the vault shut, for people and agents alike.
smoke_vault_without_anchor() {
  test "$(curl -sS -b "$work/cookies" -o "$work/vault-error.json" -w '%{http_code}' "$status_url/api/v1/vault/items")" = 503
  jq -e '.code == "vault.unavailable"' "$work/vault-error.json" >/dev/null
  test "$(curl -sS -H "Authorization: Bearer $vault_token" -o "$work/vault-error.json" -w '%{http_code}' \
    "$status_url/api/v1/vault/items")" = 503
  jq -e '.code == "vault.unavailable"' "$work/vault-error.json" >/dev/null
  printf 'Without its rollback anchor the restored vault answered vault.unavailable, while monitoring and SSH went on.\n'
}

# With the anchor, the restored vault holds the item, without its grant, and the revoked Agent cannot use it; the
# database's login still follows its item.
smoke_vault_restored() {
  local csrf value body
  value=$(cat "$work/vault-value")
  csrf=$(curl -fsS -b "$work/restored-cookies" "$status_url/api/v1/me" | jq -er '.csrf | select(length > 0)')
  curl -fsS -b "$work/restored-cookies" -H "X-CSRF-Token: $csrf" "$status_url/api/v1/vault/items/$vault_item" > "$work/restored-item.json"
  jq -e '.name == "Reference recovery fixture" and .type == "api"' "$work/restored-item.json" >/dev/null
  if grep -Fq "$value" "$work/restored-item.json"; then
    echo 'The restored vault disclosed the item secret without a reveal.' >&2
    return 1
  fi
  curl -fsS -b "$work/restored-cookies" "$status_url/api/v1/vault/grants" |
    jq -e --arg id "$vault_item" 'all(.grants[]; .item_id != $id)' >/dev/null
  test "$(curl -sS -X POST -H "Authorization: Bearer $vault_token" -H 'Content-Type: application/json' --data '{}' \
    -o "$work/vault-error.json" -w '%{http_code}' "$status_url/api/v1/vault/items/$vault_item/use")" = 404
  jq -e '.code == "vault.not_found"' "$work/vault-error.json" >/dev/null
  body=$(curl -fsS -b "$work/restored-cookies" "$status_url/api/v1/vault/items/$linked_item" |
    jq -c --arg value "$(openssl rand -hex 32)" '{revision, login: {password: $value}}')
  curl -fsS -X PATCH -b "$work/restored-cookies" -H "X-CSRF-Token: $csrf" -H 'Content-Type: application/json' \
    --data "$body" "$status_url/api/v1/vault/items/$linked_item" |
    jq -e 'select(.links | length == 1 and .[0].state == "current") | .links[0].revision == .revision' >/dev/null
  printf 'The restored vault kept the item without its revoked grant; the Agent cannot even tell it is there.\n'
  printf 'The restored database login still follows its vault item.\n'
}
