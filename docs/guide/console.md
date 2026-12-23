# The console

Beacon serves the console at `/workspace/` on port 17001, under `public_url`. `/console` and every older address under it lead to the console page of the same name. The root `/` is public: the default status page ([Publish a status page](status-pages.md)), or else a page introducing Beacon.

## Sign in {#signing-in}

Open `https://status.example.com/workspace/` (or `/console`):

1. **Enter your username and password**, then choose **Sign in**. With a passkey, choose **Use a passkey** instead; there is no step 2.
2. **Give the second factor, if your account has one**: a code from your authenticator app, a code by email (**Use an email code**), a passkey, or a recovery code. Choose **Verify**, or **Back** to start again. With **Remember this device for 30 days**, this browser skips the step until then.

If an owner requires two-factor sign-in and you have none yet, step 2 first shows a QR code for your authenticator app, then your recovery codes, once, with **Continue** ([Two-factor sign-in](people.md#two-factor-sign-in)).

- **A sign-in lasts 12 hours**, unless an owner changes **A sign-in lasts** under **System settings › Security** (`security.session_lifetime`).
- **The browser holds only the session's id**, in an `HttpOnly`, `Secure`, `SameSite=Strict` cookie, so the console needs HTTPS (or `localhost`).
- **The session may do what the person's role allows**; a lower role takes effect at once.
- **Disabling the account** ends its sessions; **a new password** ends the others.

When sign-in fails, the form says why; [Signing in to the console fails](../self-hosting/troubleshooting.md#signing-in-to-the-console-fails) lists every message. The console takes accounts only, never a token: scripts use the [REST API](../reference/api.md).

One-time links open console pages too:

- `/workspace/setup?code=…`, from `beacon setup`, makes the first account, an owner ([The first owner](people.md#the-first-owner));
- `/workspace/join?code=…` is an invitation;
- `/workspace/reset?code=…` sets a new password;
- `/workspace/verify?code=…` confirms an email address.

## The pages {#the-pages}

The bar at the top holds the functions; the pages of the one you are in are listed on the left.

| In the bar | Its pages |
| --- | --- |
| **Overview** | What to handle, live sessions and how the bastion is used ([below](#the-overview)) |
| **Monitoring** | Monitors, Alerts, Maintenance, Status pages; Self-healing, Notification rules, Notification channels; Probe locations, Docker hosts |
| **Bastion** | Machines, Kubernetes clusters, Databases; **Job centre**: Quick command, Send a file, Saved jobs, Execution history; **Session audit**: Sessions, Command records, File transfers; Access rules, SSH access |
| **Vault** | Items, Send; **Tools**: Generator, Reports; Settings |
| **User management** | People, Groups; Agents, Tokens |
| **Audits** | Audit log, Sign-ins, Changes |
| **System settings** | General, Security, Email, Storage |
| Your initial, at the top right | **Personal settings** (My account; Domain rules, Emergency access, Export; MCP, API), the theme (light, dark or the system's), the language, **Documentation** and **Sign out** |

You see only the pages your role allows. On a phone they are in a row under the bar.

Records (sessions, commands, file transfers, the execution history and the logs) are listed newest first. Their filters stand over the list, on a phone behind **Filters**: **Today**, **7 days** (at first), **30 days** or **Custom**, then the user, the machine, the kind or the result. The search filters while you type. When nothing is found, the list says the time it covers and offers a longer one. The filters are in the address, so a view can be shared.

| Page | What it shows |
| --- | --- |
| `/workspace/` (`/console`) | The overview ([below](#the-overview)) |
| `/workspace/alerts`, `/workspace/alerts/{id}`, `/workspace/alerts/{id}/episodes/{episode}` | Alerts, by the numbers over the list: **Firing**, **Unacknowledged**, **Silenced** and **Resolved** (`?view=`), and each alert's page ([below](#the-alerts-page)) |
| `/workspace/monitors`, `/workspace/monitors/{id}`, `/workspace/monitors/new` | Monitors of every type: add, edit, clone, pause, resume, check now and remove them ([below](#monitors-and-status-pages)) |
| `/workspace/status-pages`, `/workspace/status-pages/{name}` | Public status pages, edited and published in place ([below](#monitors-and-status-pages)) |
| `/workspace/maintenance` | Maintenance: once, until ended, every so many days, weekly, monthly or by cron ([below](#silences-and-maintenance)) |
| `/workspace/locations`, `/workspace/locations/{id}` | Probe locations and their probes' tokens ([below](#monitors-and-status-pages)) |
| `/workspace/docker-hosts`, `/workspace/docker-hosts/{name}` | Docker hosts ([On a Docker host](../reference/monitors.md#docker-hosts)) |
| `/workspace/notifications`, `/workspace/notifications/{id}` | Notification channels, the Feishu app, its group bot, Pushover and Bark included, their settings and **Send a test** |
| `/workspace/notification-rules` | The recipients, where critical alerts go, when they escalate to phones, how long an acknowledgement holds |
| `/workspace/self-healing` | Healing rules: what runs when an alert fires, a job, an HTTP callback or a GitHub workflow ([Let an agent handle alerts](on-call.md)) |
| `/workspace/machines`, `/workspace/machines/{name}` | Machines, with your favourites and the machine groups at the left once there are any. A machine's note stands under its name, unless half of the machines or more have the same one. Tick several to check them, open each in a terminal tab, run a command, send a file, or change them together. A machine's page has its accounts, authorised users, sessions and command records, **Check SSH**, **Connect**, the setup script, the configuration for your own `ssh` and its [settings history](#machine-settings-history) ([Machines and access](machines.md)). A star marks a favourite (`PUT /api/v1/machines/{name}/favourite`) |
| `/workspace/terminal` | The web terminal and its file manager ([below](#the-terminal)) |
| `/workspace/clusters` | Kubernetes clusters whose credentials Beacon keeps: add, change, check and remove one, download a kubeconfig for `kubectl` with a credential of your own, and see its latest requests ([Kubernetes clusters](kubernetes.md)) |
| `/workspace/clusters/{name}/{kind}`, `/workspace/clusters/{name}/{kind}/{namespace}/{object}`, `/workspace/clusters/{name}/pods/{namespace}/{pod}/logs`, `…/files`, `…/terminal` | A cluster you may use, through Beacon's proxy as yourself: an object's YAML to edit, apply, delete, scale or restart, a pod's logs and files, and a terminal in a pod, recorded as a session ([Work in the console](kubernetes.md#console)) |
| `/workspace/databases` | Databases whose logins Beacon keeps: add, change and remove one, keep or clear an account's login, copy the `ssh` command for your own client, run a statement under **Query** as an account you may use, and see what was run ([Databases](databases.md)) |
| `/workspace/quick-command`, `/workspace/send-file` | A command to run, or a file to send to the same path, on several machines at once ([Send a file to many machines](machines.md#send-a-file)) |
| `/workspace/job-schedules` | Commands kept to run by hand, every so many minutes or by cron ([Saved jobs](machines.md#scheduled-jobs)) |
| `/workspace/jobs`, `/workspace/jobs/{id}` | The execution history: each run, filtered by user, machine, saved job and result, with each machine's result |
| `/workspace/access-rules` | Who may use which machines, as which accounts, and which Kubernetes clusters ([Access rules](machines.md#access-rules)) |
| `/workspace/ssh-access` | The address people and agents connect to, the connectivity check, recordings, and **Pause all SSH access** ([Pause access](stop.md)) |
| `/workspace/sessions`, `/workspace/sessions/{id}`, `/workspace/sessions/{id}/live`, `/workspace/sessions/{id}/join/{share}` | People's and agents' SSH sessions: live ones to watch, share or end, ended ones to replay ([below](#the-sessions-page-and-its-replay)) |
| `/workspace/commands`, `/workspace/file-transfers` | Commands on machines, in pods and on databases, those running now first; every file uploaded or downloaded |
| `/workspace/vault`, `/workspace/vault/items/{id}`, `/workspace/vault/collections/{id}` | The vault's items and collections ([The vault](vault.md#in-the-console)); `/workspace/vault/sends`, `/emergency-access`, `/tools/generator`, `/tools/import`, `/tools/export`, `/tools/domains`, `/reports` and `/settings` are its other pages |
| `/workspace/people`, `/workspace/people/{username}` | People and pending invitation and reset links ([Invite your team](people.md)) |
| `/workspace/groups`, `/workspace/groups/{name}` | User groups and their members ([below](#groups)) |
| `/workspace/agents`, `/workspace/agents/{name}` | Agents: their permissions (read-only, user, operator or custom), which machines they reach, and their tokens, OAuth sign-ins and SSH keys ([Agents](people.md#agents)) |
| `/workspace/tokens` | The tokens you may see, of every kind (**Agent**, **Machine**, **Standalone**), with what each may do, its machines and its expiry. **Revoke** where you may, and, for an owner, **Convert to agent** on a token from before agents |
| `/workspace/timeline` | The timeline ([Reconstruct what happened](reconstruct.md)) |
| `/workspace/sign-ins`, `/workspace/audit`, `/workspace/changes` | Every sign-in to the console, OAuth and SSH, accepted or refused; the audit log, where a click on a line unfolds what it went through, the action's code and the agent run; **Changes**, with **Deploys** and **Monitoring configuration**, whose versions unfold to their differences and **Revert** |
| `/workspace/settings/{section}` | **General** (healthchecks.io included), **Security** (two-factor, session lifetime), **Email** and **Storage** |
| `/workspace/mcp`, `/workspace/api` | How to connect Claude Code, Codex and other MCP clients (each signs in as one of your agents), the tools, and the REST API with its OpenAPI description |
| `/workspace/account` | Your profile, password, two-factor sign-in, passkeys, remembered devices, SSH keys, connection tokens, sign-in sessions and browser extensions |
| `/workspace/sign-in`, `/workspace/setup`, `/workspace/join`, `/workspace/reset`, `/workspace/verify`, `/oauth/authorize` | Signing in (with the two-factor step), the pages one-time links open, and the OAuth 2.1 consent page for MCP clients |

### The overview {#the-overview}

The overview is the first page and refreshes itself. It covers the last 24 hours, 7 days or 30 days, chosen at the top right (`?days=7`, `?days=30`). A part shows only what you may read, and a line opens what it names.

- **Sessions**, **Commands**, **File transfers** and **Jobs**: how many, and the difference from the period before; for jobs, how many failed when any did. The one with the most to show is open; choose another to see its course. People's part and agents' are apart. A job's commands count as the job, not under **Commands**.
- **Most active users** and **Most used machines**, by sessions and commands.
- **To handle**: monitors that are down and other alerts firing, saved jobs whose last run failed or was refused, healing rules that cannot run or keep failing, machines Beacon cannot connect to, probe locations that are offline or whose machine has expired, critical alerts that reach nobody, notification channels that keep failing, certificates, domains and tokens that expire soon, maintenance of the next seven days, and exposed, weak and reused passwords in your vault.
- **Live sessions**: who is on which machine, and since when.
- **Uptime**, **Outages** and **Failed sign-ins**, at the end.
- **Getting started**, for an owner in the first week, or as long as there is neither a machine nor a monitor, until these are done: a probe location (Beacon's own counts), a monitor, a notification channel, a status page, a machine, a vault item and an agent connected over MCP. **Hide** hides them for good for that person, in every browser (`PUT /api/v1/me/preferences` with `getting_started_hidden`).
- A warning, with the reason, when critical alerts may not reach people.

### Monitoring {#monitors-and-status-pages}

**Monitors** lists every monitor with its state, a bar of its latest checks, its 24-hour uptime and its tags. Choose one to see its uptime, response times by location and changes of state.

With `config:write`, add, edit, clone, pause, resume and remove monitors, and clear a monitor's statistics ([Add a monitor](monitoring.md#add-an-http-monitor)). Tick several to pause, resume or remove them together. Every change is a version in the configuration history. With `alerts:write`, **Check now** has every location check the monitor immediately.

**Notification channels**, **Maintenance**, **Probe locations** and **Docker hosts** have pages of their own ([Notification channels](monitoring.md#channels), [Maintenance](monitoring.md#maintenance), [Add a probe location](monitoring.md#locations), [On a Docker host](../reference/monitors.md#docker-hosts)):

- **A channel** never shows a secret once saved; a secret left empty keeps the saved one. **Send a test** sends the form as it stands, before saving.
- **A probe location** can be changed or removed (`config:write`). With `machines:write` as well, its **Probe token** section has **Issue token** or **Make a new token**. Making a new one stops the old token at once; the secret is shown once.
- **A Docker host** can be changed or removed (`config:write`), but not while a monitor names it.

**Status pages** lists the public pages. With `config:write`, **Add status page** makes one, and **Publish** saves your edits ([Publish a status page](status-pages.md)).

### Machine settings history {#machine-settings-history}

On a machine's page, **Settings history** lists each version of its accounts, note, machine groups, labels, gateway, operating system, database ports and core flag. With `machines:write`, **Restore** copies an older version into a new one, keeping the machine's current address and keys. An edit or restore from a stale view is refused: close the page and open it again.

Enrolling or explicitly replacing a machine starts a new history.

### The terminal {#the-terminal}

Terminals open on the **Machines** page (`/workspace/terminal`): **Connect** on a machine opens one. The page then shows your machines in a tree, a tab per session, the account to use, and a file manager over SFTP. `?machine=` opens one machine.

- **Tabs.** A middle click closes a tab. Alt+Shift+← and → show the tab before and after, Alt+Shift+1 to 9 the tab in that place, even while a terminal has the keyboard. The sessions stay open while you are on the console's other pages.
- **When a session ends**, Enter, or **Reconnect**, opens a new one.

The toolbar's **…** menu has:

- **Paste**, **Rename this tab**, and **Get connection token**;
- **Duplicate tab**: a new session on the same machine as the same account;
- **Full screen**, until Escape, and **Side by side**, two tabs at once;
- **Broadcast input**: what you type goes to every open session, each checked and recorded as its own;
- **Terminal appearance**: the font size, the font and the theme, and **Copy what you select, and paste with a right click** (off by default). Your account keeps these for every browser (`PUT /api/v1/me/preferences`).

For right-click paste, the browser asks once to let Beacon read the clipboard, which it cannot at an address without https.

**Files** browses the machine as the tab's account:

- **Upload** several files, chosen or dropped. What arrived before **Cancel** stays.
- **Download** a file, or a directory as one `.tar.gz`, each file recorded as a download.
- **Edit** a text file of up to 1 MiB, or make a directory.
- **From a row's …** menu, rename, move, change permissions (in octal, `755`) or delete. A directory of up to 10,000 entries can be deleted here; use a shell for a larger tree.

Each is a file transfer on record. The file manager ends when you close it, after five idle minutes, or when your access ends.

**Share** shares the tab's session with a person or as a link, to watch or to watch and type ([Sessions](machines.md#sessions)). A **Telnet device** has no file manager. Beacon signs in with the login set under **Accounts** on its page; otherwise you sign in at its prompt ([Telnet devices](machines.md#telnet-devices)).

### Mute notifications {#silences-and-maintenance}

Two things keep alerts from notifying people:

- **Maintenance**, planned on its page. An agent's is **Announced only**: people are still notified.
- **A silence**, made with **Silence** on an alert and listed under **Alerts › Silenced**. An agent's or a token's is recorded but still lets people be notified. An alert that begins to fire under a person's silence is listed there too, and people are notified of it when the silence ends.

With `maintenance:write`, choose **Add maintenance**. A click on a line unfolds it, with **Edit**, and **End maintenance** while it is in progress or **Call off maintenance** before it starts. Whoever may silence (`alerts:write`) can **End** a silence. A window's silences end with the window. Agents and scripts use `schedule_maintenance` or `POST /api/v1/maintenance`.

### Permissions {#forms-and-roles}

What you do in the console needs the same scopes as in the API and the command line. Each change is recorded in the **Audit log**, with `via` `console`, and echoed to the alert chat.

A page your role does not allow says what the role cannot do. Point at it to see the scope it needs.

When someone else saves what you have open in a form, nothing of theirs is overwritten: the form says *Someone changed this meanwhile.*, with what they changed. **Keep my changes** puts yours on theirs; then save. Close the form to leave theirs as it is.

Expiring resources have no console page; use the files, the API or the command line for them.

### Groups {#groups}

A group is a team of people that access rules and shared vault collections can name instead of each person.

- **Owners** make, change and delete groups (**Add group**); everyone else with the console sees them.
- **The name** is lower-case and never changes.
- **Members** are people with accounts; someone whose account is gone drops out of every group.
- **Each change** is audited (`group_create`, `group_update`, `group_member_add`, `group_member_remove`, `group_delete`) and echoed to the alert chat. Scripts use `/api/v1/groups` ([REST API](../reference/api.md#people-and-ssh-keys)).

### The command palette {#the-command-palette}

Press <kbd>⌘</kbd> <kbd>K</kbd> (<kbd>Ctrl</kbd> <kbd>K</kbd> on Windows and Linux), or choose **Search** in the bar, and type to find pages, monitors, alerts, machines, Kubernetes clusters, databases, sessions, groups, agents, your vault items and, for owners, people. <kbd>Enter</kbd> opens what is selected; a machine you may use is also listed as **Connect**, which opens a terminal on it.

On a page with a list, <kbd>/</kbd> goes to its search.

## The alert's page {#the-alerts-page}

Open an alert from **Alerts**, the overview or a notification. A notification, and the card's **View timeline** button, open the episode it was sent for: `/workspace/alerts/{id}/episodes/{episode}`.

- **While that episode is current**, the page shows the alert as it is now.
- **Once a later one has begun**, it shows what Beacon kept of that episode, with **Open current incident**, or **Open latest incident** when the alert no longer fires.
- **If Beacon no longer keeps the episode**, the page says **The linked incident is no longer kept.** and shows the alert as it is now.

While the alert fires, someone with `alerts:write` can:

- **Check again**: every location checking the alert's targets checks them now. Beacon waits up to 45 seconds and adds the result to the timeline as **Checked again**. Group and push monitor alerts have none.
- **Silence** for 30 minutes to 24 hours (**For**), with **Why**. It also acknowledges the alert, and people are not notified until it ends. If the alert still fires then, they are told once, and escalation starts over. On an alert already silenced, the new silence replaces the old one from now, whether it ends sooner or later. An agent's or a token's silence never replaces a person's.
- **Acknowledge**, while nobody holds the alert, to become its owner.
- **Take over alert**, as a person, when an agent, a token, a phone or another person holds it. Write a **Note** on what you will do next ([Take over an alert](on-call.md#take-over-an-alert)).
- From the **…** menu, as an owner when Beacon has a public address, **Copy share link** and **Revoke share links** ([Signed links](#signed-links)).

Below the header, while a silence holds, stands who made it and until when, with **End silence**. A person's mutes the alert. An agent's or a token's says **Agent silence**: it is recorded only, and people are still notified.

**Details** has:

- The monitor and its description, the **Machine**, when the alert started, how long it lasted and who acknowledged it.
- **Last time**: the last note left on an earlier incident, with **View incident**.
- **Timeline**: what happened to the alert, in order. **Full timeline** opens it with changes and sessions around it ([Reconstruct what happened](reconstruct.md)).
- **Notes**: **Add note** says what you found or did; a note beginning `public:` shows on the status pages.
- **Related alerts**: alerts on the same machine, of the same monitor or in the same failure domain, each with who acknowledged it.
- **What each location sees**, for an alert of no monitor: each location's result, reason and response time. A monitor's is on its own page.
- **Self-healing**: the healing rules and the jobs that ran for the alert.
- **Notification record**: which channels were told, when, and whether it arrived.

**Earlier incidents** lists the alert's earlier episodes.

To acknowledge or silence several alerts, choose them on **Alerts** and press **Acknowledge** or **Silence**, at most 100 in a request over the API. An alert a person has already acknowledged, or silenced for longer, stays as it is, and the console names it and who has it. **Machine** under **Filters** narrows the list to one machine's alerts.

If the alert changed while you acted (a new episode began, say), Beacon refuses and asks you to read it again. **Check again** does not change the alert's status: the monitoring rule decides it.

The Feishu app card updates in place as sessions in the alert's evidence close. Updates to a card are batched at least five minutes apart, and the last 10% of the Feishu budget is kept for urgent delivery.

To work on a machine from an incident:

1. **Open the machine** from **Machine** on the alert's page, or on the **Machines** page.
2. **Connect.** **Connect** on its page connects in the browser, with no key of your own. For your own `ssh`, add your public key once under **My account › SSH keys** (**Add SSH key**) and copy the **SSH config** block under **Setup** ([Connect as yourself](machines.md#connect-as-yourself)).
3. **Return to the alert** and say in **Notes** what you did and what is left.

## Incident history {#incident-history}

**Resolved** on **Alerts** lists every retained resolved episode, the newest first.

Each episode keeps an outcome: `history` in `GET /api/v1/alerts?state=resolved`, `outcomes` in `GET /api/v1/alerts/{id}`.

| Part | What it holds |
| --- | --- |
| Times | When the episode started and Beacon marked it resolved, and its severity |
| `participation` | The latest alert action of each known kind of actor. Standalone credentials are unattributed; a delivered callback alone does not make an agent a participant |
| `human_acknowledgement` | The latest explicit acknowledgement by an identified person |
| `agent_deliveries` | When each callback accepted the alert, and whether its programme reported a start, a failure or completion, as the runner observed it |
| `verification` | The latest on-demand check's counts by target and location |
| `passing_check` | One complete passing check near rule recovery |
| Sessions | Links to at most eight related sessions |

- **The full alert evidence** is kept seven days after recovery, or until the group fires again.
- **The outcome** is kept for `storage.incident_retention`, 180 days by default (**Keep incident history for** under **System settings › Storage**).
- **Audit entries and recordings** follow their own retention settings.

History is private to viewers with `status:read`, separate from the public status pages. Episodes removed before an upgrade cannot be reconstructed.

## Session replay {#the-sessions-page-and-its-replay}

**Sessions** lists every shell, file transfer and tool call on machines, clusters and databases: **Online** has those open now, **History** those that ended. Each row says who, on which machine, as which account, from which address, how many commands were run and for how long, with **Replay**, or **Watch** and **End** while it is open. Filter by time (the last 7 days at first), user, machine and kind. A single command is under **Command records**. **Export CSV** downloads the newest 10,000 rows the filters select, as on **Command records**, **File transfers**, **Sign-ins** and the **Audit log** ([Sessions](machines.md#sessions)).

A session's page replays its asciicast v3 recording ([asciinema-player](https://github.com/asciinema/asciinema-player)) at 0.5× to 8×, and **Recording** downloads it. A recording holds the output, window sizes, shell command markers and the exit status. Choose a command to replay from there, or open its output.

SFTP and port forwards keep connection metadata, not a recording.

A live session's page shows it as it runs and, with `machines:write`, has **End session**, which asks for a reason. An owner's **…** menu has **Create share link** and **Revoke all links** ([Signed links](#signed-links)).

A live terminal session can also be shared with **Share**, for others to join from the console ([Sessions](machines.md#sessions)). **Shared with me** on **Sessions** lists the sessions shared with you, each with **Join**. If the share lets you type but your access rules do not allow that machine as that account, you only watch.

What you see follows your current permissions:

- **Session summaries** need `status:read`.
- **Command text and recordings** need `sessions:read` or `machines:ssh`, and access to the recorded machine.
- **A credential limited to some machines** sees only the sessions, commands and file transfers of their current enrolments; enrolling a machine again under the same name is a new enrolment.
- **Older SSH audit entries** that name a machine only by name show command text only to credentials with unrestricted session access.

## Signed links {#signed-links}

A signed link opens a shared page for anyone who holds it, without signing in. The signature is the `s` query parameter; the signing key is in Beacon's database. Links last `pages.link_ttl`, 30 days by default. A signed-out request with an expired, revoked or invalid link gets a plain 404.

- **An alert link** opens one alert episode to read. To respond, or to browse related alerts and replays, sign in.
- **A session link** opens that session, and plays or downloads its recording when there is one.
- Signed in, a shared address uses your own role and machine access.

To share, sign in as an owner; Beacon needs its **Public address** (**System settings › General**). Open the alert or session, then its **…** menu:

- on an alert, **Copy share link** copies a link to the current episode, which opens while its detail is kept and asks for a sign-in after that;
- on a session, **Create share link** shows the link and its expiry, with **Copy link**. When the session was opened at a command, the recording starts there.

Send links only to people who should see the alert or recording, and set **Shared links last** (`pages.link_ttl`, **System settings › General**) to how long they need.

To end links already issued, use the same menu:

- **Revoke share links** on an alert covers every episode of its alert group, links in chat included.
- **Revoke all links** on a session covers its page and its signed recording link.
- Links to a related alert or session are revoked on its own page.

Revocations live in the database, so restoring an older backup restores its revocations too: a link revoked since then works again until it expires.

The card's **View timeline** button while the alert fires, and alert links in REST and MCP answers, are signed links. The button of a resolved alert, the chat's **Replay** links, and session links in REST and MCP answers, ask the reader to sign in.

Older links to `/alerts/{id}` or `/sessions/{id}` at the root redirect (`308`), when valid, to the same page under `/console`; expiry and revocation apply on both paths. See [The console says 404 on an old link](../self-hosting/troubleshooting.md#the-console-says-404-on-an-old-link).

## Open shared pages with a token {#tokens-instead}

Any credential with the scope opens the shared alert and session pages (`/console/alerts/{id}`, `/console/alerts/{id}/episodes/{episode}` and `/console/sessions/{id}`) view-only, as it opens the matching API routes. That is a token (`lbt_…`) or an OAuth access token (`lba_…`), with:

- `status:read` for an alert's page;
- `sessions:read` or `machines:ssh` for a session's page and its recording.

Send it as `Authorization: Bearer …`. A credential without the scope and an unknown one get the same 404. A request with neither a credential nor a signed link goes to the console, which asks for a sign-in.

## Next

- [Let an agent handle alerts](on-call.md)
- [Publish a status page](status-pages.md)
- [Pause access](stop.md)
