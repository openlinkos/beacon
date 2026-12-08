# On a server

This guide takes you from a bare Linux machine to the parts of Beacon that live on servers. At the end:

- the centre runs on one machine, with you as its owner;
- two probe locations check your services;
- you have previewed and published the service you want users to see;
- one server is enrolled and you can replay a personal SSH session and an agent’s session;
- a drill sends an alert to your test chat and you can open and acknowledge the same incident.

The guide is written for someone who runs a few servers, has root on a machine with Docker, and uses an agent on a workstation. To see the whole loop before you commit a server, [try it on your laptop](../guide/quickstart.md) first.

Run the centre’s commands from `/opt/beacon`. Use `sudo` with `docker` if your user needs it to access the Docker socket. Run workstation commands as your own user.

| Step | Time |
| --- | --- |
| [0. What you need](#0-what-you-need) | Prepare the machines, DNS names, test chat and agent workstation |
| [1. Install the centre](#1-install-the-centre) | 3 minutes, of which the script runs for 1 to 2 |
| [2. The first probe](#2-the-first-probe) | 5 minutes for two locations |
| [3. The first machine](#3-the-first-machine) | 4 minutes |
| [4. First account, public status and agent](#4-the-first-agent) | About 5 minutes for the client, plus a probe cycle for your first monitor |
| [5. Test chat, agent wake and recovery](#5-the-first-drill) | Allow for destination and hook setup, then about 10 minutes for the drill |

For the 30-minute onboarding target, record the time from starting this guide to seeing the recovery in your test destination. Record DNS and any app approval waits separately.

## 0. What you need

Three words first:

- The **centre** is the machine Beacon runs on.
- A **probe location** is a small machine somewhere your users are. It runs `beacon-probe`, which checks your services every minute and sends the results to the centre.
- A **machine** is a server agents may work on through Beacon.

You need:

- **The centre**: Linux with 2 CPUs, 4 GB of memory and 40 GB of disk; [Docker Engine](https://docs.docker.com/engine/install/) with Docker Compose v2; the OpenSSH client (`ssh-keygen`).
- **Two DNS names** pointing at the centre:
  - one for people and agents: `status.example.com` below. It serves the API, MCP, the console, the status page, and the SSH channel on port 17002.
  - one for machines: `metrics.example.com`, the gateway the probes report to.
- **Open ports.** Ports 80 and 443 must be reachable from the Internet, for Let's Encrypt and for the traffic. Port 17002 must be reachable from wherever your agents run.
- **An e-mail address** Let's Encrypt can write to about the certificates. It must be a real one: the installer refuses `example.com` addresses.
- **A small machine for the first probe location**: any Linux with systemd, on x86_64 or arm64, with 64 MB of memory to spare. A VPS where your users are is best. The centre itself will do for the second location.
- **A machine agents may work on**, which the centre can reach on its SSH port. The probe machine will do.
- **An agent** on a workstation with a browser, to sign it in ([step 4](#4-the-first-agent)). For automatic wake, prepare a receiver the centre can reach and an agent CLI that can run under the receiver's Linux account. The local example uses `curl`, `sha256sum` and `openssl`.
- **A test destination** for human notifications, which you will add as a [notification channel](../guide/monitoring.md#channels): a Slack incoming webhook, a Telegram bot, or a receiver of the signed JSON webhook that relays to a test chat. If you use a Feishu or Lark app, arrange to add its bot and have its version and callback subscription approved.

## 1. Install the centre

3 minutes.

**Fetch the reference deployment.** On the centre, fetch it and look at the release it names:

```bash
git clone https://github.com/openlinkos/beacon.git
sudo cp -r beacon/deploy /opt/beacon && cd /opt/beacon
grep BEACON_VERSION .env.example
```

Keep the release pinned by `BEACON_VERSION` for this walkthrough. That pin matches the shipped rules, monitors and probe installer. The installer copies `.env.example` to `.env` on its first run. See [Upgrades](upgrade.md) when you are ready to change versions.

**Run the installer:**

```bash
sudo ./install.sh
```

The script asks for the two host names and the e-mail address. To run it unattended, give them in the environment: `sudo env STATUS_HOST=… METRICS_HOST=… ACME_EMAIL=… ./install.sh`.

Then it does the rest:

- copies `.env.example` to `.env`;
- puts your names into the starter monitors (`monitors/monitors.yaml`);
- validates the compose file, the Caddyfile and the rules, each with its own image;
- pulls the four images (Beacon, VictoriaMetrics, vmalert and Caddy) and starts Beacon, which generates its keys and the rule engine's token and keeps them encrypted in its database, never leaving the machine;
- exports the rule engine's token for vmalert, checks the starter catalogue and monitors with a dry run and imports them;
- starts vmalert and Caddy, and waits until all four are healthy and the rule engine's first alert has reached Beacon.

It took 69 seconds on a well-connected host. Allow one to two minutes on a 2-CPU machine with ordinary bandwidth, most of it pulling images.

You should see it end like this:

```
Validating with the images of v0.3.0-rc.59 …
Waiting for Beacon …
Waiting for all containers to be healthy …

Beacon is up (69s).
  https://status.example.com          the console (/workspace/), REST API (/api/v1), MCP (/mcp) and status pages
  https://metrics.example.com         the gateway for machines
  status.example.com:17002            the SSH channel
```

After it come the next steps, which are the steps of this guide.

**Check both host names**, from anywhere:

```bash
curl https://status.example.com/healthz          # ok
curl https://metrics.example.com/api/v1/targets  # {"code":"auth.required",…}: refused without a token, as it should be
```

Then open `https://status.example.com/` in a browser. It is the example status page from `catalog/status_pages.yaml`, saying **No data yet** until the probes report.

Nobody is notified of anything yet. Without a notification channel or a chat, alerts are recorded and shown in the API, MCP and the console. That is all the next steps need.

If it does not go like this:

- **`install.sh: …` and it stops**: the message says what is missing (root, Docker, Compose v2, a real e-mail address, two different host names). Or it says which file does not validate, with the command that shows why: the compose file, the Caddyfile, the rules, or the starter catalogue and monitors.
- **`curl` fails on TLS**: the first certificate takes up to a minute after the start. If it still fails, check that both names resolve to the centre and that ports 80 and 443 are open. `docker compose logs caddy` says what Let's Encrypt answered.

[deploy/README.md](https://github.com/openlinkos/beacon/blob/main/deploy/README.md) says where each file of the deployment is.

## 2. The first probe

5 minutes for two locations.

Beacon tells an outage from a hiccup by agreement. With one location reporting, its failure is enough. With more, a monitor is down only when at least two locations fail it, and they are at least half of the locations reporting. So the first location gives you data and alerts, and the second keeps one location's bad network from waking anyone.

**Enrol the first location.** The catalogue already holds one location, `edge-1`. The catalogue is `catalog/locations.yaml`, imported into Beacon's database at the first start. On the centre, enrol the location. Save the one-time token into a private temporary file.

```bash
edge_1_token=$(mktemp)
docker exec beacon beacon enroll probe edge-1 > "$edge_1_token"
```

You should see `enrolled probe-edge-1 (probe:write, expires …); the token above is not shown again`. The file at `$edge_1_token` holds a line starting with `lbt_`.

**Install the probe.** Transfer `/opt/beacon/probe/` and the file at `$edge_1_token` to a private directory on the probe machine over SSH. Save the file as `edge-1.token` there. From that directory, run this as root.

```bash
sh probe/install.sh -gateway https://metrics.example.com -token-file edge-1.token
```

About 10 seconds later it ends with:

```
edge-1: beacon-probe beacon …; installed: token agent.env beacon-probe beacon-probe.service beacon-heartbeat; 13 MB resident
the gateway at https://metrics.example.com accepted the first push; the location's results arrive every minute
```

Once the first push succeeds, remove the temporary file on the centre and its transferred copy. The probe uses the copy installed at `/etc/beacon-probe/token`.

From then on the location checks each monitor the gateway hands it, at the monitor's own interval. Changing what is checked never means touching the probe again.

**Add the second location.** Use the centre itself or another small machine. The systemd installer sets up one probe per host. On the centre, use `sudoedit /opt/beacon/catalog/locations.yaml` to add the following below `edge-1`:

```yaml
  - id: edge-2
    name: Germany - Frankfurt      # public: name places and networks, never vendors
    region: overseas
    network: BGP
```

**Import the files and enrol it.** Import the files into Beacon, first to see what would change, then for real. Then enrol the new location:

```bash
docker exec beacon beacon config import /etc/beacon -dry-run
docker exec beacon beacon config import /etc/beacon -note "second probe location"
edge_2_token=$(mktemp)
docker exec beacon beacon enroll probe edge-2 > "$edge_2_token"
```

The dry run should list one line, `+ location edge-2`, under `would change 1 items (nothing changed):`. The import lists the same under `version 2: import of 1 items`.

**Install the second probe.** For another machine, transfer the `probe/` directory and save the second token there as `edge-2.token`. Run the same HTTPS install command with that file. On the centre itself, use the loopback gateway from the same terminal.

```bash
sudo sh probe/install.sh -gateway http://127.0.0.1:17006 -token-file "$edge_2_token"
```

Once the second push succeeds, remove the temporary token file and any transferred copy.

An import replaces the catalogue and the monitors with the files. Complete this import before you add the monitor and public component below. On later imports, use `-dry-run` to catch console, API or MCP changes that the files would remove.

- [Monitor a service](../guide/monitoring.md) explains the two ways of changing the configuration, and how to keep them in step.
- [Probe locations](probes.md) has where to put them, what the machine needs, and what to do when the install does not end like the above.

**Check what arrives.** Once you have an account ([step 4](#4-the-first-agent)), the console's **Monitors** page shows each monitor's state and each location's latest result. VictoriaMetrics' own UI is on the centre at `http://127.0.0.1:8428/vmui`. From your workstation, reach it through `ssh -N -L 8428:127.0.0.1:8428 centre`. `probe_success` has one series per location and monitor, 1 for success. The public page at `https://status.example.com/` now shows its components' state.

## 3. The first machine

4 minutes, for a machine agents will work on.

**Add the machine.** On the centre:

```bash
docker exec beacon beacon machine add edge-1 edge-1.example.net -note "the first probe machine"
```

Beacon connects once and pins the machine's host key. From now on it will refuse any other key for this machine. Then it prints what the machine needs:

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

Two more settings are worth making now rather than later:

- **What the `beacon` account may do is the real boundary.** Give it only what the work needs, for example in `/etc/sudoers.d/beacon`: `beacon ALL=(root) NOPASSWD: /usr/bin/systemctl restart beacon-probe, /usr/bin/journalctl`.
- **Exempt the centre from OpenSSH's penalties** if the machine supports `PerSourcePenaltyExemptList` (introduced in 9.8). Add `PerSourcePenaltyExemptList 203.0.113.7` to `beacon.conf` with the centre's source address, then validate and reload sshd.

[Give agents a machine](../guide/machines.md) has the rest.

## 4. The first agent

Create the first account from the link printed by `docker exec beacon beacon setup` on the centre. Open the link on your workstation and create the owner account. If the centre already has an owner, sign in at `https://status.example.com/workspace` and use that account instead.

### Choose what users see {#choose-what-users-see}

1. In **Monitors**, add an HTTP monitor. Name it and enter a healthy HTTP or HTTPS endpoint that both probes can reach, checked from every probe location, then save. After a check interval, its page shows a result from each location. See [Add a monitor](../guide/monitoring.md#add-an-http-monitor) for the settings.
2. In **Status pages**, open the existing `status` page and add a component for the monitor you just added, with a public title such as `API`. Check the incident updates and maintenance that will become visible.
3. Save, then open `https://status.example.com/status` in a signed-out browser and check the new component. Remove the example components you do not want. Leave at least one component on the page and keep `drill` out of it. These changes apply to the [public status page](../guide/status-pages.md) while the probes keep checking the monitor.

For a separate page, follow [Create a public page](../guide/status-pages.md#create-a-public-page). This installation's example remains the default while you publish a page at its own named address.

### Connect yourself and the agent {#connect-yourself-and-the-agent}

**Check the machine from Beacon.** On a release with [Check machine SSH](../guide/machines.md#check-machine-ssh), open **Machines**, select `edge-1` and press **Check SSH**. A ready result confirms that the pinned host key matched and the machine accepted Beacon's certificate.

**Check personal SSH.** Follow [Connect as yourself](../guide/machines.md#connect-as-yourself) to register your personal key and run `hostname` on `edge-1`. Replay the session in **Sessions** and check that it shows your username.

**Connect the agent's MCP client.** On the workstation, follow [Codex's MCP sign-in](../integrations/codex.md) if you use Codex. For Claude Code, add the server and sign in through the browser.

```bash
claude mcp add --transport http --scope user beacon https://status.example.com/mcp
claude mcp login beacon
```

You can also authenticate by selecting `beacon` in `/mcp` inside Claude Code. On Beacon's consent page, choose the **On call** preset and select `edge-1`. Ask the Agent to call Beacon's `whoami` and then `run_command` on `edge-1` with the command `hostname`. Open its replay in **Sessions** and check that the actor is `person / agent`. This check uses Beacon's SSH channel without registering a key for the MCP client. For the agent's own `ssh` and `scp`, set up a [separate agent key](../integrations/claude-code.md#connect-with-your-own-ssh-scp-and-rsync).

- Roles and invitations are in [Invite your team](../guide/people.md).
- Codex, other clients and headless agents with tokens are in [Integrations](../integrations/index.md).

## 5. The first drill

**Connect one test destination.** Use the fresh instance from this guide or a separate test instance. In the console, open **Notification channels** and add your test destination: Slack, a signed JSON webhook to a receiver you run that relays to your test group, Telegram, or another of the [kinds Beacon sends to](../guide/monitoring.md#channels). Make it a default channel, so that the drill, whose monitor names no channels, reaches it. Press **Test**: the message must arrive in the destination. For the [Feishu or Lark app](../integrations/feishu.md), set it up in **Settings › Alerting** (or `PATCH /api/v1/settings/alerting`) with its test chat, and choose **The Feishu app** under **Critical alerts go to** (`escalation.critical.channel: app`). Keep `public_url` reachable by the testers.

### Prepare a first wake on the centre {#prepare-a-first-wake-on-the-centre}

[Install the matching `beacon-oncall` release](../integrations/headless.md#install-the-matching-linux-release). The example below uses the private Docker bridge and Claude Code. You can also [use your own receiver or Agent](../guide/on-call.md#wake-an-agent).

**Prepare the account and credentials.** Change `alice` to your Beacon username from step 4. Keep the agent limited to the enrolled test machine `edge-1`: `-machines edge-1` gives it an access rule of its own for that machine alone. The separate Linux user `beacon-oncall` will run the receiver and the Agent CLI.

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

**Sign in to your model provider.** Set up Claude Code or Codex as the Linux user created above. The guide includes the sign-in and status commands for both and the way to pass an API key to the foreground receiver. [Sign in as the receiver user](../integrations/headless.md#sign-in-as-the-receiver-user)

**Check the first-drill credentials.** Use the matching release with `beacon-oncall check` (rc.44 or later). Set the address to Beacon’s `public_url` and use the name after `token:` in the hook's `reporter` setting. Run as the same Linux user that will receive the hook.

```sh
sudo -u beacon-oncall -H /usr/local/bin/beacon-oncall check \
  -url https://status.example.com -owner alice -agent reference-drill -machine edge-1 \
  -agent-token-file /etc/beacon-oncall/beacon-token \
  -reporter reference-drill-reporter -report-token-file /etc/beacon-oncall/run-report-token
```

The check reads the current Agent and reporter credentials from the centre. It confirms the Agent belongs to the expected owner, has the scopes needed for the drill and is limited to its enrolled machine. The reporter must be a separate token granted only `alerts:report`. It also checks the SSH channel is open and reports a disconnected connector. The drill below verifies a signed wake, an actual run and delivery to the test chat.

**Configure the hook.** Follow the [private bridge address and firewall steps](../guide/on-call.md#a-private-receiver-on-the-centre) to set `beacon_gateway`. Use its printed URL in the example. Hooks are settings (`agents`, with their secrets in `agent_secrets`). Add this one under **Agent hooks** in **Settings › Alerting**, or, as here, through `PUT /api/v1/settings` with a short-lived settings token. It takes effect as soon as it is saved.

```sh
(
  set -eu
  admin=$(docker exec beacon beacon token create reference-drill-settings -scopes accounts:write,config:write -expires 1h)
  secret=$(sudo cat /etc/beacon-oncall/hook-secret)
  current=$(curl -fsS -H "Authorization: Bearer $admin" https://status.example.com/api/v1/settings)
  jq -nc --argjson cur "$current" --arg secret "$secret" --arg url http://172.20.0.1:17007/beacon '
    {if_version: $cur.version,
     settings: ($cur.settings | .agents += [{name: "reference-drill", kind: "webhook", url: $url,
       severities: ["critical"], service: "^drill$", reporter: "token:reference-drill-reporter"}]),
     secrets: {agent_secrets: {"reference-drill": {secret: $secret}}}}' |
    curl -fsS -X PUT -H "Authorization: Bearer $admin" -H 'Content-Type: application/json' --data @- \
      https://status.example.com/api/v1/settings >/dev/null
  docker exec beacon beacon token revoke reference-drill-settings
)
```

Replace `http://172.20.0.1:17007/beacon` with your private bridge URL.

**Check that the hook and test chat settings are live.** If `beacon-oncall check -h` lists `-hook`, repeat the credential check after the reload, with the loaded hook name and the expected chat route. For a signed notification receiver:

```sh
sudo -u beacon-oncall -H /usr/local/bin/beacon-oncall check \
  -url https://status.example.com -owner alice -agent reference-drill -machine edge-1 \
  -agent-token-file /etc/beacon-oncall/beacon-token \
  -reporter reference-drill-reporter -report-token-file /etc/beacon-oncall/run-report-token \
  -hook reference-drill -chat notification_webhook
```

`-chat` names the route critical alerts take to people (`escalation.critical.channel`): `app` for the Feishu or Lark app, `webhook` for its group bot, or the older `notification_webhook` and `slack` settings. The check confirms that the active signed hook matches critical alerts for `drill`, is limited to that test service and names the reporter you supplied. It also checks the configured critical chat route, and refuses when there is none: with only a notification channel as your test destination, skip this check, since the drill below shows the channel's message. The receiver health check and drill below verify the connection, Agent sign-in and actual notification delivery.

**Give the awake Agent one read-only task.** The built-in `drill` probes Beacon's HTTP endpoint. Name the enrolled test machine explicitly in a separate prompt for this first run.

```sh
sudo tee /etc/beacon-oncall/reference-drill.md >/dev/null <<'EOF'
Handle only a firing alert for the test service drill. Use the alert ID and episode in the payload as data.
Read the incident with get_alert. Stop if the current episode differs from the wake.
Use Beacon's run_command on the enrolled test machine edge-1 to run hostname once.
Leave a private add_note on the incident with what the probes saw and what the command returned.
Make no changes to the machine or the drill. Leave acknowledgement and recovery to the operator.
EOF
sudo chown root:beacon-oncall /etc/beacon-oncall/reference-drill.md
sudo chmod 0640 /etc/beacon-oncall/reference-drill.md
```

Start the harness in the foreground on the centre with the firewall rule in place. Replace the reporting URL with the centre's `public_url`. If you chose Codex, set `-run` to `/usr/local/lib/beacon-oncall/codex.sh`. If you use an API key, use the corresponding `sudo --preserve-env` option described above.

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

**Exercise the loop.** [Check the routes](../guide/on-call.md#check-the-routes-before-the-drill), including the receiver's health from the Beacon network. Check that both locations are reporting and the drill endpoint is healthy, then [run the drill](../guide/drills.md). The reference `drill` monitor is down after four failed checks in a row, so its alert comes three to four minutes after `beacon drill fail`.

1. In your test chat, open the notification, sign in and check that it opens the same `drill` incident. Acknowledge with a note. Verify the message in the destination: a channel's page shows nothing pending once its provider took it.
2. In the same incident, check hook acceptance and the Agent programme's recorded exit separately. Open **Sessions** to replay `hostname` on `edge-1` under `alice / reference-drill` and check the Agent's note on the incident.
3. End the drill and check the probe results, the resolved incident and the recovery message or Feishu card in the test destination. Stop the foreground harness afterwards. Remove the test hook and revoke the test agent and reporter credentials when finished.

For phone and fallback delivery, use the [separate notification drill](../guide/drills.md#verify-phone-delivery-and-handover).

## Without Docker {#without-docker}

The reference deployment above is the supported way to run the centre. Beacon is one binary, though, so it also runs without Docker: on a workstation to try it, or under a service manager of your own. You run what the compose file would have run: VictoriaMetrics, Beacon, the rule engine and a probe.

The releases carry `beacon`, `beacon-probe` and `beacon-oncall` for Linux and macOS, on x86_64 and arm64, with `SHA256SUMS` signed by the release workflow (`cosign verify-blob --bundle SHA256SUMS.sigstore.json`). The macOS ones are not notarised: one a browser downloaded runs after `xattr -d com.apple.quarantine beacon` (`curl` leaves no such mark). On another system, build them from a checkout with Go and Node.js: `sh scripts/build-workspace.sh`, then `go build ./cmd/beacon ./cmd/beacon-probe` ([CONTRIBUTING.md](https://github.com/openlinkos/beacon/blob/main/CONTRIBUTING.md#build-and-test)).

1. **Run VictoriaMetrics.** Download `victoria-metrics` for your system from [its releases](https://github.com/VictoriaMetrics/VictoriaMetrics/releases), at the version `deploy/compose.yaml` names, and check it against the release's `_checksums.txt`. Take `vmutils` from the same release for the rule engine.

   ```bash
   victoria-metrics-prod -httpListenAddr=127.0.0.1:8428 -storageDataPath=./vm-data -retentionPeriod=400d
   ```

2. **Start Beacon.** The variables seed the settings of an empty database, on the first start only; later you change them under **Settings**. Without `BEACON_LANGUAGE` and `BEACON_TIMEZONE`, messages are in Chinese and times in Asia/Shanghai.

   ```bash
   export BEACON_DATA_DIR="$PWD/beacon-data"
   BEACON_PUBLIC_URL=http://localhost:17001 BEACON_SSH_PUBLIC_ADDRESS=localhost:17002 \
   BEACON_VM_URL=http://127.0.0.1:8428 BEACON_LANGUAGE=en BEACON_TIMEZONE=Europe/London \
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

5. **Add a probe location.** In the console, open **Probe locations**, choose **Add location**, then **Issue token** in its drawer. Save the token to a file, and start the probe with it. It logs `the gateway accepted the results` when its first results arrive.

   ```bash
   beacon-probe agent -gateway http://127.0.0.1:17006 -token-file probe.token -state ./probe-state
   ```

From there, go on as from [step 4](#4-the-first-agent): add a monitor and a status page, then a machine ([Give agents a machine](../guide/machines.md)).

## What next

- [Using Beacon](../guide/using-beacon.md) covers the remaining operations tasks by capability.
- [Upgrades](upgrade.md), [Backup and restore](backup.md) and [Security model](security.md) keep it running.
- [Troubleshooting](troubleshooting.md) for when something above does not happen.
- [Goals](../about/goals.md): what Beacon is for, and what it will not do.
