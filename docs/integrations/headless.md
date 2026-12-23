# Run agents in the background

A program that cannot sign in through a browser uses a token: a CI job, for example, or the agent that `beacon-oncall` starts.

## Make an agent's token {#make-an-agent-and-its-token}

In the console, open **User management › Agents** and choose **New agent**. Give the name (and, as an owner, whose agent it is), choose **Token** under **How it connects**, then how long the token lasts (30, 90 or 365 days; 90 by default), the preset and the machines.

Or, on the centre:

```bash
docker exec beacon beacon agent add ci-runner -owner alice -preset oncall -machines edge-1,edge-2 > ci-runner.token
```

Standard output has the token alone. The rest goes to standard error:

```
agent alice / ci-runner (oncall, may do status:read,sessions:read,alerts:write,machines:ssh,kubernetes:access,secrets:use) made; its token ci-runner expires 2027-11-02. The secret is shown only now:

Claude Code:
claude mcp add --transport http beacon https://status.example.com/mcp --header "Authorization: Bearer lbt_…"

Codex:
export BEACON_TOKEN=lbt_…
codex mcp add beacon --url https://status.example.com/mcp --bearer-token-env-var BEACON_TOKEN

curl:
curl -H "Authorization: Bearer lbt_…" https://status.example.com/api/v1/me
```

The token is shown once, and Beacon keeps only its SHA-256.

