# The operations console

Use the console to handle alerts, connect to machines by SSH and hand incidents over to the next shift. The overview shows what needs your attention. From the console, you can also:

- review alerts, ownership and verification checks;
- schedule maintenance and see what is silenced;
- find recordings of sessions opened by people and agents;
- manage people, agents and their access, or pause agents' access to machines;
- configure routine HTTP monitors and review configuration history.

Agents use the same incident records through the [REST API](../reference/api.md) and the [MCP tools](../reference/mcp.md). A valid signed card link opens the incident for reading. Sign in to see the actions and pages your role permits.

To give colleagues their own accounts, [invite your team](people.md).

Beacon serves the console itself, at `/workspace/` on port 17001, beside the API and MCP, under `public_url`. `/console` and every older address under it lead to the console's page of the same name. The site's root `/` is public ([Publish a status page](status-pages.md)).

The console is a React application built into Beacon's binary. Every page uses one navigation layout, light, dark or system theme, `⌘K` quick jump, and the same account permissions. Beacon serves it and its session API in one process. When no default public status page sits at `/`, the root renders a public product showcase introducing Beacon's probing, SSH channel, MCP server and published status pages.

## Sign in {#signing-in}

Open `https://status.example.com/workspace/` (or `/console`). Beacon asks you to sign in at `/workspace/sign-in`, then opens the page you requested.

