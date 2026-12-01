#!/bin/sh
# Installs or updates Beacon's reference deployment on this machine (deploy/README.md; docs/self-hosting/install.md walks
# through the first half hour).
#   sudo ./install.sh                                              asks for the host names and the ACME address
#   sudo env STATUS_HOST=… METRICS_HOST=… ACME_EMAIL=… ./install.sh    unattended
# Idempotent: it makes what is missing (.env, the rules token export for vmalert, the host names in the starter
# monitors), validates, pulls, starts Beacon, checks and imports the starter catalogue and monitors on first start,
# starts vmalert and Caddy, waits for health and prints the next steps. All runtime settings live in Beacon's
# database.
set -eu

cd "$(dirname "$0")"
start=$(date +%s)
say() { printf '%s\n' "$*"; }
die() { printf 'install.sh: %s\n' "$*" >&2; exit 1; }

[ "$(id -u)" = 0 ] || die "run it as root (sudo ./install.sh): the rules token file belongs to uid 65532"
command -v docker >/dev/null 2>&1 || die "Docker is not installed: https://docs.docker.com/engine/install/"
docker compose version >/dev/null 2>&1 || die "Docker Compose v2 is missing (docker compose version fails)"

# 1. .env: Beacon's version, the two host names, the ACME address
[ -f .env ] || cp .env.example .env
value() { sed -n "s/^$1=//p" .env | tail -n 1; }
set_value() { # set_value NAME VALUE: in .env
  if grep -q "^$1=" .env; then
    sed "s|^$1=.*|$1=$2|" .env > .env.tmp && cat .env.tmp > .env && rm -f .env.tmp
  else
    printf '%s=%s\n' "$1" "$2" >> .env
  fi
}
pick() { # pick NAME CURRENT EXAMPLE PROMPT: the environment, else .env unless it still holds the example, else ask
  v=$2
  [ -n "$v" ] || v=$(value "$1")
  [ "$v" != "$3" ] || v=""
  if [ -z "$v" ]; then
    [ -t 0 ] || die "$1 is not set: put it in .env or in the environment"
    printf '%s: ' "$4" >&2
    read -r v
  fi
  [ -n "$v" ] || die "$1 is required"
  set_value "$1" "$v"
  printf '%s\n' "$v"
}
STATUS_HOST=$(pick STATUS_HOST "${STATUS_HOST:-}" status.example.com \
  "Host name for people and agents (the API, MCP, pages and SSH channel), such as status.example.com") || exit 1
METRICS_HOST=$(pick METRICS_HOST "${METRICS_HOST:-}" metrics.example.com \
  "Host name for machines (the gateway), such as metrics.example.com") || exit 1
ACME_EMAIL=$(pick ACME_EMAIL "${ACME_EMAIL:-}" "" "Address for Let's Encrypt's notices about the certificates") || exit 1
case "$ACME_EMAIL" in
  *@example.com | *@example.net | *@example.org) die "Let's Encrypt refuses example.com addresses; use a real one" ;;
  *@*) ;;
  *) die "ACME_EMAIL must be an address" ;;
esac
[ "$STATUS_HOST" != "$METRICS_HOST" ] || die "the two host names must differ: Caddy routes by name"
version=$(value BEACON_VERSION)
[ -n "$version" ] || die "BEACON_VERSION is not set in .env"

# 2. vmalert's rules-token mount file (owner 65532, mode 0400). Beacon generates and encrypts all keys and tokens
#    in its own database on first start; install.sh exports the rules token here once Beacon is up.
install -d -o 65532 -g 65532 -m 0750 secrets
[ -f secrets/rules-token ] || install -o 65532 -g 65532 -m 0400 /dev/null secrets/rules-token
chown 65532:65532 secrets/rules-token
chmod 0400 secrets/rules-token

# 3. The starter monitors' host names, where the files still carry the example ones
for f in monitors/*.yaml; do
  if grep -q -e 'status\.example\.com' -e 'metrics\.example\.com' "$f"; then
    sed -e "s/status\.example\.com/$STATUS_HOST/g" -e "s/metrics\.example\.com/$METRICS_HOST/g" "$f" > "$f.tmp" &&
      cat "$f.tmp" > "$f" && rm -f "$f.tmp"
  fi
done

# 4. Validate before starting anything: the compose file, the Caddyfile and the rules. Beacon checks the
#    catalogue and the monitors itself before it imports them (below).
say "Validating with the images of $version …"
docker compose config -q || die "compose.yaml or .env is wrong (docker compose config says why)"
if [ "${BEACON_SKIP_PULL:-0}" != "1" ]; then
  docker compose pull -q || die "could not pull the images"
fi
docker compose run --rm --no-deps -T caddy caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile >/dev/null 2>&1 ||
  die "the Caddyfile does not validate: docker compose run --rm --no-deps caddy caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile"
docker compose run --rm --no-deps -T vmalert -dryRun -rule='/etc/vmalert/rules/*.yml' >/dev/null 2>&1 ||
  die "the rules do not validate: docker compose run --rm --no-deps vmalert -dryRun -rule='/etc/vmalert/rules/*.yml'"

# 5. Ensure the compose network carries its fixed subnet so Caddy keeps the one address Beacon trusts.
want=$(docker compose config | sed -n 's/^[ -]*subnet: *//p' | head -n 1)
have=$(docker network inspect beacon -f '{{range .IPAM.Config}}{{.Subnet}} {{end}}' 2>/dev/null || true)
if [ -n "$want" ] && [ -n "$have" ]; then
  case " $have " in
  *" $want "*) ;;
  *)
    say "The compose network predates its fixed subnet ($want): recreating it"
    docker compose down --remove-orphans
    ;;
  esac
