# The operations console

Use the console to handle alerts, connect to machines by SSH and hand incidents over to the next shift. The overview shows what needs your attention. You can also:

- review alerts, who owns them and the checks that verified them;
- schedule maintenance and see what is silenced;
- replay the sessions of people and agents;
- manage people, agents and their access, or pause agents' access to machines;
- change monitors and review the configuration's history.

Agents use the same records through the [REST API](../reference/api.md) and the [MCP tools](../reference/mcp.md). A valid signed card link opens the incident for reading; sign in for the actions your role permits. To give colleagues their own accounts, [invite your team](people.md).

Beacon serves the console at `/workspace/` on port 17001, beside the API and MCP, under `public_url`. `/console` and every older address under it lead to the console page of the same name. The root `/` is public: the default status page ([Publish a status page](status-pages.md)), or else a page introducing Beacon.

## Sign in {#signing-in}

Open `https://status.example.com/workspace/` (or `/console`). Beacon asks you to sign in at `/workspace/sign-in`, then opens the page you asked for.

1. **Enter your username and password**, then choose **Sign in**.
2. **Give the second factor, if your account has one**: a code from your authenticator app, or a recovery code. Choose **Verify**, or **Back** to start again.

If an owner requires two-factor sign-in and you have none yet, step 2 first shows a QR code for your authenticator app, then your recovery codes, once, with **Continue** ([Two-factor sign-in](people.md#two-factor-sign-in)).

- **A sign-in lasts 12 hours**, unless an owner changes **A sign-in lasts** under **Settings › Security** (`security.session_lifetime`).
- **The browser holds only the session's id**, in an `HttpOnly`, `Secure`, `SameSite=Strict` cookie; Beacon keeps only its SHA-256. Because the cookie is `Secure`, the console needs HTTPS (or `localhost`).
- **The session may do what the person's role allows**, read again on every request, so a lower role takes effect at once.
- **Disabling the account, or a new password,** ends its sessions.

When sign-in fails, the form says why; [Signing in to the console fails](../self-hosting/troubleshooting.md#signing-in-to-the-console-fails) lists every message. The console takes accounts only, never a token: scripts use the [REST API](../reference/api.md). A console session an earlier release made from a token ends at its next request.

One-time links open console pages too. A used or wrong one says so and offers **Sign in**.

- `/workspace/setup?code=…`, from `beacon setup`, makes the first account, an owner ([The first owner](people.md#the-first-owner));
- `/workspace/join?code=…` is an invitation;
- `/workspace/reset?code=…` sets a new password.

## The pages {#the-pages}

Every page has the same frame:

- a sidebar of pages in groups that fold away; the current page's group stays open, and on a phone the menu button opens the sidebar;
- a top bar naming the page's group, with **Go to…** and **MCP** at the right;
- the page title with its main actions, one **add** button at the right; an item's own page has a back arrow;
- at the foot, Beacon's version and links to the public site (**Public home**), the documentation and the code on GitHub.

Lists show the newest first, 50 to a page. Every filter is in the URL, so every view can be shared.

Each page manages one kind of thing and is named after it; what a thing can do is on its own page (the browser terminal is part of a machine, an agent's tokens part of the agent). The sidebar's groups:

- **Monitoring**: **Monitors**, **Alerts** (with resolved alerts as a view), **Silences**, **Status pages**, **Maintenance**, **Probe locations**, **Docker hosts** and **Notification channels**.
- **Machines**: **Machines**, **Terminal**, **Kubernetes clusters**, **Jobs**, **Access rules** and **Account templates**.
- **Vault**: **Items**, **Collections**, **Send**, **Emergency access**, **Tools** (the generator, import and export) and **Reports**.
- **Audit**: the **Timeline** ([Reconstruct what happened](reconstruct.md)), **Sessions**, **Command records**, **File transfers**, **Sign-ins**, the **Audit log** and **Changes**.
- **Administration**: **People**, **Groups**, **Agents**, **Tokens**, **Settings**, and **MCP** and **API**, how agents and programs reach Beacon.

**My account**, from your name at the foot of the sidebar, holds your profile, password, two-factor sign-in, passkeys and security keys, remembered devices and SSH keys. The house icon beside it (**Public home**), the footer and the sign-in page (**Beacon home**) link to the public site: the first published status page, or Beacon's home page until there is one.

| Page | What it shows |
| --- | --- |
| `/workspace/` (`/console`) | The overview across the three products ([below](#the-overview)) |
| `/workspace/alerts`, `/workspace/alerts/{id}`, `/workspace/alerts/{id}/episodes/{episode}` | Alerts in the views **Firing**, **Unacknowledged**, **Silenced** and **Resolved**, with the **Incident history** (`?view=`), and each alert's page ([below](#the-alerts-page)). `/workspace/incidents` leads here |
| `/workspace/silences` | Silences ([below](#silences-and-maintenance)). `/workspace/alerts?view=silences`, the view it was before, leads here |
| `/workspace/monitors`, `/workspace/monitors/{id}`, `/workspace/monitors/new` | Monitors of every type: add, edit, clone, pause, resume, check now and remove them ([below](#monitors-and-status-pages)) |
| `/workspace/status-pages`, `/workspace/status-pages/{name}` | Public status pages, edited and published in place ([below](#monitors-and-status-pages)) |
| `/workspace/maintenance` | Maintenance: once, until ended, every so many days, weekly, monthly or by cron ([below](#silences-and-maintenance)) |
| `/workspace/locations`, `/workspace/locations/{id}` | Probe locations with their region, network and how many monitors fail from each, and their probes' tokens ([below](#monitors-and-status-pages)) |
| `/workspace/docker-hosts`, `/workspace/docker-hosts/{name}` | Docker hosts with their address, TLS and how many monitors name each ([On a Docker host](monitoring.md#docker-hosts)) |
| `/workspace/notifications`, `/workspace/notifications/{id}` | Notification channels, each with its provider's settings and **Send a test** |
| `/workspace/machines`, `/workspace/machines/{name}` | Machines in their tree of groups, with labels, accounts, connection, connectivity (Beacon's last check of SSH, about every five minutes) and last session. Select several to check them, open each in a terminal tab, put them in or out of a group, add or remove a label or an account, set or clear their note, or remove them. A machine's drawer has who can reach it, **Check SSH** (as its default account, or per account under **Accounts**, each with its last check and a bar of its history), **Open terminal**, the configuration for your own `ssh`, what the machine needs and its [settings history](#machine-settings-history) ([Machines and access](machines.md)). A star marks a favourite; **Favourites** lists them first, here and in the terminal (`PUT /api/v1/machines/{name}/favourite`) |
| `/workspace/terminal` | The web terminal and its file manager ([below](#the-terminal)) |
| `/workspace/clusters` | Kubernetes clusters whose credentials Beacon keeps, with their server and the kind of credential (never its value): add, change, check and remove one, download a kubeconfig for `kubectl` with a credential of your own, and see its latest requests ([Kubernetes clusters](kubernetes.md)). **Open** goes to a cluster's own pages |
| `/workspace/clusters/{name}/{kind}`, `/workspace/clusters/{name}/{kind}/{namespace}/{object}`, `/workspace/clusters/{name}/pods/{namespace}/{pod}/logs`, `/workspace/clusters/{name}/pods/{namespace}/{pod}/terminal` | A cluster you may use, through Beacon's proxy as yourself: its objects kind by kind, an object's YAML to edit, apply, delete, scale or restart, a pod's logs, and a terminal in a pod, recorded as a session. Every request is on the record, as `kubectl`'s are ([Work in the console](kubernetes.md#console)) |
| `/workspace/databases` | Databases whose logins Beacon keeps (never shown), with their engine and address: add, change and remove one, keep or clear an account's login, copy the `ssh` command for your own client, **Run SQL** as an account you may use, and see what was run ([Databases](databases.md)) |
| `/workspace/jobs`, `/workspace/jobs/{id}` | A command run, or a file sent to the same path, on several machines at once, with each machine's result ([Send a file to many machines](machines.md#send-a-file)) |
| `/workspace/job-schedules` | A command on machines every so many minutes or by cron, each run a job ([Scheduled jobs](machines.md#scheduled-jobs)) |
| `/workspace/access-rules` | Who may use which machines, as which accounts, and which Kubernetes clusters ([Access rules](machines.md#access-rules)) |
| `/workspace/account-templates` | A machine account described once, with the machines that have it, and added to many machines at once ([Account templates](machines.md#account-templates)) |
| `/workspace/sessions`, `/workspace/sessions/{id}`, `/workspace/sessions/{id}/live`, `/workspace/sessions/{id}/join/{share}` | People's and agents' SSH sessions: live ones to watch, share or end, ended ones to replay; **Shared with me**, and a shared session joined; **Export CSV** ([below](#the-sessions-page-and-its-replay)) |
| `/workspace/commands`, `/workspace/file-transfers` | Every command run through Beacon, with who, where and its exit code, and every SQL statement sent through a forward (**SQL statements**); every file uploaded or downloaded; **Export CSV** |
| `/workspace/vault`, `/workspace/vault/items/{id}` | The vault's items: filters, the list with quick copy and the open item ([The vault](vault.md#in-the-console)); `/workspace/vault/collections`, `/sends`, `/emergency-access`, `/tools/generator`, `/tools/import`, `/tools/export` and `/reports` are its other pages |
| `/workspace/people`, `/workspace/people/{username}` | People and pending invitation and reset links; a person's role, two-factor, sessions and agents ([Invite your team](people.md)). Older `/workspace/members` addresses lead here |
| `/workspace/groups`, `/workspace/groups/{name}` | User groups and their members ([below](#groups)) |
| `/workspace/agents`, `/workspace/agents/{name}` | Agents: their permissions (read-only, on-call, operator or custom), how they sign in, which machines they reach, and their tokens, OAuth sign-ins and SSH keys |
| `/workspace/tokens` | The tokens you may see, of every kind (**Agent**, **Machine**, **Standalone**), with what each may do, its machines and its expiry. **Revoke** where you may, **Open the agent** for an agent's token, and, for an owner, **Make it an agent** on a token from before agents. Machines' and scripts' tokens are made on the host with `beacon enroll` and `beacon token create` |
| `/workspace/sign-ins`, `/workspace/audit`, `/workspace/changes` | Every sign-in to the console, OAuth and SSH, accepted or refused, and the hash-chained audit log, both with **Export CSV**; deploy change events and configuration versions, with diff and undo |
| `/workspace/settings/{section}` | **General**, **Security** (two-factor, session lifetime), **SSH channel**, **Storage** and **Alerting** (the people on call, the chat, escalation to phones, how long an acknowledgement holds, and **Agent hooks**). `/workspace/settings` opens **General** |
| `/workspace/mcp`, `/workspace/api` | How to connect Claude Code, Codex and other MCP clients (each signs in as one of your agents), the tools, and the REST API with its OpenAPI description |
| `/workspace/account` | Your profile, password, two-factor sign-in, SSH keys, sign-in sessions and browser extensions |
| `/workspace/sign-in`, `/workspace/setup`, `/workspace/join`, `/workspace/reset`, `/oauth/authorize` | Signing in (with the two-factor step), one-time setup, invitation and password-reset links (older `/console/...` links lead here), and the OAuth 2.1 consent page for MCP clients |

### The overview {#the-overview}

The overview is the first page. It refreshes itself, and each part links to its page:

- **First steps**, for an owner until they are done: a probe location (Beacon's own counts), a monitor, a notification channel, a status page, a machine, a vault item and an agent connected over MCP. Each is ticked from what Beacon holds, not from clicks, and links to where it is done. **Hide** hides them for good for that person, in every browser (`PUT /api/v1/me/preferences` with `getting_started_hidden`).
- A warning, with the reason, when critical alerts may not reach people.
- How many monitors are up, down, pending, in maintenance and paused, and how many alerts await a person.
- What is firing, the worst first, with who acknowledged it; maintenance in force or planned.
- The machines, those behind NAT that are not connected, and who is on a machine now (each live session opens to be watched).
- For people with the vault, its health: how many passwords were checked, and how many are weak or reused.
- The monitors' latest changes of state, with their reasons.

### Monitors and status pages {#monitors-and-status-pages}

**Monitors** lists every monitor with its state, a bar of its latest checks, its 24-hour uptime and its tags. Down and degraded come first, then pending, not yet checked, up, in maintenance and paused, by name within each.

- **A group** lists its monitors under it, as in Uptime Kuma, folded until you open its arrow; this browser remembers which are open. Its row counts its monitors up and down (`2 of 3 up · 1 down`) and has a bar of the state they gave it.
- **Search and filters** (state, tag and type) are in the address, so a filtered list can be shared. Matches inside a group show with the group opened. `GET /api/v1/monitors` takes the same filters.

Choose a monitor to see beside the list:

- its state and why, uptime over 24 hours, 30 days and a year, latency and certificate or domain expiry;
- response times by location over an hour to a week, and each location's latest result and reason;
- a group's monitors with their states;
- its changes of state, the maintenance that covers it and the status pages that show it.

With `config:write`, add, edit, clone, pause, resume and remove monitors, one or several at once, and clear a monitor's statistics ([Add a monitor](monitoring.md#add-an-http-monitor)). Every change is a version in the configuration history. With `alerts:write`, **Check now** has every location check the monitor at once.

**Notification channels**, **Maintenance**, **Probe locations** and **Docker hosts** have pages of their own ([Notification channels](monitoring.md#channels), [Maintenance](monitoring.md#maintenance), [Add a probe location](monitoring.md#locations), [On a Docker host](monitoring.md#docker-hosts)):

- **A channel's drawer** has its provider's settings; a new channel with no name is named after its kind. It hides a secret as you type it (**Show** reads it back) and never shows it once saved; a secret left empty keeps the saved one. **Send a test** sends the form as it stands, before saving.
- **A probe location's drawer** changes or removes it (`config:write`). With `machines:write` as well, its **Probe token** section has **Issue token**, or, once issued, its dates and **Make a new token**. Making one stops the old token at once, so it asks first; the secret is shown once.
- **A Docker host's drawer** changes or removes it (`config:write`): its address, and with **Over TLS** the names of its certificate, key and CA files in the probes' secrets directory. A host a monitor names cannot be removed.

**Status pages** lists the public pages with their address and number of components; **Open** shows one as the public sees it. With `config:write`, **Add status page** makes one from a name, a title and the monitors to show. Its editor is laid out like the page: logo, title, description, **Pin an announcement**, groups of components, footer, custom domain, languages and the rest. **Publish** saves, **Open page** shows it, and a component's **…** menu has **Badges** ([Publish a status page](status-pages.md)).

### Machine settings history {#machine-settings-history}

In a machine's drawer, **Settings history** › **Show** lists each revision of its accounts, core flag and note: when, who and what changed. With `machines:write`, **Restore** copies an older revision into a new one, keeping the machine's current address and keys. An edit or restore from a stale view is refused: close the drawer and open it again.

Enrolling or explicitly replacing a machine starts a new history. For a machine from before this history, the first recorded edit keeps a snapshot of the settings before it.

### The terminal {#the-terminal}

**Terminal** (`/workspace/terminal`) shows your machines in a tree, a tab per session, the account to use, and a file manager over SFTP. `?machine=` opens one machine.

- **Tabs.** The button before the tabs hides the tree for room; on a phone it hides once a tab opens. A middle click closes a tab. Alt+Shift+← and → show the tab before and after, Alt+Shift+1 to 9 the tab in that place, even while a terminal has the keyboard.
- **A session that ends** says so in its tab. Enter, or **Reconnect**, opens a new one.
- **The toolbar** has **Find**, the text size, **Reconnect**, **Files** and **Share**.

The toolbar's **…** menu holds the rest:

- **Paste**, **Rename this tab**, and **Connect with your own client**;
- **Duplicate tab**: a new session on the same machine as the same account;
- **Full screen**, until Escape, and **Side by side**, two tabs at once;
- **Type in all tabs**: what you type goes to every open session, under a banner, each checked and recorded as its own;
- **Terminal appearance**: the font size, the font and the theme, and **Copy what you select, and paste with a right click** (as PuTTY does; off by default). Your account keeps these for every browser (`PUT /api/v1/me/preferences`).

The fonts are the console's monospace, JetBrains Mono, Fira Code, Source Code Pro, Cascadia Mono, Menlo, Consolas or DejaVu Sans Mono, where installed. The themes follow the console's light or dark, or are dark, light, solarized dark, solarized light or high contrast. For right-click paste, the browser asks once to let Beacon read the clipboard, which it cannot at an address without https.

**Files** browses the machine as the tab's account:

- **Upload** several files, chosen or dropped, each with its progress and **Cancel** (what arrived before it stays).
- **Download** a file, or a directory as one `.tar.gz` that Beacon streams over the same SFTP session, each file recorded as a download.
- **Edit** a text file of up to 1 MiB, or make a directory.
- **From a row's …** menu, rename, move, change permissions (in octal, `755`) or delete. Deleting a directory first says how many entries it holds, up to 10,000; a larger tree is a shell's work.

Each is a file transfer on record: a deleted directory is a `remove` of each file and an `rmdir` of each directory, and a saved file keeps its diff. The file manager on one machine as one account is one SFTP session. It ends when you close it, after five idle minutes, or when your access ends.

**Share** shares the tab's session with a person or as a link, to watch or to watch and type; the button beside it lists who joined, to remove them or end the share ([Sessions, commands and transfers](machines.md#sessions)). A **Telnet device** opens in a tab marked **Telnet**, with no account to choose and no file manager. Beacon signs in with the login set under **Device login** in its drawer; otherwise you sign in at its prompt ([Telnet devices](machines.md#telnet-devices)).

### Silences and maintenance {#silences-and-maintenance}

The **Silences** and **Maintenance** pages keep alerts from paging people:

- **Maintenance**: **Current and planned**, and **Past** (ended or called off). Each shows its title and monitors, its state (**In progress**, **Planned**, or **Announced only** for an agent's), how it repeats, its next occurrence and who planned it.
- **Silences**: what each covers, why, by whom, until when and its state (**Active**, **Pending** or **Expired**), as Alertmanager holds them. An agent's or a token's silence is recorded but still lets people be notified.

With `maintenance:write`, **Plan maintenance**, **End** it while in progress, or **Call off** what has not started. **Plan maintenance** takes a title, what visitors will notice, the monitors, and when and how it repeats, in a time zone; agents and scripts use `schedule_maintenance` or `POST /api/v1/maintenance`. Whoever may silence (`alerts:write`) can **End** a silence. A window's silences end with the window.

### Forms and roles {#forms-and-roles}

The console's forms are the API's and the command line's operations, on the same scopes, run as the signed-in person with `via` `console`. Each is recorded in the audit log and echoed to the alert chat.

A form the person's role does not allow is not offered, and is refused if sent anyway. A page your role does not allow says **Not available to you**, and which scope it needs.

### Groups {#groups}

A group is a team of people that access rules and shared vault collections can name instead of each person. **Administration › Groups** lists the groups with their members: search, sort, or select several to delete. A group opens beside the list (`/workspace/groups/{name}`) with its description and members.

- **Owners** make, change and delete groups (**Add group**); everyone else with the console sees them.
- **The name** is lower-case and never changes, so what names the group keeps meaning it.
- **Members** are people with accounts; someone whose account is gone drops out of every group.
- **Each change** is audited (`group_create`, `group_update`, `group_member_add`, `group_member_remove`, `group_delete`) and echoed to the alert chat. Scripts use `/api/v1/groups` ([REST API](../reference/api.md#people-and-ssh-keys)).

### The command palette {#the-command-palette}

Press <kbd>⌘</kbd> <kbd>K</kbd> (<kbd>Ctrl</kbd> <kbd>K</kbd> on Windows and Linux), or the **Go to…** box, to go anywhere by typing: every sidebar page, your account, the theme, the language, the documentation and the OpenAPI description. As you type, it finds monitors, alerts, machines, sessions, groups, agents, your vault items and, for owners, people.

The arrow keys move, <kbd>Enter</kbd> opens, <kbd>Esc</kbd> closes. On a page with a list, <kbd>/</kbd> goes to its search.

## The alert's page {#the-alerts-page}

Open an alert from **Alerts**, the overview or a notification. A notification, and the card's **Timeline** button, open the episode it was sent for: `/workspace/alerts/{id}/episodes/{episode}`.

- **While that episode is current**, the page shows the alert as it is now.
- **Once a later one has begun**, it shows what Beacon kept of that episode under **An earlier incident of this alert**, with a link to the current one: its checks, the notes, actions and notifications in the audit log over its time (a note's first 500 characters), the agents woken and the related sessions.
- **If Beacon no longer keeps the episode**, the page says so and shows the alert as it is now. Links from before episode links open the alert group.

The header has the title, severity, state (who acknowledged it, who silenced it and until when), monitor, and when it started and resolved. While the alert fires, someone with `alerts:write` can:

- **Check again**: every location checking the alert's targets checks them now. Beacon waits up to 45 seconds and adds the result to the timeline as **Checked again**, with failures and missing results by location and target. Group and push monitor alerts have none, since no probe checks them.
- **Silence** for 30 minutes to 24 hours (**For**), with **Why**. It also acknowledges the alert, and people are not notified until it ends. On an alert already silenced, the new silence replaces the old one from now, whether it ends sooner or later. An agent's or a token's silence never replaces a person's.
- **Acknowledge**, while nobody holds the alert, to become its owner.
- **Take over the alert**, as a person, when an agent, a token, a phone or another person holds it. Write a **Handover note** on what you will do next; people see it on the alert, the card and in the chat ([Take over an alert](on-call.md#take-over-an-alert)).
- From the **…** menu, as an owner when Beacon has a public address, **Copy a share link** and **Revoke share links** ([Signed links](#signed-links)).

Below the header:

- **The silence**, while one holds, with **End silence**. A person's mutes the alert; an agent's or a token's says **Agent silence**: recorded only, people are still notified.
- **Runbook** and **Dashboard**, when the alert links them.
- **What each location sees**: each probe location's **Result** (**Passing**, **Failing** or **No recent result**), **Why**, **Failing since** and **Response** time, as in `get_alert`. A group's alert lists the **Monitors in the group**; a push monitor's says **What the job reported** (its last push, up or down, why, its message and duration).
- **Machines for this service:** the monitor's designated machine ([Add a monitor](monitoring.md#add-an-http-monitor)), when your account reaches it; it opens the machine's drawer.
- **Notes**, with author and time. **Add a note** says what you found or did; a note beginning `public:` shows on the status pages.
- **Around it**: related alerts in the same failure domain, with why; changes deployed around it; and sessions on related machines in the alert's window, as far as your machine access goes. A session opens with its replay.
- **Timeline**: everything in time order, as in `get_alert`: the start, acknowledgements (**took over from** for a handover), notes, silences, checks, agents woken and their runs, sessions, commands, deployed changes and the recovery.
- Other silences that cover the alert, such as one by labels, each with **End**.
- **Earlier incidents**: each retained resolved episode, with its duration, who acknowledged it and the agents woken.

The window opens 30 minutes before the alert started, as for the [evidence](on-call.md#the-evidence). The page reads the alert again every 15 seconds. If the alert changed while you acted (a new episode began, say), Beacon refuses and asks you to read it again. The alert's status follows the monitoring rule, not the checks.

The Feishu app card updates in place as sessions in the alert's evidence close. **Finished SSH sessions** shows the session, machine and command counts and the latest finish; its **Timeline** button opens the alert's page. Updates to a card are batched at least five minutes apart, and the last 10% of the Feishu budget is kept for urgent delivery.

To work on a machine from an incident:

1. **Open the machine** from **Machines for this service:**, or on **Machines**.
2. **Connect.** **Open terminal** in its drawer connects in the browser, with no key of your own. For your own `ssh`, add your public key once under **My account › SSH keys** (**Add SSH key**) and copy the drawer's **Your own ssh** block ([Connect as yourself](machines.md#connect-as-yourself)).
3. **Return to the alert** and add the handover in **Notes**.

## Incident history {#incident-history}

The **Resolved** view of **Alerts** lists the groups resolved in the last seven days. Below, **Incident history** lists every retained resolved episode, the newest first, with its severity, title, start and duration. **Load more** reads older ones; **Every severity** filters both lists. An alert's page lists its own under **Earlier incidents**.

Each episode keeps an outcome: `history` in `GET /api/v1/alerts?state=resolved`, `outcomes` in `GET /api/v1/alerts/{id}`.

| Part | What it holds |
| --- | --- |
| Times | When the episode started and Beacon marked it resolved, and its severity |
| `participation` | The latest alert action of each known kind of actor. Standalone credentials are unattributed; a delivered hook alone does not make an agent a participant |
| `human_acknowledgement` | The latest explicit acknowledgement by an identified person |
| `agent_deliveries` | When each agent hook accepted the alert, and whether its programme reported a start, a failure or completion, as the runner observed it |
| `verification` | The latest on-demand check's counts by target and location |
| `passing_check` | One complete passing check near rule recovery |
| Sessions | Links to at most eight related sessions |

The passing check kept is the last complete pass finished at or before rule recovery, or else the first finished after it. A complete pass has at least one requested target-location observation, all successful; its time is when Beacon finished collecting. It stays even if a later check failed or missed observations, and names who requested each check where it can.

Older archived episodes may lack some of this. An outcome summarises what was observed; it does not prove who caused recovery.

- **The full alert evidence** is kept seven days after recovery, or until the group fires again.
- **The outcome** is kept for `storage.incident_retention`, 180 days by default (**Keep incident history for** under **Settings › Storage**).
- **Audit entries and recordings** follow their own retention settings.

History is private to viewers with `status:read`, separate from the public status pages. Episodes removed before an upgrade cannot be reconstructed.

## The session's page and its replay {#the-sessions-page-and-its-replay}

**Sessions** lists every shell, command, transfer and tool call on machines, the newest first, with who, the machine, what, how long and the exit status. Narrow it to **Live** or **Ended**, a machine, a name, or a kind (shell, command, SFTP, port forward, file tool or pod), to leave out, say, each file manager visit's SFTP session. **Export CSV** downloads up to 10,000 selected rows, as on **Command records**, **File transfers**, **Sign-ins** and the **Audit log** ([Sessions, commands and transfers](machines.md#sessions)).

A session's page shows:

- the machine and account, who, and the kind of session, with its command;
- **Started**, **Ended**, **Exit status**, **Through** (ssh, MCP or the API), **Bytes in and out**, who stopped it and why, and the **Job** that ran it;
- the replay of its asciicast v3 recording ([asciinema-player](https://github.com/asciinema/asciinema-player)) at a **Speed** of 0.5× to 8×, and **Recording** to download it. A recording can hold input, output, window sizes, shell command markers and the exit status;
- **Commands**, each with its exit status, and who typed it when that was someone who joined through a share. Choose one to replay from there, or open its output; **Find a command** filters them;
- **Joined through a share**: who joined, each with **Watch** or **Watch and type**;
- for a database forward, **Database** (protocol, database and user) and **SQL statements**: the count, why recording stopped if it did, and each statement with its database ([Reach a database](machines.md#databases));
- **Output** for a command run without a terminal, and **File transfers** for a session that moved files.

SFTP and port forwards keep connection metadata, not a recording, and say so. A shell without usable command integration may have a replay and no commands.

- **On Command records**, a row opens the command: who ran it where, its exit status, duration and **Output** (from the transcript, or the recording up to the next command). **Play from here** opens the replay where it starts.
- **On File transfers**, a row opens the transfer and, for a file written, its diff, or its hashes and why no diff is kept ([What a file became](reconstruct.md#files)).

A live session has **Watch live** and, with `machines:write`, **End session**, which asks for a reason. An owner's **…** menu has **Create share link** and **Revoke all share links** ([Signed links](#signed-links)).

A live terminal session can also be shared, for others to join from the console: **Share** is in its terminal and on its live view ([Sessions, commands and transfers](machines.md#sessions)).

- **Shared with me**, above the list on **Sessions**, lists the sessions shared with you, each with **Join**.
- A joined session shows the terminal from its current screen, who else is in it, and whether you may type.
- If the share lets you type but your access rules do not allow that machine as that account, you only watch, and the page says why.

What you see follows your current permissions:

- **Session summaries** need `status:read`.
- **Command text and recordings** need `sessions:read` or `machines:ssh`, and access to the recorded machine.
- **A credential limited to some machines** sees only sessions of their current enrolments; enrolling a machine again under the same name is a new enrolment.
- **Older SSH audit entries** that name a machine only by name show command text only to credentials with unrestricted session access.

## Signed links {#signed-links}

A signed link opens a shared page for anyone who holds it, without signing in. The signature is the `s` query parameter; the signing key is in Beacon's database. Links last `pages.link_ttl`, 30 days by default. A signed-out request with an expired, revoked or invalid link gets a plain 404.

- **An alert link** opens one alert episode to read. To respond, or to browse related alerts and replays, sign in; your account's permissions apply, to command text as to replays.
- **A session link** opens that session, and plays or downloads its recording when there is one.
- **Sign in** returns you to the same page. Signed in, a shared address uses your own role and machine access.

To share, sign in as an owner; Beacon needs its **Public address** (**Settings › General**). Open the alert or session, then its **…** menu:

- on an alert, **Copy a share link** copies a link to the current episode, which opens while its detail is retained;
- on a session, **Create share link** shows the link and its expiry, with **Copy link**.

Send links only to people who should see the alert or recording, and set **Shared links last** (`pages.link_ttl`, **Settings › General**) to how long they need.

To end links already issued, use the same menu:

- **Revoke share links** on an alert covers every episode of its alert group, links in chat included.
- **Revoke all share links** on a session covers its page and its signed recording link.
- Links to a related alert or session are separate grants: revoke them on its own page.

You can then create a fresh link. Signed-in users keep what their accounts allow.

Revocations live in the database, so restoring an older backup restores its revocations too: a link revoked since then works again until it expires.

The card's **Timeline** button, and alert links in REST and MCP answers, are signed links. The chat's **Replay** links, and session links in REST and MCP answers, ask the reader to sign in. Links issued earlier keep their expiry and revocation.

Older links to `/alerts/{id}` or `/sessions/{id}` at the root redirect (`308`), when valid, to the same page under `/console`; expiry and revocation apply on both paths. Other old console paths redirect with their query, so bookmarks keep working ([The console says 404 on an old link](../self-hosting/troubleshooting.md#the-console-says-404-on-an-old-link)).

## Tokens instead {#tokens-instead}

Any credential with the scope opens the shared alert and session pages (`/console/alerts/{id}`, `/console/alerts/{id}/episodes/{episode}` and `/console/sessions/{id}`) view-only, as it opens the matching API routes. That is a token (`lbt_…`) or an OAuth access token (`lba_…`), with:

- `status:read` for an alert's page;
- `sessions:read` or `machines:ssh` for a session's page and its recording.

Send it as `Authorization: Bearer …`. A credential without the scope, an unknown one and none all get the same 404.

## How it is built, what it does not do {#how-it-is-built-what-it-does-not-do}

The console is a React application built into Beacon's binary. The pages that work without it (shared alert and session pages, status pages and the MCP consent page) use the OpenLinkOS design system ([`@openlinkos/ui`](https://github.com/openlinkos/design/tree/master/packages/ui)).

- **Nothing fetched from elsewhere.** Scripts, stylesheets, fonts and the player are embedded in the binary. The `Content-Security-Policy` allows scripts, styles, fonts and forms from Beacon only.
- **One page for every screen**: below 920px the sidebar folds into the menu button, and forms take one column on phones.
- **Outside text cleaned.** Alert annotations, notes and commands are cleaned by the bridge and escaped on output.
- **Language and theme.** Each person chooses English or Chinese (the configured language until they do), and light, dark or the system's scheme, kept on their account.
- **Not indexed.** Pages are marked `noindex`, since their links carry signatures.

It does not offer sign-in from anywhere else: Beacon's own accounts are the only way in. Nor is there an approval workflow: the forms do what the person's role already allows through the API, and the pause switch is the brake.

Expiring resources have no console page; use the files, the API or the command line for them. Changes from every entry point are checked, versioned and attributed.

## Check it

Run the loop once as a person:

1. **Open an alert** from the card or `/workspace/alerts`.
2. **Read what each location sees, and its timeline.** You will see each location's latest result with its reason, and the events in time order.
3. **Open a permitted session's replay from it.** Choose a session under **Around it**; its page replays the recording.
4. **Check the record is complete.** Put the timeline from `get_alert` (or the API's `GET /api/v1/alerts/{id}`) next to the alert's page. Both should show the same events: the hook's call, the sessions, the `probe_now` result and the notes.

## Next

- [Put an agent on call](on-call.md): where the records the console shows come from.
- [Publish a status page](status-pages.md): the same story, public and one service at a time.
- [Stop an agent, pause everything](stop.md): the pause switch on the Machines page, and the rest of the brakes.
