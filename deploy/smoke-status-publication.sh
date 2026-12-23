#!/usr/bin/env bash
# Sourced by smoke.sh. The temporary monitor checks the local centre, and is removed before the drill. Status
# pages are edited in place through REST with the owner's console session, as the console does: what is
# saved is public at once, and a change made against an older version of the configuration is refused.
# shellcheck disable=SC2154 # smoke.sh supplies the URLs, its work directory, owner_api and the read token.

smoke_public_components() {
  curl -fsS --max-time 15 "$status_url/status/status.json" |
    jq -ce '.components | map({name, title}) | sort_by(.name)'
}

smoke_public_maintenance() {
  curl -fsS --max-time 15 "$status_url/status/status.json" |
    jq -c --arg title "$1" --arg description "$2" 'any(.maintenance[]?; .title == $title and .description == $description)'
}

smoke_schedule_publication_maintenance() {
  local secret=$1 service=$2 title=$3 description=$4 start end body
  read -r start end < <(python3 - <<'PY'
from datetime import datetime, timedelta, timezone

now = datetime.now(timezone.utc).replace(microsecond=0)
print((now + timedelta(hours=2)).isoformat(), (now + timedelta(hours=3)).isoformat())
PY
)
  body=$(jq -cn --arg service "$service" --arg title "$title" --arg description "$description" \
    --arg start "$start" --arg finish "$end" \
    '{services: [$service], title: $title, description: $description, starts_at: $start, ends_at: $finish}')
  curl -fsS --max-time 15 "$status_url/api/v1/maintenance" \
    -H "Authorization: Bearer $secret" -H 'Content-Type: application/json' --data "$body" | jq -er '.id'
}

smoke_restore_starter_status_file() {
  if [[ -f "$work/starter-status-pages.yaml" ]]; then
    mv "$work/starter-status-pages.yaml" "$fixtures/catalog/status_pages.yaml"
  fi
}

smoke_first_status_private() {
  local name=$1 title=$2 maintenance=$3 description=$4 path response
  local body="$work/status-first-unpublished.html"
  curl -fsS --max-time 15 "$status_url/" > "$body"
  if grep -Fq -e "$name" -e "$title" -e "$maintenance" -e "$description" "$body"; then
    echo 'The signed-out landing page exposed the unpublished page or maintenance.' >&2
    return 1
  fi
  for path in /status /status.json "/status/$name" "/status/$name.json"; do
    response=$(curl -sS --max-time 15 -o "$body" -w '%{http_code}' "$status_url$path")
    if [[ "$response" != 404 ]] || grep -Fq -e "$name" -e "$title" -e "$maintenance" -e "$description" "$body"; then
      printf 'Expected HTTP 404 with no draft content on signed-out %s, got HTTP %s.\n' "$path" "$response" >&2
      return 1
    fi
  done
}

# The first status page of a centre that has none: its maintenance stays private until the page is saved.
smoke_first_status_page() {
  local name=first-reference-page title='First reference status page'
  local maintenance='First page private maintenance' description='Maintaining the reference centre before publication.'
  local canonical="$status_url/status/$name" maintenance_secret maintenance_id url body

  if [[ -f "$work/console-session.json" ]]; then
    jq -e 'any(.navigation[].Items[]; .Href == "/workspace/status-pages")' "$work/console-session.json" >/dev/null
  fi
  owner_api GET /config/status_pages | jq -e '.status_pages | length == 0' >/dev/null
  maintenance_secret=$(beacon token create smoke-first-publication -scopes maintenance:write -expires 1h)
  printf '::add-mask::%s\n' "$maintenance_secret"
  maintenance_id=$(smoke_schedule_publication_maintenance "$maintenance_secret" beacon "$maintenance" "$description")
  smoke_first_status_private "$name" "$title" "$maintenance" "$description"
  printf 'Maintenance on a monitor no page shows stayed private.\n'

  body=$(jq -nc --arg title "$title" '{title: $title, components: [{name: "services", title: "Services", services: ["beacon"]}]}')
  owner_api PUT "/config/status_pages/$name?note=first+reference+status+page" --data "$body" |
    jq -e '.version > 0' >/dev/null
  for url in "$canonical" "$status_url/status" "$status_url/"; do
    curl -fsS --max-time 15 "$url" > "$work/status-first-public.html"
    grep -Fq "<link rel=\"canonical\" href=\"$canonical\">" "$work/status-first-public.html"
    grep -Fq "$title" "$work/status-first-public.html"
    grep -Fq "$maintenance" "$work/status-first-public.html"
    grep -Fq "$description" "$work/status-first-public.html"
  done
  for url in "$canonical.json" "$status_url/status.json"; do
    curl -fsS --max-time 15 "$url" |
      jq -e --arg name "$name" --arg title "$title" --arg url "$canonical" --arg id "$maintenance_id" \
        --arg maintenance "$maintenance" --arg description "$description" '
        .name == $name and .title == $title and .url == $url and ([.components[].name] == ["services"]) and
        any(.maintenance[]?; .id == $id and .title == $maintenance and .description == $description)' >/dev/null
  done
  printf 'First status page and its maintenance are public on the named and default routes once saved.\n'

  curl -fsS --max-time 15 -X DELETE "$status_url/api/v1/maintenance/$maintenance_id" -H "Authorization: Bearer $maintenance_secret" >/dev/null
  beacon token revoke smoke-first-publication >/dev/null
}