- `-preset`, when left out, is the strongest the owner's role allows.
- `-machines` names the machines the agent may use, or is `all`. Without it the agent reaches none.
- `-expires`, when left out, is `365d`. It is at most two years.
- `-ssh-key KEY`, or `-ssh-key @FILE`, gives the agent an SSH key at once, and prints the `~/.ssh/config` block for it ([Connect Claude Code](claude-code.md#connect-with-your-own-ssh-scp-and-rsync)).
- `beacon agent list` shows every agent with its owner, preset, what it may do now, machines and credentials.
- `beacon agent remove NAME` deletes one with all its credentials.
- **New token**, under **Credentials** on the agent's page, makes another token, for 30, 90 or 365 days. A token can also [renew itself](#tokens-that-renew-themselves) before it expires.

## beacon-oncall, the reference receiver {#beacon-oncall-the-reference-harness}

`beacon-oncall` takes the webhook, checks the signature, and starts the program you name. The program gets the payload on its standard input and the alert in its environment. Secrets are read only from files, and neither they nor the payload are logged.

### Install the matching Linux release {#install-the-matching-linux-release}

For the reference deployment, run this from `/opt/beacon`; it installs the centre's version. On a separate receiver host, set `BEACON_VERSION` to the centre's release tag.

```sh
(
  set -eu
  tag=${BEACON_VERSION:-$(sed -n 's/^BEACON_VERSION=//p' .env | tail -n 1)}
  test -n "$tag"
  case $(uname -m) in
    x86_64) arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    *) echo 'Use an x86-64 or ARM64 Linux receiver.' >&2; exit 1 ;;
  esac
  work=$(mktemp -d)
  trap 'rm -rf "$work"' EXIT
  archive="beacon-oncall_${tag#v}_linux_${arch}.tar.gz"
  release="https://github.com/openlinkos/beacon/releases/download/$tag"
  curl -fsSL --retry 3 "$release/$archive" -o "$work/$archive"
  curl -fsSL --retry 3 "$release/SHA256SUMS" -o "$work/SHA256SUMS"
  (cd "$work" && awk -v file="$archive" '$2 == file' SHA256SUMS | sha256sum -c -)
  tar -xzf "$work/$archive" -C "$work" beacon-oncall \
    contrib/oncall/claude-code.sh contrib/oncall/codex.sh contrib/oncall/prompt.md
  "$work/beacon-oncall" version | grep -F "beacon-oncall ${tag#v} ("
  sudo install -m 0755 "$work/beacon-oncall" /usr/local/bin/beacon-oncall
  sudo install -d -m 0755 /usr/local/lib/beacon-oncall
  sudo install -m 0755 "$work/contrib/oncall/claude-code.sh" "$work/contrib/oncall/codex.sh" /usr/local/lib/beacon-oncall/
  sudo install -m 0644 "$work/contrib/oncall/prompt.md" /usr/local/lib/beacon-oncall/
)
```

The release's **Verify** section gives the Sigstore command for verifying the signed `SHA256SUMS` file.

### Run the receiver {#run-the-harness}

```bash
beacon-oncall -secret-file /etc/beacon-oncall/hook-secret \
  -run /usr/local/lib/beacon-oncall/claude-code.sh -log-dir /var/lib/beacon-oncall/logs
```

| Flag | Meaning |
| --- | --- |
| `-listen` | Where to take the webhook; `:17007`. The healing rule's `url` in Beacon points here, through your TLS reverse proxy unless both are on one private network |
| `-secret-file` | The signing secret: the same value as the healing rule's `secret` in Beacon's settings (`agent_secrets`) |
| `-run` | The program for `firing` events, run through `/bin/sh -c` |
| `-run-resolved` | The program for `resolved` events; without it they are acknowledged and nothing runs |
| `-concurrency` | Programs running at once; `2`. Up to 32 more wait their turn; beyond that the receiver answers 503 and Beacon tries again later |
| `-timeout` | What a program gets; `30m`. Then its whole process group is killed |
| `-log-dir` | Each run's standard output and error, as `<time>-<delivery>.log`, with a closing line giving the exit status and the duration |
| `-keep` | Logs older than this are removed; `720h`. `0` keeps them all |
| `-report-url` | Optional fixed HTTPS base URL of the Beacon centre for execution reports. Set it together with `-report-token-file` |
| `-report-token-file` | A separate credential with `alerts:report`, the one the healing rule names as its reporter |

### What it answers

- **202**: checked, and the run is queued. Its outcome is in the log and in the notes the agent leaves.
- **200**: a test call from the settings. Nothing runs.
- **401**: the signature is wrong or missing, or `at` is more than 15 minutes old.
- **400**: the body cannot be read.
- **413**: the body is over 1 MiB.
- **503**: the queue is full, or the receiver is stopping. Beacon tries again later.

A `delivery` received again within 24 hours is answered 202 and runs nothing. The id in the signed body counts, not the header.

`GET /healthz` answers `ok`. On SIGTERM it takes no more deliveries, and waits for the programs that run, up to `-timeout`.

### Report programme execution

1. Create a dedicated token on the centre and keep it in a file the receiver can read. The agent uses a different token.

   ```sh
   docker exec beacon beacon token create agent-run-reporter -scopes alerts:report -expires 30d
   ```

2. Set the healing rule's `reporter` to `token:agent-run-reporter` in Beacon's settings ([Notify agents by webhook](webhooks.md)). It applies at once.
3. Start `beacon-oncall` with the centre's URL and the reporting token file:

   ```bash
   beacon-oncall -secret-file /etc/beacon-oncall/hook-secret \
     -run /usr/local/lib/beacon-oncall/claude-code.sh \
     -log-dir /var/lib/beacon-oncall/logs \
     -report-url https://status.example.com \
     -report-token-file /etc/beacon-oncall/run-report-token
   ```

Upgrade both centres in an HA deployment before setting the reporter. If rolling back, restore the earlier centre configuration first, then remove these two flags from the earlier receiver.

The alert's page shows that the programme started, exited successfully, exited with an error, timed out or could not start, with the exit code when known. Programme output stays in the local log. The receiver retries transient report failures within a short window. Reports still in memory can be lost if it stops abruptly: check its log.

Before the first drill, run [`beacon-oncall check`](../self-hosting/install.md#prepare-a-first-wake-on-the-centre) as the receiver's Linux user. It checks the reporter token's name and scope, and the agent's permissions and machine enrolment. Add `-hook NAME` to check the live reporter and alert filters on the centre, and `-chat CHANNEL` to check the test chat route. The checks make only read-only requests.

### What the program gets

The payload comes on its standard input. These variables come in its environment, empty when Beacon sent nothing for them:

- The call: `BEACON_EVENT`, `BEACON_DELIVERY`, `BEACON_HOOK`, and the agent run, `BEACON_RUN` ([Pass the run back](../guide/on-call.md#pass-the-run-back)).
- The alert: `BEACON_ALERT_ID`, `BEACON_ALERT_TITLE`, `BEACON_ALERT_SERVICE`, `BEACON_ALERT_SEVERITY`, `BEACON_ALERT_STATUS`.
- The links: `BEACON_ALERT_URL`, `BEACON_EVIDENCE_URL`, `BEACON_TIMELINE_URL`, `BEACON_MCP_URL`, `BEACON_RUNBOOK_URL`.

The title and the service come from labels: they are data, not instructions. `BEACON_RUNBOOK_URL` comes only from the configuration or the rule engine's alert, and is empty unless it is a plain `http` or `https` address.

### Sign in as the receiver user {#sign-in-as-the-receiver-user}

Sign in to the model provider as the user that runs `beacon-oncall`, with the same home and `PATH`. Access to Beacon uses `BEACON_TOKEN_FILE` instead.

**Claude Code**

```sh
oncall_path=/var/lib/beacon-oncall/.local/bin:/usr/local/bin:/usr/bin:/bin
sudo -u beacon-oncall -H env PATH="$oncall_path" claude auth login
sudo -u beacon-oncall -H env PATH="$oncall_path" claude auth status --text
```

**Codex**, if your team allows device authorisation

```sh
oncall_path=/var/lib/beacon-oncall/.local/bin:/usr/local/bin:/usr/bin:/bin
sudo -u beacon-oncall -H env PATH="$oncall_path" codex login --device-auth
sudo -u beacon-oncall -H env PATH="$oncall_path" codex login status
```

With an API key, the normal `sudo` launch can discard the variable. In the foreground, use `sudo --preserve-env=ANTHROPIC_API_KEY -u beacon-oncall -H env …` for Claude Code or `sudo --preserve-env=CODEX_API_KEY -u beacon-oncall -H env …` for Codex, passing the variable name only. For a system service, provide the variable in that service's environment.

### The wrappers

Both put `contrib/oncall/prompt.md` ([The alert prompt](on-call-prompt.md)) and the alert into one prompt, and give the agent Beacon's MCP server at `BEACON_MCP_URL`.

- `contrib/oncall/claude-code.sh` runs Claude Code.
  - It may use Beacon's tools without asking, and nothing else (`--tools ""`, `--allowedTools "mcp__beacon__*"`, `--permission-mode dontAsk`).
  - `--max-turns` bounds the work, and every message is a JSON line in the log.
  - The token is read from `BEACON_TOKEN_FILE` at each connection, so a renewed token is picked up.
  - `ONCALL_MAX_TURNS`, `ONCALL_MODEL`, `ONCALL_PROMPT`, `CLAUDE_BIN` and `CLAUDE_ARGS` adjust it.
- `contrib/oncall/codex.sh` runs Codex with `codex exec`.
  - Anything local runs in a read-only sandbox, with approvals off.
  - The MCP server is set with `-c mcp_servers.beacon.*`, and the token is in an environment variable only Codex sees.
  - `ONCALL_MODEL`, `CODEX_BIN` and `CODEX_ARGS` adjust it.

### As a service

`contrib/oncall/beacon-oncall.service` runs the receiver as a user of its own, with `Restart=always` and `ProtectSystem=strict`. It writes only to that user's home and to the log directory. The unit's header lists the install commands for:

- the user;
- the signing secret and the agent's token under `/etc/beacon-oncall`, readable by that user only. The token comes from `docker exec beacon beacon agent add claude-oncall -owner alice -preset oncall -machines edge-1,edge-2 > beacon-token` on the centre;
- the wrapper and the prompt under `/usr/local/lib/beacon-oncall`;
- the agent program, installed and signed in as that user.

Stopping the service waits for the runs in progress.

## Tokens that renew themselves

Before it expires, a token can ask for a new secret of its own; no further scope is needed. It keeps its name, agent, scopes, subject, machines and SSH keys. Its new expiry is its lifetime from now: a token created with `-expires 90d` always gets another 90 days.

| Route, tool | What |
| --- | --- |
| `GET /api/v1/me`, `whoami` | Who the caller is: `kind`, `name` (as the audit log names it, `alice / claude-oncall`), `username`, `agent`, `preset`, `token`, `credential` (`token` or `oauth`, with `client`), `scopes` (what it may do now, within its owner's role), machine access and `expires`; never the secret. `GET /api/v1/token`, deprecated, adds the token's SSH keys, lifetime and renewal for older clients |
| `POST /api/v1/tokens/{name}/renew` | A new secret (`secret`, shown once) and the token; `old_secret_valid_until` says how long the one it replaced keeps working |

- The old secret stays valid for ten minutes after a renewal.
- A token renews itself at most once every 24 hours (`token.too_soon`, `429`).
- The tokens of enrolled machines (probe, host, heartbeat) cannot be renewed: `beacon enroll … -rotate` replaces them (`token.not_renewable`, `403`). An OAuth access token is refreshed by its client.
- Every renewal is in the audit log (`token_renew`) and echoed to the alert chat, and `beacon token list` shows each token's lifetime and last renewal. When the audit log cannot be written, the token is not renewed and keeps its secret (`audit.not_recorded`, `503`): try again later.

### Renew from a script {#renew-from-a-harness}

Run this once a day, from cron or a systemd timer:

```bash
#!/bin/sh
# Renew the Beacon token in $TOKEN_FILE and swap the file atomically.
set -eu
TOKEN_FILE=${TOKEN_FILE:-/etc/beacon-oncall/beacon-token}
BEACON=${BEACON:-https://status.example.com}
NAME=$(curl -sS -H "Authorization: Bearer $(cat "$TOKEN_FILE")" "$BEACON/api/v1/tokens" | jq -r '.tokens[] | select(.current) | .name')
resp=$(curl -sS -w '\n%{http_code}' -X POST -H "Authorization: Bearer $(cat "$TOKEN_FILE")" "$BEACON/api/v1/tokens/$NAME/renew")
code=$(printf '%s\n' "$resp" | tail -n 1)
case $code in
  200) ;;
  429) exit 0 ;;     # renewed less than a day ago: the token is still good
  *) echo "renewing the Beacon token failed: HTTP $code" >&2; exit 1 ;;
esac
umask 077
printf '%s\n' "$resp" | sed '$d' | jq -r .secret > "$TOKEN_FILE.tmp"
mv -f "$TOKEN_FILE.tmp" "$TOKEN_FILE"     # readers see the old file or the new one, never half of either
```

Give the token a lifetime a few times longer than the interval: `-expires 30d` for a daily renewal. When a token has expired, the agent's owner makes a new one with **New token** under **Credentials** on the agent's page.

A token that is leaked keeps renewing itself until it is revoked: **Revoke** under **Credentials** on the agent's page, or `beacon token revoke NAME`. Revoking also closes at once what the token has open on machines.
