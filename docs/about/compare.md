# How Beacon compares

Beacon holds each of its three parts to one open-source product: monitoring to [Uptime Kuma](https://github.com/louislam/uptime-kuma), the bastion to [JumpServer](https://github.com/jumpserver/jumpserver), and the vault to [Vaultwarden](https://github.com/dani-garcia/vaultwarden) with Bitwarden's clients ([Goals](goals.md#product-goals-three-pillars)). This page lists what people use day to day in each of them, and says how far Beacon has it.

It describes Beacon `v0.3.0-rc.63`, and the three as their open-source releases stood in December 2026: Uptime Kuma 2, JumpServer 4 (the community edition), and Vaultwarden with Bitwarden's web vault, browser extensions and apps. A feature is marked **Yes** only where Beacon's code does it, not where a plan says it will. Each row links to the guide that describes it, so you can try it, and [How to check](#how-to-check) says where the code and its tests are.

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
| JumpServer | 43 | 3 | 4 | 11 |
| Vaultwarden and Bitwarden | 48 | 6 | 5 | 2 |

Beacon is closest to the three where they meet what agents need: checks of HTTP and common services, SSH, a record of every session, and shared logins. It falls short at the edges of each: the less common monitor types and notification services, the protocols beyond SSH, Telnet, the Kubernetes API and five databases' (PostgreSQL, MySQL, SQL Server, MongoDB, Redis), and the apps around a password manager (desktop, phone, command line). [Known gaps](#known-gaps) lists every shortfall.

## Monitoring and alerts: Uptime Kuma

### Monitor types

| What Uptime Kuma has | Beacon | Notes |
| --- | --- | --- |
| HTTP(s), with accepted status codes | Yes | [Monitor types](../guide/monitoring.md#types) |
| A keyword in the answer, or its absence | Yes | Also as a regular expression ([Monitor types](../guide/monitoring.md#types)) |
| A JSON query with a comparison | Partial | A dotted path compared with `==`, `!=`, `<`, `<=`, `>`, `>=` or `contains`; no JSONata expressions ([Monitor types](../guide/monitoring.md#types)) |
| TCP port | Yes | With TLS, and lines to send and expect ([Monitor types](../guide/monitoring.md#types)) |
| Ping | Yes | [Monitor types](../guide/monitoring.md#types) |
| DNS records, with a chosen resolver | Yes | A, AAAA, CNAME, MX, NS, TXT, SRV, PTR, CAA and SOA ([Monitor types](../guide/monitoring.md#types)) |
| Push: a job reports in | Yes | [Push monitors](../guide/heartbeats.md#make-a-push-monitor) |
| Docker container | Yes | The Engine on each probe location's own host, or a Docker host chosen per monitor from Beacon's list: an Engine on TCP, with TLS and a client certificate whose files stay on the probes. A socket path is the probe's own setting, not one of the list's ([Docker containers](../guide/monitoring.md#docker)) |
| A group of monitors | Yes | Its monitors listed under it in the list of monitors, folded until opened; its row has its own heartbeat bar and counts its monitors up and down ([Monitor types](../guide/monitoring.md#types)) |
| PostgreSQL, MySQL and MariaDB, Redis | Yes | In their own protocols, with an optional query and expected value ([Monitor types](../guide/monitoring.md#types)) |
| MongoDB | Yes | Asks `hello` and can require the primary; signs in with SCRAM, runs a command of your own and checks its reply with a JSON query ([Monitor types](../guide/monitoring.md#types)) |
| SMTP | Yes | Greeting, `EHLO` and optional `STARTTLS`; sends no mail ([Monitor types](../guide/monitoring.md#types)) |
| MQTT | Yes | The connection, or a message on a topic checked with a keyword or a JSON query ([Monitor types](../guide/monitoring.md#types)) |
| gRPC | Partial | Calls the standard health service only, where Uptime Kuma calls any method and looks for a keyword ([Monitor types](../guide/monitoring.md#types)) |
| A warning before a certificate expires | Yes | `cert_expiry_days` ([When a monitor is down](../guide/monitoring.md#evaluation)) |
| Microsoft SQL Server | Yes | Signs in with SQL Server authentication, encrypted as the server asks, and runs a query with an optional expected value; for a named instance, give its port ([SQL Server](../guide/monitoring.md#more-services)) |
| Kafka producer | Partial | Asks the brokers for the topic's metadata and can write a record to it, over TLS; signs in with SASL/PLAIN, SCRAM-SHA-256 or SCRAM-SHA-512, but not with AWS IAM ([Kafka](../guide/monitoring.md#more-services)) |
| RabbitMQ | Yes | The management API's health checks, on each node in turn ([RabbitMQ](../guide/monitoring.md#more-services)) |
| RADIUS | Yes | An Access-Request with PAP, the NAS identifier and the station ids ([RADIUS](../guide/monitoring.md#more-services)) |
| SNMP | Yes | Gets one OID with v1, v2c or v3 (authentication with MD5, SHA-1 or SHA-2, privacy with DES or AES-128), with a condition on its value ([SNMP](../guide/monitoring.md#more-services)) |
| Game servers (Steam, GameDig) | Partial | Five query protocols, with the players online: Minecraft (Java and Bedrock editions), the Source engine's A2S_INFO, id Tech 3's `getstatus` (Quake III, Call of Duty 1 to 4, Urban Terror, Wolfenstein: Enemy Territory) and FiveM and RedM; GameDig knows hundreds of games and their own protocols ([Game servers](../guide/monitoring.md#more-services)) |
| A real browser (Chromium) | Yes | A Chromium given to each probe location, on its host or a browser service elsewhere, driven over the DevTools protocol: the status, a keyword in the rendered text and the load time, with a screenshot of what the browser saw kept as evidence on the monitor's page, in the alert's evidence and in `get_monitor` ([Pages in a real browser](../guide/monitoring.md#browser)) |
| Tailscale ping | Yes | From each location whose host is in the tailnet, through its own Tailscale (`tailscaled`'s local API, or the `tailscale` command), with the latency and whether the path was direct or relayed through DERP ([Tailscale ping](../guide/monitoring.md#tailscale)) |

Beacon also checks container registries, Git repositories and when a domain's registration expires ([Watch things that expire](../guide/heartbeats.md#watch-things-that-expire)).

### Check options

| What Uptime Kuma has | Beacon | Notes |
| --- | --- | --- |
| Checks from the server it runs on, with nothing else to install | Yes | Beacon's own probe location, on for a new install; probe locations elsewhere add places to check from ([Beacon's own location](../self-hosting/probes.md#beacons-own-location)) |
| Interval, retries, retry interval and timeout | Yes | [Monitor types](../guide/monitoring.md#types) |
| Reminders while a monitor stays down | Yes | `resend_interval` ([When a monitor is down](../guide/monitoring.md#evaluation)) |
| Upside-down mode | Yes | A group refuses it: set it on the monitors in the group ([When a monitor is down](../guide/monitoring.md#evaluation)) |
| Method, headers, body, accepted status codes, redirects, ignoring TLS errors | Yes | [Monitor types](../guide/monitoring.md#types) |
| Basic authentication and a bearer token | Yes | The secret is a file on each probe, never in the monitor ([Monitor types](../guide/monitoring.md#types)) |
| Tags with values and colours, a description, a parent group | Yes | [Monitor types](../guide/monitoring.md#types) |
| IPv4 or IPv6 only | Yes | `ip_version`, **IP version** in the console's form ([Monitor types](../guide/monitoring.md#types)) |
| NTLM, OAuth 2 client credentials, a client certificate (mTLS) | Yes | NTLMv2 with a domain and workstation, OAuth 2 client credentials, and a client certificate with a CA and server name of its own. Secrets and keys are files on each probe ([Proxies, client certificates, OAuth 2 and NTLM](../guide/monitoring.md#http-options)) |
| An HTTP or SOCKS proxy | Yes | HTTP, HTTPS and SOCKS 5, with a user and password; set on each monitor rather than chosen from a shared list ([Proxies, client certificates, OAuth 2 and NTLM](../guide/monitoring.md#http-options)) |

### Notifications

| What Uptime Kuma has | Beacon | Notes |
| --- | --- | --- |
| Many notification services | Partial | 58: a signed webhook; Slack, Discord, Telegram, Microsoft Teams, Google Chat, Mattermost, Rocket.Chat, Zulip, Webex, Flock, Stackfield and Bitrix24; email by SMTP, Mailgun, SendGrid, Resend and Brevo; Feishu (and Lark), DingTalk, WeCom, KOOK, ServerChan, PushPlus and PushDeer; Pushover, Pushbullet, Pushsafer, Bark, ntfy, Gotify, gorush, Techulus Push, Apprise API and Home Assistant; Matrix, Signal, Threema, LINE, OneBot (QQ), Whapi.Cloud and WAHA (WhatsApp); PagerDuty, Opsgenie, Splunk On-Call, Grafana OnCall, GoAlert, PagerTree, SIGNL4, Squadcast, Alerta and Keep, which close on recovery the incident the firing opened; and SMS through Twilio, seven.io, 46elks, Octopush, SMSC and SMSEagle. Uptime Kuma has about 90 ([Notification channels](../guide/monitoring.md#channels)) |
| A **Test** button | Yes | With the form as it stands, before it is saved ([Notification channels](../guide/monitoring.md#channels)) |
| Default channels, and adding a channel to every monitor | Yes | [Notification channels](../guide/monitoring.md#channels) |
| Message templates of your own | Yes | A title and a body per channel, with placeholders or Go templates, previewed in the channel's form; a small, safe set of functions rather than LiquidJS ([Message templates](../guide/monitoring.md#message-templates)) |

### Status pages

| What Uptime Kuma has | Beacon | Notes |
| --- | --- | --- |
| Several public pages | Yes | Each with 90 days of history and each component's last 30 minutes, as Uptime Kuma's latest beats, JSON and an Atom feed ([Define your own page](../guide/status-pages.md#define-your-own-page)) |
| A page on a domain of its own | Yes | [A host of its own](../guide/status-pages.md#a-host-of-its-own) |
| Monitors under group headings | Yes | [Manage components](../guide/status-pages.md#manage-components) |
| A logo, a description and a footer | Yes | The logo is an `https` address, not an upload ([Define your own page](../guide/status-pages.md#define-your-own-page)) |
| A pinned announcement, and incidents | Yes | Incidents come from the alerts, with notes marked `public:` as their updates ([Incidents and updates](../guide/status-pages.md#incidents-and-updates)) |
| Certificate expiry beside each monitor | Yes | `show_cert_expiry` ([Define your own page](../guide/status-pages.md#define-your-own-page)) |
| Maintenance on the page | Yes | [Maintenance](../guide/status-pages.md#maintenance) |
| Custom CSS | Yes | For one page and its incidents; it may restyle anything but load nothing, so no fonts or images from elsewhere ([In the browser](../guide/status-pages.md#in-the-browser)) |
| The page refreshing itself in the browser | Yes | Every 5 minutes, or `refresh_seconds`, without a reload ([In the browser](../guide/status-pages.md#in-the-browser)) |
| Analytics, and hiding the page from search engines | Yes | Plausible, Umami, Matomo or Google Analytics, the page's security policy letting in that service alone; `noindex` hides it from search engines ([In the browser](../guide/status-pages.md#in-the-browser)) |

### Maintenance and badges

| What Uptime Kuma has | Beacon | Notes |
| --- | --- | --- |
| Manual maintenance, and a single window | Yes | [Maintenance](../guide/monitoring.md#maintenance) |
| Recurring on weekdays, on days of the month, or by cron, in a time zone | Yes | [Maintenance](../guide/monitoring.md#maintenance) |
| Recurring every so many days | Yes | `interval`, 1 to 365 days, from a time of day in a time zone ([Maintenance](../guide/monitoring.md#maintenance)) |
| Badges for status, uptime, response time and certificate expiry | Yes | Uptime over 24 hours, 7 or 30 days, a year or any window up to a year; the latest or the average response time; certificate and domain days ([Badges](../guide/monitoring.md#badges)) |
| A badge's style, label and colours set in its address | Yes | shields.io's four styles, `label`, `labelColor` and `color` ([Badges](../guide/monitoring.md#badges)) |

### The console

| What Uptime Kuma has | Beacon | Notes |
| --- | --- | --- |
| The list of monitors with heartbeat bars and 24-hour uptime | Yes | [Monitors and status pages](../guide/console.md#monitors-and-status-pages) |
| Search, and filters by state and tag | Yes | And by type; down and degraded first, paused last, as Uptime Kuma sorts ([Monitors and status pages](../guide/console.md#monitors-and-status-pages)) |
| Pausing, resuming and deleting several monitors at once | Yes | [Monitors and status pages](../guide/console.md#monitors-and-status-pages) |
| Cloning a monitor | Yes | A paused copy ([Add a monitor](../guide/monitoring.md#add-an-http-monitor)) |
| A response-time chart, and uptime over 24 hours, 30 days and a year | Yes | Response times by location ([Monitors and status pages](../guide/console.md#monitors-and-status-pages)) |
| The monitor's events | Yes | Changes of state, with their reasons ([Monitors and status pages](../guide/console.md#monitors-and-status-pages)) |
| A dark theme | Yes | Light, dark or the system's ([The operations console](../guide/console.md)) |
| Many languages | Partial | English and Chinese |
| Use on a phone | Yes | [The pages](../guide/console.md#the-pages) |

### Sign-in, API and data

| What Uptime Kuma has | Beacon | Notes |
| --- | --- | --- |
| A sign-in with two-factor codes | Yes | Several people with roles, where Uptime Kuma has one user ([Two-factor sign-in](../guide/people.md#two-factor-sign-in)) |
| API keys | Yes | Tokens with scopes and an expiry, for the whole REST API and MCP ([Scopes](../reference/api.md#scopes)) |
| Prometheus metrics | Yes | Each monitor's state, response time, uptime and expiries on `/metrics`, and each location's results in VictoriaMetrics, queried with PromQL ([Metrics and alert rules](../reference/metrics.md)) |
| Leaving the sign-in to a reverse proxy, or turning it off | By design not | People sign in only with Beacon's own accounts ([Invite your team](../guide/people.md)) |
| SQLite, or a database server | Yes | SQLite, or [PostgreSQL](../self-hosting/postgres.md) rather than MariaDB |
| Choosing how long history is kept | Partial | Set on VictoriaMetrics (400 days in the reference deployment), not in the console ([Backup and restore](../self-hosting/backup.md)) |
| Clearing a monitor's statistics | Yes | Uptime, latest checks and events kept by Beacon; the probes' results in VictoriaMetrics stay ([Add a monitor](../guide/monitoring.md#add-an-http-monitor)) |
| Exporting and importing monitors | Yes | YAML files, with a dry run ([Files, import and export](../guide/monitoring.md#files-import-and-export)) |

## The bastion: JumpServer

Beacon's bastion is for SSH, with Telnet for network devices. It reaches machines with certificates valid for five minutes, so it keeps no machine passwords; a Telnet device's own login it keeps sealed and signs in with, never showing it. It has no approval workflow ([Goals](goals.md#not-doing)), and it records what people and agents do rather than blocking it: no command filters, session locks, clipboard controls or watermarks, and an access rule says who may use what, not action by action. JumpServer's other protocols and its tickets are the largest differences.

### Machines

| What JumpServer has | Beacon | Notes |
| --- | --- | --- |
| A tree of nested groups | Yes | [Accounts, groups and access rules](../guide/machines.md#access-rules) |
| Labels | Yes | [Accounts, groups and access rules](../guide/machines.md#access-rules) |
| Several accounts on one machine | Yes | [Accounts, groups and access rules](../guide/machines.md#access-rules) |
| A connectivity test | Yes | One machine from its page, or many chosen in the table at once, each outcome in a sentence; and every machine checked by Beacon every five minutes or so, its last outcome and time kept and shown in a **Connectivity** column with a filter, as JumpServer's asset list has it, which also narrows to the machines where any account failed. Account by account, as JumpServer's accounts have it: one account or each checked from the machine's page, Beacon's own checks as each account when set to, each account's last outcome and its history of changes over 30 days ([Check machine SSH](../guide/machines.md#check-machine-ssh)) |
| Acting on many assets at once | Yes | The machines chosen in the table put in a group or taken out, given or relieved of a label or an account, their note set or cleared, removed, or each opened in a terminal tab; one call for them all, each machine checked and recorded as its own change ([Accounts, groups and access rules](../guide/machines.md#access-rules)) |
| Machines in networks the bastion cannot reach | Yes | A gateway: one machine Beacon reaches relays SSH to the others in its network, as `ssh -J` does, with Beacon's own certificate for the hop and access to the target alone; one hop, no chains ([Machines behind a gateway](../guide/machines.md#machines-behind-a-gateway)). Or each machine connects out with `ssh -R` ([Machines behind NAT](../guide/machines.md#machines-behind-nat)) |
| Importing machines from a file | Yes | A CSV file, every row checked before any is added; in the console, with `beacon machine import` and through REST ([Import machines from a file](../guide/machines.md#import-machines)) |
| Organisations, each with its own machines and people | No | One team per Beacon |
| Favourite machines | Yes | A star, and **Favourites** first in the machine tree and the terminal's ([The pages](../guide/console.md#the-pages)) |

### Accounts

| What JumpServer has | Beacon | Notes |
| --- | --- | --- |
| Passwords and keys kept for each machine account, pushed and rotated | By design not | Machines trust Beacon's certificate authority and each connection gets a certificate valid for five minutes, so there is nothing to keep or rotate ([Goals](goals.md#design-goals), goal 7) |
| Discovering the accounts on a machine | Yes | **Discover accounts** on a machine's page lists the users that exist there, read as its default account in a session on record like any command (`getent passwd`, or macOS's directory, or `/etc/passwd`); the system's own, under the machine's `UID_MIN` from `/etc/login.defs`, left out until asked for, those that are accounts already marked; those chosen added as its accounts in one recorded change. No secret is gathered: Beacon signs in with its certificates, and the machine's own sshd decides. Also through REST and `list_machines` ([Discover accounts](../guide/machines.md#discover-accounts)) |
| Creating the account on the machine | Yes | **Set it up for me** signs in once with a root or sudo login, checks the pinned host key and runs the lines; or a person runs them ([Add a machine](../guide/machines.md#add-a-machine)) |
| Account templates | Yes | A machine account (its name and a note) described once and added to the machines chosen, a group's or a label's at once, each machine checked and recorded as its own change; it lists the machines with its account, and removing it leaves their accounts. No secret in it: machines trust Beacon's certificate authority ([Account templates](../guide/machines.md#account-templates)) |
| An account named at connection time, or one with the person's own name | No | Only the accounts listed for the machine |

### Authorisation

| What JumpServer has | Beacon | Notes |
| --- | --- | --- |
| Rules from people and groups to machines by name, group or label, with accounts and a validity | Yes | Agents and tokens are subjects too; a rule lets its subjects use what it selects, in every way Beacon offers ([Access rules](../reference/permissions.md#access-rules)) |
| Actions on a rule: connect, upload, download, delete, share | By design not | Beacon records every command and session rather than blocking them; reach is decided by who may use what ([Goals](goals.md#design-goals), goal 6) |
| Groups of people | Yes | [Groups](../guide/console.md#groups) |
| Who reaches a machine | Yes | `beacon machine who`, and the machine's page; the other way round, what a person, an agent or a token reaches, on **Access rules** and with `beacon access reach` ([Accounts, groups and access rules](../guide/machines.md#access-rules)) |
| Allowing copy and paste or not | By design not | Beacon records every command and session rather than blocking them; reach is decided by who may use what ([Goals](goals.md#design-goals), goal 6) |
| Sign-in limited by address or time of day | By design not | Beacon records every command and session rather than blocking them; reach is decided by who may use what ([Goals](goals.md#design-goals), goal 6) |

### Connecting

| What JumpServer has | Beacon | Notes |
| --- | --- | --- |
| A web terminal | Yes | [The pages](../guide/console.md#the-pages) |
| SSH to the bastion, with a menu of machines | Yes | Sign in with your own name to get the menu ([Accounts, groups and access rules](../guide/machines.md#access-rules)) |
| SFTP, scp and rsync through the bastion | Yes | [Let the agent connect](../guide/machines.md#let-the-agent-connect) |
| Port forwarding | Yes | `ssh -L` ([Reach a database](../guide/machines.md#databases)) |
| Your own SSH client | Yes | With a key registered in Beacon, or a connection token: a password made in the console for one machine as one account, which `ssh`, `sftp`, `scp`, `rsync` and any SSH client sign in with, once or up to 100 times, for up to 24 hours; what it opened closes when it ends or is revoked ([Connect as yourself](../guide/machines.md#connect-as-yourself), [Connect with a token](../guide/machines.md#connect-with-a-token)) |

### Web terminal and files

| What JumpServer has | Beacon | Notes |
| --- | --- | --- |
| Tabs, with the machines in a tree beside them | Yes | [The pages](../guide/console.md#the-pages) |
| A file manager: upload, download, rename, delete, new folder | Yes | Over SFTP, each operation a file transfer record; several files uploaded at once, chosen or dropped, each with its progress; a text file edited in place, its diff kept; a directory downloaded as one `.tar.gz` and deleted with all it holds, after saying how much; permissions changed; files moved between directories. A visit is one session, as in JumpServer ([The pages](../guide/console.md#the-pages)) |
| Font size and terminal theme | Yes | The font size, the font (the console's monospace or seven others, where installed) and six themes (following the console, dark, light, solarized dark and light, high contrast), kept on the person's account for every tab and browser ([The pages](../guide/console.md#the-pages)) |
| Sharing a live session, so that someone else can type in it | Yes | With a person, or as a link anyone signed in may use, to watch or to watch and type, for up to 24 hours; joiners see who else is in it, and the session's own person removes them or ends the share. A share never gives anyone more than their own access, and the recording names who typed what ([Sessions, commands and transfers](../guide/machines.md#sessions)) |
| Typing into several sessions at once | Yes | **Type in all tabs**, under a banner; each session checked and recorded as its own ([The pages](../guide/console.md#the-pages)) |
| Split screen | Yes | **Side by side**: two sessions at once ([The pages](../guide/console.md#the-pages)) |
| Copy on select, paste with a right click, keyboard shortcuts and full screen | Yes | Copying on select and a right click's paste are a choice kept on the person's account; Alt+Shift+arrows and digits switch tabs; a tab duplicated or renamed; the terminal and its tabs fill the screen ([The pages](../guide/console.md#the-pages)) |
| A watermark | By design not | Beacon records every command and session rather than blocking them; reach is decided by who may use what ([Goals](goals.md#design-goals), goal 6) |

### Sessions

| What JumpServer has | Beacon | Notes |
| --- | --- | --- |
| Live sessions, watched and ended with a reason | Yes | [Sessions, commands and transfers](../guide/machines.md#sessions) |
| Replaying and downloading recordings | Yes | asciicast v3, at 0.5× to 8×, its commands found by their words and played from ([The session's page and its replay](../guide/console.md#the-sessions-page-and-its-replay)) |
| Recordings in S3-compatible storage | Yes | `ssh.recordings: s3` ([The SSH channel](../reference/config.md#the-ssh-channel)) |
| Choosing how long sessions are kept | Yes | `ssh.keep`, 180 days by default ([The SSH channel](../reference/config.md#the-ssh-channel)) |
| Locking one session and letting it go on later | By design not | Beacon records every command and session rather than blocking them; reach is decided by who may use what ([Goals](goals.md#design-goals), goal 6) |

### Commands and files

| What JumpServer has | Beacon | Notes |
| --- | --- | --- |
| Command records with exit status and risk, searched across sessions | Partial | Exact for `ssh host command`, the tools and jobs. Every statement or command on a database Beacon keeps the login of is a record too, with its rows, documents or reply type, or its error, and its duration, and so are the SQL statements sent in the clear through a forward to a machine's PostgreSQL or MySQL port. No risk levels: Beacon flags no command. In a shell, exit statuses need bash 4.4 or later, and lines typed inside a program the shell runs (`sudo -i`, a nested `ssh`) are in the recording only. Each record opens with its output, as Beacon has it ([Sessions, commands and transfers](../guide/machines.md#sessions)) |
| Command filters that refuse, warn or allow | By design not | Beacon records every command and session rather than blocking them; reach is decided by who may use what ([Goals](goals.md#design-goals), goal 6) |
| File transfer records | Yes | SFTP operations, `scp` and `rsync` copies and the file tools; files moved by other commands are in the recording only ([Sessions, commands and transfers](../guide/machines.md#sessions)). A file written keeps its SHA-256 before and after and, for text, a diff ([What a file became](../guide/reconstruct.md#files)) |
| Commands held for someone's approval | By design not | No approval workflow ([Goals](goals.md#not-doing)) |

### Jobs

| What JumpServer has | Beacon | Notes |
| --- | --- | --- |
| A command on many machines at once | Yes | Ten at a time, each machine a recorded session; in the background with `run_command` ([Sessions, commands and transfers](../guide/machines.md#sessions)) |
| Ansible playbooks | Partial | People and agents run their own `ansible` and `ansible-playbook` through the SSH channel, with an inventory from Beacon of the machines they reach, grouped by machine groups and labels (`GET /api/v1/machines?format=ansible`, or `list_machines`). Every task is a recorded session, each command a record and each file copied a transfer, tied to the run that `BEACON_RUN` names. Beacon keeps and runs no playbooks itself: no playbook library, and no runs started from the console ([Run Ansible through Beacon](../guide/machines.md#ansible)) |
| Scheduled and periodic jobs | Yes | Cron in a time zone, or every so many minutes; each run a job, as its maker ([Scheduled jobs](../guide/machines.md#scheduled-jobs)) |
| A file sent to many machines | Yes | Over SFTP, each machine checked against the access rules and recorded ([Send a file to many machines](../guide/machines.md#send-a-file)) |

### Logs, sign-in and approvals

| What JumpServer has | Beacon | Notes |
| --- | --- | --- |
| The sign-in log, accepted and refused | Yes | Console, OAuth and SSH ([Sessions and the sign-in log](../guide/people.md#sessions-and-the-sign-in-log)) |
| The log of who changed what | Yes | Hash-chained ([Who the audit log names](../guide/people.md#who-the-audit-log-names)) |
| People's sign-in sessions, listed and ended | Yes | [Sessions and the sign-in log](../guide/people.md#sessions-and-the-sign-in-log) |
| Logs exported to a file | Yes | **Export CSV** on sessions, command records, file transfers, sign-ins and the audit log: what the filters select, up to 10,000 rows, guarded against spreadsheet formulas; `format=csv` on the same endpoints for scripts ([CSV exports](../reference/api.md#csv-exports)). The timeline of a window or an agent run exports as one bundle: recordings, transcripts, command outputs, diffs and the audit entries with the chain to a signed checkpoint, each file with its SHA-256 ([Export a bundle](../guide/reconstruct.md#export)) |
| Two-factor codes (TOTP), which an administrator can require | Yes | Codes sent by email count too ([Two-factor sign-in](../guide/people.md#two-factor-sign-in), [Email codes](../guide/people.md#email-codes)) |
| Passkeys | Yes | A passkey alone signs in, as both factors, or a passkey or security key is the second step; a browser can be remembered for 30 days ([Passkeys and security keys](../guide/people.md#passkeys)) |
| SMS and RADIUS | No | |
| LDAP, Active Directory, OIDC, SAML, CAS, and sign-in with Feishu, DingTalk or WeCom | By design not | People sign in only with Beacon's own accounts ([Invite your team](../guide/people.md)) |
| Tickets: asking for access, confirming a sign-in | By design not | No approval workflow ([Goals](goals.md#not-doing)) |

### Other protocols

| What JumpServer has | Beacon | Notes |
| --- | --- | --- |
| SSH and SFTP | Yes | [Give agents a machine](../guide/machines.md) |
| Databases | Partial | PostgreSQL, MySQL (MariaDB too), SQL Server, MongoDB and Redis, whose logins Beacon keeps sealed: people and agents use them with their own client through the SSH channel (`ssh -L` to the database's name: `psql`, `mysql`, `sqlcmd`, `mongosh`, `redis-cli`, no password asked), with `run_command`, or on the console's Run panel (**Databases**), and never hold the password. Beacon signs in, over TLS to the server when it requires it, from its own host or through a machine, and records each connection as a session to replay, watch and end, and each statement or command with its rows, documents or reply type, or its error, and duration, the result kept for those it ran; never the password, a statement's bound parameters, or the values a Redis command writes. Access rules select databases and their accounts. No Oracle, ClickHouse or other engines' protocols; MongoDB and Redis as one server, without replica sets, sharding or Redis Cluster ([Databases](../guide/databases.md)) |
| RDP and VNC | By design not | No remote desktop ([Goals](goals.md#not-doing)) |
| Kubernetes | Yes | Clusters whose credentials Beacon keeps, used with `kubectl` through Beacon by people and agents, who never hold the credential, and by people in the console: its objects kind by kind, an object's YAML to edit, delete, scale or restart, a pod's logs followed and downloaded, a web terminal in a pod, and a pod's files listed, downloaded and uploaded (by commands Beacon runs in the container, as `kubectl cp` does; not in a container without a shell). Every request, from either, audited with its metadata and a write's body (Secrets' values redacted); exec and attach recorded as sessions to replay, watch live and end; port-forwards recorded. Access rules select clusters as machines, with optional impersonation for the cluster's own RBAC; no rules within a cluster (that is its RBAC's). The port of a `kubectl port-forward` is not recorded ([Kubernetes clusters](../guide/kubernetes.md#console)) |
| Telnet | Yes | For people and agents: the browser terminal, `ssh` through the channel, `run_command` and jobs, at an address or through a gateway. Beacon signs in with the device's login it keeps for the account, which nobody reads back and no record holds, as JumpServer fills in a stored account; without one, a person signs in at the device's prompt. Recorded, replayed, watched, shared and ended as SSH sessions are, each line entered a command record. A device reports no exit status, and has no files ([Telnet devices](../guide/machines.md#telnet-devices)) |
| Web applications | No | |

## The vault: Vaultwarden and Bitwarden

Beacon's vault follows Bitwarden's model, with two deliberate differences: Beacon's server can decrypt the items, so that an agent can use a secret without seeing it, and Beacon has no policies, since it keeps credentials and records their use rather than policing it ([Security](../guide/vault.md#security)). The apps around Bitwarden are the largest gap.

### Items

| What Bitwarden has | Beacon | Notes |
| --- | --- | --- |
| Logins with a username, a password, a TOTP secret and addresses | Yes | [What it holds](../guide/vault.md#items) |
| Matching a login's addresses to a page | Yes | Bitwarden's six match types, base domains by the Public Suffix List, and equivalent domains: Bitwarden's well-known groups, which each person may exclude, and groups of their own ([How addresses match](../guide/vault.md#matching)) |
| Secure notes, cards, identities and SSH keys | Yes | And API credentials, which Bitwarden lacks ([What it holds](../guide/vault.md#items)) |
| Custom fields | Yes | Text, hidden, yes/no and linked, which the browser extension fills ([What it holds](../guide/vault.md#items)) |
| Password history | Yes | The last five ([What it holds](../guide/vault.md#items)) |
| Asking for the password again on an item | Yes | "Reprompt" ([What it holds](../guide/vault.md#items)) |
| Cloning an item | Yes | Everything you may see, secrets under a reveal's rules; never attachments ([Clone an item](../guide/vault.md#clone)) |
| Passkeys kept in a login | Yes | ES256 passkeys made and used through the browser extension in place of the browser's own authenticator; the private key stays in Beacon, which signs, and leaves it only in a password-protected export ([Passkeys](../guide/vault.md#passkeys)) |

### Organising

| What Bitwarden has | Beacon | Notes |
| --- | --- | --- |
| Folders | Yes | Each person's own, nested by name as in Bitwarden (`Work/Clients`) ([Trash, folders and favourites](../guide/vault.md#organise)) |
| Favourites | Yes | Each person's own, shared items included ([What it holds](../guide/vault.md#items)) |
| A trash, emptied after 30 days, with restore | Yes | [Trash, folders and favourites](../guide/vault.md#organise) |
| An archive, out of the list, search and filling | Yes | Each person's own, as favourites are, shared items included ([Trash, folders and favourites](../guide/vault.md#organise)) |
| Search | Yes | By name, username, address and the other summaries; not in notes ([In the console](../guide/vault.md#in-the-console)) |
| Sorting the list by its columns | Yes | Name, where it lives and when it was last edited, remembered by the browser ([In the console](../guide/vault.md#in-the-console)) |
| Acting on several items at once | Yes | Moving them to a folder, assigning them to collections or taking them out, the archive, the trash, restoring and deleting for good, each item checked as on its own ([Trash, folders and favourites](../guide/vault.md#organise)) |

### Sharing

| What Bitwarden has | Beacon | Notes |
| --- | --- | --- |
| Collections | Yes | [Personal vault and collections](../guide/vault.md#sharing) |
| Nested collections | Yes | By name, as in Bitwarden (`Ops/Databases` under `Ops`), each keeping its own members and permissions ([Personal vault and collections](../guide/vault.md#sharing)) |
| Groups | Yes | [Personal vault and collections](../guide/vault.md#sharing) |
| Collection permissions | Yes | View without passwords, view, edit and manage ([Personal vault and collections](../guide/vault.md#sharing)) |
| Roles: owner, admin, manager, user, custom | Partial | Beacon's owners and the vault's admins (people or groups an owner names) manage every collection, and `manage` on a collection is much like a manager; no custom roles ([Personal vault and collections](../guide/vault.md#sharing)) |
| Policies, master password requirements among them | By design not | Beacon keeps credentials and records their use; it does not police how people use them ([Security](../guide/vault.md#security)) |
| Event logs | Yes | Every reveal, copy, use, export, grant and change, in the audit log and the item's history ([Security](../guide/vault.md#security)) |
| An administrator recovering someone's account | Yes | An owner makes a password reset link; the vault stays readable, since the server holds its key ([Passwords](../guide/people.md#passwords)) |
| Several organisations | No | One team per Beacon |

### Generator and TOTP

| What Bitwarden has | Beacon | Notes |
| --- | --- | --- |
| Passwords and passphrases | Yes | [Generator and TOTP](../guide/vault.md#generator) |
| TOTP codes counting down, with SHA-1, SHA-256 or SHA-512 and `otpauth://` addresses | Yes | [Generator and TOTP](../guide/vault.md#generator) |
| Usernames: a random word, a plus-addressed or a catch-all email | Yes | [Generator and TOTP](../guide/vault.md#generator) |
| Email aliases from forwarding services (SimpleLogin, addy.io and others) | Partial | SimpleLogin, addy.io, Firefox Relay, Fastmail and Forward Email; not DuckDuckGo, which publishes no API, nor self-hosted servers ([Generator and TOTP](../guide/vault.md#generator)) |
| The history of generated passwords | Yes | The last 20 values copied or used, kept in the browser tab only ([Generator and TOTP](../guide/vault.md#generator)) |
| Reading a TOTP secret from a QR code | Yes | A picture pasted, dropped or chosen in the item form, or the page in the browser extension, read in the browser ([Generator and TOTP](../guide/vault.md#generator)) |

### Send, emergency access and attachments

| What Bitwarden has | Beacon | Notes |
| --- | --- | --- |
| Text Sends, encrypted in the browser, with a password, a view limit, expiry and deletion dates, the sender hidden, the text hidden until shown, and a private note | Yes | [Send](../guide/vault.md#send) |
| File Sends | Yes | Encrypted in the browser like text, at most 100 MiB unless an owner allows more ([Send](../guide/vault.md#send)) |
| Editing a Send, and copying its link again | Partial | Its settings change without its content; its link is copied again only in the browser that made it, which keeps the key wrapped under a key of its own, as Beacon holds no key of the person's that its server cannot read ([Send](../guide/vault.md#send)) |
| Emergency access with a wait time, approved or rejected | Yes | The grantor is told in the alert chat, above their vault and by email ([Emergency access](../guide/vault.md#emergency-access)) |
| Emergency takeover | Partial | Moves the grantor's personal items to the contact; does not hand over the account itself ([Emergency access](../guide/vault.md#emergency-access)) |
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
| Security keys (WebAuthn), YubiKey among them over FIDO2 | Yes | Passkeys too, which also sign in alone; attestation is not verified ([Passkeys and security keys](../guide/people.md#passkeys)) |
| Email codes | Yes | Six digits to a confirmed address, valid for ten minutes, while a mail server is set ([Email codes](../guide/people.md#email-codes)) |
| YubiKey OTP and Duo | No | |
| Remembering a device | Yes | For 30 days, the password still asked; listed and forgotten on My account ([Remember this device](../guide/people.md#remember-this-device)) |

### Apps and filling

| What Bitwarden has | Beacon | Notes |
| --- | --- | --- |
| A web vault | Yes | [In the console](../guide/vault.md#in-the-console) |
| A browser extension | Partial | Chrome, Edge and Firefox, built from the repository; not in the browsers' stores, and none for Safari ([Install](../guide/vault.md#browser-install)) |
| Listing, copying and filling the page's logins, with a shortcut and an icon in login fields | Yes | [Use](../guide/vault.md#browser-use) |
| Offering to save a new login, or to update a changed password | Yes | A bar in the page, once switched on; a changed password is told at sign-in within 15 minutes of entering your Beacon password ([Use](../guide/vault.md#browser-use)) |
| Filling when a page loads | Yes | Off at first, with Bitwarden's warning; only an `https` page's one login, saved for its very host ([Use](../guide/vault.md#browser-use)) |
| Locking the vault after a time, with a PIN or biometrics | Yes | The console locks after 1 minute to 4 hours without activity, or when the browser restarts, and unlocks with the password and code, or with a passkey that verifies you by fingerprint, face or the device's PIN; the extension's secrets need a sign-in within the last 15 minutes ([Locking](../guide/vault.md#lock)) |
| A command line | Partial | On the host only: import and export of collections, and the purge; agents use REST and MCP instead ([Command line](../guide/vault.md#cli)) |
| Desktop apps | No | |
| Phone apps, filling in other apps | No | |
| The vault offline | No | |

### Administration and encryption

| What Bitwarden has | Beacon | Notes |
| --- | --- | --- |
| Managing people: invitations, disabling, signing out, resetting two-factor | Yes | [Invite your team](../guide/people.md#invite-people) |
| Invitations and notices by email | Yes | Through an owner's mail server: invitations and reset links sent to an address, and notices of new sign-ins, password and two-factor changes, keys and emergency access, only to a confirmed address ([Email](../guide/people.md#email)) |
| End-to-end encryption: the server never sees a key | By design not | Beacon's server decrypts items, so that it can send an API credential for an agent that may not see it ([Security](../guide/vault.md#security)). Send is the exception |

## What only Beacon does

None of the three does these:

- **Agents are users.** An agent is an identity of its own that acts for one person and never does more than that person's role allows, read afresh on every request. It signs in to MCP through the browser, or holds a token with scopes and an expiry. It reaches machines through the same SSH channel as people, without a machine key, and everything it does is named `person / agent` ([Agents](../guide/people.md#agents), [Give agents a machine](../guide/machines.md)).
- **Several locations, and a reason.** A monitor is checked from the probe locations you choose. It is down when at least two locations fail it and they are at least half of those reporting, or when the only location reporting fails it, so one location's bad network among several wakes nobody. Every failed check keeps its reason: `dns`, `connect`, `tls`, `timeout`, `http_status`, `keyword` and the rest. Uptime Kuma checks from the one place it runs ([When a monitor is down](../guide/monitoring.md#evaluation), [Why a check failed](../guide/monitoring.md#reasons)).
- **Secrets used without being seen.** An agent with a `use` grant on an API credential sends its request through Beacon. Beacon puts the secret in the header and takes it out of the answer ([Agents: use without seeing](../guide/vault.md#agents)).
- **One timeline.** One call, `get_alert`, returns an alert with each location's result, the changes just before it, the agents woken, the sessions and commands on its machines, and the notes people and agents left, in time order ([The evidence](../guide/on-call.md#the-evidence)).
- **Acting from the chat.** The people on call acknowledge and silence an alert with buttons on its message in Feishu, Telegram or Slack, received without a public address, and nobody else can: each press is checked against the people on call and audited with who pressed it. Uptime Kuma's notifications only tell ([Act on alerts from the chat](../guide/monitoring.md#chat-actions)).

## Known gaps

Every row above marked Partial or No, in one place.

**Monitoring, against Uptime Kuma:**

- Partial: JSON queries (a path, not JSONata); gRPC (health service only); Kafka (no AWS IAM sign-in); game servers (five protocols: Minecraft Java and Bedrock, Source, id Tech 3, FiveM); notification services (58 against about 90); languages (English and Chinese); how long history is kept (set on VictoriaMetrics).

**The bastion, against JumpServer:**

- Partial: command records (exit statuses need bash 4.4, lines inside programs are in the recording only, and no risk levels); databases (PostgreSQL, MySQL, SQL Server, MongoDB and Redis, each as one server; no Oracle or ClickHouse); Ansible (your own `ansible-playbook` through the channel; no playbooks kept or run from the console).
- No: organisations; accounts named at connection time; SMS and RADIUS; web applications.

**The vault, against Vaultwarden and Bitwarden:**

- Partial: roles (no custom roles); forwarded email aliases (no DuckDuckGo, no self-hosted servers); emergency takeover (items, not the account); copying a Send's link again (only in the browser that made it); the browser extension (no stores, no Safari); the command line (on the host only).
- No: several organisations; YubiKey OTP and Duo; desktop and phone apps; the vault offline.

## How to check

Each part's code is in the repository, with its tests beside it:

| Part | Code | Tests to read first |
| --- | --- | --- |
| Monitors and their verdict | `internal/monitor`, `internal/monitors`, `internal/probe` | `TestQuorumOfLocations`, `TestDownAfterRetriesUpOnFirstSuccess`, `TestUpsideDownPauseMaintenance`, `TestClearStats` |
| Docker hosts | `internal/catalog` (`docker.go`), `internal/monitor` (`docker.go`), `internal/probe` (`docker.go`) | `TestDockerHost` (a fake Engine over TCP with TLS and client certificates), `TestDockerHosts` |
| Tailscale pings | `internal/probe` (`tailscale.go`), `internal/monitor` (`tailscale.go`) | `TestTailscale` (a fake `tailscaled` local API on a Unix socket), `TestTailscaleCommand` (a fake `tailscale` command), `TestTailscaleMonitor`, `TestTailscalePathInBeats` |
| Game servers | `internal/probe` (`game.go`, `game_more.go`) | `TestGameMinecraft`, `TestGameSource`, `TestGameBedrock`, `TestGameQuake3`, `TestGameFiveM` (fake servers over TCP, UDP and HTTP) |
| Pages in a real browser | `internal/probe` (`browser.go`, `cdp.go`), `internal/wsconn` (`client.go`), `internal/gateway` (`screenshots.go`), `internal/bridge` (`screenshots.go`) | `TestBrowserChecks`, `TestBrowserWithChromium` (with a Chromium on the machine), `TestScreenshots`, `TestScreenshotEvidence`, `TestMonitorScreenshotTool` |
| Notification channels | `internal/channels`, `internal/telegram`, `internal/slack`, `internal/bridge` (`chat_actions.go`) | `TestChannelsDeliverAndRetry`, `TestTemplatesUsedForFiringAndRecovery`, `TestTelegramPressAcknowledgesForThePersonOnCall`, `TestTelegramWebhookIsReportedNotRemoved`, `TestSlackPressOverSocketMode`, `TestOnlyTheLeaderReceivesPresses`, `TestChatActionAcknowledgesForThePersonOnCall` |
| Email, invitations and notices | `internal/mail`, `internal/api` | `TestQueueRetriesAndKeepsNoSecret`, `TestNoticesGoOnlyToConfirmedAddresses`, `TestInvitationByEmail`, `TestAddressesConfirmedBeforeNotices`, `TestSignInNotices` |
| Sign-in: email codes | `internal/api`, `internal/store` | `TestEmailCodeSignIn`, `TestEmailCodeRefusals`, `TestEmailCodesWithoutAMailer`, `TestEmailCodes` |
| Status pages and badges | `internal/status`, `internal/web` | `TestIncidentsFromAlerts`, `TestStatusJSONFeedBadges`, `TestStatusPageLook`, `TestBadgeLooks` |
| The bastion | `internal/sshgate`, `internal/store` (access rules, their one-time moves, schedules) | `TestAccessRules`, `TestAccountsAndUse`, `TestCriticalByLabel`, `TestRuleActionsBecomeUse`, `TestRuleConditionsDropped`, `TestCriticalGrantsBecomeRules`, `TestCommandRulesDropped`, `TestCommandRecords`, `TestLineLog`, `TestTerminateAndWatch`, `TestShareSession`, `TestJobs`, `TestScheduledJobs`, `TestSendFile`, `TestImportMachines`, `TestGatewayAddAndReach`, `TestGatewayHops`, `TestTelnetSession`, `TestTelnetRefused`, `TestTelnetKeptLogin`, `TestTelnetRun`, `TestTelnetAgentSSH`, `TestTelnetJob`, `TestConnectToken`, `TestConnectTokenEnds`, `TestAnsibleInventory`, `TestAnsibleLikeConnection`, `TestExitStatusBeforeTheEnd`, `TestFileManagerVisitIsOneSession`, `TestFileManagerTree`, `TestScheduledConnectivity`, `TestChangeMachines`, `TestChangeMachinesAccountsAndNote`, `TestAccountTemplates`, `TestParseUsers`, `TestMachineUsers`, `TestConnectivityByAccount`, `TestConnectivityHistoryBounds`, `TestSessionCommandsNameRecords` |
| Kubernetes clusters | `internal/kube`, `internal/store` (clusters, their rules and records), `internal/api` (the console's way to the proxy) | `TestProxyAuthentication`, `TestProxyHeaders`, `TestRequestRecord`, `TestWriteBodies`, `TestWatchAndPause`, `TestExecRecorded`, `TestRecheckAndTerminate`, `TestConsoleDoor`, `TestConsoleExec`, `TestClusterProxyRoute`, `TestPodFiles`, `TestPodFilesErrors`, `TestPodFilesRoute`, `TestKubeconfig`, `TestImportKubeconfig`, `TestClusterRules` |
| Databases | `internal/sshgate` (`databases.go`, `dbproxy.go`, `dbrun.go`, `dbsession.go`, `dbsqlserver.go`, `dbmongo.go`, `dbredis.go`), `internal/sqlwire`, `internal/tds`, `internal/bson`, `internal/mongowire`, `internal/resp`, `internal/store` (databases, their logins and rules) | `TestDatabaseForwardPostgres`, `TestDatabaseForwardMySQL`, `TestDatabaseForwardSQLServer`, `TestDatabaseForwardMongo`, `TestDatabaseForwardRedis`, `TestDatabaseForwardRefusals`, `TestRunSQL`, `TestRunCommandEngines`, `TestCheckDatabaseEngines`, `TestDatabaseCancel`, `TestDatabases`, `TestDatabaseEngines`, `TestDatabaseRules`, `TestDatabaseRoutes`, `TestTimelineOfADatabase`, `TestDatabasesOverTheSocket` |
| The vault | `internal/vault`, `contrib/browser-extension` | `TestCollectionPermissions`, `TestMigrateEditExceptSecrets`, `TestPreferences`, `TestVaultLock`, `TestAgentGrants`, `TestSends`, `TestEmergencyAccessLifecycle`, `TestImportExportRoundTrip`, `TestMoreImportFormats`, `TestCSVImportFormats`, `TestXMLImportFormats`, `TestJSONAndTextImportFormats`, `TestTeamImportFormats`, `TestImportBitwardenZip`, `TestImportOnePasswordVaultsAsCollections`, `TestExportTheOrganisation`, `TestLinkedFields`, `TestForwardedEmailAliases`, `TestReports`, `TestPasskeysKept`, `TestPasskeysImportExport` |
| The timeline | `internal/bridge` | `TestTimeline` |
| The console | `frontend/src/areas`: monitoring, access, vault and platform | No unit tests of its own; `internal/web` tests what serves it |

`go test ./...` runs them all. If a row here is wrong, [open an issue](https://github.com/openlinkos/beacon/issues).
