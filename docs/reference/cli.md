# Command line

Every command and flag of Beacon's three binaries:

- `beacon` is the service, and the commands that run it and administer the running service.
- `beacon-probe` is the probe agent that runs on every probe location.
- `beacon-oncall` is the reference harness that runs an agent when Beacon wakes it.

Each answers `version` (the version, commit and build) and `help` (the whole usage).

## beacon

`serve` runs the service. Every other command talks to the running service over its admin socket in the data directory. That is `/var/lib/beacon` by default, or `BEACON_DATA_DIR` when that is set. So run them inside the container:

```bash
docker exec beacon beacon token list
```

| Command | What it does |
| --- | --- |
| `serve` | Run the service: the console, the API and MCP, the router and the bridge, the gateway and the SSH channel. Takes `-data-dir` (default `/var/lib/beacon`), `-listen` (`:17001`), `-gateway-listen` (`:17006` or `off`), `-ssh-listen` (`:17002` or `off`), `-storage` (`sqlite` or `postgres`), `-postgres-dsn-file`, `-ha`, `-ha-name` and `-ha-id`. All runtime settings live in the database ([System settings](config.md)) |
| `config` | The configuration in the database and the rule engine's token: [import, export, history, revert, rules-token](#beacon-config) |
| `setup` | Print the one-time link that makes the first account, an owner, valid 30 minutes |
| `user` | People: [list, invite, disable, enable, role, reset](#beacon-setup-user-agent) |
| `agent` | Agents of a person: [add, list, machines, remove](#beacon-setup-user-agent) |
| `token` | Credentials: [create, list, revoke, ssh-key, machines, claim](#beacon-token) |
| `machine` | Machines: [add, set, login, who, group, connector, list, remove, ca](#beacon-machine-ssh) |
| `access` | Access rules: [list, add, remove, enable, disable, reach](#beacon-machine-ssh) |
| `ssh` | The SSH channel: [pause, resume, status, terminate](#beacon-machine-ssh) |
| `kube` | Kubernetes clusters whose credentials Beacon keeps: [add, list, remove, check, config](#beacon-kube) |
| `database` | Databases whose logins Beacon keeps: [add, set, login, list, remove](#beacon-database) |
| `enroll` | A machine's gateway token: [probe, host or heartbeat](#beacon-enroll-silence-drill) |
| `silence` | Silences: [create, list, expire](#beacon-enroll-silence-drill) |
| `vault` | The vault's collections on the host: [import, export, purge](#beacon-vault) |
| `drill` | Rehearse an outage: [fail, off, status](#beacon-enroll-silence-drill) |
| `audit` | The audit log's chain: [verify](#beacon-audit-storage) |
| `storage` | The database's health: [check](#beacon-audit-storage); the move to PostgreSQL: [migrate](#beacon-audit-storage) |
| `healthcheck` | Exit 0 when the service answers; the image's health check. Takes `-url` (default `http://127.0.0.1:17001/livez`, which is 200 on a healthy standby; `/healthz` is the load balancer's check and is 503 there) |
| `version` | The version, commit and build |
| `help` | The whole usage, with the roles, presets and scopes |

### beacon config

The catalogue and the monitors live in the database ([Monitor a service](../guide/monitoring.md)). These commands change them as one versioned change. `import` reads `DIR/catalog` and `DIR/monitors`, the layout `export` writes, and also the layout from before monitors (`DIR/targets` and `DIR/targets/modules.yml`), turned into monitors.

| Subcommand | Flags | What it does |
| --- | --- | --- |
| `import` DIR | `-dry-run`, `-note` | Make DIR's files the catalogue and the monitors, as one change. `-dry-run` says what would change and changes nothing; `-note` says why, kept with the change and shown in the alert chat |
| `export` DIR | | Write the configuration there in the same layout, and remove files the configuration does not hold |
| `history` | `-limit` | The changes: version, time, who, via, action, note. `-limit` (default 20) says how many |
| `revert` VERSION | `-note` | Go back to a version from `history` |
| `rules-token` | `-rotate` | Print the rule engine's bearer token on standard output, or generate and store a new one with `-rotate` |

### beacon setup, user, agent

People's own accounts and their agents ([Invite your team](../guide/people.md)). One-time links and token secrets print once, on standard output. Everything else goes to standard error.

`setup` prints the one-time link that makes the first account, an owner. The link works once and lasts 30 minutes.

**`beacon user`** — the people:

| Subcommand | Flags | What it does |
| --- | --- | --- |
| `list` | | People, their roles, the machines they reach and their agents, and invitations not yet used |
| `invite` | `-role`, `-note` | A one-time link to join as a role. `-role` is one of `viewer`, `oncall`, `operator`, `owner`; `-note` says who it is for |
| `disable` NAME, `enable` NAME | | Stop or restore someone's sign-in |
| `role` NAME ROLE | | Change the role; their sessions and agents follow at once |
| `reset` NAME | | A one-time link to choose a new password; their console sign-ins and their agents' OAuth sign-ins end then, and their agents' tokens keep working unless revoked |
| `two-factor-reset` NAME | | Take two-factor sign-in off the account of someone who lost their authenticator and recovery codes; their console sessions end, and they set it up again at their next sign-in when the owner requires it |

**`beacon agent`** — a person's agents:

| Subcommand | Flags | What it does |
| --- | --- | --- |
| `add` NAME | `-owner`, `-preset`, `-scopes`, `-machines`, `-expires`, `-ssh-key` | An agent of a person and its first token, with the snippets that use it. `-owner` names the person; `-preset` is `readonly`, `oncall` or `operator`, the strongest the owner's role allows; `-scopes` gives custom scopes instead of a preset; `-machines` the machines it reaches as a machine list (below), none when left out; `-expires` (default `365d`); `-ssh-key` adds a public key for the channel, a key or `@FILE` |
| `list` | | Every agent: owner, preset, what it may do, machine access, tokens, OAuth sign-ins, keys |
| `machines` NAME LIST | | Set the machines an agent reaches, as a machine list (below) |
| `remove` NAME | | Remove an agent, with its tokens, OAuth sign-ins and keys |

A **machine list** is `all`, `none`, or machine names, separated by commas. `all` is every machine, critical ones included, and machines added later. Each name can end in `@END`, when its access ends: a duration (`72h`, `30d`), a date (`2026-12-31`), a time in RFC 3339, or `never`. A machine named already keeps its end unless another is given ([Machine access](permissions.md#machine-access)).

### beacon token

Credentials with scopes by name, for machines and for experts. Agents' tokens come from [beacon agent](#beacon-setup-user-agent) or the console. The secret of a new token prints once, on standard output.

| Subcommand | Flags | What it does |
| --- | --- | --- |
| `create` NAME | `-scopes`, `-expires`, `-ssh-key`, `-machines` | A token. `-scopes` (default `status:read`), comma-separated; `-expires` (default `365d`); `-ssh-key` a public key for the channel, a key or `@FILE`; `-machines` the machines it reaches, as a [machine list](#beacon-setup-user-agent), none when left out |
| `list` | | Every token: scopes, machine access, expiry, lifetime, when renewed, who made it |
| `revoke` NAME | | Delete a token at once |
| `ssh-key` NAME `add` KEY | | Add a public key to a token (`@FILE` reads it from a file) |
| `ssh-key` NAME `remove` FINGERPRINT | | Remove one of a token's keys |
| `machines` NAME LIST | | The machines a token reaches through the channel, as a [machine list](#beacon-setup-user-agent): `all` for every machine, machines added later included, or names, each of which may end |
| `claim` NAME | `-owner`, `-agent`, `-preset` | Make a legacy token an agent of a person. `-owner` names the person; `-agent` names the agent (the token's own name by default); `-preset` is `readonly`, `oncall`, `operator` or `custom` (it keeps its scopes), never one that asks for a scope the token does not hold |

### beacon machine, ssh

Machines, their groups, access rules and the SSH channel ([Give agents a machine](../guide/machines.md)), as `beacon` on the host: it may do all of it, critical machines included. `add` prints what the machine needs on its side.

**`beacon machine`**:

| Subcommand | Flags | What it does |
| --- | --- | --- |
| `add` NAME HOST[:PORT] | `-protocol`, `-gateway`, `-user`, `-accounts`, `-labels`, `-groups`, `-databases`, `-platform`, `-critical`, `-note`, `-replace`, `-key`, `-host-key` | Pin a machine's host key and reach it at its address. `-gateway` names another machine Beacon reaches it through, as `ssh -J` does, for a machine in a network Beacon cannot reach: HOST[:PORT] is then its address in the gateway's network ([Machines behind a gateway](../guide/machines.md#machines-behind-a-gateway)). `-user` is the default account on the machine (default `beacon`); `-accounts` more accounts, `name` or `name:note`, comma-separated (the setup it prints trusts Beacon's certificates for those accounts alone); `-labels` `key=value` pairs; `-groups` the machine groups it sits in; `-databases` the ports behind it that are databases, `port=postgres` or `port=mysql`, comma-separated, whose forwards have their SQL statements recorded (none: 5432 and 3306 are read as theirs; [Reach a database](../guide/machines.md#databases)); `-platform` `linux` or `other`; `-critical` marks it critical (core): only an owner changes it, or the mark; `-note` says what it is; `-replace` pins the host key of a machine that is added already. `-protocol telnet` adds a Telnet device, a shell and commands but no files: port 23 by default, at its address or through `-gateway`, with no host key and no setup; like the address, the protocol changes only with `-replace`, which forgets the login Beacon keeps ([Telnet devices](../guide/machines.md#telnet-devices)) |
| `add` NAME connector | the same | A machine behind NAT, which connects out to Beacon with `ssh -R`; `-key` is the public key it connects with, `-host-key` its host key (learned at its first connection when left out) |
| `import` FILE | `-commit` | Check a CSV file of machines row by row (`name`, `address`, `accounts`, `groups`, `labels`, `note`); with `-commit`, add the rows without problems and print what remains on them ([Import machines from a file](../guide/machines.md#import-machines)) |
| `set` NAME | `-accounts`, `-labels`, `-groups`, `-databases`, `-platform`, `-note`, `-critical`, `-gateway` | Change a machine's settings: each flag given replaces that setting (`-labels -`, `-groups -` and `-databases -` clear them; `-critical true` or `false`; `-gateway MACHINE` changes its route, `-gateway -` has Beacon dial its address itself) |
| `login` NAME | `-account`, `-username`, `-password-file`, `-login-prompt`, `-password-prompt`, `-shell-prompt`, `-clear` | Keep the login Beacon signs in to a Telnet device with, for an account (`-account`; none: its default one): `-username` its user name, `-password-file FILE` its password, read from the file or with `-` from standard input, never from the command line; the prompts are regular expressions (`""` for the default). A flag left out keeps what is kept. `-clear` forgets it. Beacon never shows it again ([Telnet devices](../guide/machines.md#telnet-devices)) |
| `who` NAME | | Who reaches the machine: each person, agent and token, as which accounts, through which rules |
| `group` | `-parent` | The machine tree: `group list`, `group add NAME [-parent ID]`, `group remove ID`, `group put ID MACHINE…` and `group take ID MACHINE…` |
| `connector` NAME | `-key` | Set or change the key a connector machine connects out with |
| `list` | | Every machine: address (with `via GATEWAY` for a machine behind a gateway, and `(telnet)` for a Telnet device), accounts, groups, host key, whether a connector is connected |
| `remove` NAME | | Remove a machine |
| `ca` | | The certificate authority key machines trust (`TrustedUserCAKeys`) |

**`beacon access`** — who may use which machines, as which accounts, and which Kubernetes clusters and databases ([Access rules](permissions.md#access-rules)):

| Subcommand | Flags | What it does |
| --- | --- | --- |
| `list` | | Every access rule: subjects, machines, accounts, clusters, databases with their accounts, state |
| `add` | `-name`, `-subjects`, `-machines`, `-clusters`, `-databases`, `-database-accounts`, `-accounts`, `-from`, `-until`, `-actions` | A rule, which lets its subjects use what it selects in every way Beacon offers. `-subjects` is `everyone`, `user:NAME`, `group:NAME`, `agent:NAME`, `token:NAME`, comma-separated; `-machines` is `all`, machine names, `group:ID`, `label:KEY=VALUE`, critical machines as any other; `-clusters` selects Kubernetes clusters the same way, which the subjects use with kubectl ([Kubernetes clusters](../guide/kubernetes.md#access)); `-databases` selects databases Beacon keeps the logins of the same way, and `-database-accounts` the databases' accounts it allows (every one when left out; [Databases](../guide/databases.md#access)); `-accounts` the machines' accounts it allows (every one when left out); `-from` and `-until` RFC 3339 times. `-actions` is taken and ignored, as earlier scripts send it |
| `remove` ID, `enable` ID, `disable` ID | | Remove a rule, or switch it on or off |
| `reach` SUBJECT | | What a subject (`user:NAME`, `agent:NAME`, `token:NAME`) reaches now, machine by machine |

**`beacon ssh`** — the brake on agents' access to machines:

| Subcommand | What it does |
| --- | --- |
| `pause` | Stop agents' access to every machine, at once; the brake besides access rules and ending sessions |
| `resume` | Allow it again |
| `status` | Whether the channel is on, paused since when, and its host key |
| `terminate` SESSION `-reason` TEXT | End a live session now; its record, the audit log and the chat say why |

### beacon kube {#beacon-kube}

Kubernetes clusters whose credentials Beacon keeps ([Kubernetes clusters](../guide/kubernetes.md)), as `beacon` on the host: it may add a cluster at this host's own address and change a critical one. A value given as `@FILE` is read from the file.

| Subcommand | Flags | What it does |
| --- | --- | --- |
| `add` NAME | `-server`, `-ca`, `-insecure`, `-tls-server-name`, `-token`, `-client-cert`, `-client-key`, `-kubeconfig`, `-context`, `-impersonate`, `-labels`, `-groups`, `-critical`, `-note`, `-replace` | Add a cluster: its API server (`-server`, https), the CA bundle it chains to (`-ca`, PEM; none: the system's roots) or `-insecure` to check no certificate, the name to check it for (`-tls-server-name`), and the credential Beacon keeps: `-token`, or `-client-cert` and `-client-key`. Or `-kubeconfig FILE` alone, of which `-context`'s cluster and user are taken (its current context when left out; a user that runs a plugin is refused). `-impersonate` names who acts to the cluster; `-labels` `key=value` pairs and `-groups` machine group IDs, for rules to select it by; `-critical` marks it critical (core): only an owner changes it, or the mark; `-replace` replaces a cluster of the same name |
| `list` | | Every cluster: server, the kind of credential, impersonation, critical, its URL through Beacon |
| `remove` NAME | | Remove a cluster and its credential; what is open on it closes |
| `check` NAME | | Ask the cluster for its version and whether it takes the credential Beacon keeps |
| `config` NAME | `-namespace`, `-token-file`, `-run`, `-ca` | Print a kubeconfig that reaches the cluster through Beacon: its server is Beacon's public URL with `/k8s/NAME`, its user a placeholder for a Beacon token or `-token-file` for where kubectl reads it; `-run` `ALERT/DELIVERY` names an agent run in the server; `-ca` Beacon's own CA bundle, when its certificate is not a public one |

### beacon database {#beacon-database}

PostgreSQL, MySQL, SQL Server, MongoDB and Redis databases whose logins Beacon keeps ([Databases](../guide/databases.md)), as `beacon` on the host: it may add a database at this host's own address (as only `beacon machine add` on the host adds a machine there), change a critical one and keep an account's login. A value given as `@FILE` is read from the file.

| Subcommand | Flags | What it does |
| --- | --- | --- |
| `add` NAME | `-engine`, `-address`, `-accounts`, `-via`, `-tls`, `-ca`, `-tls-server-name`, `-default-database`, `-auth-source`, `-labels`, `-groups`, `-critical`, `-note`, `-replace` | Add a database: `-engine` `postgres`, `mysql` (MariaDB too), `sqlserver`, `mongodb` or `redis`, `-address` `HOST` or `HOST:PORT` (by default 5432, 3306, 1433, 27017 or 6379), `-accounts` its accounts, `name` or `name:note`, comma-separated, the names clients and access rules use. `-via` names the machine Beacon reaches it through (none: Beacon's own host); `-tls` is `off` (the default), `require` or `verify`, with `-ca` the PEM bundle its certificate chains to (none: the system's roots) and `-tls-server-name` the name to check it for; `-default-database` the database a client that names none signs in to (for Redis, a number); `-auth-source` MongoDB's database its users are defined in (none: `admin`); `-labels` `key=value` pairs and `-groups` machine group IDs, for rules to select it by; `-critical` marks it critical (core); `-replace` adds it again in place of the database of its name, without its logins. It prints the commands that keep a login and give access |
| `set` NAME | `-address`, `-via`, `-tls`, `-ca`, `-tls-server-name`, `-default-database`, `-auth-source`, `-accounts`, `-labels`, `-groups`, `-critical`, `-note` | Change what the flags give, the rest staying; `-` clears a value (`-via -`: Beacon's own host). A new address, route or TLS forgets every login Beacon kept for it, and an account left out of `-accounts` loses its own |
| `login` NAME | `-account`, `-user`, `-password-file`, `-clear` | Keep the login Beacon signs in to an account with (`-account`; on a database of one account it may be left out): `-user` the server's user name, `-password-file FILE` its password, read from the file or with `-` from standard input, never from the command line. A flag left out keeps what is kept. `-clear` forgets it. Beacon never shows it again |
| `list` | | Every database: engine, address, the machine it goes through, TLS, its accounts and whether a login is kept for each, groups, note |
| `remove` NAME | | Remove a database and the logins kept for it; what is open on it closes, and its sessions stay on record |

### beacon enroll, silence, drill

**`beacon enroll`** — a machine's gateway token, printed once and alone on standard output, so a deploy script can pass it straight to the machine:

| Subcommand | Flags | What it does |
| --- | --- | --- |
| `probe` NAME | `-rotate` | A probe location's token, with the scopes to push results and fetch what to check |
| `host` NAME | `-rotate` | A host's token, to push its own metrics |
| `heartbeat` NAME | `-rotate` | A job's token, to push heartbeats |
| `rules` NAME | `-rotate` | A rule engine sender token with `alerts:send` |

`-rotate` replaces the token of a machine that is enrolled already. The new token, the old one's end and the audit entry are written together: if the audit log cannot be written, nothing changes and the old token keeps working.

**`beacon silence`**:

| Subcommand | Flags | What it does |
| --- | --- | --- |
| `create` | `-matchers`, `-alert`, `-duration`, `-comment` | Stop notifying alerts that carry the given labels: `-matchers` as `alertname=X,service=Y`, or `-alert` with an alert group's id. `-duration` (at most 24h) and `-comment` are required |
| `list` | | Silences active and pending, ending soonest first |
| `expire` ID | | End a silence now, so the alerts it covered notify again |

### beacon vault {#beacon-vault}

**`beacon vault`** — what an operator needs of the [vault](../guide/vault.md) without the console. It works on collections, recorded as the command line's user, and never reaches people's personal vaults:

| Subcommand | Flags | What it does |
| --- | --- | --- |
| `import` FILE | `-collection`, `-format`, `-password-file` | Import a file into the collection named (or its id): `-format` is `bitwarden_json`, `bitwarden_csv`, `1password_csv`, `1password_1pux`, `1password_1pif`, `chrome_csv`, `firefox_csv`, `keepass_xml`, `keepassxc_csv`, `lastpass_csv`, `apple_csv`, `dashlane_csv`, `protonpass_csv`, `protonpass_json`, `nordpass_csv`, `keeper_csv`, `enpass_json`, `roboform_csv`, `zohovault_csv`, `keepass1_xml`, `safeincloud_xml`, `stickypassword_xml`, `passworddepot_xml`, `pwsafe_xml`, `passbolt_csv`, `msecure_csv`, `avira_csv`, `truekey_csv`, `myki_csv`, `buttercup_csv`, `padlock_csv`, `codebook_csv`, `logmeonce_csv`, `delinea_csv`, `netwrix_csv`, `psono_json`, `passwordboss_json`, `passman_json` or `kaspersky_txt` (`bitwarden_json`, `1password_1pux`, `protonpass_json` and `dashlane_csv` take the zip file as it is; Bitwarden's brings its attachments, and each 1Password vault goes into a collection nested under the one named); `-password-file` holds a password-protected Bitwarden export's password. Records that cannot be read are listed and skipped |
| `export` | `-collection`, `-password-file`, `-out` | Write the collection to `-out` in Bitwarden's password-protected JSON, sealed with the password in `-password-file` |
| `purge` | | Delete now what the hourly sweep would: items in the trash for 30 days, grants that ended 30 days ago and Sends past their deletion date |

### beacon audit, storage

**`beacon audit`** and **`beacon storage`** read the database itself, without the service and without locking it, so they work while it runs. Each takes `-data-dir`, `-storage` and `-postgres-dsn-file`:

| Subcommand | Flags | What it does |
| --- | --- | --- |
| `audit verify` | `-from-seq` | Walk the audit log's hash chain — from the checkpoint covering `-from-seq`, or over everything still present — and say where it broke (exit 1) or how much it verified |
| `storage check` | | The database's health: the backend's own check (SQLite's integrity check, or every table on PostgreSQL), what each bucket holds, and the audit chain's verification |
| `storage migrate` | `-to`, `-postgres-dsn-file` | Move the SQLite database into the PostgreSQL one `-postgres-dsn-file` names, in one transaction with the counts checked before it commits. A genesis record notes the import. The SQLite file is kept, and keeps serving until `beacon serve` runs with `-storage postgres`. Rolling back is leaving `-storage` at `sqlite` (what was written to PostgreSQL after the move is not in the SQLite file). `-to postgres` is the destination today. Stop the service first: the steps are in [Run on PostgreSQL](../self-hosting/postgres.md) |

**`beacon drill`** — rehearse an outage ([Rehearse an outage](../guide/drills.md)):

| Subcommand | What it does |
| --- | --- |
| `fail` 15m | Make `/drill/healthz` answer 503 for that long, and watch the alerts fire |
| `off` | End the drill |
| `status` | Whether a drill runs and until when |

## beacon-probe

The probe agent ([Probe locations](../self-hosting/probes.md)). The files modules name in `password_file` and the other `*_file` fields are read from `-secrets-dir` only (default `/etc/beacon-probe/secrets`), by file name. A module that names a path is refused. `docker` modules ask the Docker Engine on the probe's own host at `-docker-host` (default `unix:///var/run/docker.sock`; `tcp://host:port` for one listening on TCP without TLS, such as a socket proxy); from the centre comes at most a Docker host, an Engine on TCP, never a socket ([Docker containers](../guide/monitoring.md#docker)). `browser` modules load their pages in the Chromium at `-browser` only (default from `BEACON_PROBE_BROWSER`, empty for none): `http://host:port` of one started with `--remote-debugging-port`, or the `ws://` or `wss://` address of its DevTools WebSocket, such as a browser service's; without one they fail with `browser` ([Pages in a real browser](../guide/monitoring.md#browser)). `tailscale` modules ping through the Tailscale on the probe's host: `tailscaled`'s local API at `-tailscale-socket` (default from `BEACON_PROBE_TAILSCALE_SOCKET`; empty for `/var/run/tailscale/tailscaled.sock`, `/run/tailscale/tailscaled.sock` or `/var/run/tailscaled.socket`), or else the `tailscale` command; without either they fail with `tailscale` ([Tailscale ping](../guide/monitoring.md#tailscale)).

| Subcommand | Flags | What it does |
| --- | --- | --- |
| `agent` | `-gateway`, `-token-file`, `-state`, `-interval`, `-textfile`, `-proc`, `-listen`, `-secrets-dir`, `-docker-host`, `-browser`, `-tailscale-socket` | Push mode: fetch targets and modules from the gateway (`-gateway`), probe every `-interval` (default `1m`) and push the results. A queue on disk in `-state` (default `/var/lib/beacon-probe`) holds them when the gateway cannot be reached. `-token-file` (default `/etc/beacon-probe/token`) holds the token from `beacon enroll probe`. `-textfile` (default `/var/lib/beacon-probe/textfile`) reads `*.prom` files, heartbeats. `-proc` (default `/proc`) reads the host's own metrics. `-listen` (default `127.0.0.1:17009`, empty for none) serves `/healthz` and `/metrics` for a look by hand |
| `serve` | `-listen`, `-modules`, `-textfile`, `-proc`, `-secrets-dir`, `-docker-host`, `-browser`, `-tailscale-socket` | Pull mode, like the Blackbox Exporter: answer `/probe` and `/metrics` for a scraper. `-modules` (default `/etc/beacon-probe/modules.yml`) reloads on SIGHUP |
| `check` | `-modules` | Validate the module file, as the centre checks it on import |
| `run` MODULE TARGET | `-modules`, `-secrets-dir`, `-docker-host`, `-browser`, `-tailscale-socket`, `-screenshot` | Probe once and print the result; `-screenshot FILE` writes what a `browser` module's browser saw, a JPEG, whether the check passed or failed |
| `version` | | The version, commit and build |

## beacon-oncall

The reference harness on the agent's machine ([Agents woken by a webhook](../integrations/webhooks.md)). It takes Beacon's signed webhook and answers at once. Then it starts the program named by `-run` through `/bin/sh -c`, with the payload on standard input and the alert in `BEACON_*` environment variables. The harness decides nothing: the program does.

| Flag | Default | What it does |
| --- | --- | --- |
| `-listen` | `:17007` | The address to take Beacon's webhook on |
| `-secret-file` | required | The file with the hook's signing secret, the same value as the hook's `agent_secrets.<name>.secret` in Beacon's settings |
| `-run` | required | The program for firing events |
| `-run-resolved` | none | The program for resolved events; without it they are acknowledged and nothing runs |
| `-report-url` | none | Fixed HTTPS base URL for programme execution reports. Set both report flags |
| `-report-token-file` | none | The file with the separate `alerts:report` credential named by the hook |
| `-concurrency` | `2` | Programs running at once; the rest wait. At most 32 |
| `-timeout` | `30m` | The time a program gets before its process group is killed |
| `-log-dir` | `/var/lib/beacon-oncall/logs` | Each run's output, as `<time>-<delivery>.log` |
| `-keep` | `720h` | Logs older than this are removed; `0` keeps them all |

### Check a first drill

`beacon-oncall check` reads the centre's current credentials and SSH enrolment before the [first drill](../self-hosting/install.md#prepare-a-first-wake-on-the-centre). Run it as the Linux user that will receive the hook. Each flag is required.

| Flag | What it expects |
| --- | --- |
| `-url` | The centre's public base URL |
| `-owner`, `-agent` | The expected Beacon account and Agent name |
| `-machine` | The one enrolled machine selected for the drill |
| `-agent-token-file` | The Agent's existing credential file |
| `-reporter` | The token name following `token:` in the hook configuration |
| `-report-token-file` | The harness's separate `alerts:report` token file |
| `-hook` | Optional loaded hook name to inspect on the centre before dispatch |
| `-chat` | Optional expected critical chat route when `-hook` is set |

The check exits with status 1 when a credential or the machine does not pass. The signed drill exercises the configured hook and verifies delivery and execution.

`beacon-oncall version` prints the version, commit and build. The wrappers around Claude Code and Codex, and the unit that runs it, are in `contrib/oncall` in the repository.
