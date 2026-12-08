# Troubleshooting

This page lists what you see when something does not work, why, and what to do. Each entry is headed by what you see.

Beacon's messages say what went wrong, and usually how to put it right. The quotes below are those messages, as the command line, the logs, the API and an agent's ssh print them.

The commands assume the reference deployment, run from `/opt/beacon` on the centre. Elsewhere, drop `docker exec beacon` and run `beacon` itself.

Four places answer most questions:

- **The logs.** `docker compose logs beacon` (the service's log, in JSON lines) and `docker compose logs vmalert`. On a probe machine, `journalctl -u beacon-probe -n 50`.
- **The monitor's page** in the console, or `GET /api/v1/monitors/{id}` (the MCP tool `get_monitor`): what Beacon judged, and each location's latest result and reason.
- **`alerting` in `GET /api/v1/monitors`**, or the MCP tool `list_monitors`: whether alerts can reach people now, and why not. On the centre, `curl http://127.0.0.1:17001/readyz` gives the same reasons without a token. The reference deployment does not publish `/readyz` through Caddy.
- **VictoriaMetrics' UI**, `http://127.0.0.1:8428/vmui` on the centre: what the probes have actually sent.

## Installing

### install.sh stops with a message

`install.sh` checks what it needs before it starts anything. It stops at the first problem, with `install.sh: …` and the reason:

- **Something is missing or wrong**: `run it as root`, `Docker is not installed`, `Docker Compose v2 is missing`, `Let's Encrypt refuses example.com addresses; use a real one`, `the two host names must differ: Caddy routes by name`.
- **A file does not validate**: it names the file and the command that shows why, such as `the rules do not validate: docker compose run --rm --no-deps vmalert -dryRun -rule='/etc/vmalert/rules/*.yml'`, or, on the first start, `the starter catalogue and monitors do not validate: docker exec beacon beacon config import /etc/beacon -dry-run`.

Fix what it names and run it again. It is safe to run any number of times.

Two other messages:

- **`not every container is healthy after 3 minutes`**: one of the four did not start. `docker compose ps` shows which, and `docker compose logs <name>` why.
- **`the rule engine's alerts have not reached the gateway in 2 minutes`** points at vmalert: `docker compose logs vmalert`.

### The first certificate is not issued

`curl https://status.example.com/healthz` fails on TLS.

**Why.** The first certificate takes up to a minute after the start.

**What to do.** If it still fails after that, check:

- that both names resolve to the centre (`dig +short status.example.com`);
- that ports 80 and 443 are open from the Internet;
- what Let's Encrypt answered: `docker compose logs caddy`.

### A beacon command cannot reach the running service

A command such as `beacon token list` fails with `cannot reach the running service at /var/lib/beacon/ctl.sock: …` and `(run this inside the container: docker exec beacon beacon …; or set BEACON_DATA_DIR to the -data-dir beacon serve was started with)`.

**Why.** The command line talks to the service through an admin socket in the data directory. The socket exists only where the service runs.

**What to do.**

- In the reference deployment, that is inside the container: run `docker exec beacon beacon token list`.
- Elsewhere, run it as the service's user or as root; the socket refuses everyone else. Set `BEACON_DATA_DIR` when the data directory is not `/var/lib/beacon`.

### A setting does not take effect

**Why.** Settings live in Beacon's database and take effect when they are saved ([Configuration](configuration.md)). The `BEACON_*` variables in `compose.yaml` only seed an empty database, so editing them later changes nothing. A save that does not pass is refused whole:

- `settings.invalid` (422) says which field;
- `settings.conflict` (409) says that someone saved a newer version first.

**What to do.** Change it in the section of the console's **Settings** that holds it: General, Security, SSH channel, Storage or Alerting. Or use `PATCH /api/v1/settings/{section}` or `PUT /api/v1/settings` from the version you read ([Configuration](configuration.md) says which section holds what). After rotating the rule engine's token, run `sudo ./install.sh` so that `vmalert` reads the new one.

## Probes

### A probe location shows no data

The location has no `probe_success` series in vmui, or a monitor's page in the console shows fewer locations reporting than expected (`1 of 2 locations reporting`). Or `ProbeLocationDown` fired: a location that has sent nothing for 10 minutes.

On the probe machine, `journalctl -u beacon-probe -n 50` says why:

| In the log | Why | What to do |
| --- | --- | --- |
| `401`, `auth.invalid` | The token file is not the one `beacon enroll probe` printed, or it was replaced with `-rotate` | Enrol again with `-rotate` and run `probe/install.sh -token-file FILE` with the new token |
| `403`, `location.inactive`, `location edge-2 is not in the catalogue` | The location's id is not in the catalogue, or was removed by an import of files that lack it | Add it to the catalogue and import, or put it through the API ([Monitor a service](../guide/monitoring.md)) |
| `403`, `the machine of location edge-2 has expired` | A resource of kind `vps` with the location's name has a date in the past | Renew the resource with a new date |
| `cannot fetch from the gateway; using the cached copy` with a connection error | The machine cannot reach `metrics.example.com` on 443 (or the gateway's own port) | Check DNS, the firewall and the address in `/etc/beacon-probe/agent.env` |
| `502`, `upstream`, `VictoriaMetrics did not answer Beacon's gateway` | Beacon cannot reach VictoriaMetrics, so it cannot store the results | Start VictoriaMetrics, or set its address under **Settings › Storage**; Beacon's log names the address it tried |

**Enrolling fails.** Enrolling also checks the catalogue. `beacon enroll probe edge-2` fails with `location edge-2 is not in the catalogue` until it is there. The second time, it fails with `probe-edge-2 is enrolled already; enroll it with -rotate to replace its token`.

**A location reports, but one of your monitors is missing from it.** The monitor's `locations` and `regions` decide who checks it; with neither, every location does ([Where it is checked from](../guide/monitoring.md#targets)). A probe older than the monitors' release skips ping, DNS and the newer HTTP options; upgrade it. A probe picks up a change within a minute.

**Results arrive late or in bursts.** Check the probe machine's clock. Results carry timestamps, and `probe/install.sh` warns when the clock is not synchronised with NTP.

### A target always fails

`probe_success` is 0 for a target that works in your browser.

**Why.** The reason is on the monitor's page, in `probe_failure_info{reason}` and in the evidence ([Why a check failed](../guide/monitoring.md#reasons)). The probe also logs each failure as `probe failed`, with the module (`monitor-<id>`), the target, the reason and a detail.

**See it for yourself.** Run the probe once by hand on the probe machine, with the module file it was handed:

```bash
sudo -u beacon-probe /opt/beacon-probe/bin/beacon-probe run -modules /var/lib/beacon-probe/state/modules.yml monitor-shop https://shop.example.com/healthz
```

It prints the result's metrics and, when it fails, `failed: <reason>: <detail>`.

**Common causes:**

- a monitor that does not accept the status the service answers with, or allows no redirects (`http_status`, `redirects`; see `accepted_status` and `max_redirects`);
- a method the service refuses;
- a monitor that names a `password_file` the probe's secrets directory does not hold (`config`);
- a proxy that the location cannot reach or that refuses it (`proxy`), or a token endpoint that gives it no token (`oauth2`; the probe's log says what the endpoint answered);
- a path that is slow from that location only (`timeout`; see the location's `probe.timeout` and `probe.retries`).

## Alerts

### An alert never arrives

You expected an alert, and `GET /api/v1/alerts` (or `list_alerts`) has none. Follow the alert's path:

1. **Do enough locations fail?** Beacon judges each monitor itself ([When a monitor is down](../guide/monitoring.md#evaluation)). A monitor is down only when at least two locations fail it, and they are at least half of those reporting, or the only one reporting. One location's failure among several never fires `ServiceDown`, by design. The monitor's page shows each location's latest result.
2. **Long enough?** A location fails a monitor once it has failed more times in a row than the monitor's `retries`, checked again after `retry_interval`; until then the monitor is `pending`. `ServiceDegraded` (at least two locations but fewer than half) and `MainlandPathDegraded` wait 5 minutes. `probe_now`, or a check from the monitor's page, has every location check it at once.
3. **Is it paused or in maintenance?** A paused monitor is not checked, and its alerts resolve. A person's maintenance window keeps its monitors in `maintenance`, quiet.
4. **Is it muted?** A silence matching the alert keeps it from notifying: `beacon silence list`. An inhibition rule mutes an alert while another fires. In the reference deployment, `ServiceDown` mutes `ServiceDegraded` and `MainlandPathDegraded` for the same service.
5. **For the rule engine's alerts** (`ProbeLocationDown`, `ResourceExpiring` and rules of your own): does vmalert reach Beacon? When its alerts do not arrive, `alerting` in `GET /api/v1/monitors` says `no Watchdog from the rule engine since start` or `the Watchdog from the rule engine stopped`.

   Then read `docker compose logs vmalert`. Its notifier must point at the gateway (`-notifier.url=http://beacon:17006`) with the rules token that `install.sh` exports to `secrets/rules-token`. A token with `alerts:send` posts alerts of its own, and its Watchdog does not count.

**During a drill**, `curl -i https://status.example.com/drill/healthz` must answer `503` with `drill` while it runs. `beacon drill status` says until when. The reference `drill` monitor is down after four failed checks in a row, three to four minutes after `beacon drill fail`.

### Nobody is told of an alert

The alert is in `list_alerts`, but no card, no message and no phone call came.

- **Nowhere to tell.** Without [notification channels](../guide/monitoring.md#channels), the Feishu app or phone escalation, alerts are recorded and shown, and nothing else. Add a channel under **Notification channels** and press **Test**, or [set up the Feishu app](../integrations/feishu.md) in **Settings › Alerting**. An alert goes to its monitor's channels, or to the default channels when the monitor names none.
- **A notification channel failed.** Its page shows the notices still `pending` and the `last_error` (such as `webhook: HTTP 401`), and the log says `a notification channel did not take a notice; trying again`. Beacon tries again with growing pauses for a day.
- **The Feishu app failed.** The log says `feishu card failed; falling back`. `alerting` in `GET /api/v1/monitors` lists `the Feishu long connection is down`, `a Feishu API call failed in the last 10 minutes` or `the Feishu API budget for this month is used up`.
- **It went to the custom bot.** `info` alerts go to the group's custom bot, as plain messages, not cards. So do warnings, once the app has used 70% of `feishu.monthly_budget`.
- **No page yet.** With the reference delays, a critical alert without a human acknowledgement or an active silence escalates:
  - it submits a Feishu urgent alert after 10 minutes, and a Pushover page after 15;
  - failed submissions retry at one-minute intervals while the alert remains eligible;
  - the alert timeline shows when the provider's API accepted a submission; the device acknowledgement is a separate event.

  A human acknowledgement pauses escalation for `ack_ttl` (4 hours by default).

### The agent is not woken

An alert fired, and the hook's agent did nothing. Look at the alert's calls first: `agents` in `get_alert` gives each call's status, HTTP status, attempts and error. In the console, the alert's timeline shows each call as **Agent woken**.

- **No call at all.** A hook is called:
  - only for the severities it lists (`[critical]` by default);
  - with `service`, only when the regular expression matches the whole `service` label;
  - when a new alert group is first notified, so a group that was already firing when you added the hook does not wake it.

  Hooks are settings (`agents` in `GET /api/v1/settings`), with no page in the console: a change takes effect when it is saved.
- **401 from `beacon-oncall`.** Its log says `refused`, with a `reason`:
  - `bad signature`: the harness's `-secret-file` and the hook's secret (`agent_secrets` in the settings) differ;
  - `no signature`;
  - `stale delivery`: the payload's `at` is more than 15 minutes older than the harness's clock. Check both clocks.
- **404 or a connection error.** The hook's `url` does not reach the harness. Check the reverse proxy in front of it, and `-listen` (`:17007` by default). On the harness's machine, `curl http://127.0.0.1:17007/healthz` answers `ok` while it runs.
- **202 and still nothing.** The harness took the call. What happened next is in the run's log under `-log-dir`, one file per delivery, ending with the program's exit status. A program that cannot start, or an agent that is not signed in as the service's user, shows there.

## Agents and machines

### The agent cannot reach a machine

The agent's ssh fails, or a tool such as `run_command` returns an error. The channel says why. On ssh, it prints a line starting with `beacon:` and exits with status 1. On MCP and the API, it returns an error code.

| The agent sees | Why | What to do |
| --- | --- | --- |
| `Permission denied (publickey)` | The key ssh offers belongs to no agent or token that may use the channel now: it was never registered, the agent has no credential that works, its preset gives no `machines:ssh`, or its owner is disabled | Have the agent register it with `POST /api/v1/ssh-keys`, or add it on the agent's page (**Add SSH key**); check the agent's page for a working credential and its preset |
| `beacon: you may not reach the machine: the agent lacks the machines:ssh scope` (`machine.forbidden`) | The agent's preset, or its owner's role, gives no `machines:ssh` | Give the agent the On call or Operator preset on its page, within its owner's role; for a token of its own, create one with that scope |
| `beacon: no such machine called "edge-3"; machines you reach: edge-1, edge-2` (`machine.not_found`) | The user name is not a machine's name | `beacon machine list`; the user name in ssh is the machine's name |
| `beacon: you may not reach the machine edge-2; machines you reach: edge-1` (`machine.forbidden`) | No access rule gives the agent (or its owner, for an agent) the machine, or the OAuth sign-in it uses is limited to other machines | Add an access rule that names it, its group or a label it has (**Access rules** on the console, or `beacon access add`); for an OAuth sign-in, sign in again from the client and tick it. The machine's **Who can reach it** shows the rules that do |
| `beacon: access to machines is paused since …` (`ssh.paused`) | Someone paused the channel | `beacon ssh resume`, once whoever paused it agrees |
| `beacon: the machine cannot be reached: edge-1: dial tcp …` (`machine.unreachable`) | Beacon cannot open a connection to the machine's SSH port | The machine is down, or its firewall does not let the centre in |
| `… ssh: handshake failed: ssh: unable to authenticate …` (`machine.unreachable`) | The machine's sshd does not accept Beacon's certificate | Run the lines `machine add` printed: `/etc/ssh/beacon_ca.pub`, the `Match User` block with `TrustedUserCAKeys` for the machine's account, the `beacon` account, `systemctl reload ssh`. A machine whose account was changed in Beacon needs the `Match User` line for the new account |
| `… ssh: handshake failed: ssh: host key mismatch` (`machine.unreachable`) | The machine's host key is not the one Beacon pinned, after a reinstall for instance | Check why it changed, then `beacon machine add NAME HOST -replace` |
| `… its host keys could not be learned: another machine has this address or host key: machine edge-1 has …` (`machine.unreachable`) | The connector of a machine behind NAT forwards the SSH server of a machine Beacon already has, or a server with one of its host keys | Check what the connector forwards. A machine cloned from another's image needs host keys of its own (`rm /etc/ssh/ssh_host_*; ssh-keygen -A`, then reload sshd) |
| `… its host keys could not be learned: the machine offers no Ed25519 host key through its connector …` (`machine.unreachable`) | A machine behind NAT has no Ed25519 host key, and Beacon pins no other kind it learns through a connector | Give its host key, the content of the machine's `/etc/ssh/ssh_host_ecdsa_key.pub`: `beacon machine add NAME connector -replace -host-key "ecdsa-sha2-nistp256 AAAA…"` on the host, or a person adding it again in the console |
| `beacon: the machine's connector is not connected; …` (`machine.disconnected`) | A machine behind NAT is not connected to the channel | On the machine, `systemctl status beacon-connector`; `beacon machine list` shows `disconnected` |
| `beacon: the machine is a Telnet device, where only a shell and commands work: …` (`machine.telnet`) | The machine is a network device reached over Telnet, which has a shell and no files: a command over `ssh`, `scp`, `sftp`, forwards and the file tools do not reach it | Open its shell (the console's **Terminal**, or `ssh` without a command), or use `run_command` ([Telnet devices](../guide/machines.md#telnet-devices)) |
| `Beacon could not sign in to the Telnet device: …` (`machine.telnet_sign_in`) | The device refused the login Beacon keeps, asked for none or showed no shell prompt in time, or asks for a login and Beacon keeps none for the account | Check the login and the prompts in the device's drawer (**Device login**), and its recording, which shows what the device printed ([Telnet devices](../guide/machines.md#telnet-devices)) |
| `beacon: the SSH channel is not configured` (`ssh.disabled`) | `beacon serve` was started with `-ssh-listen off` (or `BEACON_SSH_LISTEN=off`), so the channel is closed. Its keys need no setting: Beacon makes them in its database | Start it with `-ssh-listen` set to an address, `:17002` in the reference deployment ([Turn it on](../guide/machines.md#turn-it-on)) |
| `beacon: machine settings changed; reload the current version and try again` (`machine.changed`) | The machine was enrolled again, or its account or keys changed, since the connection opened | Connect again; with a multiplexed connection (`ControlMaster`), close the master first (`ssh -O exit`) |
| `beacon: the session reached its recording limit and Beacon closed it (16 MiB)` (`ssh.recording_limit`) | The session's input and output reached the recording's 16 MiB limit, counted as the bytes that passed | Copy larger files with `scp` or `sftp`, whose SFTP sessions the limit does not cover; keep long output short with `head`, `tail` or `grep` |
| `beacon: the session's recording could not be written, and Beacon closed it` (`ssh.evidence_unavailable`) | Writing the recording failed while the session ran: the disk is full, or the recordings directory cannot be written | Free space under `data_dir/recordings/` or fix its permissions; Beacon's log names the session and the error |

Two more cases:

- **Every agent fails on one machine at once**, after a run of failed attempts. OpenSSH's penalties (9.8 and later) may have caught the centre's address, from which every agent arrives. Add `PerSourcePenaltyExemptList` with the centre's address to the machine's `beacon.conf` ([Add a machine](../guide/machines.md#add-a-machine)).
- **Connections close without an answer.** The channel closes an address's connections without an answer:
  - for the rest of 10 minutes after 20 failed handshakes from it within those 10 minutes;
  - while 64 connections, or 10 from that address, have yet to sign in.

  An IPv6 address counts by its /64. `beacon_ssh_connections_refused_total` counts such connections by reason.

### The agent's credential is refused

The API or MCP answers 401 or 403. Or the MCP client says it cannot connect, or asks to sign in again.

- **`auth.invalid`, `the token is unknown or has expired`.** The token expired, was revoked, or is mistyped. Or the agent was deleted, or its owner disabled.
  - `beacon token list` shows each token's expiry and last renewal, and the agent's page its credentials.
  - Make a new token with **New token** on the agent's page (`beacon token create` for a token of its own).
  - Give the agent a way to renew it ([Tokens that renew themselves](../integrations/headless.md#tokens-that-renew-themselves)).
- **An OAuth client asks to sign in again.** Its sign-in was revoked, or the time allowed on the consent page is up. Sign in again from the client (`/mcp` in Claude Code, `codex mcp login beacon`).
- **The consent page says *This sign-in cannot go on*, Beacon does not know the client.** The line beneath says why. Claude Code names itself with a document at `claude.ai` that Beacon fetches:
  - `could not be fetched` means Beacon cannot reach it;
  - `… is not a public address` means a proxy on the centre answers DNS with addresses of its own (a fake-IP mode).

  Let Beacon reach the host directly, or set `oauth.client_id_documents` to `false` (`PATCH /api/v1/settings/general`). The clients then register themselves, which Claude Code and Codex do.
- **A renewed token that the client no longer has.** A client registered with a fixed header, as `claude mcp add --header` does, keeps the old secret. That stops working ten minutes after a renewal: add it again with the new secret. The wrappers in `contrib/oncall` read the token file on every connection instead.
- **`auth.scope`.** The route or tool needs a scope the credential does not have. The message names it: `the token lacks the … scope` for a token of its own, and for an agent what its preset within its owner's role allows. Change the agent's preset on its page, or ask an owner for a role that allows it ([Scopes](../reference/api.md#scopes)).
- **`auth.too_many_failures`.** 20 failed attempts from one address (an IPv6 /64) within 10 minutes block it for the rest of those 10 minutes. A client retrying with a mistyped token causes it, or with a token that expired or was revoked more than 7 days ago.

  Clients at the same address whose credentials already worked there keep working, and so does an OAuth client refreshing with the refresh token it got there. A credential new to that address waits until the lockout ends. A restart forgets which credentials worked where.

  The gateway counts apart from the API, MCP and the console. Each part answers the lockout its own way:
  - the REST API and the gateway answer `auth.too_many_failures`. The message says how long is left, and the response carries `Retry-After`;
  - `POST /oauth/token` answers 429 `too_many_requests` (the OAuth error code), with the same wait in `error_description` and the same header;
  - MCP answers with a 401, because its library has no 429. The text names the wait, and the response carries `Retry-After`.
- **`token.too_soon` (429) on a renewal.** The token renewed itself less than 24 hours ago and is still good.

### probe_now names locations as missing

`probe_now` returns with locations under `missing`, or `complete` is false.

- **A location is missing** when it did not answer within `wait`. Its probe is down (see [A probe location shows no data](#a-probe-location-shows-no-data)), or it runs a `beacon-probe` older than probing on demand.
- **`probe.busy` (429)**: the target was probed on demand less than 15 seconds ago, or the token has three requests in flight. Wait and ask again.
- **`probe.not_found` (404)**: no active location probes that target. Check the target's spelling, and the locations and regions of its monitor.

## The console and status pages

### Signing in to the console fails

The sign-in page at `/workspace/sign-in` says why:

- `Wrong username or password.`: one of the two is wrong; the answer is the same for both. A lost password takes a reset link from an owner (**People**, or `beacon user reset NAME`).
- `This account is disabled; an owner can enable it.`: an owner enables it on **People**, or with `beacon user enable NAME`.
- `Too many failed sign-ins; try again in a few minutes.`: one of two limits was reached:
  - 10 wrong passwords for this username within 10 minutes, from anywhere, and 3 of them from your address;
  - 20 failures from your address within 10 minutes.

  Another address that has not got the username wrong can still sign in, so the person can sign in from their own. The answer's `Retry-After` says how long is left. The account forms (setup, invitation, reset) say the same.
- **The sign-in seems to work, and the sign-in page comes back**: the browser did not keep the session's cookie. The console's cookies are `Secure`, so it must be opened over HTTPS (or on `localhost`); over plain HTTP signing in never holds. Open it through the TLS proxy at `public_url`.

People sign in with their accounts only; a token does not open the console.

**Nobody has an account yet?** The setup link is in Beacon's log (`Beacon has no accounts yet: open this one-time link …`), and `beacon setup` prints a new one ([The first owner](../guide/people.md#the-first-owner)).

**A link from setup, an invitation or a reset fails:**

- `This link has expired. Run beacon setup to make a new one.`: a setup link has run out of its 30 minutes. Run `beacon setup` again. There is no owner to ask yet.
- `This link has expired; ask an owner for a new one.`: an invitation or a reset link has run out of its time (24 hours, or 30 minutes for a reset). An owner makes another.
- `This link does not work: it was used already, or it is wrong. Ask an owner for a new one.`: the link was spent or mistyped.

An expired link is kept for 7 days after it expires. It is dropped only when a newer link is made once those 7 days have passed. Until then the old page still says it expired; once it is dropped, the page reads as used or wrong. [The console](../guide/console.md#signing-in) has the details.

### The console says 404 on an old link

A link from the chat, a card or an agent's note opens a page that says it was not found. Every failure of a signed link is the same plain 404, so that a wrong link reveals nothing. The usual reasons:

- **The link has expired.** Links last `pages.link_ttl`, 30 days by default. Sign in and find the alert under `/workspace/alerts`, or the session under `/workspace/sessions`.
- **The alert is gone.** Beacon keeps alert groups for 7 days after they resolve. After that their page is gone, signed in or not. Its sessions stay for `ssh.keep`, its notes are in the audit log, and an incident on a status page stays for 91 days.
- **The link was cut.** The signature is the `?s=…` part at the end. A link copied without it, or shortened, fails.
- **It was opened on a status page's own host name.** Only the status page answers there. The console is at `public_url`.
- **The database was replaced.** Links are signed with a key Beacon keeps in its database. A new database signs with a new key, and older links fail.

Links from before 0.3.0, which name `/alerts/{id}` or `/sessions/{id}` at the site's root, still work until they expire. They are sent on (`308`) to the same page under `/console` ([Signed links](../guide/console.md#signed-links)).

### A status page shows no data

A component, or the whole page, says **No data yet**, and its bar has grey days. The page shows what the probes agree on, minute by minute. So no data means no probe result for the component's services:

- **The component names a monitor that does not exist.** The change that added the page warns: `status page "public": component "website" names monitor "example.com", which does not exist; it shows no data until it does`. The names must match the monitors' ids exactly.
- **The component names a `page` label that only internal monitors carry.** Monitors labelled `visibility: internal` never back a component through `page`. The warning says `… which no public monitor carries …`.
- **No location reports.** The probes are down, or cannot reach the gateway: see [A probe location shows no data](#a-probe-location-shows-no-data).
- **VictoriaMetrics does not answer.** The log says `status pages: reading the probes failed`.
- **A push monitor or group has nothing judged yet.** Its job has not pushed since Beacon started judging it, or it is paused. If VictoriaMetrics refuses Beacon's own writes, the log says `the monitors' state could not be written to VictoriaMetrics`.

Days before the probes started reporting stay grey. A past day is computed again until six hours after it ended, for results that probes queued while their path was down. [Status pages](../guide/status-pages.md) has the rules.

## Configuration

### An import did not change the configuration {#an-import-or-sighup-did-not-change-the-configuration}

You edited the catalogue or monitor files, and the change is not in force.

- **The files are not read by themselves.** After the first start, the configuration lives in Beacon's database. Import the files: `docker exec beacon beacon config import /etc/beacon -dry-run`, then without `-dry-run`. An import makes the configuration what the files hold: what people and agents changed since, and the files lack, goes. Keep it first with `beacon config export DIR`.
- **The files fail their checks.** Then nothing changes, and the message says why. The dry run checks them the same way.

`nothing to change: version N holds this already` means the files and the database already agree.

### A change is refused with config.conflict or config.invalid

- **`config.conflict` (409).** The change was based on an older version (`if_version`) and a later one is in force. Or a revert touches an item a later change touched. Read the item again (`GET /api/v1/config`, `get_monitor`) and decide afresh.
- **`config.invalid` (422).** The change would not pass the checks, and the message says which; nothing changed. A common one: a location cannot go while a monitor names it.

[Monitor a service](../guide/monitoring.md) has the rules.