smoke_first_status_restored() {
  test "$(curl -sS --max-time 15 -o /dev/null -w '%{http_code}' "$status_url/status/first-reference-page")" = 404
  test "$(curl -sS --max-time 15 -o /dev/null -w '%{http_code}' "$status_url/status/first-reference-page.json")" = 404
  curl -fsS --max-time 15 "$status_url/status.json" |
    jq -e '.name == "status" and ([.components[].name] | sort) == ["beacon", "website"] and
      all(.maintenance[]?; .title != "First page private maintenance")' >/dev/null
  printf 'The starter status page was restored before the component and outage drills.\n'
}

smoke_new_monitor_results() {
  curl -fsS --max-time 15 "$status_url/api/v1/monitors/$1" -H "Authorization: Bearer $read_token" |
    jq -e '[.location_results[] | select(.status == "up") | .location] | unique | sort == ["edge-1", "edge-2"]' >/dev/null
}

smoke_add_publication_monitor() {
  local service=$1 body
  body=$(jq -nc --arg id "$service" --arg url "$status_url/healthz" \
    '{id: $id, name: "Reference internal service", type: "http", target: $url, interval: 20, timeout: 10, severity: "info"}')
  owner_api POST "/monitors?note=reference+publication+monitor" --data "$body" |
    jq -e --arg id "$service" '.monitor.id == $id and .version > 0' >/dev/null
  wait_for 'Both probes passed the new monitor' 120 smoke_new_monitor_results "$service"
}

smoke_remove_publication_monitor() {
  owner_api DELETE "/monitors/$1?note=reference+publication+monitor" >/dev/null
  test "$(curl -sS --max-time 15 -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $read_token" \
    "$status_url/api/v1/monitors/$1")" = 404
}

# A component added to the starter page in place, with the maintenance of its monitor, and removed again.
smoke_status_publication() {
  local id=reference-component title='Reference test component' service=reference-internal-service
  local baseline expected page next config_version maintenance_secret maintenance_id response
  local maintenance_title='Reference private maintenance' maintenance_text='Replacing a component on the internal test service.'

  baseline=$(smoke_public_components)
  jq -e --arg id "$id" 'length > 0 and all(.[]; .name != $id)' <<< "$baseline" >/dev/null
  smoke_add_publication_monitor "$service"
  maintenance_secret=$(beacon token create smoke-publication -scopes maintenance:write -expires 1h)
  printf '::add-mask::%s\n' "$maintenance_secret"
  maintenance_id=$(smoke_schedule_publication_maintenance "$maintenance_secret" "$service" "$maintenance_title" "$maintenance_text")
  test "$(smoke_public_maintenance "$maintenance_title" "$maintenance_text")" = false
  printf 'Maintenance on a monitor the page does not show stayed off the signed-out status page.\n'

  page=$(owner_api GET /config/status_pages/status)
  config_version=$(owner_api GET /config/status_pages | jq -er '.version')
  next=$(jq -c --arg id "$id" --arg title "$title" --arg service "$service" \
    '.components += [{name: $id, title: $title, services: [$service]}]' <<< "$page")
  expected=$(jq -c --arg id "$id" --arg title "$title" '. + [{name: $id, title: $title}] | sort_by(.name)' <<< "$baseline")
  # A change made against an older version of the configuration is refused, and changes nothing.
  response=$(curl -sS --max-time 15 -X PUT -b "$work/cookies" -H "X-CSRF-Token: $owner_csrf" -H 'Content-Type: application/json' \
    -o "$work/status-conflict.json" -w '%{http_code}' --data "$next" "$status_url/api/v1/config/status_pages/status?if_version=$((config_version - 1))")
  test "$response" = 409
  jq -e '.code == "config.conflict"' "$work/status-conflict.json" >/dev/null
  test "$(smoke_public_components)" = "$baseline"
  owner_api PUT "/config/status_pages/status?if_version=$config_version&note=reference+component" --data "$next" >/dev/null
  test "$(smoke_public_components)" = "$expected"
  curl -fsS --max-time 15 "$status_url/status" > "$work/status-public.html"
  grep -Fq "$title" "$work/status-public.html"
  grep -Fq "$maintenance_title" "$work/status-public.html"
  grep -Fq "$maintenance_text" "$work/status-public.html"
  test "$(smoke_public_maintenance "$maintenance_title" "$maintenance_text")" = true
  printf 'The component and its monitor'"'"'s maintenance are public once the page is saved, and a stale save was refused.\n'

  owner_api PUT "/config/status_pages/status?note=reference+component+removed" --data "$page" >/dev/null
  test "$(smoke_public_components)" = "$baseline"
  curl -fsS --max-time 15 "$status_url/status" > "$work/status-after-removal.html"
  if grep -Fq "$title" "$work/status-after-removal.html"; then
    printf 'The temporary component is still visible after removal.\n' >&2
    return 1
  fi
  test "$(smoke_public_maintenance "$maintenance_title" "$maintenance_text")" = false
  curl -fsS --max-time 15 -X DELETE "$status_url/api/v1/maintenance/$maintenance_id" -H "Authorization: Bearer $maintenance_secret" >/dev/null
  beacon token revoke smoke-publication >/dev/null
  smoke_remove_publication_monitor "$service"
  printf 'Removing the component restored the page before the drill.\n'
}
