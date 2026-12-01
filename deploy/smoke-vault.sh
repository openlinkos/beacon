#!/usr/bin/env bash
# Sourced by smoke.sh. The API credential's endpoint is inside the Beacon container and is never called:
# every check reads the vault's own state, and the grant's end is checked by a refused use.
# shellcheck disable=SC2154 # smoke.sh supplies the URLs, its work directory, the owner's session and owner_api.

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

# A restore without the independent rollback anchor keeps the vault shut, for people and agents alike.
smoke_vault_without_anchor() {
  test "$(curl -sS -b "$work/cookies" -o "$work/vault-error.json" -w '%{http_code}' "$status_url/api/v1/vault/items")" = 503
  jq -e '.code == "vault.unavailable"' "$work/vault-error.json" >/dev/null
  test "$(curl -sS -H "Authorization: Bearer $vault_token" -o "$work/vault-error.json" -w '%{http_code}' \
    "$status_url/api/v1/vault/items")" = 503
  jq -e '.code == "vault.unavailable"' "$work/vault-error.json" >/dev/null
  printf 'Without its rollback anchor the restored vault answered vault.unavailable, while monitoring and SSH went on.\n'
}

# With the anchor, the restored vault holds the item, without its grant, and the revoked Agent cannot use it.
smoke_vault_restored() {
  local csrf value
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
  printf 'The restored vault kept the item without its revoked grant; the Agent cannot even tell it is there.\n'
}
