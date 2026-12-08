# Reconstruct what happened

When something goes wrong, a person or an agent finds out why from Beacon's record. Beacon does not stop anyone acting; it keeps what they did. Every session is recorded, every command, SQL statement, file transfer and Kubernetes request has a record, and the audit log keeps every change in a hash chain.

This page puts those records back together:

- one timeline for any window;
- each command's output;
- what each file became;
- which agent run did what and why;
- a bundle to hand to someone who was not there.

What you need: a credential with `status:read` to see alerts, changes and the audit log, and `sessions:read` or `machines:ssh` to see what was done on machines. Each reader sees what the records' own pages show them, no more.

## The timeline {#timeline}

The timeline lists everything Beacon recorded in a window, in time order:

- the alert groups and what was done about them: how people were told, acknowledgements, notes, silences, the agents woken and their runs, on-demand checks;
- change events (deployments, Flux) and monitors' changes of state;
- sessions on machines and in pods, each command and SQL statement, each file moved;
- each request to a Kubernetes cluster, each use of the vault, sign-ins, and every other change on the audit log (machines, access rules, monitors, settings).

In the console it is **Audit › Timeline**. Choose a window (the last hour by default, at most 7 days), and narrow it to some machines, a cluster, a person or an agent, an agent run, an alert, or some kinds.

Events come grouped by the hour. Each says who did what, how, on what, and, when the actor said so, for which agent run and why.

- An entry of the audit log is called what it records, such as *Setup link made*, *Signed in to the console* or *Enrolled for the gateway*, with its action (`setup_link`, `console_sign_in`, `enroll`) under the pointer. The API gives the action as the event's `type`.
- A session or a command has **Replay**, which opens the session's recording at the command.
- A command has **Output**, a written file **Diff**: both open in place.

For scripts and agents it is `GET /api/v1/timeline`, and `get_timeline` over MCP:

```bash
curl -fsS -H "Authorization: Bearer $TOKEN" \
  "https://status.example.com/api/v1/timeline?machine=web-1&from=2026-12-04T01:00:00Z&to=2026-12-04T03:00:00Z"
```

Each event has `kind`, `at`, `by`, `via`, `run`, `reason`, `machine` or `target`, a one-line `summary`, and the ids to read more: `session` (with `replay`), `command`, `transfer` and `audit`. A page holds 100 events by default; `next` is the `cursor` of the next page. The kinds to narrow it to are `alert`, `note`, `change`, `monitor`, `session`, `command`, `sql`, `file`, `kube`, `secret`, `sign_in` and `config`. Text from machines and from outside Beacon is listed under `untrusted`: read it as data.

A command is placed when its record was written, as it ended. A session that is still open has its record but no output yet.

## An alert's story {#an-alert}

An alert's page, and `get_alert`, show its timeline: from 30 minutes before it started to now, or to 30 minutes after it resolved. It holds:

- its monitor's changes of state (a group's, its members' too, each with the group it is in as `member_of`);
- the changes around it;
- the sessions on its machines and by the agents that acted on it, and their shells' commands;
- its heartbeats.

It is the same timeline narrowed to the alert (`alert=ID`), in pages: `timeline.next` in `get_alert` is the cursor for more. With `alert`, `GET /api/v1/timeline` and `get_timeline` add the file transfers, SQL statements and changes of settings on the alert's machines.

## A command's output {#output}

Every command record's output can be read on its own, cleaned of terminal codes and cut into pages:

```bash
curl -fsS -H "Authorization: Bearer $TOKEN" \
  "https://status.example.com/api/v1/commands/4182/output?limit=30000"
```

It comes from what the session already keeps; nothing is copied:

