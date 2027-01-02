# Changelog

## Unreleased

#### New

- Install a collector on any Linux machine from Beacon, over the bastion's SSH, for one machine or many. It sends the machine's metrics and security events to Beacon.
- Set what a collector collects in Beacon: the collection interval (5 to 300 seconds), the collector plugins, the processes to follow and the security events, for all machines, a machine group or one machine. A change is in force within a minute.
- Collectors report more about a machine: file descriptors, kernel and TCP counters, sockets, conntrack, processes by name and systemd units, under the metric names of node_exporter and process-exporter.
- Beacon evaluates alert rules itself: PromQL expressions with a duration, an effective time, a no-data alert and a choice of machines, with history, a test and import and export of Prometheus rule files. vmalert is no longer needed for rules of your own.
- 22 built-in alert rules cover every machine with a collector: CPU, load, memory, swap, disk space and inodes, file systems, file descriptors, OOM kills, disk and network errors, conntrack, the clock, named processes, systemd units and reboots.
- Query metrics through Beacon with `GET /api/v1/metrics/query` and the MCP tool `query_metrics`. A person or an agent reads the series of the machines they may use.
- Dashboards for machines: an overview of every machine's CPU, memory, disk, load and network, and on each machine's page the tab Monitoring with its charts and its processes.
- Instant query: run a PromQL expression in the console and read the result as a table or a chart.
- Alert rules, silences, inhibit rules and security events each have a page in the console, and the machines' list shows each collector's state with CPU and memory.
- Silence alerts by matchers (`=`, `!=`, `=~`, `!~`), with a preview of what a silence covers, a start and an end of your choice or no end at all. A person's or an agent's silence no longer stops at 24 hours.
- Inhibit rules are managed through `/api/v1/inhibit-rules`, and an alert that another alert inhibits stays in the alert list, marked as inhibited with the alert that inhibits it.
- Notification rules choose recipients by severity, labels and time of the week, and repeat a notification at an interval up to a maximum count. The first rule that matches decides, and your present settings are the default rule.
- The alert list counts its alerts by service and by alert name, and filters by both.
- A call to an agent carries the alert rule (`alert.rule`), the value that fired it (`alert.value`) and the machines it is about (`alert.machines`). Alert rules with `notify_at_once`, security alerts and `MachineDown` notify without the group wait.
- `MachineDown` fires when a machine's collector has sent nothing for three collection intervals and at least a minute.
- Security events: a collector reports logins, process starts, listening ports and changes to watched files. Beacon lists them by machine and raises `UnexpectedLogin`, `LoginBruteForce`, `SuspiciousProcess`, `ListeningPortOpened` and `WatchedFileChanged`.
- `beacon silence create -matchers` takes all four operators and any duration.
- `beacon storage verify` also checks the chain of security events.

#### Before you upgrade

- Alerts are grouped by machine as well: a `routing.group_by` that is still `[alertname, service]` becomes `[alertname, service, machine]`. Each machine then has an alert of its own, and a self-healing rule runs for each machine's alert. Alerts that fire during the upgrade stay as they are.
- An alert that an inhibit rule suppresses now appears in the alert list, in the state `inhibited`. Scripts that count firing alerts see more of them.
- `POST /api/v1/silences` takes exactly one of `duration`, `ends_at` and `until_ended`.
- The units in `deploy/probe/` set no memory limit any more. Add `MemoryMax=` to your own unit if a probe must stay under one.
- A host token may now read `GET /api/v1/agent`, which answers its collection configuration.
- Set `gateway.public_url` or `public_url` before installing collectors: a collector sends to that address.
- Where machines see Beacon at another address than `ssh.public_address`, set `ssh.source_addresses`, or `UnexpectedLogin` fires for Beacon's own logins.

## 0.3.0

### rc.83 (2027-01-02)

#### New

- **Silence until resolved** comes first among the silences on a card, in a chat and in the console, where it is the default.

#### Before you upgrade

- The runbook pages in `deploy/runbooks/` are gone, and the shipped vmalert rules no longer name them. Rules of your own that link there need another address.

### rc.82 (2026-12-31)

#### New

- Silence an alert until it resolves: choose **Silence until resolved** on its Feishu card, its page or its Telegram or Slack message. The silence ends with the alert, so you are notified if the alert fires again, and after 30 days at the latest. Agents and scripts give `resolved` as the duration.
- On a Feishu alert card, the links have a row of their own under the **Handle** list, with a line between them.

#### Before you upgrade

- Alerts no longer link to a runbook or a dashboard, and the settings `links.runbook` and `links.grafana_service` are gone: open the alert's page instead. A callback's payload no longer has `links.runbook` and `links.dashboard`, nor has an alert in the API `runbook` and `dashboard`, and `beacon-oncall` no longer sets `BEACON_RUNBOOK_URL`. Take the two settings out of scripts that change the settings, or they get an error.

### rc.81 (2026-12-31)

#### New

- A Feishu alert card has four parts, in one order for every alert: what is wrong in a sentence, its fields with a small label over each value (started, handler, object, silenced until, probe locations, self-healing), the **Handle** list with the links, and the last thing somebody did, an acknowledgement or a note, with its time and author.

### rc.80 (2026-12-31)

#### Fixed

- A note added to an alert redraws its Feishu card at once. In rc.79 the card showed the note only after something else changed it.

### rc.79 (2026-12-31)

#### Fixed

- A Feishu alert card shows the alert's last note again, with its time marked and its author in bold, and is drawn again when a note is added. The alert's page has the earlier notes.
- The card names an agent by its display name in the title and the description as well.
- The card of a firing alert gives the time it started without the time passed since, which stayed as it was when the card was drawn.
- The alert about an owner role given with `beacon` on the host says it was given by the command line on the server.

### rc.78 (2026-12-31)

#### New

- A Feishu alert card is now a list of short lines: when the alert started, what it is about, who is handling it and how self-healing jobs went, and a description while the alert fires. Acknowledging and silencing are in one list, **Handle**, and cards sent before still work. Notes and deliveries to HTTP callbacks and GitHub workflows are on the alert's page.
- Give an agent a display name in any script, when you connect it or later on its page. Alerts, cards, chat messages and records show it, and the agent signs in with the same name as before.
- An agent's token or browser sign-in can be given without an end: choose **No end** under **Valid for** or on the page in the browser. **Edit** in a token's menu changes how long it lasts, and the token itself stays the same.

#### Fixed

- **Open alert** on the card of a resolved alert opens the alert without a sign-in, as it does while the alert fires. So does the link in the message a Feishu group bot sends when an alert resolves.
- Signing in from some websites, such as Cursor on the web, no longer stops on the page where you press **Allow**. The browser returns to the website.
- That page is shorter. It says whether a website or a program on this computer signs in, lists each agent on one line, and shows what a role may do once you choose it.

### rc.77 (2026-12-30)

#### New

- When an agent acknowledges or silences an alert, notifications pause as they do for a person. The card, the chat and the alert's page show which agent has it, and a person can take the alert over at any time.

#### Fixed

