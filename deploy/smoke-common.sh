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

# What a test reports, with the seconds since its script set start.
passed() { printf '%4ds  %s\n' "$((SECONDS - start))" "$*"; }
wait_for() { # wait_for DESCRIPTION SECONDS COMMAND...
  local description=$1 deadline=$((SECONDS + $2))
  shift 2
  until "$@"; do
    if ((SECONDS >= deadline)); then
      printf 'Timed out: %s\n' "$description" >&2
      return 1
    fi
    sleep 2
  done
  passed "$description"
}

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

# A block of commands, or a file, that a page of the documentation gives: the standard input, which must stand there
# word for word, printed. So the tests run what the pages say, and neither changes without the other. BEACON_DOCS is
# another docs folder to compare with.
on_page() { # on_page PAGE
  local docs=${BEACON_DOCS:-$(dirname "${BASH_SOURCE[0]}")/../docs}
  python3 -I - "$docs" "$1" "$(cat)" <<'PYTHON'
import pathlib, re, sys, textwrap
docs, page, block = pathlib.Path(sys.argv[1]), sys.argv[2], sys.argv[3].strip()
if (docs / "self-hosting").is_dir():  # the site before these pages
    print(f"::notice::docs/{page} is not here yet: its commands are not compared", file=sys.stderr)
else:
    text = (docs / page).read_text(encoding="utf-8")
    blocks = re.findall(r"^ *```\w*\n(.*?)^ *```", text, re.S | re.M)
    if block not in [textwrap.dedent(b).strip() for b in blocks]:
        sys.exit(f"docs/{page} does not say this (any more):\n{block}")
print(block)
PYTHON
}

# A machine of this runner that trusts Beacon's certificates, enrolled as target, and first-person's way to it.
# Beacon's containers run and $work is the test's directory; $work/sshd.pid is the server's.
smoke_machine() {
  local host
  # shellcheck disable=SC2154 # the test that calls it has it
  host=$(docker network inspect beacon_default --format '{{(index .IPAM.Config 0).Gateway}}')
  if [[ ! -x /usr/sbin/sshd ]]; then
    sudo apt-get -qq update
    sudo apt-get -y -qq install openssh-server >/dev/null
  fi
  ssh-keygen -q -t ed25519 -N '' -f "$work/host_key"
  docker compose exec -T beacon beacon machine ca > "$work/ca.pub"
  cat > "$work/sshd.conf" <<CONFIG
ListenAddress $host
Port 22300
HostKey $work/host_key
PidFile $work/sshd.pid
TrustedUserCAKeys $work/ca.pub
AuthenticationMethods publickey
PasswordAuthentication no
UsePAM no
CONFIG
  /usr/sbin/sshd -f "$work/sshd.conf" -E "$work/sshd.log"
  docker compose exec -T beacon beacon machine add target "$host:22300" -user "$(id -un)" >/dev/null
  docker compose exec -T beacon beacon access add -name 'First person' -subjects user:first-person -machines target >/dev/null
}
