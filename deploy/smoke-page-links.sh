#!/usr/bin/env bash
# Sourced by smoke.sh. All links and recorded commands belong to the disposable runner.

smoke_share_status() {
  local expected=$1 url=$2 response
  shift 2
  response=$(curl -sS --max-time 15 -o /dev/null -w '%{http_code}' "$@" "$url")
  if [[ "$response" != "$expected" ]]; then
    printf 'Expected HTTP %s at %s, got %s.\n' "$expected" "${url%%\?*}" "$response" >&2
    return 1
  fi
}

# The owner makes a share link through REST with the console's session, as the console does.
smoke_create_share() {
  owner_api POST "/share-links/$1/$2" | jq -er '.url'
}

# Without a signature, a session's page sends the reader on to the console, which asks them to sign in,
# and its recording is not there.
smoke_share_unsigned() {
  local path=$1 location
  if [[ "$path" == */recording ]]; then
    smoke_share_status 404 "$status_url$path"
    return
  fi
  smoke_share_status 302 "$status_url$path" -D "$work/share-unsigned.headers"
  location=$(awk 'tolower($1) == "location:" {sub(/\r$/, "", $2); print $2}' "$work/share-unsigned.headers")
  test "$location" = "/workspace${path#/console}"
}

smoke_page_link_revocation() {
  local alert_path="/console/alerts/$1" replay="/console/sessions/$2" other_id other_path run
  local incident_url incident_path replay_url other_url recording_path recording_url replacement redirect url alias sign_in
  local management="$status_url/api/v1/share-links/session/$2" preview="$work/shared-alert.html"
  run=$(rpc '{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"run_command","arguments":{"machine":"target","command":"id -un"}}}')
  other_id=$(jq -er '.result.structuredContent | select(.exit_code == 0 and .stdout == "beacon\n") | .session' <<< "$run")
  test "$other_id" != "$2"
  other_path="/console/sessions/$other_id"

  incident_url=$(smoke_create_share alert "$1")
  replay_url=$(smoke_create_share session "$2")
  other_url=$(smoke_create_share session "$other_id")
  [[ "$incident_url" == "$status_url$alert_path/episodes/"*\?s=* ]]
  [[ "$replay_url" == "$status_url$replay"\?s=* ]]
  [[ "$other_url" == "$status_url$other_path"\?s=* ]]
  curl -fsS --max-time 15 "$incident_url" > "$preview"
  incident_path=${incident_url#"$status_url"}
  incident_path=${incident_path%%\?*}
  sign_in="/workspace/sign-in?next=$(jq -nr --arg page "$incident_path" '$page | @uri')"
  grep -Fq "href=\"$sign_in\"" "$preview"
  if grep -Fq -e "$2" -e "$other_id" "$preview"; then
    echo 'The signed-out incident disclosed a related session ID.' >&2
    return 1
  fi
  # The owner's console lists both sessions on the incident, each with the way to its replay.
  curl -fsS --max-time 15 -b "$work/cookies" "$status_url/api/v1/alerts/$1" |
    jq -e --arg a "$2" --arg b "$other_id" --arg replay "$status_url/workspace/sign-in?next=%2Fconsole%2Fsessions%2F" '
      [.evidence.done.sessions[] | select(.page == $replay + .id) | .id] | index($a) != null and index($b) != null' >/dev/null
  printf 'The shared incident hid session records and led to its own sign-in; the owner could still open both replays.\n'
  smoke_share_status 404 "$status_url$replay?${incident_url#*\?}"
  smoke_share_status 401 "$management?${incident_url#*\?}" -X POST

  curl -fsS --max-time 15 "$replay_url" > "$work/shared-replay.html"
  recording_path=$(sed -n 's/.*id="player".*data-src="\([^"]*\)".*/\1/p' "$work/shared-replay.html")
  [[ "$recording_path" == "$replay/recording"\?s=* ]]
  recording_url="$status_url$recording_path"
  curl -fsS --max-time 15 "$recording_url" > "$work/shared-recording"
  cmp "$work/recording" "$work/shared-recording"

  # The console's session changes nothing without its CSRF secret.
  smoke_share_status 403 "$management/revoke" -X POST -b "$work/cookies" -H "Origin: $status_url"
  smoke_share_status 200 "$replay_url"
  owner_api POST "/share-links/session/$2/revoke" | jq -e '.ok' >/dev/null
  printf '%s\n' "$replay_url" "$recording_url" > "$work/revoked-page-links"
  smoke_page_links_denied

  # A modern signature names its canonical path and must never gain authority through the old path.
  for url in "$replay_url" "$recording_url"; do
    alias=$status_url${url#"$status_url/console"}
    test "$(curl -sS --max-time 15 -o /dev/null -D "$work/share-alias.headers" -w '%{http_code}' "$alias")" = 308
    redirect=$(awk 'tolower($1) == "location:" {sub(/\r$/, "", $2); print $2}' "$work/share-alias.headers")
    test "$status_url$redirect" = "${url%%\?*}"
    smoke_share_unsigned "$redirect"
  done
  curl -fsS --max-time 15 -b "$work/cookies" "$status_url/api/v1/sessions/$2" | jq -e '.recording_available' >/dev/null
  curl -fsS --max-time 15 -b "$work/cookies" "$status_url/api/v1/sessions/$2/recording" > "$work/owner-recording"
  cmp "$work/recording" "$work/owner-recording"
  smoke_share_status 200 "$other_url"
  smoke_share_status 200 "$incident_url"
  replacement=$(smoke_create_share session "$2")
  [[ "$replacement" == "$status_url$replay"\?s=* && "$replacement" != "$replay_url" ]]
  smoke_share_status 200 "$replacement"
  smoke_page_links_denied
  printf 'The owner revoked the shared replay and recording; their own playback and the other shares still worked.\n'
}

smoke_page_links_denied() {
  local url
  test -s "$work/revoked-page-links" || return 1
  while IFS= read -r url; do
    smoke_share_status 404 "$url" || return 1
  done < "$work/revoked-page-links"
}

smoke_page_links_restored() {
  smoke_page_links_denied
  printf 'The cold restore retained the revoked replay and recording link state.\n'
}