- An alert about an expiring resource, sign-ins, the owner role or secrets no longer lists deployments that have nothing to do with it.
- Once you remove an expired resource, its alert no longer says that it expires soon.
- With vmalert, removing an expired resource no longer notifies people of its alert a second time.

#### Before you upgrade

- An agent's acknowledgement now pauses notifications for 4 hours, or as long as **An acknowledgement holds for** is set to, and its silence for as long as the silence lasts. Until now people were still notified. This also applies to acknowledgements agents made shortly before the upgrade. If people should always be notified, tell your agents not to acknowledge or silence alerts, or give them a role without `alerts:write`. In the API, `ack.paused` is gone.

### rc.76 (2026-12-30)

#### New

- To see what an agent did for an alert, filter sessions, command records, file transfers or the operation log by the alert, or by a single agent run.
- The operation log can also be filtered by machine, cluster or database.

#### Fixed

- An alert no longer lists deployments and sessions only because they happened while it was firing. It shows the changes from just before it started and the sessions of the agents it called.
- A Feishu alert card is shorter. It shows what is wrong, since when, who has it and the latest note, with the buttons to act. The other notes and how people were told are on the alert's page, where you also write a note.
- An alert's page, in the console or behind a shared link, shows each thing once: notes and acknowledgements are in **Response record**, and a part with nothing in it is left out.

#### Before you upgrade