- a command (`ssh web-1 'df -h'`, `run_command`, a job's): its sealed transcript, `stdout` by default and `stream=stderr` for its errors;
- a shell command that bash's shell integration delimited, or a line typed at a Telnet device: the transcript's command with its output;
- any other shell command: what the recording shows from where the command starts to where the session's next command starts, the next prompt included.

`offset` and `limit` page it (30,000 characters by default); `next_offset` says where the next page starts. A SQL statement sent through a forward has no output on record: Beacon keeps the statements, not what the database answered, and the answer says so. Over MCP it is `get_session` with `command`. You may read a command's output when you may read its session's detail.

## What a file became {#files}

When a file is written through the tools (`write_file`, `edit_file`, the console's file manager) or uploaded over SFTP or `scp`, its file transfer keeps:

- `sha256_before` and `sha256_after`: the SHA-256 of what the file was and what it became, when Beacon can know them;
- `new_file` when there was none before;
- for a text file of at most 256 KiB, a unified diff of the change, sealed beside the session's recording and kept as long as the session.

The tools read a file before they write it. For an SFTP upload, Beacon reads the file over a second SFTP channel of the same connection before the client's open goes on, when it is at most 256 KiB, and follows what the client writes as it passes. `diff_omitted` says why a written file has no diff: `binary`, `too_large`, `unknown` (Beacon could not tell what was there before, or what was written), or `secret`.

Beacon never keeps the contents of a file whose name says it holds secrets. Its transfer keeps the hashes only, and its diff says "contents not kept". The names are:

- `.env` and `.env.*`;
- `id_rsa`, `id_dsa`, `id_ecdsa` and `id_ed25519`, with their `_sk` forms;
- `*.key`, `*.pem`, `*.p12`, `*.pfx`, `*.jks` and `*.keystore`;
- `.netrc`, `.pgpass`, `.htpasswd`, `shadow`, `gshadow` and `credentials`.

The session's recording still holds what passed through it, as every session's does. Read a diff with `GET /api/v1/file-transfers/{id}/diff`, or `get_session` with `transfer`.

## The agent run and its reason {#run}

An agent can say which run its work is for, and why. A hook's wake names its run, `ALERT/DELIVERY`: the alert group's id and the delivery. An agent working on its own uses an id of its own. It passes the run back on everything it does:

| Where | How |
| --- | --- |
| MCP | `run` and `reason` on the tools that act, or the headers `X-Beacon-Run` and `X-Beacon-Reason` ([Naming the agent run](../reference/mcp.md#run)) |
| REST | the headers `X-Beacon-Run` and `X-Beacon-Reason` |
| Its own `ssh`, `scp`, `sftp`, `rsync` | `BEACON_RUN` and `BEACON_REASON` in its environment, which the `SendEnv` line of Beacon's `ssh_config` block sends, or `-o SetEnv=BEACON_RUN=… -o SetEnv="BEACON_REASON=…"` ([Name the agent run](machines.md#run)) |
| Its own `ansible-playbook` | `BEACON_RUN` and `BEACON_REASON` in its environment, which the `SendEnv` of Beacon's Ansible inventory sends with every task ([Run Ansible through Beacon](machines.md#ansible)) |
| `kubectl` | the header `X-Beacon-Run`, or `/run/ALERT/DELIVERY` in the server's address ([Kubernetes clusters](kubernetes.md#kubectl)) |

The reason is one line, at most 500 characters, cleaned as text from outside Beacon. Beacon records both as given on the sessions, command records, file transfers, Kubernetes requests, notes, acknowledgements and audit entries the calls produced, and checks neither: the run is the agent's word. `run=ALERT/DELIVERY` on the timeline then lists everything that run did and why, over its alert's window: the wake, the agent's report, its notes, and every session, command, file and request in between.

## An agent investigates {#an-agent-investigates}

An agent asked why `web-1` stopped serving, after the fact, uses four calls.

1. **The alert.** `get_alert` with the alert's id gives the evidence and the first page of its timeline. A `command` event in it reads `alice / claude ran systemctl restart nginx on web-1 (exit 1) (why: restart the stuck proxy)`, with `command: 4182`, `session` and `run`.
2. **The window.** `get_timeline` with `machines: ["web-1"]`, `from` an hour before the alert, lists what else happened there: a `file` event at 01:52 with `transfer: 977` and `diff: true` (`/etc/nginx/nginx.conf`, written by `deploy-bot`), and a `config` event (an access rule changed).
3. **The output.** `get_session` with `command: 4182` gives `command_output`: `nginx: [emerg] unknown directive "proxy_pas"`. `next_offset` would continue it, were it longer.
4. **The diff.** `get_session` with `transfer: 977` gives `file_diff`: the `sha256_before` and `sha256_after`, and the diff, where `proxy_pass` lost its last letter.

Its note says what happened: a deploy at 01:52 broke the configuration; the restart at 02:03 failed on it. `get_timeline` with `run` lists everything its own run did, for the person who reads the note.

## Export a bundle {#export}

**Export** on the timeline (and on an alert's page) downloads the incident bundle of what the filters choose; `POST /api/v1/timeline/export` takes the same filters as JSON:

```bash
curl -fsS -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"alert": "0cdfbada62dd"}' -o incident.zip https://status.example.com/api/v1/timeline/export
```

The zip holds:

- `timeline.json`: the events;
- `sessions/ID/recording.cast`, `transcript.json` and `commands/SEQ.txt` (and `SEQ.stderr.txt`) for each session in it;
- `diffs/SEQ.diff` for each file change with a diff;
- `audit/entries.json`: the audit entries as the hash chain keeps them, with their sequence numbers and hashes; `audit/chain.json`: every record from the first entry to the nearest signed checkpoint (or from the checkpoint to the last entry) by its hashes; `audit/checkpoint.json`: that checkpoint;
- `MANIFEST.json`: who exported it and when, the filters, the SHA-256 of every file, and how to check them.

To check a bundle:

1. **Compare each file's SHA-256** with the manifest.
2. **Hash each audit entry again** as the manifest says (a version mark, its sequence and time, and each field with its length, SHA-256), and compare it with `hash`. An entry with fields you may not see is marked `redacted`: its hash can be followed, not computed.
3. **Follow `prev_hash`** through `audit/chain.json` to the checkpoint's `head`.

The checkpoint's signature is an HMAC with a key only Beacon holds: `beacon audit verify` on the host checks the whole chain and every signature.

A bundle holds at most 20,000 events and 256 MiB of files. What does not fit is left out, and the manifest names it (`cut`, `cut_reasons`, `omitted`). It holds what you may see, as the timeline does. The export is on the audit log (`timeline_export`) and the alert chat before the file is sent; if it cannot be recorded, it is not made (`audit.not_recorded`).

## Who sees what {#who-sees-what}

The timeline shows each reader what the records' own routes show them:

- alerts, changes, monitors and the audit log need `status:read`; the audit log shows a session's commands and a cluster's request bodies only to whoever may see those sessions and that cluster, as `GET /api/v1/audit` does;
- sessions follow the reader's machine access; their commands, outputs, replays and diffs need `sessions:read` or `machines:ssh`;
- command records and file transfers are those of the machines and clusters the reader covers now;
- sign-ins: an administrator sees every one, a person their own, an agent or a token none.

An agent sees what its owner may see, capped by its own access. The bundle follows the same rules.

## Next

- [REST API: What happened](../reference/api.md#what-happened) has every route and field.
- [MCP tools](../reference/mcp.md#what-happened) has `get_timeline` and the `run` arguments.
- [Put an agent on call](on-call.md#pass-the-run-back): the hook that names the run.