fi

# Start VictoriaMetrics and Beacon first so Beacon initializes its database, keys and rules token.
docker compose up -d --remove-orphans victoriametrics beacon
say "Waiting for Beacon …"
i=0
while [ $i -lt 60 ]; do
  [ "$(docker inspect -f '{{.State.Health.Status}}' beacon 2>/dev/null)" = healthy ] && break
  sleep 2
  i=$((i + 1))
done
[ "$(docker inspect -f '{{.State.Health.Status}}' beacon 2>/dev/null)" = healthy ] ||
  die "Beacon is not healthy after 2 minutes: docker compose logs beacon"

# Sync vmalert's bearer token from Beacon's database and import the starter catalogue and monitors on first start,
# after a dry run that checks them as the import will.
rules_changed=0
t=$(mktemp)
docker exec beacon beacon config rules-token > "$t" || { rm -f "$t"; die "could not read rules token from Beacon"; }
if ! cmp -s "$t" secrets/rules-token; then
  install -o 65532 -g 65532 -m 0400 "$t" secrets/rules-token
  rules_changed=1
fi
rm -f "$t"
if [ "$(docker exec beacon beacon config history -limit 2 | wc -l)" -le 2 ]; then
  docker exec beacon beacon config import /etc/beacon -dry-run >/dev/null ||
    die "the starter catalogue and monitors do not validate: docker exec beacon beacon config import /etc/beacon -dry-run"
  docker exec beacon beacon config import /etc/beacon -note "initial reference installation" >/dev/null ||
    die "could not import the starter catalogue and monitors"
fi

docker compose up -d --remove-orphans vmalert caddy
if [ "$rules_changed" = 1 ]; then
  docker compose restart vmalert >/dev/null
fi

say "Waiting for all containers to be healthy …"
healthy=0
i=0
while [ $i -lt 90 ]; do
  healthy=1
  for c in beacon beacon-victoriametrics beacon-vmalert beacon-caddy; do
    [ "$(docker inspect -f '{{.State.Health.Status}}' "$c" 2>/dev/null)" = healthy ] || { healthy=0; break; }
  done
  [ $healthy = 1 ] && break
  sleep 2
  i=$((i + 1))
done
[ $healthy = 1 ] || die "not every container is healthy after 3 minutes: docker compose ps; docker compose logs"

# 6. Check the loop: the gateway answers (401 without a token), and the rule engine's Watchdog reached it
metrics() { docker compose exec -T caddy wget -q -O - "$1" 2>/dev/null || true; }
code=$(docker compose exec -T caddy wget -q -S -O /dev/null http://beacon:17006/api/v1/targets 2>&1 | sed -n 's/^ *HTTP\/[0-9.]* \([0-9]*\).*/\1/p' | tail -n 1)
[ "$code" = 401 ] || die "the gateway does not answer as expected (401 without a token; got '${code:-nothing}')"
sent=0
i=0
while [ $i -lt 12 ]; do
  if metrics http://beacon:17001/metrics | grep -Eq '^beacon_gateway_requests_total\{[^}]*route="alerts"[^}]*code="200"'; then
    sent=1
    break
  fi
  sleep 10
  i=$((i + 1))
done
[ $sent = 1 ] || die "the rule engine's alerts have not reached the gateway in 2 minutes: docker compose logs vmalert"

took=$(( $(date +%s) - start ))
say ""
say "Beacon is up (${took}s)."
say "  https://$STATUS_HOST          the console (/workspace/), REST API (/api/v1), MCP (/mcp) and status pages"
say "  https://$METRICS_HOST         the gateway for machines"
say "  $STATUS_HOST:17002            the SSH channel"
say ""
say "Next (docs/self-hosting/install.md has the details and how long each takes); run these from this directory:"
say "  1. Create your owner account (open the link it prints), then add a notification channel in the console:"
say "       docker exec beacon beacon setup"
say "  2. A probe location (edge-1 is in catalog/locations.yaml; add yours in the console or through the API):"
say "       probe_token=\$(mktemp)"
say "       docker exec beacon beacon enroll probe edge-1 > \"\$probe_token\""
say "     then on that machine, with probe/ and the private token file copied over:"
say "       sh probe/install.sh -gateway https://$METRICS_HOST -token-file edge-1.token"
say "  3. A machine people and agents may reach (prints the lines its sshd needs):"
say "       docker exec beacon beacon machine add NAME HOST"
say "  4. Connect your AI agent:"
say "       claude mcp add --scope user --transport http beacon https://$STATUS_HOST/mcp"
say "     and /mcp in Claude Code to sign it in through the browser; a headless agent gets a token with"
say "       docker exec beacon beacon agent add NAME -owner YOU -preset oncall"
