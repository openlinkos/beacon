#!/bin/sh
# Starts Beacon's try environment on this machine (docs/guide/quickstart.md): five containers, the whole
# loop, no domain and no certificate, everything on the loopback interface.
#   sh up.sh
# Idempotent: it makes what is missing (the demo machine's host key, the exported rules token and SSH CA
# public key from Beacon's database), starts what is down, imports the starter catalogue and monitors on
# first start, enrolls the probe, pins the demo machine's host key, and prints the one-time setup link.
# Stop and forget everything with: docker compose down -v
set -eu

cd "$(dirname "$0")"
start=$(date +%s)
say() { printf '%s\n' "$*"; }
die() { printf 'up.sh: %s\n' "$*" >&2; exit 1; }

command -v docker >/dev/null 2>&1 || die "Docker is not installed: https://docs.docker.com/engine/install/"
docker compose version >/dev/null 2>&1 || die "Docker Compose v2 is missing (docker compose version fails)"
command -v ssh-keygen >/dev/null 2>&1 || die "ssh-keygen is missing: install the OpenSSH client"

# 1. .env: the release to run
[ -f .env ] || cp .env.example .env

# 2. Local trial mounts for vmalert, probe and the demo container
mkdir -p secrets
[ -s secrets/demo-host-key ] || ssh-keygen -q -t ed25519 -N '' -C "beacon-try demo-host-key" -f secrets/demo-host-key
[ -f secrets/rules-token ] || : > secrets/rules-token
[ -f secrets/ssh-ca-key.pub ] || : > secrets/ssh-ca-key.pub
[ -f secrets/probe-edge-1.token ] || : > secrets/probe-edge-1.token
chmod 0644 secrets/rules-token secrets/ssh-ca-key.pub secrets/demo-host-key secrets/demo-host-key.pub secrets/probe-edge-1.token

# 3. Start VictoriaMetrics and Beacon first so Beacon initializes its database, SSH CA and rules token
say "Starting Beacon and VictoriaMetrics …"
docker compose up -d --quiet-pull victoriametrics beacon
say "Waiting for Beacon …"
i=0
while [ $i -lt 60 ]; do
  [ "$(docker inspect -f '{{.State.Health.Status}}' beacon-try 2>/dev/null)" = healthy ] && break
  sleep 2
  i=$((i + 1))
done
[ "$(docker inspect -f '{{.State.Health.Status}}' beacon-try 2>/dev/null)" = healthy ] ||
  die "Beacon is not healthy after 2 minutes: docker compose logs beacon"

docker compose exec -T beacon beacon config rules-token > secrets/rules-token ||
  die "could not read rules token: docker compose logs beacon"
docker compose exec -T beacon beacon machine ca > secrets/ssh-ca-key.pub ||
  die "could not read SSH CA public key: docker compose logs beacon"
chmod 0644 secrets/rules-token secrets/ssh-ca-key.pub

if [ "$(docker compose exec -T beacon beacon config history -limit 2 | wc -l)" -le 2 ]; then
  docker compose exec -T beacon beacon config import /etc/beacon -note "try environment" >/dev/null ||
    die "could not import the starter catalogue and monitors"
fi

# 4. Start vmalert and the demo machine (whose sshd trusts secrets/ssh-ca-key.pub), then enroll the probe and pin demo
say "Starting the rule engine and demo machine …"
docker compose up -d --build --quiet-pull vmalert demo
i=0
while [ $i -lt 30 ]; do
  [ "$(docker inspect -f '{{.State.Health.Status}}' beacon-try-demo 2>/dev/null)" = healthy ] && break
  sleep 2
  i=$((i + 1))
done
[ "$(docker inspect -f '{{.State.Health.Status}}' beacon-try-demo 2>/dev/null)" = healthy ] ||
  die "the demo machine is not healthy: docker compose logs demo"

docker compose exec -T beacon beacon enroll probe edge-1 -rotate > secrets/probe-edge-1.token ||
  die "could not enroll the probe: docker compose logs beacon"
chmod 0644 secrets/probe-edge-1.token
docker compose up -d --force-recreate --quiet-pull probe
say "Enrolled the probe location edge-1; it checks demo-web every 20 seconds."
if ! docker compose exec -T beacon beacon machine list 2>/dev/null | grep -q '^demo[[:space:]]'; then
  docker compose exec -T beacon beacon machine add demo demo:22 -replace >/dev/null &&
    say "Added the demo machine (host key pinned, account beacon)."
else
  say "The demo machine is added already."
fi

# 5. The entrance, and the first account
took=$(( $(date +%s) - start ))
say ""
say "Beacon's try environment is up (${took}s):"
say "  http://localhost:17001          the console (/workspace/), REST API (/api/v1) and MCP (/mcp)"
say "  http://localhost:18080          the demo service this environment watches"
if link=$(docker compose exec -T beacon beacon setup 2>/dev/null) && [ -n "$link" ]; then
  say ""
  say "Make the first account (an owner): open this one-time link within 30 minutes:"
  printf '  %s\n' "$link"
else
  say ""
  say "An account exists already (or 'beacon setup' failed; run it by hand to see why)."
  say "Sign in at http://localhost:17001/workspace/sign-in"
fi
