#!/usr/bin/env bash
# Sourced by the tests that install Beacon on a disposable runner.

# A check that stops a script names itself: the command, as the script has it and so without the secrets it holds,
# where it stands and what called it.
set -E
smoke_stopped() {
  local result=$1 command=$2 frame
  [[ $- == *e* ]] || return 0 # a failure that stops nothing
  printf 'Stopped (exit %s) at: %s\n' "$result" "$command" >&2
  for ((frame = 1; frame < ${#BASH_SOURCE[@]}; frame++)); do
    printf '  %s line %s\n' "${BASH_SOURCE[frame]##*/}" "${BASH_LINENO[frame - 1]}" >&2
  done
}
trap 'smoke_stopped "$?" "$BASH_COMMAND"' ERR

# Who has which port, for the output of a script that failed.
smoke_ports() {
  echo 'Listening on this runner:' >&2
  sudo ss -ltnup >&2 || true
}

# On some of GitHub's virtual machines their own proxy listens on 127.0.0.2:443, and then nothing can have
# 0.0.0.0:443 (https://github.com/actions/runner-images/issues/15496). The tests reach Caddy at 127.0.0.1, so that
# is where they publish it, on every machine alike.
smoke_https_on_loopback() { # smoke_https_on_loopback DIRECTORY: beside its compose.yaml
  sudo ss -H -ltnp 'sport = :443' | sed 's/^/On port 443 before Caddy: /'
  cat > "$1/compose.override.yaml" <<'YAML'
services:
  caddy:
    ports: !override ["127.0.0.1:80:80", "127.0.0.1:443:443", "127.0.0.1:443:443/udp"]
YAML
}
