# On a server

Starting from a bare Linux machine, install the centre, one probe location and one machine, then run a drill. For a trial only, [try it on your laptop](../guide/quickstart.md).

Run the centre's commands from `/opt/beacon`. Use `sudo` with `docker` if your user needs it to access the Docker socket. Run workstation commands as your own user.

## 0. What you need

- **The centre**, the machine Beacon runs on: Linux with 2 CPUs, 4 GB of memory and 40 GB of disk; [Docker Engine](https://docs.docker.com/engine/install/) with Docker Compose v2; the OpenSSH client (`ssh-keygen`).
- **Two DNS names** pointing at the centre:
  - one for people and agents: `status.example.com` below. It serves the API, MCP, the console, the status page, and the SSH channel on port 17002.
  - one for machines: `metrics.example.com`, the gateway the probes report to.
- **Open ports.** Ports 80 and 443 must be reachable from the Internet, for Let's Encrypt and for the traffic. Port 17002 must be reachable from wherever your people and agents are.
- **An e-mail address** Let's Encrypt can write to about the certificates. It must be a real one: the installer refuses `example.com` addresses.
- **A small machine for a probe location**: any Linux with systemd, on x86_64 or arm64, with 64 MB of memory to spare. A VPS where your users are is best.
- **A machine to sign in to**, which the centre can reach on its SSH port. The probe machine will do.
- **An agent** on a workstation with a browser, to sign it in ([step 4](#4-the-first-agent)). To have an agent notified of alerts, prepare a receiver the centre can reach and an agent CLI that can run under the receiver's Linux account. The example on the centre uses `curl`, `jq`, `sha256sum` and `openssl`.
- **A test destination** for notifications to people, which you will add as a [notification channel](../guide/monitoring.md#channels): a Slack incoming webhook, a Telegram bot, or a receiver of the signed JSON webhook that relays to a test chat. If you use a Feishu or Lark app, arrange to add its bot and have its version and callback subscription approved.

## 1. Install the centre

**Fetch the reference deployment.** On the centre, fetch it and look at the release it names:

```bash
git clone https://github.com/openlinkos/beacon.git
sudo cp -r beacon/deploy /opt/beacon && cd /opt/beacon
grep BEACON_VERSION .env.example
```

Keep the release pinned by `BEACON_VERSION` for the first installation: the shipped rules, monitors and probe installer match it. To change versions later, see [Upgrades](upgrade.md).

**Run the installer:**

```bash
sudo ./install.sh
```

The script asks for the two host names and the e-mail address. To run it unattended, give them in the environment: `sudo env STATUS_HOST=… METRICS_HOST=… ACME_EMAIL=… ./install.sh`.

It copies `.env.example` to `.env`, starts Beacon, VictoriaMetrics, vmalert and Caddy, imports the starter catalogue and monitors, and waits until all four containers are healthy. It usually takes one to two minutes. At the end it prints this, then the next steps:

```
Validating with the images of v0.3.0-rc.64 …
Waiting for Beacon …
Waiting for all containers to be healthy …

Beacon is up (69s).
  https://status.example.com          the console (/workspace/), REST API (/api/v1), MCP (/mcp) and status pages
  https://metrics.example.com         the gateway for machines
  status.example.com:17002            the SSH channel
```

**Check both host names**, from anywhere:

```bash
curl https://status.example.com/healthz          # ok
curl https://metrics.example.com/api/v1/targets  # {"code":"auth.required",…}: refused without a token, as it should be
```

Then open `https://status.example.com/` in a browser. It is the example status page, saying **No data yet** until the first probe reports ([step 2](#2-the-first-probe)).

There is no notification channel yet, so alerts are only recorded and shown in the console, the API and MCP.

If it does not go like this:

- **`install.sh: …` and it stops**: the message says what is missing (root, Docker, Compose v2, a real e-mail address, two different host names). Or it says which file does not validate, with the command that shows why.
- **`curl` fails on TLS**: the first certificate takes up to a minute after the start. If it still fails, check that both names resolve to the centre and that ports 80 and 443 are open. `docker compose logs caddy` says what Let's Encrypt answered.

[deploy/README.md](https://github.com/openlinkos/beacon/blob/main/deploy/README.md) says where each file of the deployment is.

## 2. The first probe

Nothing is checked until a probe location reports. Install the first one where your users are. Beacon can also check from the centre itself; the reference deployment starts with that switched off ([Beacon's own location](probes.md#beacons-own-location)).

**Enrol the location.** The starter catalogue holds one location to install, `edge-1`. On the centre, enrol it and save the one-time token into a private temporary file:

```bash
edge_1_token=$(mktemp)
docker exec beacon beacon enroll probe edge-1 > "$edge_1_token"
```

You should see `enrolled probe-edge-1 (probe:write, expires …); the token above is not shown again`. The file at `$edge_1_token` holds a line starting with `lbt_`.

**Install the probe.** Transfer `/opt/beacon/probe/` and the file at `$edge_1_token` to a private directory on the probe machine over SSH. Save the file as `edge-1.token` there. From that directory, run this as root:

```bash
sh probe/install.sh -gateway https://metrics.example.com -token-file edge-1.token
```

It ends with:

```
edge-1: beacon-probe beacon …; installed: token agent.env beacon-probe beacon-probe.service beacon-heartbeat; 13 MB resident
the gateway at https://metrics.example.com accepted the first push; the location's results arrive every minute
```

Once the first push succeeds, remove the temporary file on the centre and its transferred copy. The probe uses the copy installed at `/etc/beacon-probe/token`.

More locations come the same way: put each in the catalogue, enrol it and install its probe ([Probe locations](probes.md)). Beacon's own location is a setting, not part of the files, so importing them leaves it alone.

**Check what arrives.** Once you have an account ([step 4](#4-the-first-agent)), the console's **Monitors** page shows each monitor's state and each location's latest result. VictoriaMetrics' own UI is on the centre at `http://127.0.0.1:8428/vmui`. From your workstation, reach it through `ssh -N -L 8428:127.0.0.1:8428 centre`. `probe_success` has one series per location and monitor, 1 for success.

## 3. The first machine

**Add the machine.** On the centre:

```bash
docker exec beacon beacon machine add edge-1 edge-1.example.net -note "the first probe machine"
```

Beacon connects once and pins the machine's host key; from then on it refuses any other key for this machine. Then it prints what the machine needs:

```
added edge-1 at edge-1.example.net:22 as beacon; its host key is SHA256:…
On the machine, as root, if not done yet (Beacon's certificates are trusted for beacon alone):
  echo 'ssh-ed25519 AAAA… beacon-ca' > /etc/ssh/beacon_ca.pub
  printf 'Match User beacon\n  TrustedUserCAKeys /etc/ssh/beacon_ca.pub\nMatch all\n' > /etc/ssh/sshd_config.d/beacon.conf
  id beacon >/dev/null 2>&1 || useradd -m -s /bin/bash -p '*' beacon
  sshd -t && systemctl reload ssh
(see docs/guide/machines.md for sudo and for PerSourcePenaltyExemptList)
```

**On the machine, as root**, run the first three lines printed by `machine add`. They configure the certificate authority (CA) that signs each short-lived connection and create the account those certificates name. Check that `sshd_config` includes `/etc/ssh/sshd_config.d/*.conf`, then run `sshd -t`. Once it passes, reload `ssh` on Debian or Ubuntu, or `sshd` on distributions such as RHEL.

If `machine add` fails with `the machine cannot be reached`, the centre cannot open a connection to the machine's SSH port. Allow it in the machine's firewall. For a machine behind NAT, add it the other way round, as [Machines behind NAT](../guide/machines.md#machines-behind-nat) describes.

Make two more settings:

- **Limit what the `beacon` account may do.** Its rights on the machine decide what people and agents can do once signed in. Give it only what the work needs, for example in `/etc/sudoers.d/beacon`: `beacon ALL=(root) NOPASSWD: /usr/bin/systemctl restart beacon-probe, /usr/bin/journalctl`.
- **Exempt the centre from OpenSSH's penalties** if the machine supports `PerSourcePenaltyExemptList` (introduced in 9.8). Add `PerSourcePenaltyExemptList 203.0.113.7` to `beacon.conf` with the centre's source address, then validate and reload sshd.

[Manage machines](../guide/machines.md) has the rest.

## 4. The first account {#4-the-first-agent}

On the centre, run `docker exec beacon beacon setup`. Open the one-time link it prints on your workstation and create the owner account. If the centre already has an owner, sign in at `https://status.example.com/workspace` and use that account instead.

### Choose what users see {#choose-what-users-see}

1. In **Monitors**, add an HTTP monitor. Name it and enter a healthy HTTP or HTTPS endpoint that the probe machine can reach, checked from every probe location, then save. After a check interval, its page shows a result from each location. See [Add a monitor](../guide/monitoring.md#add-an-http-monitor) for the settings.
2. In **Status pages**, open the existing `status` page, add the monitor you just added with **Add monitors**, and give its component a public title such as `API`. Check the incident updates and maintenance that will become visible.
3. Choose **Publish**, then open `https://status.example.com/status` in a signed-out browser and check the new component. Remove the example components you do not want. Leave at least one component on the page and keep `drill` out of it.

For a separate page, follow [Create a public page](../guide/status-pages.md#create-a-public-page).

### Connect the first machine {#connect-yourself-and-the-agent}

**Check the machine from Beacon.** Open **Machines**, select `edge-1` and press **Check SSH** ([Check machine SSH](../guide/machines.md#check-machine-ssh)). **Machine SSH is ready** confirms that the pinned host key matched and the machine accepted Beacon's certificate.

**Check personal SSH.** Follow [Connect as yourself](../guide/machines.md#connect-as-yourself) to register your personal key and run `hostname` on `edge-1`. Replay the session in **Sessions** and check that it shows your username.

**Connect the agent's MCP client.** On the workstation, follow [Codex's MCP sign-in](../integrations/codex.md) if you use Codex. For Claude Code, add the server and sign in through the browser:

```bash
claude mcp add --transport http --scope user beacon https://status.example.com/mcp
claude mcp login beacon
```

You can also authenticate by selecting `beacon` in `/mcp` inside Claude Code. Then check it:

1. **On Beacon's consent page**, choose the **User** preset and select `edge-1`.
2. **Ask the agent** to call Beacon's `whoami`, and then `run_command` on `edge-1` with the command `hostname`.
3. **Open its replay** in **Sessions** and check that the actor is `person / agent`.

The MCP client needs no SSH key of its own. For the agent's own `ssh` and `scp`, set up a [separate agent key](../integrations/claude-code.md#connect-with-your-own-ssh-scp-and-rsync).

- Roles and invitations are in [Invite your team](../guide/people.md).
- Codex, other clients and headless agents with tokens are in [Integrations](../integrations/index.md).

## 5. The first drill

Use the fresh instance from this guide or a separate test instance.

1. **Add the destination.** In the console, open **Monitoring › Notification channels** and add your test destination: Slack, a signed JSON webhook to a receiver you run that relays to your test group, Telegram, or another of the [kinds Beacon sends to](../guide/monitoring.md#channels).
2. **Tick Default for new monitors**, so that the drill, whose monitor names no channels, reaches it.
3. **Test it.** Press **Send a test**: the message must arrive in the destination.

For the [Feishu or Lark app](../integrations/feishu.md), set it up in **Monitoring › Notification channels** (or `PATCH /api/v1/settings/alerting`) with its test chat, and choose **Feishu app** under **Critical alerts go to** in **Monitoring › Notification rules** (`escalation.critical.channel: app`). Keep `public_url` reachable by the testers.

### Let an agent handle the drill {#prepare-a-first-wake-on-the-centre}

[Install the matching `beacon-oncall` release](../integrations/headless.md#install-the-matching-linux-release). The example below uses the private Docker bridge and Claude Code. You can also [use your own receiver or agent](../guide/on-call.md#wake-an-agent).

**Prepare the account and credentials.** Change `alice` to your Beacon username from step 4. Keep the agent limited to the enrolled test machine `edge-1`: `-machines edge-1` gives it an access rule of its own for that machine alone. The separate Linux user `beacon-oncall` will run the receiver and the agent CLI.

```sh
(
  set -eu
  umask 077
  id beacon-oncall >/dev/null 2>&1 || sudo useradd --system --user-group --home-dir /var/lib/beacon-oncall --create-home --shell /usr/sbin/nologin beacon-oncall
  sudo install -d -m 0750 -o beacon-oncall -g beacon-oncall /var/lib/beacon-oncall/logs
  sudo install -d -m 0750 -o root -g beacon-oncall /etc/beacon-oncall
  work=$(mktemp -d)
  trap 'rm -rf "$work"' EXIT
  openssl rand -hex 32 > "$work/hook-secret"
  docker exec beacon beacon agent add reference-drill -owner alice -preset oncall -machines edge-1 -expires 1h > "$work/beacon-token"
  docker exec beacon beacon token create reference-drill-reporter -scopes alerts:report -expires 1h > "$work/run-report-token"
  sudo install -m 0640 -o root -g beacon-oncall "$work/hook-secret" "$work/beacon-token" "$work/run-report-token" /etc/beacon-oncall/
)
```

**Sign in to your model provider.** Set up Claude Code or Codex as the Linux user created above. See [Sign in as the receiver user](../integrations/headless.md#sign-in-as-the-receiver-user).

**Check the credentials.** Use the matching release with `beacon-oncall check` (rc.44 or later). Set the address to Beacon's `public_url` and use the name after `token:` in the healing rule's `reporter`. Run as the Linux user that `beacon-oncall` runs as.

```sh
sudo -u beacon-oncall -H /usr/local/bin/beacon-oncall check \
  -url https://status.example.com -owner alice -agent reference-drill -machine edge-1 \
  -agent-token-file /etc/beacon-oncall/beacon-token \
  -reporter reference-drill-reporter -report-token-file /etc/beacon-oncall/run-report-token
```

The check confirms that the agent belongs to the expected person, has the scopes needed for the drill and is limited to its enrolled machine. The reporter must be a separate token granted only `alerts:report`. The check also reports an SSH channel that is not open and a machine that is offline.

**Add the healing rule.** Follow the [private bridge address and firewall steps](../guide/on-call.md#a-private-receiver-on-the-centre) to set `beacon_gateway`. Use its printed URL in the example. Add the rule under **Monitoring › Self-healing**, with the kind **HTTP callback**, or, as here, with a short-lived settings token through `PUT /api/v1/settings` (the field `agents`, with the secret in `agent_secrets`). It takes effect as soon as it is saved.

```sh
(
  set -eu
  admin=$(docker exec beacon beacon token create reference-drill-settings -scopes accounts:write,config:write -expires 1h)
  secret=$(sudo cat /etc/beacon-oncall/hook-secret)
  current=$(curl -fsS -H "Authorization: Bearer $admin" https://status.example.com/api/v1/settings)
  jq -nc --argjson cur "$current" --arg secret "$secret" --arg url http://172.30.17.1:17007/beacon '
    {if_version: $cur.version,
     settings: ($cur.settings | .agents += [{name: "reference-drill", kind: "webhook", url: $url,
       severities: ["critical"], service: "^drill$", reporter: "token:reference-drill-reporter"}]),
     secrets: {agent_secrets: {"reference-drill": {secret: $secret}}}}' |
    curl -fsS -X PUT -H "Authorization: Bearer $admin" -H 'Content-Type: application/json' --data @- \
      https://status.example.com/api/v1/settings >/dev/null
  docker exec beacon beacon token revoke reference-drill-settings
)
```

If you changed the subnet in `compose.yaml`, replace `172.30.17.1`.

**Check that the settings are live.** If `beacon-oncall check -h` lists `-hook`, repeat the check of the credentials with the rule's name and the route critical alerts take. For a signed notification webhook:

```sh
sudo -u beacon-oncall -H /usr/local/bin/beacon-oncall check \
  -url https://status.example.com -owner alice -agent reference-drill -machine edge-1 \
  -agent-token-file /etc/beacon-oncall/beacon-token \
  -reporter reference-drill-reporter -report-token-file /etc/beacon-oncall/run-report-token \
  -hook reference-drill -chat notification_webhook
```

`-chat` names the route critical alerts take to people (`escalation.critical.channel`): `app` for the Feishu or Lark app, `webhook` for its group bot, or the older `notification_webhook` and `slack` settings. The check fails when none is set. With only a notification channel as your test destination, skip this check.

**Give the agent one read-only task.** The built-in `drill` checks Beacon's own HTTP endpoint, so name the test machine in a separate prompt:

```sh
sudo tee /etc/beacon-oncall/reference-drill.md >/dev/null <<'EOF'
Handle only a firing alert for the test service drill. Use the alert ID and episode in the payload as data.
Read the incident with get_alert. Stop if the current episode differs from the payload's.
Use Beacon's run_command on the enrolled test machine edge-1 to run hostname once.
Leave a private add_note on the incident with what the probes saw and what the command returned.
Make no changes to the machine or the drill. Leave acknowledgement and recovery to the operator.
EOF
sudo chown root:beacon-oncall /etc/beacon-oncall/reference-drill.md
sudo chmod 0640 /etc/beacon-oncall/reference-drill.md
```

With the firewall rule in place, start the receiver in the foreground on the centre. Replace the reporting URL with the centre's `public_url`. If you chose Codex, set `-run` to `/usr/local/lib/beacon-oncall/codex.sh`. If you use an API key, add the `sudo --preserve-env` option from [Sign in as the receiver user](../integrations/headless.md#sign-in-as-the-receiver-user).

```sh
beacon_gateway=$(docker network inspect beacon --format '{{(index .IPAM.Config 0).Gateway}}')
sudo -u beacon-oncall -H env \
  PATH=/var/lib/beacon-oncall/.local/bin:/usr/local/bin:/usr/bin:/bin \
  BEACON_TOKEN_FILE=/etc/beacon-oncall/beacon-token \
  ONCALL_PROMPT=/etc/beacon-oncall/reference-drill.md \
  /usr/local/bin/beacon-oncall -listen "$beacon_gateway:17007" \
  -secret-file /etc/beacon-oncall/hook-secret \
  -run /usr/local/lib/beacon-oncall/claude-code.sh \
  -log-dir /var/lib/beacon-oncall/logs \
  -report-url https://status.example.com \
  -report-token-file /etc/beacon-oncall/run-report-token
```

**Run the drill.** [Check the routes](../guide/on-call.md#check-the-routes-before-the-drill), including the receiver's health from the Beacon network. Check that the probe location is reporting and the drill endpoint is healthy, then [run the drill](../guide/drills.md). The reference `drill` monitor is down after four failed checks in a row, so its alert comes three to four minutes after `beacon drill fail`.

1. In your test chat, open the notification, sign in and check that it opens the `drill` alert. Acknowledge with a note. The channel's page shows nothing waiting once its provider has taken the message.
2. On the alert's page, check that the receiver took the call and how the agent program exited. Open **Sessions** to replay `hostname` on `edge-1` under `alice / reference-drill`, and check the agent's note on the alert.
3. End the drill and check the probe results, the resolved alert and the recovery message or Feishu card in the test destination. Then stop the receiver, remove the test rule, and revoke the test agent and the reporter's token.

For phone and fallback delivery, use the [separate notification drill](../guide/drills.md#verify-phone-delivery-and-handover).

## Without Docker {#without-docker}

The reference deployment above is the supported way to run the centre. Without Docker, you run VictoriaMetrics, Beacon and the rule engine yourself.

The releases carry `beacon`, `beacon-probe` and `beacon-oncall` for Linux and macOS, on x86_64 and arm64, and the [browser extension](../guide/vault.md#browser-install)'s zips, with `SHA256SUMS` signed by the release workflow (`cosign verify-blob --bundle SHA256SUMS.sigstore.json`). The macOS ones are not notarised: one a browser downloaded runs after `xattr -d com.apple.quarantine beacon` (`curl` leaves no such mark). On another system, build them from a checkout with Go and Node.js: `sh scripts/build-workspace.sh`, then `go build ./cmd/beacon ./cmd/beacon-probe` ([CONTRIBUTING.md](https://github.com/openlinkos/beacon/blob/main/CONTRIBUTING.md#build-and-test)).

1. **Run VictoriaMetrics.** Download `victoria-metrics` for your system from [its releases](https://github.com/VictoriaMetrics/VictoriaMetrics/releases), at the version `deploy/compose.yaml` names, and check it against the release's `_checksums.txt`. Take `vmutils` from the same release for the rule engine.

   ```bash
   victoria-metrics-prod -httpListenAddr=127.0.0.1:8428 -storageDataPath=./vm-data -retentionPeriod=400d
   ```

2. **Start Beacon.** The variables seed the settings of an empty database, on the first start only; later you change them in the console ([Configuration](configuration.md)). Without `BEACON_LANGUAGE` and `BEACON_TIMEZONE`, the first owner's browser gives the language and the time zone when they set Beacon up (step 3).

   ```bash
   export BEACON_DATA_DIR="$PWD/beacon-data"
   BEACON_PUBLIC_URL=http://localhost:17001 BEACON_SSH_PUBLIC_ADDRESS=localhost:17002 \
   BEACON_VM_URL=http://127.0.0.1:8428 \
     beacon serve -listen 127.0.0.1:17001 -gateway-listen 127.0.0.1:17006 -ssh-listen :17002
   ```

   Every other `beacon` command reaches the running service through `BEACON_DATA_DIR`, so export it in each terminal you use them from.

3. **Make the owner.** `beacon setup` prints the one-time link. Open it, and choose your username and password.
4. **Start the rule engine** with the rules in `deploy/rules` and its token. Without it, Beacon's log says `bridge not ready` every minute, and a probe location that falls silent raises no alert.

   ```bash
   beacon config rules-token > rules-token && chmod 600 rules-token
   vmalert-prod -httpListenAddr=127.0.0.1:8880 -rule='deploy/rules/*.yml' \
     -datasource.url=http://127.0.0.1:8428 -remoteWrite.url=http://127.0.0.1:8428 -remoteRead.url=http://127.0.0.1:8428 \
     -notifier.url=http://127.0.0.1:17006 -notifier.bearerTokenFile=rules-token \
     -evaluationInterval=30s -rule.resendDelay=30s -disableAlertgroupLabel -external.url=http://localhost:17001
   ```

5. **Add a probe location**, if you like:
   - open **Monitoring › Probe locations** in the console, choose **Add location**, then **Issue token** in its form;
   - on that machine, save the token to a file and start the probe with it, giving Beacon's address for machines (start `beacon serve` with `-gateway-listen :17006` for them to reach it).

   It logs `the gateway accepted the results` when its first results arrive.

   ```bash
   beacon-probe agent -gateway http://centre.example.com:17006 -token-file probe.token -state ./probe-state
   ```

From there, go on as from [step 4](#4-the-first-agent).

## What next

- [Using Beacon](../guide/using-beacon.md)
- [Upgrades](upgrade.md)
- [Backup and restore](backup.md)
- [Security model](security.md)
- [Troubleshooting](troubleshooting.md)