1. **Enter your username and password**, then choose **Sign in**.
2. **Give the second factor, when your account has one.** The next step asks for the code from your authenticator app or one of your recovery codes. Choose **Verify**, or **Back** to start again. When an owner requires two-factor sign-in and you have none yet, this step shows a QR code to add to an authenticator app first, then your recovery codes, once, with **Continue** ([Two-factor sign-in](people.md#two-factor-sign-in)).

What a sign-in is:

- **A sign-in lasts 12 hours** unless an owner changes **A sign-in lasts** under **Settings › Security** (`security.session_lifetime`).
- **The browser holds only the session's id**, in a cookie that is `HttpOnly`, `Secure` and `SameSite=Strict`. Beacon keeps only its SHA-256.
- **The cookie is `Secure`**, so the console needs HTTPS (or `localhost`).
- **What the session may do is what the person's role allows**, read again on every request. A lower role takes effect at once.
- **Disabling the account, or a new password,** ends its sessions.

When the sign-in fails, the form says why. [Signing in to the console fails](../self-hosting/troubleshooting.md#signing-in-to-the-console-fails) lists every message and what to do about it.

People sign in with an account only. The console takes no token: scripts use the [REST API](../reference/api.md) with their token, and a console session that an earlier release made by signing in with a token ends at its next request. One-time links open the console's pages too:

- `/workspace/setup?code=…`, from `beacon setup`, makes the first account, an owner ([The first owner](people.md#the-first-owner));
- `/workspace/join?code=…` is an invitation;
- `/workspace/reset?code=…` sets a new password.

A link that was used already, or is wrong, says so and offers **Sign in**.

## The pages {#the-pages}

Every page has the same frame:

- a sidebar of pages in groups, each of which folds away, opened with the menu button on a phone;
- a top bar that names the page's group, with **Go to…** and **MCP** at the right;
- the page title with its main actions, one **add** button at the right; an item's own page has a back arrow beside its title;
- at the foot, Beacon's version, with links to the public site (**Public home**), the documentation and the code on GitHub.

Lists show the newest first, 50 to a page. Every filter is a link, so every view has a URL you can share.

Use the **Overview** to check what needs attention. Each page in the sidebar manages one kind of thing and is named after it; what a thing can do is on its own page (the browser terminal is part of a machine, an agent's tokens are part of the agent). The sidebar groups the pages:

- **Monitoring**: **Monitors**, **Alerts** (with resolved alerts as a view), **Silences**, **Status pages**, **Maintenance**, **Probe locations** and **Notification channels**.
- **Machines**: **Machines**, **Terminal**, **Kubernetes clusters**, **Jobs**, **Access rules** and **Account templates**.
- **Vault**: **Items**, **Collections**, **Send**, **Emergency access**, **Tools** (the generator, import and export) and **Reports**.
- **Audit**: the **Timeline** ([Reconstruct what happened](reconstruct.md)), **Sessions**, **Command records**, **File transfers**, **Sign-ins**, the **Audit log** and **Changes**.
- **Administration**: **People**, **Groups**, **Agents**, **Tokens**, **Settings**, and **MCP** and **API**, how agents and programs reach Beacon.

Groups fold away; the one holding the current page stays open.

Your own profile, password, two-factor sign-in, passkeys and security keys, remembered devices and SSH keys are under **My account**, from your name at the foot of the sidebar. The house icon beside it (**Public home**), the footer and the sign-in page (**Beacon home**) link to the public site: the first published status page, or Beacon's home page until one is published.

| Page | What it shows |
| --- | --- |
| `/workspace/` (`/console`) | Overview across the three products: a new install's first steps, monitors up, down, pending, in maintenance and paused, alerts awaiting a person, what is firing, maintenance, the machines and who is on them now, the vault's health, and the latest changes of state ([below](#the-overview)) |
| `/workspace/alerts`, `/workspace/alerts/{id}`, `/workspace/alerts/{id}/episodes/{episode}` | Alerts in the views **Firing**, **Unacknowledged**, **Silenced** and **Resolved** (with the **Incident history**) (`?view=`); each alert's page ([below](#the-alerts-page)) handles acknowledgement, taking over, notes, silences, checking again and share links. `/workspace/incidents` leads here |
| `/workspace/silences` | Silences: what each covers, why, by whom, until when and its state ([below](#silences-and-maintenance)). `/workspace/alerts?view=silences`, the view it was before, leads here |
| `/workspace/monitors`, `/workspace/monitors/{id}`, `/workspace/monitors/new` | Monitors of every type with their state, heartbeats, uptime, response times, locations and events; add, edit, clone, pause, resume, check now and remove them ([below](#monitors-and-status-pages)) |
| `/workspace/status-pages`, `/workspace/status-pages/{name}` | Public status pages: add one, and edit and publish it in place ([below](#monitors-and-status-pages)) |
| `/workspace/maintenance` | Maintenance: once, until ended, every so many days, weekly, monthly or by cron |
| `/workspace/locations`, `/workspace/locations/{id}` | Probe locations with their region, network and how many monitors fail from each; add, change and remove one, and issue its probe's token |
| `/workspace/notifications`, `/workspace/notifications/{id}` | Notification channels, each with its provider's settings and **Send a test** |
| `/workspace/machines`, `/workspace/machines/{name}` | Machines in their tree of groups, with labels, accounts, connection, connectivity (the last check of SSH, Beacon's every five minutes or so) and last session; several chosen in the table are checked, opened each in a terminal tab, put in a group or taken out of one, given or relieved of a label or an account, their note set or cleared, or removed, at once; a machine's drawer with who can reach it, **Check SSH** (as its default account, or as one account or each under **Accounts**, where each account shows its last check and a bar of its history), **Open terminal**, the ssh configuration for your own `ssh`, what the machine needs and its settings history ([Machines and access](machines.md)). A star marks your favourite machines, which **Favourites** gathers first in this tree and in the terminal's (`PUT /api/v1/machines/{name}/favourite`) |
| `/workspace/terminal` | The web terminal: your machines in a tree, a tab per session, the account to use, and a file manager over SFTP (`?machine=` opens one). **Files** browses the machine as the tab's account: upload several files at once, chosen or dropped on it, each with its progress and **Cancel** (what arrived before it stays); download a file, or a directory as one `.tar.gz` archive that Beacon streams over the same SFTP session, each file in it recorded as a download; open a text file of up to 1 MiB to edit and save it; make a directory; and, from a row's **…** menu, rename, move to another directory, change permissions (in octal, `755`), and delete a file, or a directory with all it holds after saying how many entries that is (up to 10,000; a larger tree is a shell's work). Each is a file transfer on record (a directory deleted is a `remove` of each file and an `rmdir` of each directory), and a file saved keeps its diff; the file manager open on a machine as an account is one SFTP session, which ends when you close it, after five minutes with nothing done in it, or when your access ends. The button before the tabs hides the tree of machines for room, as it hides by itself on a phone once a tab opens; a middle click closes a tab, and Alt+Shift+← and → show the tab before and after, Alt+Shift+1 to 9 the tab in that place, even while a terminal has the keyboard. When a tab's session ends, the tab says so, and Enter in it, or **Reconnect**, opens a new one. The toolbar keeps **Find**, the text size, **Reconnect**, **Files** and **Share** at hand, and its **…** menu holds the rest: **Paste**; **Duplicate tab**, a new session on the same machine as the same account; **Rename this tab**; **Full screen**, the terminal and its tabs filling the screen until Escape; **Side by side**, which shows two tabs at once; **Type in all tabs**, which sends what you type to every open session, under a banner, each session checked and recorded as its own; **Connect with your own client**; and **Terminal appearance**, which chooses the font size, the font (the console's monospace, JetBrains Mono, Fira Code, Source Code Pro, Cascadia Mono, Menlo, Consolas or DejaVu Sans Mono, where installed) and the theme (following the console's light or dark, or dark, light, solarized dark, solarized light or high contrast), and **Copy what you select, and paste with a right click**, as PuTTY does (off unless you choose it; the browser asks once to let Beacon read the clipboard, which it cannot at an address without https): every tab shows it at once, and your account keeps it for every browser you sign in to (`PUT /api/v1/me/preferences`). **Share** shares the tab's session with a person or as a link, to watch or to watch and type, and the button beside it lists who joined, to remove them or end a share ([Sessions, commands and transfers](machines.md#sessions)). A Telnet device opens in a tab like any machine, marked **Telnet**, without an account to choose or a file manager: Beacon signs in with the login it keeps, which a machine's drawer sets under **Device login**, or else you sign in at its prompt ([Telnet devices](machines.md#telnet-devices)) |
| `/workspace/clusters` | Kubernetes clusters: those whose credentials Beacon keeps, with their server and the kind of credential (never its value); add, change, check and remove one, download a kubeconfig with a credential of your own for `kubectl`, and see its latest requests ([Kubernetes clusters](kubernetes.md)). **Open** goes to a cluster's own pages |
| `/workspace/clusters/{name}/{kind}`, `/workspace/clusters/{name}/{kind}/{namespace}/{object}`, `/workspace/clusters/{name}/pods/{namespace}/{pod}/logs`, `/workspace/clusters/{name}/pods/{namespace}/{pod}/terminal` | A cluster you may use, through Beacon's proxy as yourself: its objects kind by kind (namespaces, nodes, events, workloads, services, ingresses, config maps and Secrets' names), filtered by namespace and searched by name; an object's YAML, to edit and apply as JSON, delete, scale or restart; a pod's logs, followed, searched and downloaded; a terminal in a pod, recorded as a session. Every request is on the record as `kubectl`'s are ([Work in the console](kubernetes.md#console)) |
| `/workspace/databases` | Databases: those whose logins Beacon keeps, with their engine, address and which accounts keep a login (never the login); add, change and remove one, keep or clear an account's login, the `ssh` command for your own client, **Run SQL** as an account you may use, and what was run on it ([Databases](databases.md)) |
| `/workspace/jobs`, `/workspace/jobs/{id}` | A command run on several machines at once, with each machine's output and exit code; or a file sent to the same path on several machines ([Send a file to many machines](machines.md#send-a-file)) |
| `/workspace/job-schedules` | Scheduled jobs: a command on machines every so many minutes or by cron, each run a job, with its latest runs ([Scheduled jobs](machines.md#scheduled-jobs)) |
| `/workspace/access-rules` | Who may use which machines, as which accounts, and which Kubernetes clusters |
| `/workspace/account-templates` | Account templates: a machine account (its name and a note) described once, with the machines that have it, and added to the machines chosen, a group's or a label's at once, each machine checked and recorded as its own change ([Account templates](machines.md#account-templates)) |
| `/workspace/sessions`, `/workspace/sessions/{id}`, `/workspace/sessions/{id}/live`, `/workspace/sessions/{id}/join/{share}` | People's and agents' SSH sessions: live ones to watch, share or end, ended ones to replay with their commands and file transfers ([below](#the-sessions-page-and-its-replay)); **Shared with me** above them, and a shared session joined; **Export CSV** |
| `/workspace/commands`, `/workspace/file-transfers` | Every command run through Beacon with who, where and its exit code, and every SQL statement sent through a forward (**SQL statements**); every file uploaded or downloaded; **Export CSV** |
| `/workspace/vault`, `/workspace/vault/items/{id}` | The vault's items: filters, the list with quick copy and the open item ([The vault](vault.md#in-the-console)); `/workspace/vault/collections`, `/sends`, `/emergency-access`, `/tools/generator`, `/tools/import`, `/tools/export` and `/reports` are its other pages |
| `/workspace/people`, `/workspace/people/{username}` | People and pending invitation and reset links; a person's drawer with their role, two-factor, sessions, agents and reset links ([Invite your team](people.md)). Older `/workspace/members` addresses lead here |
| `/workspace/groups`, `/workspace/groups/{name}` | User groups and their members ([below](#groups)) |
| `/workspace/agents`, `/workspace/agents/{name}` | Agents, their permissions (read-only, on-call, operator or custom access), how they sign in and which machines they reach; an agent's tokens, OAuth sign-ins and SSH keys |
| `/workspace/tokens` | The tokens you may see, of every kind (**Agent**, **Machine**, **Standalone**): what each may do, its machines and when it expires. **Revoke** where you may, **Open the agent** for an agent's token, and, for an owner, **Make it an agent** on a token from before agents. Machines' and scripts' tokens are made on the host with `beacon enroll` and `beacon token create` |
| `/workspace/sign-ins`, `/workspace/audit`, `/workspace/changes` | Every sign-in to the console, OAuth and SSH, accepted or refused; the hash-chained audit log; both with **Export CSV**; deploy change events and configuration versions with diff and undo |
| `/workspace/settings/{section}` | Settings in sections: **General**, **Security** (two-factor, session lifetime), **SSH channel**, **Storage** and **Alerting** (the people on call, the chat, escalation to phones, how long an acknowledgement holds, and **Agent hooks**). `/workspace/settings` opens **General** |
| `/workspace/mcp`, `/workspace/api` | How to connect Claude Code, Codex and other MCP clients (each signs in as one of your agents), the tools, and the REST API with its OpenAPI description |
| `/workspace/account` | Your profile, password, two-factor sign-in, SSH keys, sign-in sessions and browser extensions |
| `/workspace/sign-in`, `/workspace/setup`, `/workspace/join`, `/workspace/reset`, `/oauth/authorize` | Signing in (with the two-factor step), one-time setup, invitation and password-reset links (older `/console/...` links lead here), and the OAuth 2.1 consent page for MCP clients |

### The overview {#the-overview}

The overview is the first page, across the three products:

- for an owner, until they are done, the first steps that make a new install of use, each ticked from what Beacon holds rather than from clicks and each a link to where it is done: a probe location (Beacon's own counts), a monitor, a notification channel, a status page, a machine, an item in the vault and an agent connected over MCP. **Hide** hides them for good for that person, in every browser (`PUT /api/v1/me/preferences` with `getting_started_hidden`);
- a warning when critical alerts may not reach people, saying why;
- how many monitors are up, down, pending, in maintenance and paused, and how many alerts await a person;
- what is firing, the worst first, with who acknowledged it; and maintenance in force or planned;
- the machines, those behind NAT that are not connected, and who is on a machine now (each live session opens to be watched);
- for people with the vault, its health: how many passwords were checked, how many are weak and how many are reused;
- the latest changes of state of the monitors, with their reasons.

It refreshes itself; each part links to its page.

### Monitors and status pages {#monitors-and-status-pages}

**Monitors** lists every monitor with its state, a bar of its latest checks, its 24-hour uptime and its tags: down and degraded first, then pending, not yet checked, up, in maintenance and paused, by name within each. A group's monitors are listed under it, as in Uptime Kuma. A group's row counts its monitors up and down (`2 of 3 up · 1 down`) and has its own bar, of the state they gave it at each interval. A group stays folded until you open it with its arrow, and this browser remembers which groups are open. Search, and filter by state, tag and type; the filters are in the address, so a filtered list can be shared. A search or a filter shows what it finds inside its groups, opened. (`GET /api/v1/monitors` lists them by name, as it always has, and takes the same filters.) Choose one to see beside the list:

- its state and why, uptime over 24 hours, 30 days and a year, its latency and certificate or domain expiry;
- its response times by location over an hour to a week (a new monitor's latest checks until the range has more), and each location's latest result and reason;
- a group's monitors with their states;
- its changes of state, the maintenance that covers it and the status pages that show it.

With `config:write`, add, edit, clone, pause, resume and remove monitors, one at a time or several at once, and clear a monitor's statistics ([Add a monitor](monitoring.md#add-an-http-monitor)). The form shows the settings of the chosen type; a new monitor with no name takes its URL's host, or its target, and the form's buttons stay at the foot of the window. Every change is a version in the configuration history. With `alerts:write`, **Check now** on a monitor's page has every location check it at once. See [Monitor a service](monitoring.md#add-an-http-monitor).

**Notification channels**, **Maintenance** and **Probe locations** have pages of their own ([Notification channels](monitoring.md#channels), [Maintenance](monitoring.md#maintenance), [Add a probe location](monitoring.md#locations)):

- A channel opens in a drawer with its provider's settings. A new channel with no name is named after its kind. A secret is hidden as it is typed, and **Show** reads it back; once saved, it is never shown again. **Send a test** sends a message at once with the form as it stands, before it is saved, as Uptime Kuma's **Test** does. A saved channel's secrets stand in for those left empty.
- **Probe locations** lists each location with its region, network and how many monitors fail from it now. With `config:write`, **Add location** adds one, and a location's drawer changes or removes it. A person with `machines:write` as well sees its **Probe token** section: **Issue token** while the location has none; once it has one, when it was issued and when it expires, and **Make a new token** to replace it, which asks first, as the probe stops pushing with the old one at once. The secret is shown once.

**Status pages** lists the public pages with their address and number of components; **Open** shows the page as the public sees it. With `config:write`, **Add status page** makes one from a name, a title and the monitors to show. A page opens in an editor laid out like the page itself: its logo, title, description, a pinned announcement (**Pin an announcement**), groups of components in their order, its footer, custom domain, languages and the rest. **Publish** saves the change, **Open page** shows it, and a component's **…** menu has **Badges** ([Publish a status page](status-pages.md)).

### Machine settings history {#machine-settings-history}

In a machine's drawer, **Settings history** › **Show** lists each revision of its accounts, core flag and note, with when, who and what changed. With `machines:write`, **Restore** copies an older revision into a new one. Beacon refuses an edit or a restore made from a stale view: close the drawer and open it again to see the newer change.

Enrolling or explicitly replacing a machine starts a new history. Restoring settings preserves its current address and keys. For a machine that predates this feature, the first recorded edit keeps a snapshot of the preceding settings.

### Silences and maintenance {#silences-and-maintenance}

The **Silences** and **Maintenance** pages are what keeps alerts from paging people:

- **Maintenance.** **Current and planned** shows what is in force and to come, **Past** what ended or was called off. Each shows its title and monitors, its state (**In progress**, **Planned**, and **Announced only** for an agent's), how it repeats, its next occurrence and who planned it.
- **Silences** lists the silences as Alertmanager holds them: what each covers, why, by whom, until when and its state (**Active**, **Pending** or **Expired**). An agent's or a token's silence is recorded but still lets people be notified.

What each role may do:

- With `maintenance:write`, **Plan maintenance**, **End** it while it is in progress, or **Call off** what has not started.
- Whoever may silence (`alerts:write`) can **End** a silence.
- A window's silences end with the window.

**Plan maintenance** takes a title, what visitors will notice, the monitors, and when and how it repeats, in a time zone. Agents and scripts use `schedule_maintenance` or `POST /api/v1/maintenance`.

### Forms and roles {#forms-and-roles}

The console's forms are the API's and the command line's operations, on the same scopes. They are done as the signed-in person, with `via` `console`. Like every other write, each is recorded in the audit log and echoed to the alert chat.

A form the person's role does not allow is not offered, and is refused if sent anyway. A page your role does not allow is **Not available to you**, and says which scope it needs.

### Groups {#groups}

A group is a team of people, so that access rules and shared vault collections can name the team rather than each person. **Administration › Groups** lists the groups with their members: search, sort, and select several to delete them at once. A group opens beside the list, at `/workspace/groups/{name}`, with its description and members.

Owners make, change and delete groups (**Add group**); everyone else with the console sees them. A group's name is lower-case and never changes, so that what names the group keeps meaning it. Members are people with accounts: someone whose account is gone drops out of every group. Each change is recorded in the audit log (`group_create`, `group_update`, `group_member_add`, `group_member_remove`, `group_delete`) and echoed to the alert chat. Scripts use `/api/v1/groups` ([REST API](../reference/api.md#people-and-ssh-keys)).

### The command palette {#the-command-palette}

Press <kbd>⌘</kbd> <kbd>K</kbd> (<kbd>Ctrl</kbd> <kbd>K</kbd> on Windows and Linux), or the **Go to…** box in the top bar, to go anywhere by typing: every page of the sidebar, your account, the theme and the language, the documentation and the OpenAPI description, and, as you type, monitors, alerts, machines, sessions, groups, agents, your vault items and, for owners, people by name. The arrow keys move, <kbd>Enter</kbd> opens, <kbd>Esc</kbd> closes. On a page with a list, <kbd>/</kbd> goes to its search.

## The alert's page {#the-alerts-page}

Open an alert from **Alerts**, from the overview or from a notification. A notification names the episode it was sent for, at `/workspace/alerts/{id}/episodes/{episode}`; the card's **Timeline** button opens the same address. While that episode is the alert's current one, the page shows the alert as it is now. Once a later episode has begun, the page shows what Beacon kept of the named one under the banner **An earlier incident of this alert**, with a link to the current incident: its checks, the notes, actions and notifications the audit log holds over its time (the audit log keeps the first 500 characters of a note), the agents woken and the related sessions. If Beacon no longer keeps that episode, the page says so and shows the alert as it is now. Links issued before episode links were added open the alert group.

The header has the title, the severity, the state (who acknowledged it, and who silenced it until when), the monitor, and when it started and resolved. Its actions, for someone with `alerts:write` while the alert fires:

- **Check again** has every location that checks the alert's targets check them now, waits up to 45 seconds and adds the result to the timeline as **Checked again**, including failures and missing results by location and target. A group's and a push monitor's alerts have none, as no probe checks them.
- **Silence** asks **For** how long (30 minutes to 24 hours) and **Why**. It also acknowledges the alert. People are not notified until it ends. On an alert that is silenced already, the new silence replaces the one it has, from now, sooner or later than that would have ended. An Agent's or a token's silence never replaces a person's.
- **Acknowledge**, while nobody holds the alert, makes you its owner.
- **Take over the alert**, for a person, when someone else holds it: an agent, a token, a phone or another person. The dialog names them and shows their note. Write a **Handover note** saying what you will do next. People see it on the alert, the card and in the chat, and the timeline records the handover. If someone acknowledged the alert meanwhile, Beacon refuses and asks you to read the alert again.
- The **…** menu, for an owner when Beacon has a public address, has **Copy a share link** and **Revoke share links** ([Signed links](#signed-links)).

Below the header:

- The silence, while one holds: who silenced the alert, until when and why, with **End silence**. A person's silence mutes the alert. An Agent's or a token's says **Agent silence**: it is only recorded, and people are still notified.
- **Runbook** and **Dashboard**, when the alert links them.
- **What each location sees**: each probe location's **Result** (**Passing**, **Failing** or **No recent result**), **Why** it fails, **Failing since** and its **Response** time, as `get_alert` returns them. A group's alert lists the **Monitors in the group** instead, each with its state and why it fails, as the group's page does; a push monitor's says **What the job reported**: its last push, up or down, why, its message and how long it took. **Machines for this service:** names the machine designated for a routine [HTTP monitor](monitoring.md#add-an-http-monitor) when your account reaches it, and opens the machine's drawer.
- **Notes**: every note with its author and time. **Add a note** says what you found or did. A note beginning `public:` shows on the status pages.
- **Around it**: related alerts in the same failure domain, with why they are related; changes deployed around it; and sessions on related machines in the alert's window, filtered by your current machine access. A session opens its page with the replay.
- **Timeline**: everything in time order, as the timeline of `get_alert` has it: the start, acknowledgements (with **took over from** for a handover), notes, silences, checks, agents woken and their runs, sessions, commands, deployed changes and the recovery.
- Other silences that cover the alert, such as one made by labels for several alerts, each with **End**.
- **Earlier incidents**: each retained resolved episode of the group, with how long it lasted, the person who acknowledged it and the agents woken. Each opens what Beacon kept of it.

The window opens 30 minutes before the alert started, as for the [evidence](on-call.md#the-evidence). The page reads the alert again every 15 seconds. If the alert changed while you were acting, for example because a new episode began, Beacon refuses the action and asks you to read the alert again. The alert's status follows the monitoring rule, not the checks.

The Feishu app card updates in place when sessions in the alert's evidence close. **Finished SSH sessions** shows session, machine and command counts and the most recent finish time. Its **Timeline** button opens the alert's page, where **Around it** lists the sessions. Beacon batches session updates and spaces them at least five minutes apart per card. It reserves the last 10% of the Feishu budget for urgent delivery.

To work on a machine from an incident, open it from **Machines for this service:**, or find it on **Machines**. In the machine's drawer, **Open terminal** connects in the browser with no key of your own. To use your own `ssh`, add your public key once under **My account › SSH keys** (**Add SSH key**), then copy the drawer's **Your own ssh** block ([Connect as yourself](machines.md#connect-as-yourself)). Return to the alert to add the handover in **Notes**.

## Incident history {#incident-history}

The **Resolved** view of **Alerts** lists the groups resolved in the last seven days and, under **Incident history**, every retained resolved episode, the newest first: its severity, its title, which opens the alert, when it started and how long it lasted. **Load more** reads older episodes. The **Every severity** filter narrows both lists. An alert's own page lists its episodes under **Earlier incidents**.

Each episode keeps an outcome, which `GET /api/v1/alerts?state=resolved` returns under `history` and `GET /api/v1/alerts/{id}` under `outcomes`:

- when the episode started and when Beacon marked it resolved, with its severity;
- the latest alert action associated with each known kind of actor (`participation`). Standalone credentials appear as unattributed, and a delivered hook alone does not make an agent a participant;
- the latest explicit acknowledgement by an identified person (`human_acknowledgement`);
- each agent hook's delivery and any programme report for the episode (`agent_deliveries`): when the hook accepted the alert and whether the programme reported a start, a failure or completion. A programme report records what the runner observed;
- the latest on-demand check's counts by target and location (`verification`), and one complete passing check near rule recovery (`passing_check`);
- links to at most eight related sessions.

Beacon keeps the last complete pass finished at or before rule recovery, or the first one finished afterwards if no earlier check passed. A complete pass requires at least one requested target-location observation and successful results for all of them. The check time records when Beacon finished collecting the results. A passing check can be retained even when a later check failed or missed observations, and the record names who requested each check where it can. Older archived episodes may lack some of this evidence. The outcome is a compact summary of observed activity and does not prove who caused recovery.

The full alert evidence stays for seven days after recovery, or until the group fires again. The outcome stays for `storage.incident_retention` after recovery, 180 days by default (**Keep incident history for** under **Settings › Storage**). Audit entries and session recordings follow their own retention settings. History is private to viewers with `status:read` and separate from the public status pages. Previously removed episodes cannot be reconstructed on upgrade.

## The session's page and its replay {#the-sessions-page-and-its-replay}

**Sessions** lists every shell, command, transfer and tool call on machines, the newest first, with who, the machine, what, how long and the exit status. **Live** and **Ended** narrow the list, as do a machine, a name and the kind of session (a shell, a command, SFTP, a port forward, a file tool or a pod's), which leaves out, say, the SFTP session of each visit of the file manager. **Export CSV** downloads what they select, up to 10,000 rows, and says so when more match; **Command records**, **File transfers**, **Sign-ins** and the **Audit log** have it too ([Sessions, commands and transfers](machines.md#sessions)). A session's page shows:

- the machine and account, who, and what kind of session, with its command;
- **Started**, **Ended**, **Exit status**, **Through** (ssh, MCP or the API) and **Bytes in and out**; who stopped it and why, when it was stopped; and its **Job**, when a job ran it;
- the replay of its asciicast v3 recording, with [asciinema-player](https://github.com/asciinema/asciinema-player), at the **Speed** chosen beneath it (0.5× to 8×, going on from where it was), and **Recording** to download the file. A recording can contain input, output, window sizes, shell command markers and the exit status;
- **Commands**: each command with its exit status, and the name of whoever entered it when that was someone who joined through a share. Choose one to play the replay from there; the button beside it opens its output, as on **Command records**; **Find a command** narrows the list to those with the words typed;
- **Joined through a share**: who joined the session, each with **Watch** or **Watch and type**;
- for a forward to a database, **Database** (which protocol, the database and the user it signed in to) and **SQL statements**: how many were recorded, why none were after a point when Beacon stopped reading, and each statement with its database ([Reach a database](machines.md#databases));
- **Output** for a command run without a terminal, and **File transfers** for a session that moved files.

On **Command records**, a row opens the command: who ran it where, its exit status and how long it took, its **Output** as Beacon has it (from the transcript, or from the recording between it and the next command), and **Play from here**, which opens its session's replay where it starts. On **File transfers**, a row opens the transfer and, for a file written, what it became: its diff, or its hashes and why no diff is kept ([What a file became](reconstruct.md#files)).

A live session has **Watch live** and, for someone with `machines:write`, **End session**, which asks for a reason. An owner's **…** menu has **Create share link** and **Revoke all share links** ([Signed links](#signed-links)).

A live session with a terminal can be shared for someone else to join it from the console: **Share** in the terminal's toolbar for its own person, and on its live view for a person with `machines:write`. A signed link to a session's page is different: it shows the page and the replay to someone without an account. **Shared with me**, above the list on **Sessions**, lists the live sessions shared with you, each with **Join**. A joined session shows the terminal from its current screen, who else is in it, and whether you may type. When the share lets you type but your own access rules do not let you use that machine as the session's account, you only watch, and the page says why ([Sessions, commands and transfers](machines.md#sessions)).

SFTP and port forwards keep connection metadata, not a recording, and their page says so. A shell without usable command integration may have a replay and no commands listed.

The console applies your current permissions to session lists, alert timelines, command text and recordings. A credential limited to selected machines sees only sessions that belong to those machines' current enrolments. Enrolling a machine again under the same name creates a new enrolment. Credentials with `status:read` can see permitted session summaries. Command text and recordings require `sessions:read` or `machines:ssh` as well as access to the recorded machine. Older SSH audit entries that identify machines by name alone show command text only to credentials with unrestricted session detail access.

## Signed links {#signed-links}

Beacon's signed links let anyone who holds the link open the shared page without signing in. The signature is part of the `s` query parameter, and Beacon keeps the signing key in its database. Links last for `pages.link_ttl`, 30 days by default. A signed-out request with an expired, revoked or invalid link gets a plain 404.

An alert link opens one alert episode for viewing. Sign in with your own account to respond or browse related alerts and SSH replays, subject to that account's permissions. Command text from related SSH sessions follows the same access rules as replays. A session link lets a signed-out recipient open that session and play or download its recording when available. **Sign in** returns you to the same page. Opening a shared address while signed in uses your role and machine access.

To share from the console, sign in as an owner. Beacon needs its public address for this (**Public address** under **Settings › General**). Open the alert or the session, then its **…** menu:

- On an alert, **Copy a share link** copies a link to the alert's current episode, which opens while its detail is retained.
- On a session, **Create share link** shows the link and until when it works, with **Copy link**.

Send links only to people who should see the alert or recording, and set `pages.link_ttl` (**Shared links last**, under **Settings › General**) to fit how long recipients need access.

The same menu ends access through links already issued: **Revoke share links** on an alert, **Revoke all share links** on a session.

- For an alert, revocation covers every episode in its alert group, including links in chat.
- For a session, revocation covers both the session page and the signed recording link.

You can create a fresh link afterwards. A link previously issued for a related alert or session is a separate grant. Revoke those links from that alert's or session's own page. Signed-in users continue to access what their accounts allow.

Beacon stores revocations in its database. Restoring an older backup also restores its revocation state, so a link revoked after that backup can work again until it expires.

The card's **Timeline** button and the alert links in REST and MCP answers use signed links to the incident. The chat's **Replay** links and session links in REST and MCP answers take the reader to sign-in for the session. Previously issued signed links retain their expiry and revocation rules.

Older links may point to `/alerts/{id}` or `/sessions/{id}` at the site's root. A valid link redirects (`308`) to the same page under `/console`. Expiry and revocation apply across both paths. Other old console paths redirect with their query parameters, so bookmarks keep working ([The console says 404 on an old link](../self-hosting/troubleshooting.md#the-console-says-404-on-an-old-link)).

## Tokens instead {#tokens-instead}

Any credential with the scope opens the alert's and the session's shared pages (`/console/alerts/{id}`, `/console/alerts/{id}/episodes/{episode}` and `/console/sessions/{id}`) as it opens the matching API routes, view-only. That is a token (`lbt_…`) or an OAuth access token (`lba_…`), with:

- `status:read` for an alert's page;
- `sessions:read` or `machines:ssh` for a session's page and its recording.

Send it as `Authorization: Bearer …`. A credential without the scope, an unknown one and none all get the same 404.

## How it is built, what it does not do {#how-it-is-built-what-it-does-not-do}

The console is a React application with Beacon's brand. The pages that work without it (the shared alert and session pages, the status pages and the consent page for MCP clients) are on the OpenLinkOS design system ([`@openlinkos/ui`](https://github.com/openlinkos/design/tree/master/packages/ui)), so the family's tools look alike.

- **Nothing fetched from elsewhere.** Its scripts, stylesheets, fonts and the player's code are embedded in Beacon's binary. The `Content-Security-Policy` allows scripts, styles, fonts and forms from Beacon only.
- **One page for every screen**, all by CSS: below 920px the sidebar folds into the menu button, and forms take one column at phone widths.
- **Outside text cleaned.** Text from outside Beacon (alert annotations, notes, commands) is cleaned by the bridge and escaped on the way out.
- **Language and scheme.** The console is in the language each person chooses, English or Chinese, kept on their account (the configured one until they choose), and in the light or dark scheme they pick, or the system's.
- **Not indexed.** Its pages are marked `noindex`, since their links carry signatures.

Two things it does not do:

- **No sign-in from anywhere else.** Beacon's own accounts are the only way in.
- **No approval workflow.** The forms are what the person's role already allows through the API, and the pause switch is the brake.

Monitors, probe locations and status pages have console pages; use the files, the API or the command line for resources. Configuration changes from every entry point are checked, versioned and attributed.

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