- The console no longer has a timeline page. A person's page now opens their sessions, an agent's page opens its command records, and pressing an agent run in the operation log filters the log by it.
- Scripts and agents that read an alert need a change. In `GET /api/v1/alerts/{id}` and `get_alert`, `timeline` is now `record`, a list of the alert's own events, and `evidence.changes` is now `evidence.changes_before`. Changes made later are at `GET /api/v1/changes`, by service or machine.
- The sessions listed with an alert (`evidence.done.sessions`) are now only those of the agent runs it started, each with its `run`. All sessions are at `GET /api/v1/sessions`.
- The HTTP callback for an alert, the activity callback and the input of a self-healing job no longer have `links.timeline`, and `beacon-oncall` no longer sets `BEACON_TIMELINE_URL`. Have a program that uses them read the alert at `links.alert` (`BEACON_ALERT_URL`). To follow what people and agents do, use `after` on the sessions, the command records, the file transfers and the operation log, [as described here](https://beacon.openlinkos.com/reference/webhooks#after).
- `GET /api/v1/timeline` and the MCP tool `get_timeline` are gone. Read the sessions, the command records, the file transfers and the operation log instead: each can be filtered by person, machine, alert or agent run. Agents use `list_sessions` for sessions and commands, and `call_api` for the other two.
- `POST /api/v1/timeline/export` is now `POST /api/v1/alerts/{id}/export`, and its token needs `status:read`. The zip file holds one alert: its record and evidence, the sessions, commands and file transfers of the agents it called, and the audit entries with their proof.

### rc.75 (2026-12-30)

#### New

- While you create the Feishu app, the dialog shows under the QR code what Feishu last answered and when, so you can tell whether it still waits for you to confirm or gives no answer. An agent reads the same in `last_answer`.

#### Fixed

- A Feishu alert card cannot be forwarded, and its button to the alert's page reads **Open alert**.
- An alert's timeline, its page and its Feishu card now leave out deployments and sessions that have nothing to do with it, however long it has been firing. The page lists each change once, and a failed callback shows when it failed.

### rc.74 (2026-12-30)

#### New

- A Feishu alert card has fewer buttons. **Silence** is one list with 1, 4 and 24 hours, and what opens a page (the timeline, the runbook) looks like a link, so that **Acknowledge** stands out on a phone.

### rc.73 (2026-12-30)

#### Fixed

- The buttons of a Feishu alert card keep their labels on a phone. In a narrow chat they were squeezed into one line and showed only dots.

### rc.72 (2026-12-29)

#### New

- Connect the Feishu app by scanning a QR code. Add a channel of the type **Feishu app**, click **Create app** and confirm in Feishu: the app is connected, you are its recipient, and the dialog lists what is left to do in Feishu. An agent with the owner role can start it and give you the link.
- On the Feishu app's channel, **Check setup** shows whether its permissions and its connection are in order and sends a test card, and **Replace app** switches to a new app.

### rc.71 (2026-12-29)

#### New

- The Feishu app no longer needs a group. Leave **Alert chat ID** empty and every recipient gets the alert cards directly, in their own chat with the app. When one of them acknowledges or silences an alert, everyone's card shows it, and a buzz goes to each of them.
- When a card does not reach a recipient, the alert's **Notification record** names them and the reason, and after two failures in a row they are listed under **To handle**.

#### Before you upgrade

- Earlier versions do not start with a Feishu app that has no **Alert chat ID**. With a standby, upgrade both before you clear it, and enter a group again before you go back to an earlier version.

### rc.70 (2026-12-28)

#### New

- An agent can now find out what to request. Set **Visibility** on its page to **Names of everything its owner sees**, and it finds your vault items by name and website, and your clusters and databases by name, never with a username, password or note. It is off until you choose it, and an agent can request it.
- `beacon agent directory` turns this on or off on the host. While it is on, only the agent's owner can give it a token or an SSH key.

#### Fixed

- A request for a vault item now shows the item's name on its page and in the email, also when the agent requested it by its id.

### rc.69 (2026-12-28)

#### New

- `beacon config recipients` on Beacon's host sets who is notified of alerts, even before their chat is set up, so a script can now set up a new Beacon from start to finish. A token still cannot change the recipients.
- `beacon agent role` changes the role of an existing agent, up to its owner's. On the host, you can now give an agent the role **Owner** without removing it and making it again.
- `beacon agent until`, `beacon agent token` and `beacon agent ssh-key` set when an agent ends, print another token for it and change its SSH keys. `beacon agent add` takes `-until` too.
- `beacon user group` manages user groups on the host, and `beacon user sign-out`, `withdraw` and `remove` sign someone out, take back an invitation and delete an account.
- An agent or a member that lacks a role, a machine, a cluster, a database or something in the vault can now request it, on the page **User management › Access requests**, with the MCP tool `request_access` or with `POST /api/v1/access-requests`. Whoever may give that access sees the request under **To handle** and by email, and grants or refuses it with one click.
- When Beacon refuses something for lack of access, the message now says how to request it, for agents over MCP, REST, SSH and `kubectl` too.
- An agent with access to **My vault** can now list, make, change and delete your Sends over the API. It encrypts them itself, so Beacon still cannot read them.
- With **Use only**, an agent can now sign in to websites and APIs that take the password in a form or in JSON, and go on with the session it gets.
- With `beacon login`, an agent's command line signs in through the browser, and `beacon vault run` needs no token in the environment any more. `BEACON_TOKEN` still works.
- **Use only** is now enough for `beacon vault run`, which can also hand a program a secret as a temporary file, such as an SSH key.

#### Fixed

- An agent signed in through the browser that uses a Kubernetes cluster is now told that such a sign-in cannot, and to use a token. Before, the message said that an access rule was missing.
- A setting changed while Beacon is starting now takes effect everywhere. Before, a rule engine's token replaced at that moment was refused, and the old one accepted, until the next change or restart.
- Settings saved at the very moment Beacon reads them again now stay in effect. Before, the earlier ones could come back for a while, and the next change was refused.
- On SQLite, an internal error during a change to the database no longer blocks the changes after it, and Beacon still stops cleanly.
- A session that had only just begun when Beacon stopped is now recorded as interrupted, like every other session open at that moment.

### rc.68 (2026-12-27)

#### New

- An agent that may use all machines can now use every cluster and database its owner may use too, including those added later. The choice is now called **All machines, clusters and databases**, and `-machines all` means the same.
- An agent can have the role **Owner** and administer Beacon for you: people, agents, groups, access rules, settings, notification channels and self-healing rules. You choose this role by hand, for an owner's agent only, and the agent can never do more than its owner.
- In the vault, an agent's access has four permissions: **Use only**, **View**, **Edit** and **Manage**. You give it on an item, a collection or **My vault**.
- With that access, an agent can read, add, change and delete items, import and export them over the API, and give other agents access, within what its owner may do.
- MCP has two new tools, `save_secret` and `delete_secret`, with which an agent adds, changes and deletes vault items. Their answers show no secrets.
- When an agent needs a password or another value it should not see, it can ask you with the MCP tool `request_input` or `POST /api/v1/inputs`. You see who asks and why, what will happen and where the value goes, and fill it in. The agent learns whether the call worked, never the value, and nothing is sent if the target changed after you looked. A value that is refused can be corrected and submitted again, 5 times at most.
- `POST /api/v1/silences` silences every alert with the labels you name, for up to 24 hours.
- An agent can set Beacon up and administer it over MCP, as far as its role allows. `get_setup` lists what is still missing and the tool for each step, and `search_api` and `call_api` reach every route of the REST API, down to the settings of each type of notification channel.
- The list of MCP tools takes far less of an agent's context at the start of a conversation.
- **Getting started** on the overview is now a list in order, and each step opens the form that does it. It begins with connecting an agent, and notifications count as set up once critical alerts go to a channel that has delivered a test. `GET /api/v1/setup` returns the same list.
- An agent can now use a password or a key from the vault in a command or a file on a machine without seeing it. **Use only** is enough. Beacon takes the value out of the output, the recording and the records, which protects against accidents and not against an agent that sets out to get it: give an agent on machines only what you would trust it with.
- `use_secret` also signs in with a login's username and password, takes a method and headers, and answers with the headers for paging and rate limits. An API credential can allow several methods, under **Other methods**. A login is used only where its **Match** allows. An agent needs a secret of at least 8 characters and, unless it may read the item, one that is not weak.
- When a service gives the secret back in its answer to `use_secret`, Beacon withholds the answer, records it and raises an alert. Whoever may not read the item cannot use it in requests from then on, until someone who manages it chooses **Resume use** on its page.
- `beacon vault run` starts a program on an agent's own computer with secrets from the vault in its environment. The agent needs the permission **View**.
- An item's **Access** shows when each agent last used it, and the vault's records have the agent's run and reason.
- People and agents can have the role **Auditor**. It reads every record and can raise alerts, but it changes nothing and reads no secrets. The notes it adds to an alert are not shown on status pages.
- An agent can raise an alert about something it found, with the MCP tool `raise_alert` or `POST /api/v1/alerts`. The recipients are notified as for any alert, and every message and page says who raised it. One person, agent or token can raise 30 an hour.
- With an **Activity callback** on its page, an agent is sent what people and other agents do, seconds after it is recorded. The guide page "Supervise agents" shows how to use it.
- In the API, the timeline, the audit log and the commands take `after`, so that a program reads on where it stopped and misses nothing.
- You can disable an agent on its page and enable it again later. Meanwhile its sessions are closed, its tokens and keys are refused, and the jobs and self-healing rules it saved do not run.
- An alert about a person or an agent links to their page, and an owner can end it on the alert's page.
- Beacon raises an alert when someone is given the role **Owner**, except by an owner to their own agent, when sign-ins fail repeatedly on an account or from an address, when an agent reads many secrets and when a service gives a secret back. Turn each on or off under **Monitoring › Notification rules**.
- **Connect agent** under **User management › Agents** sets an agent's role, machines, vault access and end in one dialog, then shows what to paste into Claude Code, Codex, Cursor, another MCP client such as a hosted chat bot, or the command line.
- An agent's page shows its role, machines, vault access and end on one tab, and each is changed there.
- An agent can have an end, after which its tokens, sign-ins and SSH keys stop working.
- When you add a notification channel, one choice, **Used for**, decides whose alerts it receives. Each type is listed once, and a webhook URL stays readable while you type it.
- The record of a command names the vault items it was given and shows the agent's reason. The timeline, an item's activity and the alert chat say which agent used which password for a command on which machine.
- A database's or Telnet device's login, a cluster's token, a notification channel's secrets and those in the settings can come from a vault item. Choose **Use vault item** where you enter them, and from then on you change the password only in the item, whose page lists the places that use it.
- A cluster's client certificate and key can come from two hidden fields of a vault item too. When you change the item, the cluster is checked at once, and its page shows whether the new credential works.
- **Vault › System credentials** lists every login, token and secret Beacon uses itself: where, whether it comes from an item, who set it and when.
- `beacon agent add` prints what to paste into each client, and `beacon setup` ends with how to connect your agent. The role is now set with `-role`; `-preset` still works.

#### Fixed

- Changes to monitors, notification channels, settings and vault items made in the console are now recorded as made in the console. The audit log said API before.
- The reason and the run an agent gives are now recorded on everything it changes. The audit log left them out for agents, groups, access rules, monitors, notification channels and settings.
- A request with an API credential is no longer sent to a private address when the endpoint's name leads to one. For a service in your own network, add its host to **Allowed API hosts** under **Vault › Settings**.
- The page that opens when a client signs in lists your agents, so that Claude Code signs in as the agent you made for it and not as a second one. When something is wrong there, it says what.
- The timeline now shows a single command, or a single file read or written, on one line. Before, its session had a second one.
- **Recipients** asks for chat IDs only for the chats that have a channel, and refuses an ID for a chat without one. IDs already saved stay.
- Adding the server Beacon runs on by `localhost` is refused with what to do instead: use its LAN or public address.
- An auditor's page no longer says it can use all machines: an auditor reads every record and signs in to no machine.
- An agent or a person can no longer be saved with **Selected machines** and none chosen.
- On the page where you allow an agent to sign in, the machines you selected stay selected when its name has to be corrected. Before, the choice went back to all machines.
- The dialog that pauses SSH access now says that sessions on clusters and databases close too.
- On a phone, **Disable** is a button on an agent's page, and nothing moves into the place of **Acknowledge** once you have pressed it.
- An empty list now has the button that adds its first entry, and a count of one is written in the singular.
- The vault no longer stops with "cannot be verified" when it is read at the very moment it is changed.
- A change to an agent's role or machines now reaches clients that signed in through the browser at their next request, without signing in again.

#### Before you upgrade

- Self-healing rules that call an address or start a GitHub workflow no longer run for alerts sent with an `alerts:send` token, as rules that run a job never did. If one should, turn on **Also run for external alerts** in the rule.
- An agent or a token that already had all machines keeps the machines alone. To add clusters and databases, choose **All machines, clusters and databases** on the agent's page, and have clients that signed in through the browser sign in again.
- An agent's vault permission **View without secrets** is now called **Use only**. Such an agent could only send an API credential's request. It can now also use the item's secret in commands and files on the machines it can log in to, and send requests with a login. End the access where this is too much.
- A client that signed in through the browser with fewer machines or a lower role than its agent keeps that limit until its sign-in ends, and its agent's page shows it under **Credentials**. Sign in again to have it follow the agent.
- An operator can now give in an access rule only what they may use themselves. Rules you have stay as they are, and an owner can still give everything.
- A job someone else saved can now be switched on only by an owner, or by you when your own agent saved it. Before, any operator could. Switching it off and deleting it are as before.
- In the API and MCP, the timeline no longer has a `session` event for a session of one command or one file. Scripts read the `command` or `file` event instead, which has the session's id.
- Only an owner, or an owner's agent with the role **Owner**, can now resume SSH access after a pause. Operators can still pause it, and `beacon ssh resume` on the host works as before.
- An agent with the role **Operator** can now end sessions and, with access to all machines, change access rules within its own access. A **Custom** agent with `accounts:write` can now manage people and agents. Check your agents under **User management › Agents**, and choose a smaller role where this is too much.
- An agent you let **Read the secrets** can now download the attachments too, and export a collection it was given when its owner manages that collection. End the access where this is too much.
- API routes that only a person may use now answer an agent or a token with `403` and `auth.person_required`. Those that need a console sign-in answered `401` and `auth.required` before.
- A **Custom** agent with `config:write` or `accounts:write` can now read `GET /api/v1/settings`, which shows only whether a secret is set.
- Making an agent's token, adding its SSH key, and giving an agent the role **Owner** or a new permission now ask for your password again when you signed in more than 10 minutes ago. So does allowing a client the role **Owner**.
- Changing the labels or groups of a machine, cluster or database is now refused when an access rule would then give more than you may use yourself. Owners are not affected.
- Only an owner can now change who receives alerts and the keys of Feishu's callbacks, and turn on the buttons of a Telegram channel with an API address of its own. A script's token with `config:write` is refused.
- Nobody but you can now make a token or add an SSH key for an agent that has access to **My vault**, not even an owner.
- A token that an agent makes after signing in through the browser now ends with that sign-in. For a script that runs on its own, make the token on the agent's page. Tokens made before the upgrade are not affected.

### rc.67 (2026-12-24)

#### New

- `beacon audit verify` checks the sign-in log too.
- Status pages and shared links load faster: their stylesheet is 75 KB instead of 209 KB.
- A notification channel can receive the alerts of every monitor, also of those that name other channels: tick **Alerts of every monitor**.
- Webhook channels have a **Payload version**. Version 1 is what the old webhook setting sent.
- The metric `beacon_notifications_total` counts what notification channels send, too.

#### Fixed

- A session that Beacon closes at its recording limit always ends with an error for the client. Now and then it ended with exit status 0.
- On PostgreSQL, a statement that hangs is cancelled after 15 seconds and no longer holds up other changes. The setting `storage.audit.checkpoint_interval` takes effect again. Before, the operation log was signed every 24 hours whatever it said.
- A command you begin to type before the prompt is back, then complete with Tab or take from the history, is on record as it ran. Before, it could be missing or have the wrong text.
- A monitor whose server refuses the client certificate gives the reason `tls`. Now and then it said `connect`, mostly from probes on Windows and over HTTP/2.

#### Before you upgrade

- Back up Beacon before you upgrade. To go back to an earlier version, restore that backup: run on the upgraded data, an earlier version no longer sends every alert to the webhook or Slack address below.
- A webhook or Slack address in the settings from before notification channels becomes a notification channel on the first start and receives the same alerts. Nothing needs doing, unless a script sets the address through the API: it now belongs at `/api/v1/notification-channels`.
- Bookmarks of console pages whose address changed in rc.65 or earlier, such as `/workspace/silences` or `/workspace/settings/ssh`, no longer redirect. Open the page from the menu and save it again.
- Shared links to alerts and sessions made before rc.13 no longer open. Share the page again for whoever still needs it.
- If you installed vmalert with Beacon's rule files, delete `probes.yml` and `expiry.yml` from `rules/` and restart vmalert. Beacon raises `ProbeLocationDown` and `ResourceExpiring` itself.

### rc.66 (2026-12-23)

#### New

- Install from one file: download `compose.yaml` and run `docker compose up -d`, without cloning the repository.
- On a server, two lines in `.env` set up your own domain with an HTTPS certificate.
- The page that creates the first account asks for the language and the time zone.
- A probe location starts with one `docker run` command, which you copy from **Probe locations**.
- vmalert is optional: Beacon itself alerts when a probe location stops reporting or a resource is about to expire.
- One port, 17001, serves people, agents, probe locations and scheduled jobs.
- A push monitor shows the whole address its job calls, `push_url` in the API.
- The addresses and trusted proxies in `.env` take effect each time you change them.
- The console warns when it is opened over plain HTTP, because a browser does not keep the sign-in there.

#### Fixed

- When Beacon starts again after being stopped for some minutes, one failing location no longer takes a monitor down before the others have reported. The same holds for a monitor just created or resumed.
- Monitors are still judged while VictoriaMetrics does not answer.
- Figures on a chart's axes are readable on high-resolution screens.
- Started without its key file, Beacon says that `master.key` is missing and no longer writes a new one over data that has one.
- `beacon storage migrate` moves everything to PostgreSQL. Before, the vault, databases, notification channels, command records, file transfers and more stayed behind in `beacon.db`.
- A probe location that is stopped or restarted no longer reports the checks it breaks off as failures.
- A machine's page shows its new state as soon as **Run setup** is done.
- An uptime of 100% is no longer red while the monitor is degraded.
- Lists of self-healing rules, sessions and jobs are no longer cut off in a narrow window, and a monitor's figures stand on one line.
- Beacon's own home page says what it is: agent-native SRE infrastructure.
- The days of weekly maintenance are labelled **Days of the week**. In Chinese the label said that something was turned on.
- People are shown by username everywhere.
- An access rule shows each account separately.
- `beacon user reset` says that it also removes the person's SSH keys and passkeys.

#### Before you upgrade

- An installation made with `install.sh` keeps working: raise `BEACON_VERSION` in its `.env`, then run `docker compose pull && docker compose up -d`. To move it to the one file, see [Deployment](https://beacon.openlinkos.com/reference/deployment#from-install-sh).
- With vmalert, `ProbeLocationDown` and `ResourceExpiring` stay one alert each. A label that your copy of these rules adds is dropped: change silences and notification rules that go by it.
- Without vmalert, turn off **Warn when its Watchdog stops** in **System settings › Storage**.
- Through a proxy, `/readyz` no longer says why Beacon is not ready. To see the reason, query port 17001 on the server itself.
- If you moved to PostgreSQL with an earlier version, keep `beacon.db`: what stayed behind is still in it.
- `deploy/install.sh`, `deploy/Caddyfile`, `deploy/.env.example`, `deploy/try/`, `deploy/catalog/` and `deploy/monitors/` are no longer in the repository.

### rc.65 (2026-12-23)

#### New

- An alert shows who was on its machine and what they ran, and replays it from the command.
- Reasons say what was seen, such as "HTTP 502, expected 2xx", in the alert, the notification and the overview.
- Alerts of Beacon's own rules and monitors have titles in your language, and their content stays current, such as "edge-1 expired 26 days ago".
- The first notification channel covers every monitor. A channel that no monitor uses and an alert that reached nobody are both marked.
- **Notification rules** shows who is notified now.
- A self-healing rule whose runs fail is red, says why, and is under **To handle** from two failures in a row.
- New HTTPS monitors warn 14 days before the certificate expires, domain monitors 30 days before the domain does.
- An access rule warns when another rule grants more, or when the person's role cannot connect to machines.
- Records are searched as you type, and over a longer period when nothing is found.
- Replays and shared recordings start at the command you found.
- The search finds settings.
- Each role is shown with what it can do.
- **Machines** lists each machine once: the tree beside the list has groups and favourites only.
- Collections are added and managed in the vault's filters and are no longer in the menu.
- A probe location whose machine has expired says so, with **Change date** beside it.
- Hovering a time shows its UTC offset. The top bar names your time zone when it differs from Beacon's.

#### Fixed

- Security: a new person, agent or group with the name of one removed before used to receive what that one had left: personal vault items, places in collections, Sends, saved jobs. Removing someone now deletes these, with their personal vault.
- The setup script no longer leaves a configuration that sshd refuses.
- On PostgreSQL, machines show their last connectivity check again.
- Links from alerts open without a second sign-in.
- **Check now** works on the first monitor of a new installation.
- A successful sign-in to a machine counts as a passed check.
- A double click on **Acknowledge** no longer opens **Silence**.
- A generated password is in the field at once, and only **Done** closes the recovery codes.
- MCP clients keep working when a later version adds fields to an answer.

#### Before you upgrade

- If you ever removed someone and gave their username to somebody else, look for `vault.names_found` in the operation log after the upgrade: it names accounts that hold older vault items.
- On machines behind NAT, run `sshd -t` as root. If it says `Bad configuration option: PerSourcePenaltyExemptList`, run the script from the machine's **Setup** tab again before the machine restarts.
- Domain monitors without `cert_expiry_days` now alert 30 days before expiry. Set 0 to turn it off.
- A script that matches an alert's `title` should use its labels or `annotations`.

### rc.64 (2026-12-23)

#### New

- The console is laid out anew in three parts, monitoring, bastion and vault, in light and dark. Each machine, monitor, alert and person has a page.
- **Self-healing** runs a saved job when an alert fires, beside calling an HTTP address or starting a GitHub workflow.
- **Notification rules** say who is told of which alerts. A channel can take only some severities and hours, and an alert shows who was told.
- The terminal is on the machines' page. The **Job centre** has quick commands, files to send, saved jobs and the run history.
- Command records hold each line typed in a terminal, also inside `sudo -i`, `ssh` and `mysql`.
- The overview covers 24 hours, 7 or 30 days: what to handle, who is on which machine, and what people and agents did.
- The vault is open for as long as you are signed in.
- Planned maintenance can be changed, and several alerts acknowledged or silenced at once.
- Each release has the browser extension for Chrome, Edge and Firefox.

#### Fixed

- Security: whoever could change an address could have the password, key or token kept for it sent there. A new address now asks for the secret again.
- Security: people who reach no machine saw everyone's commands, SQL statements and file transfers (rc.56 to rc.63).
- Security: whoever could read the audit log saw the names of personal vault items and what jobs ran.
- Security: recordings kept every key typed, passwords at `sudo`'s prompt too. They keep what the screen showed.
- Security: a Redis client could get the password that Beacon keeps (rc.57 to rc.63).
- Security: some input of `kubectl exec`, changes over SFTP and database statements went unrecorded, and some records of statements showed a password.
- Security: a machine, an SSH client or a database client could stop Beacon or fill its memory.
- Security: a machine, cluster or database added under an old name showed the records of the one before, and a new person with a removed person's username got their groups.
- Security: saving a form could give back access that someone else had just taken away.
- Security: people could go on watching a live session after losing access, and a session whose client no longer answered could not be ended.
- Security: the password generator's history stayed in the browser after signing out.
- The file manager deleted and renamed files in the directory typed, not in the one listed.
- A restart no longer loses alerts that were sent once, nor the records of open sessions.
- People are told again when an alert gets worse or when its silence or acknowledgement ends, and one slow channel no longer holds up the others.

#### Before you upgrade

- In webhook receivers and message templates, handle the `event` values `severity_raised`, `silence_ended`, `alert_added` and `ack_ended`, or treat an unknown one as `firing`.
- Change the passwords that were typed into terminals, and shorten **Keep sessions for** (`ssh.keep`) to delete old recordings and command records.
- Change the passwords of Redis databases that were reached with people's or agents' own clients (rc.57 to rc.63).
- If someone you do not trust could change settings, clusters or machines, look in the audit log for `settings.update`, `cluster_update`, `machine_update` and `machine_add`, and replace the secrets of what they changed.
- A script that changes an address sends its secret again.
- To erase from the disk what was deleted before, stop Beacon and run `sqlite3 beacon.db VACUUM` in its data directory.
- If you changed the inhibit rule in `routing.inhibit`, add `machine`, `host` and `instance` to its `equal`.
- Take `/api/v1/vault/unlock`, `/vault/unlock/options`, `/vault/lock`, `/vault/activity` and `lock_timeout` out of scripts.
- Account templates are gone: in `POST /api/v1/machines/bulk`, send `add_accounts` in place of `template`.
- `DELETE /api/v1/notification-channels/{id}` can answer `200` with a `warning`. Accept it beside `204`.
- A script that turns off **Ask for my password each time** sends `password`.
- In PagerDuty, Opsgenie, Splunk On-Call, Grafana OnCall, GoAlert, Alerta, Keep, PagerTree, SIGNL4 and Squadcast, one alert can have several incidents, with keys that end in `-2`, `-3` and so on. Check automation that goes by the key.

### rc.63 (2026-12-10)

#### New

- The vault imports the files of twenty more password managers, and Bitwarden's attachments.
- Monitors for Docker hosts over TCP, Tailscale ping, and Minecraft Bedrock, Quake 3 and FiveM servers.

#### Fixed

- Security: an import could put hidden fields into the notes, where they can be read.

#### Before you upgrade

- Upgrade the probes too: older ones skip the new monitor types.

### rc.62 (2026-12-09)

#### Fixed

- Security: a Redis client could read Redis's password with `CONFIG GET` or `ACL`.
- An alert's timeline no longer shows files and SQL statements that have nothing to do with it.
- Switching terminal tabs no longer garbles the shells in the background.

### rc.61 (2026-12-09)

#### Fixed

- Security: a notification channel's saved secrets could be sent to a changed address, by a test or a save.
- Security: Redis's own password was shown by `CONFIG GET`, and some passwords in SQL Server, MongoDB and Redis Sentinel statements stayed in the records.
- Security: a directory downloaded from a machine could unpack files outside its folder.
- Security: an old probe's token could write results in the name of Beacon's own location.
- Security: Redis and SQL Server clients could make Beacon use much memory.

### rc.60 (2026-12-08)

#### New

- A new Beacon checks monitors from its own server at once, and the overview lists the first steps.
- The sign-in page says how to make the first account.
- Releases for macOS.

#### Fixed

- A probe location with nothing to check no longer raises `ProbeLocationDown`.
- Public pages follow the settings under **General** without a restart.

### rc.59 (2026-12-08)

#### New

- A Send can have a private note and hide its text until it is asked for.
- The timeline of a group's alert has the changes of its members.
- Machines can be filtered by an account that fails.

#### Fixed

- Claude Code, Codex and other MCP clients can sign in through the browser again. They could not in rc.58.

### rc.58 (2026-12-07)

#### New

- Acknowledge and silence alerts from Telegram and Slack.
- Beacon finds the accounts of a machine and checks each. Accounts and notes can be added to many machines at once.
- A pod's files are in the console.
- The vault has nested collections, an archive and sorting, and a Send can be changed after it is made.
- Imports from 1Password 7 and 8, Proton Pass and Dashlane.

#### Fixed

- Security: the page that allows an MCP client accepted a form sent from another site.
- Uptime counts time rather than checks.

### rc.57 (2026-12-07)

#### New

- SQL Server, MongoDB and Redis are used without seeing their passwords.
- Status pages show push monitors, groups and the last 30 minutes.
- A notification channel can be tested before it is saved.
- Beacon checks SSH to each machine every five minutes, and many machines can be changed at once.
- The file manager uploads several files, downloads directories and edits text files.
- A command record opens the command's output.
- The vault acts on several items at once.

#### Fixed

- Security: odd file names on a machine could lead the file manager outside its directory.
- Security: passwords in MongoDB and Redis commands that Beacon could not read, and in databases' errors, stayed in the records.
- Beacon no longer stops answering when several people open the vault, and `mongosh` no longer loses its connection.

### rc.56 (2026-12-07)

#### New

- Monitors load pages in a real browser, with a screenshot of what it saw.
- PostgreSQL and MySQL databases and Kubernetes clusters are used without seeing their credentials, in the console and with people's own clients, and all is recorded.
- The bastion takes Telnet devices, machines behind a gateway, Ansible and people's own SSH clients, and a live session can be shared.
- One timeline has everything that Beacon recorded, with an export.
- Sign in with passkeys, security keys or codes by email, and let Beacon remember a device.
- Beacon sends email: invitations, password resets and security notices.
- The vault keeps passkeys, checks for known breaches, imports ten more formats and makes email aliases.
- Notification channels of 58 kinds.
- Monitors for SQL Server, RabbitMQ, Kafka, SNMP, RADIUS and game servers.

#### Fixed

- Security: a credential without access to machines could list every machine's command records.
- Commands over SSH no longer end without an exit status, which Ansible took for an unreachable machine.

#### Before you upgrade

- Command rules are gone, with `/api/v1/command-rules` and `beacon access commands`. Every command is still recorded.
- Access rules have no networks, times or actions any more, and a rule that had them allows every use from anywhere at any time. Review those rules: the audit log has each under `access_rule_migrate`.
- A rule for all machines, a group or a label now reaches core machines too. Narrow it where that is too much.
- Take `sources` and `windows` out of scripts that write access rules (they are refused), and `beacon user machines` (it is gone).
- Upgrade the probes too: older ones skip the new monitor types and options.

### rc.55 (2026-12-03)

#### New

- The browser extension offers to save a new login and to update a changed password.
- Files can be sent by link, encrypted in the browser.
- The vault has nested folders, export as CSV, a username generator and cloned items.
- Send a file to many machines, run a job on a schedule, import machines from a CSV file and mark favourites.
- The terminal shows two sessions side by side, or types into every tab at once.
- A notification channel's messages can have a title and a text of your own.
- Maintenance can repeat every so many days, a monitor's statistics can be cleared, and badges have styles.
- The Feishu app, its recipients and the calls to agents are set up in the console.
- A person can take over an alert that someone else has acknowledged.
- Access rules can be limited to networks and times of the week (until rc.56).

#### Fixed

- A machine that refuses Beacon's certificate is no longer called unreachable, and the check says what to look at.

#### Before you upgrade

- Scripts get `503` instead of `502` when a machine or a service behind Beacon cannot be reached.
- Take `upside_down` out of group monitors: it is refused there.

### rc.54 (2026-12-02)

#### New

- A password vault: logins, notes, cards, identities, SSH keys and API credentials, in personal vaults and shared collections, with attachments, one-time codes, Send, import and export.
- Agents can use a secret of the vault without seeing it, or read it, until a time you set.
- A browser extension fills logins, and a trusted contact can get into your vault in an emergency.
- Monitors of one kind replace target sets, modules and heartbeats: HTTP, TCP, ping, DNS, push, registry, Git, domain expiry, gRPC, Docker, databases, MQTT, SMTP and groups.
- Notification channels: webhook, Slack, Discord, Telegram, Teams, email, ntfy and others, each with a test.
- Access rules say who may use which machines, as which account. Machines have several accounts, groups and labels.
- Live sessions can be watched and ended, commands and file transfers searched, and a command run on many machines.
- Two-step sign-in with an authenticator app, a sign-in log, and a list of your sessions to sign out of.
- User groups, and a command palette (<kbd>⌘</kbd> <kbd>K</kbd>) that goes to any page.
- Maintenance repeats weekly, monthly or by a cron expression. Status pages have a logo, a footer, an announcement and badges.

#### Fixed

- Commands typed on machines with bash older than 4.4 are recorded again.
- Repeating maintenance planned in the console ended an hour after it began.
- A channel hears of a failure before it hears of the recovery.
- Invitation, reset and share links are whole addresses even when Beacon has no public address set.

#### Before you upgrade

- Target sets, the module file and heartbeats become monitors on the first start. Scripts use `/api/v1/monitors` in place of `/api/v1/config/targets`, `/modules` and `/heartbeats`.
- Team credentials move into the vault with their ids. Scripts and agents use the vault's routes and tools in place of `/api/v1/team-credentials` and `use_team_credential`.
- Reference deployment: take this release's `compose.yaml` and `monitors/`, and replace `rules/` whole. Old rule files left there send alerts twice.
- The notification webhook and Slack settings become channels that stay quiet until you clear the old setting. The webhook's payload then has `version` 2.
- Scripts: `GET /api/v1/me` replaces `/capabilities`, `POST /api/v1/alerts/{id}/silence` replaces `/silences`, and `POST /api/v1/probe-now` replaces `/monitors/{id}/probe`.
- Scripts: `GET /api/v1/alerts/{id}` replaces `/evidence`, `/timeline` and `/incident-outcomes`, `/machines/{name}/files/text` replaces `/machines/{name}/file`, `/invitations` replaces `/users/invitations`, and `POST /api/v1/tokens/{name}/renew` replaces `/token/renew`.
- Agents: `save_machine` replaces `add_machine` and `update_machine`, `get_alert` replaces `get_evidence` and `get_timeline`, and `save_monitor` replaces `put_config`. Tools for people, tokens and settings are gone from MCP.
- Sign in to the console with an account: a token no longer opens it.
- Back up `vault-attachments/` in the data directory together with the database.
- Upgrade the probes too: older ones skip ping, DNS and the newer HTTP options.

### rc.53 (2026-11-29)

#### New

- Each kind of thing has a page of its own in the console, and the console works on a phone.
- Silence a service or an alert name for up to 24 hours, with a reason.
- Adding an agent starts with how it connects: through the browser, or with a token.
- The console asks before what cannot be undone, and says what will happen.

### rc.52 (2026-11-28)

#### New

- Settings and secrets are kept encrypted in Beacon's database and take effect as soon as they are saved.
- A terminal in the browser, with every session recorded.
- Team credentials keep passwords, tokens, SSH keys and notes, and an agent may use or read one where you allow it.

#### Before you upgrade

- `config.yaml`, the secret files, `-config`, `check-config` and reloading with `SIGHUP` are gone. Set everything under **Settings**, or with `beacon config set`.
- To keep your keys, name them for the first start in `BEACON_SSH_HOST_KEY_FILE`, `BEACON_SSH_CA_KEY_FILE`, `BEACON_RULES_TOKEN_FILE` and `BEACON_VM_PASSWORD_FILE`.
- Back up `master.key` in the data directory: without it the settings and secrets cannot be read.

### rc.51 (2026-11-28)

#### New

- Every token, agent and sign-in says which machines it reaches: all, those it names, or none.
- Owners see the pending password reset links and can withdraw them.
- VictoriaMetrics can ask for a username and a password.

#### Fixed

- Security: an open SSH connection went on after its machine was changed or removed. It closes at once.
- Security: a session went on unrecorded when its recording could not be written or was full. It ends.
- Security: invitations, reset links and new tokens could give more than whoever made them had, and outlived their maker's access.
- Security: a machine could write results in another's name, and one sender could resolve another's alerts.
- Security: text from alerts and probes could mention people or add links on Feishu cards, and a callback to Beacon could be sent again.
- Security: changes to access could happen without an entry in the audit log. They are refused when the entry cannot be written.
- An agent's or a token's silence no longer keeps people from being told.
- Wrong passwords lock a username only for the addresses they came from.

#### Before you upgrade

- Tokens, agents and sign-ins that named no machines now reach all of them. Review them, and narrow them with `beacon token machines`, `beacon agent machines` and `beacon user machines`.
- A script that makes a token or an agent without machines gives it none. Pass `-machines all` or names.
- Run the `Match User` line of the machine setup on each machine, so that it trusts Beacon for its one account only.
- Make new invitation and reset links: those made before no longer work.
- With `callback: http` for Feishu, turn on encryption in the app and set `feishu.encrypt_key_file` before the upgrade.
- Automation that silences alerts so that nobody is told uses `beacon silence create` on the host. A token's silence no longer does that.
- Each heartbeat names its sender: set `machine` for one sent through a probe, or enrol it with `beacon enroll heartbeat NAME`.
- Your own copies of the alert rules take the new expressions, with the job names of `deploy/metrics/scrape.yml`. The rule engine sends its alerts with the rules token.
- A token needs access to all machines to add or change one, and cannot resume SSH access: a person does, or `beacon ssh resume` on the host.
- Move credentials out of `victoriametrics.url` into `victoriametrics.username` and `victoriametrics.password_file`.
- Prometheus writes with version 1 of remote write (`protobuf_message: prometheus.WriteRequest`).
- Reference deployment: take `compose.yaml` and the `trusted_proxies` line of `config.yaml` together.
- Upgrade both instances of a pair together. After going back to an older version, tokens and agents reach no machine.

### rc.50 (2026-11-27)

#### New

- The console and the public pages have a new look, in light and dark, and <kbd>⌘</kbd> <kbd>K</kbd> jumps to a page.
- Agents and the state of SSH access can be read over REST and MCP.

### rc.49 (2026-11-26)

#### New

- A new console for desktop and phone is the default.
- Simpler status pages.

### rc.48 (2026-11-25)

#### New

- A service that is down shows the machine it runs on, which you choose in the console.

### rc.47 (2026-11-25)

#### Fixed

- An alert acknowledged only on a phone stays in the list until a person takes it over.

### rc.46 (2026-11-25)

#### New

- The incident history shows who was told, what an agent did, who took over and whether checks passed.
- `beacon-oncall check` tests an agent's setup before an alert needs it.

### rc.45 (2026-11-25)

#### New

- Check SSH to a machine without running a command on it.

### rc.44 (2026-11-25)

#### New

- Search the text of files on a machine, over REST and MCP.
- Sessions say whether a person, an agent or a token opened them.

### rc.43 (2026-11-25)

#### Fixed

- A session does not start when it cannot be recorded, and recordings kept in S3 are uploaded again after a restart.

### rc.42 (2026-11-25)

#### New

- The incident history can be filtered by severity, time and what was recorded.

### rc.41 (2026-11-25)

#### Fixed

- A Pushover emergency alert is stopped even when the first try to stop it fails.

### rc.40 (2026-11-25)

#### New

- The latest note on an alert stands beside its buttons.

#### Fixed

- A recovery that did not reach Feishu is sent again after a restart.

### rc.39 (2026-11-25)

#### Fixed

- Security: sessions, transcripts and recordings of machines that a credential does not reach could be read.

### rc.38 (2026-11-25)

#### New

- Owners make and revoke share links to an alert or a session.

#### Fixed

- Security: a shared alert opened related alerts and recordings without signing in.

### rc.37 (2026-11-25)

#### New

- Make the first public status page in the console, with a preview.

### rc.36 (2026-11-25)

#### Fixed

- A message that Feishu's group bot or Bark refused counts as failed, and a failed Feishu message is sent again.

### rc.35 (2026-11-25)

#### New

- Choose the machine behind an HTTP monitor, and open it from the alert.

#### Fixed

- An old link or card no longer acts on a newer incident of the same alert.

### rc.34 (2026-11-25)

#### New

- Add, change and remove the components of a status page in the console.

### rc.33 (2026-11-25)

#### New

- The console shows which locations report, and which results are old.

#### Fixed

- An outage is confirmed within about 40 seconds.

### rc.32 (2026-11-25)

#### New

- An alert shows when an agent's program started, ended or ran out of time.

### rc.31 (2026-11-25)

#### New

- Alerts and recoveries go to a Slack channel.

### rc.30 (2026-11-25)

#### New

- Alerts and recoveries go to a signed webhook, and those waiting survive a restart.

### rc.29 (2026-11-25)

#### New

- Each of the last 90 days on a status page opens with the keyboard or by touch.

#### Fixed

- A command that ends at once over SSH no longer loses its answer.

### rc.28 (2026-11-25)

#### New

- The overview shows where critical alerts go and whether the last ones arrived.

#### Fixed

- A first Pushover message that failed is sent again after a minute.

### rc.27 (2026-11-25)

#### New

- An alert route can wait less before its first message.

### rc.26 (2026-11-25)

#### New

- Change the locations of an HTTP monitor in the console.

#### Fixed

- Alerts follow the route set for their severity, and people are still told after an agent acknowledges one.

### rc.25 (2026-11-25)

#### New

- Team credentials: an agent calls an HTTPS address with a token it never sees.
- Resolved alerts are kept for 180 days.
- HTTP monitors can be changed and removed in the console.

#### Before you upgrade

- Manage people and agents as an owner, with an administration token or on the command line. An agent no longer can.

### rc.24 (2026-11-25)

#### New

- People register their own SSH keys and connect with their own terminal.
- Add an HTTP monitor and plan maintenance in the console.

#### Fixed

- Security: a fault in the WebSocket library (GO-2026-6278) is fixed.

### rc.23 (2026-11-23)

#### Fixed

- Security: a request could crash Beacon and its probes, by a fault in Go (CVE-2026-97054).

### rc.22 (2026-11-22)

#### New

- Add, change and remove machines in the console, and choose an agent's permissions one by one.
- The documentation is shorter and sorted by task.

### rc.21 (2026-11-06)

#### New

- The overview says whether anything needs attention, and silences and maintenance can be ended in the console.

#### Fixed

- Recordings of commands replay line by line.

### rc.20 (2026-11-06)

#### New

- A status page opens in the language of the reader's browser.
- The console lists the monitored services and the status pages.

### rc.19 (2026-11-06)

#### New

- Beacon can keep its data in PostgreSQL. Stop it before `beacon storage migrate -to postgres`.
- A second Beacon takes over when the first fails.
- Recordings can be kept in S3-compatible storage.

### rc.18 (2026-11-06)

#### New

- A status page can have a host name of its own.

#### Fixed

- Security: every user of the host could read the database that rc.17 made. The next start corrects it.

### rc.17 (2026-11-06)

#### New

- The audit log has no limit of entries, is kept for a year, and shows when an entry was changed or removed (`beacon audit verify`).

#### Before you upgrade

- The first start moves `status.db` to `beacon.db` and keeps the old file as `status.db.pre-sql`, to go back with. The data directory cannot be on a network file system.

### rc.16 (2026-11-06)

#### New

- Try Beacon on a laptop with `sh deploy/try/up.sh`.
- A lockout says how long it lasts, and a link that has expired says so.

#### Fixed

- A machine that connects out to Beacon can be used at once.

### rc.15 (2026-11-02)

#### New

- People have accounts with a role, and invite others with a link.
- Agents belong to a person and never do more than that person may. Claude Code and Codex sign in through the browser.
- Revoking access closes what is open at once.

#### Before you upgrade

- Make the first owner with the link that the first start writes to the log, or with `beacon setup`. Tokens keep working.

### rc.14 (2026-11-02)

#### Fixed

- Running `deploy/install.sh` again after a change restarts Beacon with it.

### rc.13 (2026-11-02)

#### New

- Beacon's address opens the public status page, and the console is at `/console`. Old links lead there.

### rc.12 (2026-11-02)

#### New

- Public status pages with 90 days of history, incidents, planned maintenance, a feed and badges.

### rc.11 (2026-11-02)

#### New

- The commands are `beacon`, `beacon-probe` and `beacon-oncall`. They were `linkos-beacon`, `linkos-probe` and `linkos-oncall`.

#### Before you upgrade

- Beacon: run `docker compose down`, take the new `compose.yaml`, `Caddyfile`, `metrics/scrape.yml` and `rules/`, and put `COMPOSE_PROJECT_NAME=linkos-beacon` in `.env` to keep the data where it is.
- Then change `/etc/linkos-beacon` to `/etc/beacon` and `/var/lib/linkos-beacon` to `/var/lib/beacon` in `config.yaml`, and run `sh install.sh`. Without Docker, move the two directories.
- Each probe: stop `linkos-probe`, rename the user `linkos-agent` to `beacon-probe`, move `/etc/linkos-agent` and `/var/lib/linkos-agent` to `/etc/beacon-probe` and `/var/lib/beacon-probe`, remove the old unit, and run the new `deploy/probe/install.sh`.
- Heartbeats, within a day: jobs call `beacon-heartbeat`, or write `beacon_heartbeat_last_success_timestamp_seconds`.
- The agent's machine: stop `linkos-oncall`, rename its user and its directories under `/etc`, `/var/lib` and `/usr/local/lib` to `beacon-oncall`, and install the new program and unit.
- Your own rules and dashboards: `linkos_beacon_…` and `linkos_…` become `beacon_…`, `linkos:…` becomes `beacon:…`, and the job `linkos-beacon` becomes `beacon`.

### rc.10 (2026-11-02)

#### Fixed

- Browsers no longer show the previous version's styles after an upgrade.

### rc.9 (2026-11-02)

The console has Beacon's own colours.

### rc.8 (2026-11-02)

#### Fixed

- Reloading Beacon while it starts no longer stops it.

### rc.7 (2026-11-02)

#### New

- A console in the browser: alerts, machines, sessions, tokens, the audit log and changes.
- A token that reaches machines can be revoked over REST and MCP.
- An alert shows what was changed and done before it began.

### rc.6 (2026-11-02)

Tokens have 56 characters again.

### rc.5 (2026-11-02)

Tokens have 32 characters. Those issued before keep working.

### rc.4 (2026-11-02)

#### New

- Calls to an agent can carry headers of your own, for receivers that check a secret of theirs.

### rc.3 (2026-11-02)

#### New

- `beacon-oncall` starts an agent's program, such as Claude Code or Codex, when an alert fires.
- Have every location check a service again at once.
- Alerts and sessions have pages, opened by a signed link from the chat.
- Machines behind NAT connect out to Beacon with plain OpenSSH.
- A reference deployment with an installer.

#### Before you upgrade

- Upgrade the probes before a check uses `password_file`, which now names a file in the probe's secrets directory and never a path.

### rc.2 (2026-11-02)

#### New

- An alert can call an agent, which finds the evidence, notes, changes and timeline in one place.
- Locations, targets and checks are changed through REST, MCP and the command line, with versions that can be reverted.

### rc.1 (2026-11-01)

#### New

- Agents reach machines over SSH without holding a key, and every session is recorded.

## 0.2.0

### rc.4 (2026-10-31)

#### New

- A location can try a failed check again at once.

### rc.3 (2026-10-31)

#### New

- CDN nodes can be on standby, and a location can have a longer timeout.

### rc.2 (2026-10-31)

#### New

- The project is called Beacon. It was LinkOS Status.
- Beacon has its own probes, and groups and silences alerts itself, in place of Alertmanager.

#### Before you upgrade

- The commands are `linkos-beacon` and `linkos-probe`, the image is `ghcr.io/openlinkos/beacon`, and the paths are `/etc/linkos-beacon` and `/var/lib/linkos-beacon`.
- Point the rule engine at `/api/v2/alerts`, and replace the `alertmanager` section with `rules.token_file` and `routing`.

## 0.1.0

### rc.1 (2026-10-30)

The first version: alerts from Alertmanager go to Feishu and Pushover, where people acknowledge and silence them.
