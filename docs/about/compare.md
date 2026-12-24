# How Beacon compares

Monitoring is compared with [Uptime Kuma](https://github.com/louislam/uptime-kuma), self-healing with [Nightingale](https://github.com/ccfos/nightingale) and [BlueKing Monitor](https://github.com/TencentBlueKing/bk-monitor), the bastion with [JumpServer](https://github.com/jumpserver/jumpserver), and the vault with [Vaultwarden](https://github.com/dani-garcia/vaultwarden) and Bitwarden's clients.

Versions: Beacon `v0.3.0-rc.66`, and the open-source releases of December 2026: Uptime Kuma 2, Nightingale 9.4, BlueKing Monitor (its `master` branch), JumpServer 4 (the community edition), and Vaultwarden with Bitwarden's web vault, browser extensions and apps. Planned features are not marked **Yes**. [How to check](#how-to-check) says where the code and its tests are.

| Mark | Means |
| --- | --- |
| **Yes** | Beacon does it, much as the other product does |
| **Partial** | Beacon does some of it; the row says what is missing |
| **No** | Beacon does not do it |
| **By design not** | Beacon leaves it out on purpose; the row says why |

## In short

| Compared with | Yes | Partial | No | By design not |
| --- | --- | --- | --- | --- |
| Uptime Kuma | 61 | 7 | 0 | 1 |
| Nightingale and BlueKing, self-healing | 6 | 2 | 1 | 1 |
| JumpServer | 42 | 3 | 4 | 12 |
| Vaultwarden and Bitwarden | 47 | 6 | 6 | 2 |

Beacon is closest in checks of HTTP and common services, SSH, the record of sessions, and shared logins. It falls short in the less common monitor types and notification services; the protocols beyond SSH, Telnet, the Kubernetes API and five databases' (PostgreSQL, MySQL, SQL Server, MongoDB, Redis); and the vault's desktop, phone and command-line apps. [Known gaps](#known-gaps) lists every shortfall.

## Monitoring: Uptime Kuma {#monitoring-and-alerts-uptime-kuma}

### Monitor types

| What Uptime Kuma has | Beacon | Notes |
| --- | --- | --- |
| HTTP(s), with accepted status codes | Yes | [Types](../reference/monitors.md#types) |
| A keyword in the answer, or its absence | Yes | Also as a regular expression ([Types](../reference/monitors.md#types)) |
| A JSON query with a comparison | Partial | A dotted path compared with `==`, `!=`, `<`, `<=`, `>`, `>=` or `contains`; no JSONata expressions ([Types](../reference/monitors.md#types)) |
| TCP port | Yes | With TLS, and lines to send and expect ([Types](../reference/monitors.md#types)) |
| Ping | Yes | [Types](../reference/monitors.md#types) |
| DNS records, with a chosen resolver | Yes | A, AAAA, CNAME, MX, NS, TXT, SRV, PTR, CAA and SOA ([Types](../reference/monitors.md#types)) |
| Push: a job reports in | Yes | [Push monitors](../guide/heartbeats.md#make-a-push-monitor) |
| Docker container | Yes | The Engine on each probe location's own host, or a Docker host chosen per monitor from Beacon's list: an Engine on TCP, with TLS and a client certificate whose files stay on the probes. A socket path is the probe's own setting, not one of the list's ([Docker containers](../reference/monitors.md#docker)) |
| A group of monitors | Yes | Its monitors listed under it in the list of monitors, folded until opened; its row has its own heartbeat bar and counts its monitors up and down ([Types](../reference/monitors.md#types)) |
| PostgreSQL, MySQL and MariaDB, Redis | Yes | In their own protocols, with an optional query and expected value ([Types](../reference/monitors.md#types)) |
| MongoDB | Yes | Asks `hello` and can require the primary; signs in with SCRAM, runs a command of your own and checks its reply with a JSON query ([Types](../reference/monitors.md#types)) |
| SMTP | Yes | Greeting, `EHLO` and optional `STARTTLS`; sends no mail ([Types](../reference/monitors.md#types)) |
| MQTT | Yes | The connection, or a message on a topic checked with a keyword or a JSON query ([Types](../reference/monitors.md#types)) |
| gRPC | Partial | Calls the standard health service only, where Uptime Kuma calls any method and looks for a keyword ([Types](../reference/monitors.md#types)) |
| A warning before a certificate expires | Yes | `cert_expiry_days` ([When a monitor is down](../guide/monitoring.md#evaluation)) |
| Microsoft SQL Server | Yes | Signs in with SQL Server authentication, encrypted as the server asks, and runs a query with an optional expected value; for a named instance, give its port ([SQL Server](../reference/monitors.md#more-services)) |
| Kafka producer | Partial | Asks the brokers for the topic's metadata and can write a record to it, over TLS; signs in with SASL/PLAIN, SCRAM-SHA-256 or SCRAM-SHA-512, but not with AWS IAM ([Kafka](../reference/monitors.md#more-services)) |
| RabbitMQ | Yes | The management API's health checks, on each node in turn ([RabbitMQ](../reference/monitors.md#more-services)) |
| RADIUS | Yes | An Access-Request with PAP, the NAS identifier and the station ids ([RADIUS](../reference/monitors.md#more-services)) |
| SNMP | Yes | Gets one OID with v1, v2c or v3 (authentication with MD5, SHA-1 or SHA-2, privacy with DES or AES-128), with a condition on its value ([SNMP](../reference/monitors.md#more-services)) |
| Game servers (Steam, GameDig) | Partial | Five query protocols, with the players online: Minecraft (Java and Bedrock editions), the Source engine's A2S_INFO, id Tech 3's `getstatus` (Quake III, Call of Duty 1 to 4, Urban Terror, Wolfenstein: Enemy Territory) and FiveM and RedM; GameDig knows hundreds of games and their own protocols ([Game servers](../reference/monitors.md#more-services)) |
| A real browser (Chromium) | Yes | A Chromium given to each probe location, on its host or a browser service elsewhere, driven over the DevTools protocol: the status, a keyword in the rendered text and the load time, with a screenshot of what the browser saw kept as evidence on the monitor's page, in the alert's evidence and in `get_monitor` ([Pages in a real browser](../reference/monitors.md#browser)) |
| Tailscale ping | Yes | From each location whose host is in the tailnet, through its own Tailscale (`tailscaled`'s local API, or the `tailscale` command), with the latency and whether the path was direct or relayed through DERP ([Tailscale ping](../reference/monitors.md#tailscale)) |

Beacon also checks container registries, Git repositories and when a domain's registration expires ([Watch things that expire](../guide/heartbeats.md#watch-things-that-expire)).

### Check options

| What Uptime Kuma has | Beacon | Notes |
| --- | --- | --- |
| Checks from the server it runs on, with nothing else to install | Yes | Beacon's own probe location: on for a new install, off in the reference deployment; probe locations elsewhere add places to check from ([Beacon's own location](../self-hosting/probes.md#beacons-own-location)) |
| Interval, retries, retry interval and timeout | Yes | [Types](../reference/monitors.md#types) |
| Reminders while a monitor stays down | Yes | `resend_interval` ([When a monitor is down](../guide/monitoring.md#evaluation)) |
| Upside-down mode | Yes | A group refuses it: set it on the monitors in the group ([When a monitor is down](../guide/monitoring.md#evaluation)) |
| Method, headers, body, accepted status codes, redirects, ignoring TLS errors | Yes | [Types](../reference/monitors.md#types) |
| Basic authentication and a bearer token | Yes | The secret is a file on each probe, never in the monitor ([Types](../reference/monitors.md#types)) |
| Tags with values and colours, a description, a parent group | Yes | [Types](../reference/monitors.md#types) |
| IPv4 or IPv6 only | Yes | `ip_version`, **IP version** in the console's form ([Types](../reference/monitors.md#types)) |
| NTLM, OAuth 2 client credentials, a client certificate (mTLS) | Yes | NTLMv2 with a domain and workstation, OAuth 2 client credentials, and a client certificate with a CA and server name of its own. Secrets and keys are files on each probe ([Advanced HTTP options](../reference/monitors.md#http-options)) |
| An HTTP or SOCKS proxy | Yes | HTTP, HTTPS and SOCKS 5, with a user and password; set on each monitor rather than chosen from a shared list ([Advanced HTTP options](../reference/monitors.md#http-options)) |

### Notifications

| What Uptime Kuma has | Beacon | Notes |
| --- | --- | --- |
| Many notification services | Partial | 58: a signed webhook; Slack, Discord, Telegram, Microsoft Teams, Google Chat, Mattermost, Rocket.Chat, Zulip, Webex, Flock, Stackfield and Bitrix24; email by SMTP, Mailgun, SendGrid, Resend and Brevo; Feishu (and Lark), DingTalk, WeCom, KOOK, ServerChan, PushPlus and PushDeer; Pushover, Pushbullet, Pushsafer, Bark, ntfy, Gotify, gorush, Techulus Push, Apprise API and Home Assistant; Matrix, Signal, Threema, LINE, OneBot (QQ), Whapi.Cloud and WAHA (WhatsApp); PagerDuty, Opsgenie, Splunk On-Call, Grafana OnCall, GoAlert, PagerTree, SIGNL4, Squadcast, Alerta and Keep, which close on recovery the incident the firing opened; and SMS through Twilio, seven.io, 46elks, Octopush, SMSC and SMSEagle. Uptime Kuma has about 90 ([Notification channels](../guide/monitoring.md#channels)) |
| A **Send a test** button | Yes | With the form as it stands, before it is saved ([Notification channels](../guide/monitoring.md#channels)) |
| Default channels, and adding a channel to every monitor | Yes | [Notification channels](../guide/monitoring.md#channels) |
| Message templates of your own | Yes | A title and a body per channel, with placeholders or Go templates, previewed in the channel's form; a small, safe set of functions rather than LiquidJS ([Message templates](../reference/channels.md#message-templates)) |

### Status pages

| What Uptime Kuma has | Beacon | Notes |
| --- | --- | --- |
| Several public pages | Yes | Each with 90 days of history and each component's last 30 minutes, as Uptime Kuma's latest beats, JSON and an Atom feed ([Define your own page](../guide/status-pages.md#define-your-own-page)) |
| A page on a domain of its own | Yes | [A host of its own](../guide/status-pages.md#a-host-of-its-own) |
| Monitors under group headings | Yes | [Manage components](../guide/status-pages.md#manage-components) |
| A logo, a description and a footer | Yes | The logo is an `https` address, not an upload ([Define your own page](../guide/status-pages.md#define-your-own-page)) |
| A pinned announcement, and incidents | Yes | Incidents come from the alerts, with notes marked `public:` as their updates ([Incident updates](../guide/status-pages.md#incidents-and-updates)) |
| Certificate expiry beside each monitor | Yes | `show_cert_expiry` ([Define your own page](../guide/status-pages.md#define-your-own-page)) |
| Maintenance on the page | Yes | [Maintenance](../guide/status-pages.md#maintenance) |
| Custom CSS | Yes | For one page and its incidents; it may restyle anything but load nothing, so no fonts or images from elsewhere ([In the browser](../guide/status-pages.md#in-the-browser)) |
| The page refreshing itself in the browser | Yes | Every 5 minutes, or `refresh_seconds`, without a reload ([In the browser](../guide/status-pages.md#in-the-browser)) |
| Analytics, and hiding the page from search engines | Yes | Plausible, Umami, Matomo or Google Analytics, the page's security policy letting in that service alone; `noindex` hides it from search engines ([In the browser](../guide/status-pages.md#in-the-browser)) |

### Maintenance {#maintenance-and-badges}

| What Uptime Kuma has | Beacon | Notes |
| --- | --- | --- |
| Manual maintenance, and a single window | Yes | [Maintenance](../guide/monitoring.md#maintenance) |
| Recurring on weekdays, on days of the month, or by cron, in a time zone | Yes | [Maintenance](../guide/monitoring.md#maintenance) |
| Recurring every so many days | Yes | `interval`, 1 to 365 days, from a time of day in a time zone ([Maintenance](../guide/monitoring.md#maintenance)) |

### Badges

| What Uptime Kuma has | Beacon | Notes |
| --- | --- | --- |
| Badges for status, uptime, response time and certificate expiry | Yes | Uptime over 24 hours, 7 or 30 days, a year or any window up to a year; the latest or the average response time; certificate and domain days ([Badges](../guide/monitoring.md#badges)) |
| A badge's style, label and colours set in its address | Yes | shields.io's four styles, `label`, `labelColor` and `color` ([Badges](../guide/monitoring.md#badges)) |

### The console

| What Uptime Kuma has | Beacon | Notes |
| --- | --- | --- |
| The list of monitors with heartbeat bars and 24-hour uptime | Yes | [Monitoring](../guide/console.md#monitors-and-status-pages) |
| Search, and filters by state and tag | Yes | And by type; down and degraded first, paused last, as Uptime Kuma sorts ([Monitoring](../guide/console.md#monitors-and-status-pages)) |
| Pausing, resuming and deleting several monitors at once | Yes | [Monitoring](../guide/console.md#monitors-and-status-pages) |
| Cloning a monitor | Yes | A paused copy ([Add a monitor](../guide/monitoring.md#add-an-http-monitor)) |
| A response-time chart, and uptime over 24 hours, 30 days and a year | Yes | Response times by location ([Monitoring](../guide/console.md#monitors-and-status-pages)) |
| The monitor's events | Yes | Changes of state, with their reasons ([Monitoring](../guide/console.md#monitors-and-status-pages)) |
| A dark theme | Yes | Light, dark or the system's ([The console](../guide/console.md)) |
| Many languages | Partial | English and Chinese |
| Use on a phone | Yes | [The pages](../guide/console.md#the-pages) |

### Administration {#sign-in-api-and-data}

| What Uptime Kuma has | Beacon | Notes |
| --- | --- | --- |
| A sign-in with two-factor codes | Yes | Several people with roles, where Uptime Kuma has one user ([Two-factor sign-in](../guide/people.md#two-factor-sign-in)) |
| API keys | Yes | Tokens with scopes and an expiry, for the whole REST API and MCP ([Scopes](../reference/api.md#scopes)) |
| Prometheus metrics | Yes | Each monitor's state, response time, uptime and expiries on `/metrics`, and each location's results in VictoriaMetrics, queried with PromQL ([Metrics](../reference/metrics.md)) |
| Leaving the sign-in to a reverse proxy, or turning it off | By design not | People sign in only with Beacon's own accounts ([Invite your team](../guide/people.md)) |
| SQLite, or a database server | Yes | SQLite, or [PostgreSQL](../self-hosting/postgres.md) rather than MariaDB |
| Choosing how long history is kept | Partial | Set on VictoriaMetrics (400 days in the reference deployment), not in the console ([Backup and restore](../self-hosting/backup.md)) |
| Clearing a monitor's statistics | Yes | Uptime, latest checks and events kept by Beacon; the probes' results in VictoriaMetrics stay ([Add a monitor](../guide/monitoring.md#add-an-http-monitor)) |
| Exporting and importing monitors | Yes | YAML files, with a dry run ([Configuration files](../guide/monitoring.md#files-import-and-export)) |

## Self-healing: Nightingale and BlueKing {#self-healing}

| What they have | Beacon | Notes |
| --- | --- | --- |
| A script that runs on the machine the alert names, or on machines chosen for it (Nightingale) | Yes | A saved job, on the alert's machine or on its own ([Run a job when an alert fires](../guide/on-call.md#run-a-job)) |
| The alert as JSON on the script's standard input (Nightingale) | Yes | [Run a job when an alert fires](../guide/on-call.md#run-a-job) |
| The rights of whoever saved the script last, checked at each run (Nightingale) | Yes | Of whoever saved the rule ([Run a job when an alert fires](../guide/on-call.md#run-a-job)) |
| An HTTP callback, tried again when it fails (BlueKing) | Yes | Signed, and tried four times more ([When a callback is called](../guide/on-call.md#when-a-hook-is-called)) |
| Acting by hand from the alert (BlueKing) | Yes | **Run job** on the alert's page ([Run a job by hand](../guide/on-call.md#run-by-hand)) |
| What was done listed on the alert, with its result (BlueKing) | Yes | And in the execution history, with the output ([See what ran](../guide/on-call.md#healing-runs)) |
| Acting when an alert recovers (BlueKing) | Partial | A webhook or a GitHub workflow; a job runs only when an alert fires ([When a callback is called](../guide/on-call.md#when-a-hook-is-called)) |
| Skipping, waiting or summing up while an earlier run goes on, or beyond a number of runs (BlueKing) | Partial | Skipped while the run before goes on, and beyond three an hour on one machine; neither can be changed ([Run a job when an alert fires](../guide/on-call.md#run-a-job)) |
| Flows of several steps, and tickets (BlueKing, with its own SOPS and ITSM) | No | |
| An approval before the action, when alerts come in numbers (BlueKing) | By design not | No approvals ([Goals](goals.md#design-goals), goal 6) |

## The bastion: JumpServer

Beacon's bastion reaches machines over SSH, network devices over Telnet, Kubernetes clusters and five kinds of database. It signs in to machines with certificates valid for five minutes, so it keeps no machine passwords; the logins of Telnet devices and databases and the clusters' credentials are kept sealed and never shown. JumpServer's other protocols and its tickets are the largest differences. Beacon has no approval workflow ([Goals](goals.md#not-doing)), command filters, session locks, clipboard controls or watermarks, and an access rule says who may use what, not action by action.

### Machines

| What JumpServer has | Beacon | Notes |
| --- | --- | --- |
| A tree of nested groups | Yes | [Access rules](../guide/machines.md#access-rules) |
| Labels | Yes | [Access rules](../guide/machines.md#access-rules) |
| Several accounts on one machine | Yes | [Access rules](../guide/machines.md#access-rules) |
| A connectivity test | Yes | One machine from its page, or many chosen in the table at once; and every machine checked by Beacon every five minutes by default, its last outcome and time shown in a **Last check** column with a filter, which also narrows to the machines where any account failed. Accounts can be checked one by one, with each account's last outcome and its changes over 30 days ([Check machine SSH](../guide/machines.md#check-machine-ssh)) |
| Acting on many assets at once | Yes | The machines chosen in the table put in a group or taken out, given or relieved of a label or an account, their note set or cleared, removed, or each opened in a terminal tab; one call for them all, each machine checked and recorded as its own change ([Access rules](../guide/machines.md#access-rules)) |
| Machines in networks the bastion cannot reach | Yes | A gateway: one machine Beacon reaches relays SSH to the others in its network, as `ssh -J` does, with Beacon's own certificate for the hop and access to the target alone; one hop only ([Machines behind a gateway](../guide/machines.md#machines-behind-a-gateway)). Or each machine connects out with `ssh -R` ([Machines behind NAT](../guide/machines.md#machines-behind-nat)) |
| Importing machines from a file | Yes | A CSV file, every row checked before any is added; in the console, with `beacon machine import` and through REST ([Import machines from a file](../guide/machines.md#import-machines)) |
| Organisations, each with its own machines and people | No | One team per Beacon |
| Favourite machines | Yes | A star, and **Favourites** first in the machine tree ([The pages](../guide/console.md#the-pages)) |

### Accounts

| What JumpServer has | Beacon | Notes |
| --- | --- | --- |
| Passwords and keys kept for each machine account, pushed and rotated | By design not | Machines trust Beacon's certificate authority and each connection gets a certificate valid for five minutes, so there is nothing to keep or rotate ([Goals](goals.md#design-goals), goal 7) |
| Discovering the accounts on a machine | Yes | **Discover accounts** on a machine's page signs in as its default account and lists the users that exist there (`getent passwd`, macOS's directory or `/etc/passwd`); those chosen are added as its accounts. System users, under the `UID_MIN` of `/etc/login.defs`, are left out by default. Reading and adding are both on record, and no secret is gathered. Also through REST and `list_machines` ([Discover accounts](../guide/machines.md#discover-accounts)) |
| Creating the account on the machine | Yes | **Run setup** signs in once with a root or sudo login, checks the pinned host key and runs the lines; or a person runs them ([Add a machine](../guide/machines.md#add-a-machine)) |
| An account kept once, with its password or key, for many machines | By design not | Beacon keeps no password or key for a machine's account, which leaves a name and a note: **Accounts** on **Machines** gives both to every machine chosen ([Access rules](../guide/machines.md#access-rules)) |
| An account named at connection time, or one with the person's own name | No | Only the accounts listed for the machine |

### Authorisation

| What JumpServer has | Beacon | Notes |
| --- | --- | --- |
| Rules from people and groups to machines by name, group or label, with accounts and a validity | Yes | Agents and tokens are subjects too; a rule lets its subjects use what it selects, in every way Beacon offers ([Access rules](../reference/permissions.md#access-rules)) |
| Actions on a rule: connect, upload, download, delete, share | By design not | Beacon records every command and session and blocks none; access rules decide who may use what ([Goals](goals.md#design-goals), goal 6) |
| Groups of people | Yes | [Groups](../guide/console.md#groups) |
| Who reaches a machine | Yes | `beacon machine who`, and the machine's page; the other way round, what a person, an agent or a token reaches, on **Access rules** and with `beacon access reach` ([Access rules](../guide/machines.md#access-rules)) |
| Allowing copy and paste or not | By design not | Beacon records every command and session and blocks none; access rules decide who may use what ([Goals](goals.md#design-goals), goal 6) |
| Sign-in limited by address or time of day | By design not | Beacon records every command and session and blocks none; access rules decide who may use what ([Goals](goals.md#design-goals), goal 6) |

### Connecting

| What JumpServer has | Beacon | Notes |
| --- | --- | --- |
| A web terminal | Yes | [The pages](../guide/console.md#the-pages) |
| SSH to the bastion, with a menu of machines | Yes | Sign in with your own name to get the menu ([Access rules](../guide/machines.md#access-rules)) |
| SFTP, scp and rsync through the bastion | Yes | [Let the agent connect](../guide/machines.md#let-the-agent-connect) |
| Port forwarding | Yes | `ssh -L` ([Reach a database](../guide/machines.md#databases)) |
| Your own SSH client | Yes | With a key registered in Beacon, or a connection token: a password made in the console for one machine as one account, which `ssh`, `sftp`, `scp`, `rsync` and any SSH client sign in with, once or up to 100 times, for up to 24 hours; what it opened closes when it ends or is revoked ([Connect as yourself](../guide/machines.md#connect-as-yourself), [Connect with a token](../guide/machines.md#connect-with-a-token)) |

### Web terminal {#web-terminal-and-files}

| What JumpServer has | Beacon | Notes |
| --- | --- | --- |
| Tabs, with the machines in a tree beside them | Yes | [The pages](../guide/console.md#the-pages) |
| A file manager: upload, download, rename, delete, new folder | Yes | Over SFTP, each operation a file transfer record. Several files uploaded at once, text files edited with their diff kept, a directory downloaded as `.tar.gz` or deleted whole, permissions changed, files moved. A visit is one session ([The pages](../guide/console.md#the-pages)) |
| Font size and terminal theme | Yes | The font size, eight fonts (where installed) and five themes, kept on the person's account ([The pages](../guide/console.md#the-pages)) |
| Sharing a live session, so that someone else can type in it | Yes | With a person, or as a link anyone signed in may use, to watch or to watch and type, for up to 24 hours; the session's own person removes joiners or ends the share. A share never gives anyone more than their own access, and the recording names who typed what ([Sessions](../guide/machines.md#sessions)) |
| Typing into several sessions at once | Yes | **Broadcast input**; each session checked and recorded as its own ([The pages](../guide/console.md#the-pages)) |
| Split screen | Yes | **Side by side**: two sessions at once ([The pages](../guide/console.md#the-pages)) |
| Copy on select, paste with a right click, keyboard shortcuts and full screen | Yes | Copying on select and a right click's paste are a choice kept on the person's account; Alt+Shift+arrows and digits switch tabs; a tab duplicated or renamed; the terminal and its tabs fill the screen ([The pages](../guide/console.md#the-pages)) |
| A watermark | By design not | Beacon records every command and session and blocks none; access rules decide who may use what ([Goals](goals.md#design-goals), goal 6) |

### Sessions

| What JumpServer has | Beacon | Notes |
| --- | --- | --- |
| Live sessions, watched and ended with a reason | Yes | [Sessions](../guide/machines.md#sessions) |
| Replaying and downloading recordings | Yes | asciicast v3, at 0.5× to 8×, its commands found by their words and played from ([Session replay](../guide/console.md#the-sessions-page-and-its-replay)) |
| Recordings in S3-compatible storage | Yes | `ssh.recordings: s3` ([The SSH channel](../reference/config.md#the-ssh-channel)) |
| Choosing how long sessions are kept | Yes | `ssh.keep`, 180 days by default ([The SSH channel](../reference/config.md#the-ssh-channel)) |
| Locking one session and letting it go on later | By design not | Beacon records every command and session and blocks none; access rules decide who may use what ([Goals](goals.md#design-goals), goal 6) |

### Records {#commands-and-files}

| What JumpServer has | Beacon | Notes |
| --- | --- | --- |
| Command records with exit status and risk, searched across sessions | Partial | Exact for `ssh host command`, the tools and jobs. Every statement or command on a database Beacon keeps the login of is a record too, with its rows, documents or reply type, or its error, and its duration, and so are the SQL statements sent in the clear through a forward to a machine's PostgreSQL or MySQL port. No risk levels: Beacon flags no command. In a shell, exit statuses need bash 4.4 or later; lines entered inside a program the shell runs (`sudo -i`, a nested `ssh`) are records of their own, without one. Each record opens with its output, as Beacon has it ([Sessions](../guide/machines.md#sessions)) |
| Command filters that refuse, warn or allow | By design not | Beacon records every command and session and blocks none; access rules decide who may use what ([Goals](goals.md#design-goals), goal 6) |
| File transfer records | Yes | SFTP operations, `scp` and `rsync` copies and the file tools; files moved by other commands are in the recording only ([Sessions](../guide/machines.md#sessions)). A file written keeps its SHA-256 before and after and, for text, a diff ([What a file became](../guide/reconstruct.md#files)) |
| Commands held for someone's approval | By design not | No approval workflow ([Goals](goals.md#not-doing)) |

### Jobs

| What JumpServer has | Beacon | Notes |
| --- | --- | --- |
| A command on many machines at once | Yes | Ten at a time, each machine a recorded session; in the background with `run_command` ([Sessions](../guide/machines.md#sessions)) |
| Ansible playbooks | Partial | Run your own `ansible` and `ansible-playbook` through the SSH channel, with an inventory from Beacon of the machines you reach, grouped by machine groups and labels (`GET /api/v1/machines?format=ansible`, or `list_machines`). Every task is a recorded session, with records of its commands and copied files, tied to the run that `BEACON_RUN` names. Beacon keeps no playbooks and starts no runs from the console ([Run Ansible through Beacon](../guide/machines.md#ansible)) |
| Scheduled and periodic jobs | Yes | Cron in a time zone, or every so many minutes; each run in the execution history, as its maker ([Saved jobs](../guide/machines.md#scheduled-jobs)) |
| A file sent to many machines | Yes | Over SFTP, each machine checked against the access rules and recorded ([Send a file to many machines](../guide/machines.md#send-a-file)) |

### Administration {#logs-sign-in-and-approvals}

| What JumpServer has | Beacon | Notes |
| --- | --- | --- |
| The sign-in log, accepted and refused | Yes | Console, OAuth and SSH ([Sign-ins](../guide/people.md#sessions-and-the-sign-in-log)) |
| The log of who changed what | Yes | Hash-chained ([Who the audit log names](../guide/people.md#who-the-audit-log-names)) |
| People's sign-in sessions, listed and ended | Yes | [Sign-ins](../guide/people.md#sessions-and-the-sign-in-log) |
| Logs exported to a file | Yes | **Export CSV** on sessions, command records, file transfers, sign-ins and the audit log: what the filters select, up to 10,000 rows, guarded against spreadsheet formulas; `format=csv` on the same endpoints for scripts ([CSV exports](../reference/api.md#csv-exports)). The timeline of a window or an agent run exports as one bundle: recordings, transcripts, command outputs, diffs and the audit entries with the chain to a signed checkpoint, each file with its SHA-256 ([Export a bundle](../guide/reconstruct.md#export)) |
| Two-factor codes (TOTP), which an administrator can require | Yes | Codes sent by email count too ([Two-factor sign-in](../guide/people.md#two-factor-sign-in), [Email codes](../guide/people.md#email-codes)) |
| Passkeys | Yes | A passkey alone signs in, or a passkey or security key is the second step; a browser can be remembered for 30 days ([Passkeys](../guide/people.md#passkeys)) |
| SMS and RADIUS | No | |
| LDAP, Active Directory, OIDC, SAML, CAS, and sign-in with Feishu, DingTalk or WeCom | By design not | People sign in only with Beacon's own accounts ([Invite your team](../guide/people.md)) |
| Tickets: asking for access, confirming a sign-in | By design not | No approval workflow ([Goals](goals.md#not-doing)) |

### Other protocols

| What JumpServer has | Beacon | Notes |
| --- | --- | --- |
| SSH and SFTP | Yes | [Manage machines](../guide/machines.md) |
| Databases | Partial | PostgreSQL, MySQL (MariaDB too), SQL Server, MongoDB and Redis, whose logins Beacon keeps sealed, so nobody needs the password. Run statements on the console's **Databases** page, use your own client (`ssh -L` to the database's name, then `psql`, `mysql`, `sqlcmd`, `mongosh` or `redis-cli`), or use `run_command`. Beacon signs in, over TLS when the server requires it, from its own host or through a machine, and records each connection as a session to replay, watch and end, and each statement or command with its rows, documents or reply type, or its error, and duration, the result kept for those it ran; never the password, a statement's bound parameters, or the values a Redis command writes. Access rules select databases and their accounts. No Oracle, ClickHouse or other engines' protocols; MongoDB and Redis as one server, without replica sets, sharding or Redis Cluster ([Databases](../guide/databases.md)) |
| RDP and VNC | By design not | No remote desktop ([Goals](goals.md#not-doing)) |
| Kubernetes | Yes | Beacon keeps each cluster's credential, and nobody who uses it holds it. In the console: objects kind by kind, their YAML to edit, delete, scale or restart, a pod's logs followed and downloaded, a web terminal in a pod, and a pod's files listed, downloaded and uploaded (not in a container without a shell). Or with `kubectl`, as agents do too. Every request audited with its metadata and a write's body (Secrets' values redacted); exec and attach recorded as sessions to replay, watch live and end; port-forwards recorded. Access rules select clusters; within a cluster its own RBAC decides, with optional impersonation. The port of a `kubectl port-forward` is not recorded ([Kubernetes clusters](../guide/kubernetes.md#console)) |
| Telnet | Yes | The browser terminal, `ssh`, `run_command` and jobs, at an address or through a gateway, for agents too. Beacon signs in with the device's login it keeps for the account, which nobody reads back and no record holds; without one, a person signs in at the device's prompt. Recorded, replayed, watched, shared and ended as SSH sessions are, each line entered a command record. A device reports no exit status, and has no files ([Telnet devices](../guide/machines.md#telnet-devices)) |
| Web applications | No | |

## The vault: Vaultwarden and Bitwarden

It differs from Bitwarden on purpose in two ways ([Security](../guide/vault.md#security)): Beacon's server can decrypt the items, so that an agent can use a secret without seeing it, and Beacon has no vault policies. The largest gap is the desktop, phone and command-line apps.

### Items

| What Bitwarden has | Beacon | Notes |
| --- | --- | --- |
| Logins with a username, a password, a TOTP secret and addresses | Yes | [What it holds](../guide/vault.md#items) |
| Matching a login's addresses to a page | Yes | Bitwarden's six match types, base domains by the Public Suffix List, and equivalent domains: Bitwarden's well-known groups, which each person may exclude, and groups of their own ([How addresses match](../guide/vault.md#matching)) |
| Secure notes, cards, identities and SSH keys | Yes | And API credentials, which Bitwarden lacks ([What it holds](../guide/vault.md#items)) |
| Custom fields | Yes | Text, hidden, checkbox and linked, which the browser extension fills ([What it holds](../guide/vault.md#items)) |
| Password history | Yes | The last five ([What it holds](../guide/vault.md#items)) |
| Asking for the password again on an item | Yes | **Ask for my password each time** ([What it holds](../guide/vault.md#items)) |
| Cloning an item | Yes | Everything you may see, secrets under a reveal's rules; never attachments ([Clone an item](../guide/vault.md#clone)) |
| Passkeys kept in a login | Yes | ES256 passkeys made and used through the browser extension; the private key stays in Beacon, which signs, and leaves it only in a password-protected export ([Passkeys](../guide/vault.md#passkeys)) |

### Organising

| What Bitwarden has | Beacon | Notes |
| --- | --- | --- |
| Folders | Yes | Each person's own, nested by name as in Bitwarden (`Work/Clients`) ([Organise items](../guide/vault.md#organise)) |
| Favourites | Yes | Each person's own, shared items included ([What it holds](../guide/vault.md#items)) |
| A trash, emptied after 30 days, with restore | Yes | [Organise items](../guide/vault.md#organise) |
| An archive, out of the list, search and filling | Yes | Each person's own, as favourites are, shared items included ([Organise items](../guide/vault.md#organise)) |
| Search | Yes | By name, username, address and the other summaries; not in notes ([In the console](../guide/vault.md#in-the-console)) |
| Sorting the list by its columns | Yes | Name, where it lives and when it was last edited, remembered by the browser ([In the console](../guide/vault.md#in-the-console)) |
| Acting on several items at once | Yes | Moving them to a folder, assigning them to collections or taking them out, the archive, the trash, restoring and deleting for good, each item checked as on its own ([Organise items](../guide/vault.md#organise)) |

### Sharing

| What Bitwarden has | Beacon | Notes |
| --- | --- | --- |
| Collections | Yes | [Share items](../guide/vault.md#sharing) |
| Nested collections | Yes | By name, as in Bitwarden (`Ops/Databases` under `Ops`), each keeping its own members and permissions ([Share items](../guide/vault.md#sharing)) |
| Groups | Yes | [Share items](../guide/vault.md#sharing) |
| Collection permissions | Yes | View without passwords, view, edit and manage ([Share items](../guide/vault.md#sharing)) |
| Roles: owner, admin, manager, user, custom | Partial | Beacon's owners and the vault's admins (people or groups an owner names) manage every collection, and `manage` on a collection is much like a manager; no custom roles ([Share items](../guide/vault.md#sharing)) |
| Policies, master password requirements among them | By design not | Beacon keeps credentials and records their use; it does not police how people use them ([Security](../guide/vault.md#security)) |
| Event logs | Yes | Every reveal, copy, use, export, grant and change, in the audit log and the item's history ([Security](../guide/vault.md#security)) |
| An administrator recovering someone's account | Yes | An owner makes a password reset link; the vault stays readable, since the server holds its key ([Passwords](../guide/people.md#passwords)) |
| Several organisations | No | One team per Beacon |

### Generator {#generator-and-totp}

| What Bitwarden has | Beacon | Notes |
| --- | --- | --- |
| Passwords and passphrases | Yes | [Generator](../guide/vault.md#generator) |
| TOTP codes counting down, with SHA-1, SHA-256 or SHA-512 and `otpauth://` addresses | Yes | [Generator](../guide/vault.md#generator) |
| Usernames: a random word, a plus-addressed or a catch-all email | Yes | [Generator](../guide/vault.md#generator) |
| Email aliases from forwarding services (SimpleLogin, addy.io and others) | Partial | SimpleLogin, addy.io, Firefox Relay, Fastmail and Forward Email; not DuckDuckGo, which publishes no API, nor self-hosted servers ([Generator](../guide/vault.md#generator)) |
| The history of generated passwords | Yes | The last 20 values copied or used, kept in the browser tab only ([Generator](../guide/vault.md#generator)) |
| Reading a TOTP secret from a QR code | Yes | A picture pasted, dropped or chosen in the item form, or the page in the browser extension, read in the browser ([Generator](../guide/vault.md#generator)) |

### Send {#send-emergency-access-and-attachments}

| What Bitwarden has | Beacon | Notes |
| --- | --- | --- |
| Text Sends, encrypted in the browser, with a password, a view limit, expiry and deletion dates, the sender hidden, the text hidden until shown, and a private note | Yes | [Send](../guide/vault.md#send) |
| File Sends | Yes | Encrypted in the browser like text, at most 100 MiB unless an owner allows more ([Send](../guide/vault.md#send)) |
| Editing a Send, and copying its link again | Partial | Its settings change without its content; its link is copied again only in the browser that made it, which keeps the key wrapped under a key of its own, as Beacon holds no key of the person's that its server cannot read ([Send](../guide/vault.md#send)) |

### Emergency access

| What Bitwarden has | Beacon | Notes |
| --- | --- | --- |
| Emergency access with a wait time, approved or rejected | Yes | The grantor is told in the alert chat, above their vault and by email ([Emergency access](../guide/vault.md#emergency-access)) |
| Emergency takeover | Partial | Moves the grantor's personal items to the contact; does not hand over the account itself ([Emergency access](../guide/vault.md#emergency-access)) |

### Attachments

| What Bitwarden has | Beacon | Notes |
| --- | --- | --- |
| Attachments, with size limits | Yes | Encrypted on the server ([Attachments](../guide/vault.md#attachments)) |

### Import and export

| What Bitwarden has | Beacon | Notes |
| --- | --- | --- |
| Import from other password managers | Yes | Thirty-nine formats, each read as Bitwarden reads it: Bitwarden JSON (and its zip with attachments) and CSV; 1Password 1PUX (each vault a collection when imported into one), 1PIF and CSV; Dashlane's whole CSV export; Proton Pass JSON and CSV; LastPass, Passbolt, NordPass, Keeper, RoboForm, Zoho Vault, mSecure, Avira, True Key, Myki, Buttercup, Padlock, Codebook, LogMeOnce, Delinea Secret Server and Netwrix Password Secure CSV; Enpass, Psono, Password Boss and Passman JSON; KeePass 2 and 1.x, SafeInCloud, Sticky Password, Password Depot and Password Safe XML; KeePassXC and KeePassX CSV; Kaspersky's text export; and the CSV of Chrome, Edge, Firefox, Safari and Apple Passwords. Bitwarden also reads KeePass's `.kdbx` itself, Keeper's JSON and Enpass's CSV, whose other exports Beacon reads, and the files of a dozen small or closed managers ([Import and export](../guide/vault.md#import-export)) |
| Export | Yes | Bitwarden's JSON, plain or password-protected, and its CSV ([Import and export](../guide/vault.md#import-export)) |
| Exporting an organisation's items | Yes | Every collection at once, by an owner, or one collection ([Import and export](../guide/vault.md#import-export)) |

### Reports

| What Bitwarden has | Beacon | Notes |
| --- | --- | --- |
| Exposed passwords, through Have I Been Pwned | Yes | When an owner switches it on ([Reports](../guide/vault.md#reports)) |
| Reused and weak passwords, and unsecured websites | Yes | And passwords not changed for a year ([Reports](../guide/vault.md#reports)) |
| Sites where two-step login is not switched on | Yes | From 2fa.directory's list, switched on by an owner ([Reports](../guide/vault.md#reports)) |
| A data breach report for an email address | Yes | Have I Been Pwned, with an owner's API key; lists the logins to change first ([Reports](../guide/vault.md#reports)) |

### Two-factor sign-in

| What Bitwarden has | Beacon | Notes |
| --- | --- | --- |
| Authenticator app codes, with recovery codes | Yes | [Two-factor sign-in](../guide/people.md#two-factor-sign-in) |
| Security keys (WebAuthn), YubiKey among them over FIDO2 | Yes | Passkeys too, which also sign in alone; attestation is not verified ([Passkeys](../guide/people.md#passkeys)) |
| Email codes | Yes | Six digits to a confirmed address, valid for ten minutes, while a mail server is set ([Email codes](../guide/people.md#email-codes)) |
| YubiKey OTP and Duo | No | |
| Remembering a device | Yes | For 30 days, the password still asked; listed and forgotten on **Personal settings › My account** ([Remember this device](../guide/people.md#remember-this-device)) |

### Apps {#apps-and-filling}

| What Bitwarden has | Beacon | Notes |
| --- | --- | --- |
| A web vault | Yes | [In the console](../guide/vault.md#in-the-console) |
| A browser extension | Partial | Chrome, Edge and Firefox, zipped with each release; not in the browsers' stores, and none for Safari ([Install](../guide/vault.md#browser-install)) |
| Listing, copying and filling the page's logins, with a shortcut and an icon in login fields | Yes | [Use](../guide/vault.md#browser-use) |
| Offering to save a new login, or to update a changed password | Yes | A bar in the page, once switched on; a changed password is told at sign-in within 15 minutes of entering your Beacon password ([Use](../guide/vault.md#browser-use)) |
| Filling when a page loads | Yes | Off at first, with Bitwarden's warning; only an `https` page's one login, saved for its very host ([Use](../guide/vault.md#browser-use)) |
| Locking the vault after a time, with a PIN or biometrics | No | The vault is open while a person is signed in to the console; the extension's secrets need a sign-in or the password within the last 15 minutes, and an item that asks for the password needs it every time |
| A command line | Partial | On the host only: import and export of collections, and the purge ([Command line](../guide/vault.md#cli)) |
| Desktop apps | No | |
| Phone apps, filling in other apps | No | |
| The vault offline | No | |

### Administration {#administration-and-encryption}

| What Bitwarden has | Beacon | Notes |
| --- | --- | --- |
| Managing people: invitations, disabling, signing out, resetting two-factor | Yes | [Invite your team](../guide/people.md#invite-people) |
| Invitations and notices by email | Yes | Through an owner's mail server: invitations and reset links sent to an address, and notices of new sign-ins, password and two-factor changes, keys and emergency access, only to a confirmed address ([Email](../guide/people.md#email)) |
| End-to-end encryption: the server never sees a key | By design not | Beacon's server decrypts items, so that it can send an API credential for an agent that may not see it ([Security](../guide/vault.md#security)). Send is the exception |

## What only Beacon does

- **Several locations.** A monitor is down when at least two locations fail it and they are at least half of those reporting, or when the only location reporting fails it, so one location's bad network raises no alert. Every failed check keeps its reason, such as `dns`, `connect`, `tls`, `timeout`, `http_status` or `keyword` ([When a monitor is down](../guide/monitoring.md#evaluation), [Reasons of failure](../reference/monitors.md#reasons)).
- **Acting from the chat.** The recipients acknowledge and silence an alert on its message in Feishu, Telegram or Slack, without a public address, and each press is audited ([Act on alerts from the chat](../guide/monitoring.md#chat-actions)).
- **One timeline.** An alert, each location's result, the changes just before it, the sessions and commands on its machines, and the notes of people and agents, in time order, in one `get_alert` call ([The evidence](../guide/on-call.md#the-evidence)).
- **Authorising agents.** People can authorise agents to take over their work. An agent never does more than its person's role allows, reaches machines through the bastion as people do, without a machine key, and is named `person / agent` in the records ([Agents](../guide/people.md#agents), [Manage machines](../guide/machines.md)).
- **Secrets used without being seen.** An agent with a `use` grant sends its request through Beacon, which puts the API credential in and takes it out of the answer ([Authorise an agent to use items](../guide/vault.md#agents)).

## Known gaps

**Monitoring (Uptime Kuma)**

- Partial: JSON queries (a path, not JSONata); gRPC (health service only); Kafka (no AWS IAM sign-in); game servers (five protocols: Minecraft Java and Bedrock, Source, id Tech 3, FiveM); notification services (58 against about 90); languages (English and Chinese); how long history is kept (set on VictoriaMetrics).

**Self-healing (Nightingale and BlueKing)**

- Partial: acting on recovery (a webhook or a workflow, not a job); what happens while an earlier run goes on (skipped, never waited for; the limits are fixed).
- No: flows of several steps and tickets.

**The bastion (JumpServer)**

- Partial: command records (exit statuses need bash 4.4, and no risk levels); databases (PostgreSQL, MySQL, SQL Server, MongoDB and Redis, each as one server; no Oracle or ClickHouse); Ansible (your own `ansible-playbook` through the channel; no playbooks kept or run from the console).
- No: organisations; accounts named at connection time; SMS and RADIUS; web applications.

**The vault (Vaultwarden and Bitwarden)**

- Partial: roles (no custom roles); forwarded email aliases (no DuckDuckGo, no self-hosted servers); emergency takeover (items, not the account); copying a Send's link again (only in the browser that made it); the browser extension (no stores, no Safari); the command line (on the host only).
- No: several organisations; YubiKey OTP and Duo; locking the vault after a time; desktop and phone apps; the vault offline.

## How to check

| Part | Code | Tests |
| --- | --- | --- |
| Monitors and their verdict | `internal/monitor`, `internal/monitors`, `internal/probe` | `TestQuorumOfLocations`, `TestDownAfterRetriesUpOnFirstSuccess`, `TestUpsideDownPauseMaintenance`, `TestClearStats` |
| Docker hosts | `internal/catalog` (`docker.go`), `internal/monitor` (`docker.go`), `internal/probe` (`docker.go`) | `TestDockerHost` (a fake Engine over TCP with TLS and client certificates), `TestDockerHosts` |
| Tailscale pings | `internal/probe` (`tailscale.go`), `internal/monitor` (`tailscale.go`) | `TestTailscale` (a fake `tailscaled` local API on a Unix socket), `TestTailscaleCommand` (a fake `tailscale` command), `TestTailscaleMonitor`, `TestTailscalePathInBeats` |
| Game servers | `internal/probe` (`game.go`, `game_more.go`) | `TestGameMinecraft`, `TestGameSource`, `TestGameBedrock`, `TestGameQuake3`, `TestGameFiveM` (fake servers over TCP, UDP and HTTP) |
| Pages in a real browser | `internal/probe` (`browser.go`, `cdp.go`), `internal/wsconn` (`client.go`), `internal/gateway` (`screenshots.go`), `internal/bridge` (`screenshots.go`) | `TestBrowserChecks`, `TestBrowserWithChromium` (with a Chromium on the machine), `TestScreenshots`, `TestScreenshotEvidence`, `TestMonitorScreenshotTool` |
| Notification channels | `internal/channels`, `internal/telegram`, `internal/slack`, `internal/bridge` (`chat_actions.go`) | `TestChannelsDeliverAndRetry`, `TestTemplatesUsedForFiringAndRecovery`, `TestTelegramPressAcknowledgesForThePersonOnCall`, `TestTelegramWebhookIsReportedNotRemoved`, `TestSlackPressOverSocketMode`, `TestOnlyTheLeaderReceivesPresses`, `TestChatActionAcknowledgesForThePersonOnCall` |
| Self-healing | `internal/bridge` (`healing.go`, `agents.go`), `internal/sshgate` (`alertjobs.go`), `internal/config` (`agents.go`) | `TestRuleRunsAJobOnce`, `TestRuleOnTheAlertsMachines`, `TestRunsThatDoNotRun`, `TestRunsAcrossARestart`, `TestRunAJobByHand`, `TestAlertJobs`, `TestJobRules`, `TestSelfHealing` |
| Email, invitations and notices | `internal/mail`, `internal/api` | `TestQueueRetriesAndKeepsNoSecret`, `TestNoticesGoOnlyToConfirmedAddresses`, `TestInvitationByEmail`, `TestAddressesConfirmedBeforeNotices`, `TestSignInNotices` |
| Sign-in: email codes | `internal/api`, `internal/store` | `TestEmailCodeSignIn`, `TestEmailCodeRefusals`, `TestEmailCodesWithoutAMailer`, `TestEmailCodes` |
| Status pages and badges | `internal/status`, `internal/web` | `TestIncidentsFromAlerts`, `TestStatusJSONFeedBadges`, `TestStatusPageLook`, `TestBadgeLooks` |
| The bastion | `internal/sshgate`, `internal/store` (access rules, their one-time moves, schedules) | `TestAccessRules`, `TestAccountsAndUse`, `TestCriticalByLabel`, `TestRuleActionsBecomeUse`, `TestRuleConditionsDropped`, `TestCriticalGrantsBecomeRules`, `TestCommandRulesDropped`, `TestCommandRecords`, `TestCommandSessionsHaveRecords`, `TestLineRecords`, `TestTerminateAndWatch`, `TestShareSession`, `TestJobs`, `TestScheduledJobs`, `TestSendFile`, `TestImportMachines`, `TestGatewayAddAndReach`, `TestGatewayHops`, `TestTelnetSession`, `TestTelnetRefused`, `TestTelnetKeptLogin`, `TestTelnetRun`, `TestTelnetAgentSSH`, `TestTelnetJob`, `TestConnectToken`, `TestConnectTokenEnds`, `TestAnsibleInventory`, `TestAnsibleLikeConnection`, `TestExitStatusBeforeTheEnd`, `TestFileManagerVisitIsOneSession`, `TestFileManagerTree`, `TestScheduledConnectivity`, `TestChangeMachines`, `TestChangeMachinesAccountsAndNote`, `TestParseUsers`, `TestMachineUsers`, `TestConnectivityByAccount`, `TestConnectivityHistoryBounds`, `TestSessionCommandsNameRecords` |
| Kubernetes clusters | `internal/kube`, `internal/store` (clusters, their rules and records), `internal/api` (the console's way to the proxy) | `TestProxyAuthentication`, `TestProxyHeaders`, `TestRequestRecord`, `TestWriteBodies`, `TestWatchAndPause`, `TestExecRecorded`, `TestRecheckAndTerminate`, `TestConsoleDoor`, `TestConsoleExec`, `TestClusterProxyRoute`, `TestPodFiles`, `TestPodFilesErrors`, `TestPodFilesRoute`, `TestKubeconfig`, `TestImportKubeconfig`, `TestClusterRules` |
| Databases | `internal/sshgate` (`databases.go`, `dbproxy.go`, `dbrun.go`, `dbsession.go`, `dbsqlserver.go`, `dbmongo.go`, `dbredis.go`), `internal/sqlwire`, `internal/tds`, `internal/bson`, `internal/mongowire`, `internal/resp`, `internal/store` (databases, their logins and rules) | `TestDatabaseForwardPostgres`, `TestDatabaseForwardMySQL`, `TestDatabaseForwardSQLServer`, `TestDatabaseForwardMongo`, `TestDatabaseForwardRedis`, `TestDatabaseForwardRefusals`, `TestRunSQL`, `TestRunCommandEngines`, `TestCheckDatabaseEngines`, `TestDatabaseCancel`, `TestDatabases`, `TestDatabaseEngines`, `TestDatabaseRules`, `TestDatabaseRoutes`, `TestTimelineOfADatabase`, `TestDatabasesOverTheSocket` |
| The vault | `internal/vault`, `contrib/browser-extension` | `TestCollectionPermissions`, `TestMigrateEditExceptSecrets`, `TestPreferences`, `TestAgentGrants`, `TestSends`, `TestEmergencyAccessLifecycle`, `TestImportExportRoundTrip`, `TestMoreImportFormats`, `TestCSVImportFormats`, `TestXMLImportFormats`, `TestJSONAndTextImportFormats`, `TestTeamImportFormats`, `TestImportBitwardenZip`, `TestImportOnePasswordVaultsAsCollections`, `TestExportTheOrganisation`, `TestLinkedFields`, `TestForwardedEmailAliases`, `TestReports`, `TestPasskeysKept`, `TestPasskeysImportExport` |
| The timeline | `internal/bridge` | `TestTimeline` |
| The console | `frontend/src/areas`: monitoring, access, vault and platform | No unit tests of its own; `internal/web` tests what serves it |

`go test ./...` runs them all. If a row here is wrong, [open an issue](https://github.com/openlinkos/beacon/issues).
