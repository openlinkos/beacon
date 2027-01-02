---
description: "Every command of beacon and beacon-probe, with an example and its flags."
pageClass: rf-page
---

<script setup>
import CliHelp from '../.vitepress/reference/CliHelp.vue'
</script>

# Command line

Run `beacon` in Beacon's container, on its host. Commands run this way have an owner's rights and need no sign-in.

```bash
docker compose exec beacon beacon machine list
```

`-h` after a command prints its flags. A flag that takes `@FILE` reads the file, and `-password-file -` reads standard input. Add `-T` after `exec` when you pipe something in. Without Docker, set `BEACON_DATA_DIR` to the service's data directory.

## Machines {#machine}

| Command | What it does |
| --- | --- |
| `beacon machine add web-1 203.0.113.10` | Add a machine and pin its host key. It prints what to run on the machine |
| `beacon machine add web-2 10.0.0.12 -gateway web-1` | A machine reached through another one |
| `beacon machine add home connector -key @home.pub` | A machine behind NAT, which connects out itself |
| `beacon machine import machines.csv -commit` | Add machines from a CSV file (`name`, `address`, `accounts`, `groups`, `labels`, `note`). Without `-commit`, only check it |
| `beacon machine list` | List the machines |
| `beacon machine set web-1 -labels env=prod` | Change a machine. Each flag replaces the whole setting, and `-` clears it |
| `beacon machine login switch-1 -username admin -password-file -` | Keep the login of a Telnet device |
| `beacon machine connector home -key @home.pub` | Change the key a machine connects out with |
| `beacon machine who web-1` | Show who may use a machine, by which rule |
| `beacon machine remove web-1` | Remove a machine. Its sessions stay |
| `beacon machine ca` | Print the key machines trust (`TrustedUserCAKeys`) |
| `beacon machine group list` | List the machine groups with their IDs |
| `beacon machine group add web -parent ID` | Add a group, under another with `-parent` |
| `beacon machine group put ID web-1 web-2` | Put machines in a group |
| `beacon machine group take ID web-2` | Take machines out of it |
| `beacon machine group remove ID` | Remove a group. Its machines stay |

<CliHelp of="machine" />

## Access rules {#access}

| Command | What it does |
| --- | --- |
| `beacon access add -name dba -subjects group:dba -machines label:role=db -accounts postgres` | Add an access rule |
| `beacon access list` | List the rules with their IDs |
| `beacon access reach user:alice` | Show what someone may use now |
| `beacon access disable ID` | Switch a rule off |
| `beacon access enable ID` | Switch it on |
| `beacon access remove ID` | Remove it |

<CliHelp of="access" />

## SSH access {#ssh}

| Command | What it does |
| --- | --- |
| `beacon ssh status` | Show whether access is on, and the host key |
| `beacon ssh pause` | Stop everyone's access to machines, clusters and databases |
| `beacon ssh resume` | Allow it again. In the console and the API, only an owner can |
| `beacon ssh terminate SESSION -reason "wrong machine"` | End a live session |

<CliHelp of="ssh" />

## Kubernetes clusters {#kube}

| Command | What it does |
| --- | --- |
| `beacon kube add prod -server https://203.0.113.20:6443 -ca @ca.crt -token @token` | Add a cluster with a token, or with `-client-cert` and `-client-key` |
| `beacon kube add prod -kubeconfig config -context prod` | Add one from a kubeconfig. It takes no `exec` or `auth-provider` |
| `beacon kube list` | List the clusters |
| `beacon kube check prod` | Check that the cluster answers and takes the credential |
| `beacon kube config prod > prod.yaml` | Print a kubeconfig that goes through Beacon |
| `beacon kube remove prod` | Remove a cluster and its credential |

<CliHelp of="kube" />

### Credentials {#kube-credentials}

| | |
| --- | --- |
| Token | A ServiceAccount's, or another that does not expire soon |
| Client certificate | With its key, both PEM |
| Vault item | [In place of a typed credential](vault.md#links), in the console or the API: an API credential for the token, or an item with the certificate and its key in two hidden fields |
| A changed item | The cluster gets the new credential and is checked at once. If the cluster refuses it, its last check says so |
| The end of the link | Typing a credential, or changing the server or how its certificate is checked. The cluster keeps the credential it has |
| Where it goes | Only to the server it was given for. A new server needs the credential again |
| A cluster at Beacon's own `localhost` | Added with this command only. By the server's LAN or public address, in the console too |
| Who acts, in the cluster's own log | With `-impersonate`, and a credential that may impersonate: the user `beacon:alice` in the groups `beacon:people` and `beacon:group:GROUP`, or `beacon:agent:claude-code` in `beacon:agents` and `beacon:agents-of:alice`. Otherwise, the credential's own user |
| kubectl | 1.30 or later for `exec`, 1.31 or later for `port-forward` |

## Databases {#database}

| Command | What it does |
| --- | --- |
| `beacon database add orders -engine postgres -address 10.0.0.15 -accounts app,report` | Add a database. The [engines and their fields](#database-engines) are below |
| `beacon database login orders -account report -user report -password-file -` | Keep the login of an account. The password is typed or piped, never an argument |
| `beacon database list` | List the databases, and which accounts have a login |
| `beacon database set orders -tls verify -ca @ca.crt` | Change a database. A new address, route or TLS mode forgets its logins |
| `beacon database remove orders` | Remove a database and its logins |

<CliHelp of="database" />

### Database engines {#database-engines}

| Engine | `-engine` | Port | Signs in with |
| --- | --- | --- | --- |
| PostgreSQL | `postgres` | 5432 | SCRAM-SHA-256, MD5; a plain password over TLS only |
| MySQL, MariaDB | `mysql` | 3306 | `caching_sha2_password`, `mysql_native_password`; `mysql_clear_password` over TLS only |
| SQL Server | `sqlserver` | 1433 | SQL Server authentication |
| MongoDB 3.6 or later | `mongodb` | 27017 | SCRAM-SHA-256, SCRAM-SHA-1 |
| Redis | `redis` | 6379 | An ACL user; `default` for a server with `requirepass` |

Kerberos, LDAP, Windows sign-in and client certificates are not supported.

| Field | Default | Values |
| --- | --- | --- |
| `-via` | Beacon's own host | A machine reached over SSH, not a Telnet device |
| `-tls` | `off` | `require` encrypts, `verify` checks the certificate too |
| `-ca` | The system's roots | PEM, for `verify` |
| `-tls-server-name` | The address's host | The name the certificate is checked for |
| `-default-database` | None | The database for a client that names none. A number for Redis |
| `-auth-source` | `admin` | MongoDB: where its users are defined |

One run returns 100 rows (at most 1,000) and can take 60 seconds (at most 600). The saved logins are cleared when the address, the route or TLS changes, and when the machine the route goes through gets a new host key. Save them again afterwards.

## People {#user}

| Command | What it does |
| --- | --- |
| `beacon setup` | Print the link that makes the first account |
| `beacon user invite -role oncall` | Print a link that invites someone |
| `beacon user list` | List people, and invitations that are open |
| `beacon user withdraw ID` | Take back an invitation, by its ID in the list |
| `beacon user role alice operator` | Change someone's role |
| `beacon user disable alice` | Stop someone from signing in |
| `beacon user enable alice` | Let them sign in again |
| `beacon user reset alice` | Print a link to choose a new password |
| `beacon user two-factor-reset alice` | Remove the second step of someone who lost it |
| `beacon user sign-out alice` | End their console sessions. They can sign in again |
| `beacon user remove alice` | Delete an account for good, with its agents and personal vault. To keep them, use `disable` |
| `beacon user group add dba -description "Databases"` | Add a user group, for access rules and collections |
| `beacon user group put dba alice bob` | Put people in a group |
| `beacon user group take dba bob` | Take people out of it |
| `beacon user group list` | List the groups with their members |
| `beacon user group remove dba` | Remove a group. Its people stay |

<CliHelp of="setup user" />

## Agents {#agent}

| Command | What it does |
| --- | --- |
| `beacon agent add claude-code -owner alice -role oncall -machines all` | Make an agent, and print its token and what to paste into each client. `-machines all` covers every machine, cluster and database alice may use, and without `-machines` it reaches none |
| `beacon agent list` | List the agents |
| `beacon agent role claude-code owner` | Change an agent's [role](permissions.md#presets), up to its owner's. With `owner`, it administers Beacon for you. `-scopes a,b` in place of a role gives it these scopes only |
| `beacon agent machines claude-code web-1,web-2@72h` | Set the machines an agent may use, each until an end if it has one |
| `beacon agent until claude-code 90d` | Set when an agent ends, with everything it holds. `never` removes the end |
| `beacon agent token claude-code -expires 90d` | Print another token for an agent. Its earlier ones keep working. `-expires never` makes one without an end |
| `beacon agent ssh-key claude-code add @key.pub` | Let a key sign in to SSH as the agent. `remove FINGERPRINT` takes it away |
| `beacon agent disable claude-code` | Refuse everything an agent holds until `beacon agent enable claude-code` |
| `beacon agent directory claude-code on` | Let an agent see the [names of everything its owner sees](vault.md#agents), so that it can request it. `off` ends this |
| `beacon agent callback supervisor -url https://agent.example.com:17007` | Set an agent's [activity callback](webhooks.md#activity) and print its signing secret. `-test` tries it, `-remove` removes it |
| `beacon agent remove claude-code` | Remove an agent with its tokens and keys |

<CliHelp of="agent" />

## Tokens {#token}

| Command | What it does |
| --- | --- |
| `beacon token create report -scopes status:read -expires 90d` | Make a token and print it. `-expires never` makes one without an end |
| `beacon token list` | List the tokens |
| `beacon token expires claude-code 90d` | Change how long an agent's token lasts from now. `never` removes its end, and the token itself stays the same |
| `beacon token revoke report` | Delete a token |
| `beacon token machines report web-1` | Set the machines a token may use |
| `beacon token ssh-key report add @key.pub` | Let a key sign in to SSH as the token. `remove FINGERPRINT` takes it away |
| `beacon token claim report -owner alice` | Turn a token into an agent of a person |

<CliHelp of="token" />

## Enrolment {#enroll}

| Command | What it does |
| --- | --- |
| `beacon enroll probe tokyo` | Print the token of a probe location |
| `beacon enroll host db-1` | Print the token of a host that sends its metrics |
| `beacon enroll heartbeat backup` | Print the token of a push monitor |
| `beacon enroll rules vmalert-2 -rotate` | Print the token of a rule engine. `-rotate` replaces the one there is, for the others too |

<CliHelp of="enroll" />

## Configuration {#config}

| Command | What it does |
| --- | --- |
| `beacon config export backup` | Write the monitoring configuration to a folder, as [YAML](catalogue.md) |
| `beacon config import backup -dry-run` | Replace them with a folder's. `-dry-run` only says what would change |
| `beacon config history` | List the changes with their versions |
| `beacon config revert 41` | Go back to a version |
| `beacon config rules-token` | Print the rule engine's token. `-rotate` makes a new one |
| `beacon config recipients set Alice -feishu ou_…` | Add a [recipient](config.md) of alerts, or change their IDs: `-feishu`, `-telegram`, `-slack`. `-` clears one |
| `beacon config recipients list` | List the recipients |
| `beacon config recipients remove Alice` | Remove one |

<CliHelp of="config" />

### Set up by a script {#config-script}

The recipients are set here because no token may choose them. Set them first, even before their chat exists. A token with the scopes `config:write` and `accounts:write` then changes the other [settings](config.md) and adds the notification channels over the [REST API](api.md).

## Silences {#silence}

| Command | What it does |
| --- | --- |
| `beacon silence create -matchers service=shop -duration 2h -comment "new release"` | Silence the alerts that match for the time given. A matcher is a label with `=`, `!=`, `=~` or `!~` and a value |
| `beacon silence create -alert ID -duration resolved -comment "new disk on its way"` | Silence one alert until it resolves, for at most 30 days. With a time such as `2h`, at most 24 hours |
| `beacon silence list` | List the silences |
| `beacon silence expire ID` | End one |

<CliHelp of="silence" />

## Vault {#vault}

| Command | What it does |
| --- | --- |
| `beacon vault import -collection Ops -format bitwarden_json export.json` | Import a file into a collection |
| `beacon vault export -collection Ops -password-file password -out ops.json` | Export a collection, sealed with a password |
| `beacon vault purge` | Delete now what has been in the trash for 30 days, and expired Sends |
| `beacon vault run -env PGPASSWORD="Shop database" -- psql -h db.example.com` | [Run a program](vault.md#vault-run) with a secret in its environment. It runs on any computer, after `beacon login` or with an agent's token |
| `beacon vault run -file KEY="Deploy key" -- sh -c 'ssh -i "$KEY" web-1.example.com'` | The same with the secret in a temporary file |

<CliHelp of="vault" />

Formats: `bitwarden_json`, `bitwarden_csv`, `1password_1pux`, `1password_1pif`, `1password_csv`, `apple_csv`, `avira_csv`, `buttercup_csv`, `chrome_csv`, `codebook_csv`, `dashlane_csv`, `delinea_csv`, `enpass_json`, `firefox_csv`, `kaspersky_txt`, `keepass_xml`, `keepass1_xml`, `keepassxc_csv`, `keeper_csv`, `lastpass_csv`, `logmeonce_csv`, `msecure_csv`, `myki_csv`, `netwrix_csv`, `nordpass_csv`, `padlock_csv`, `passbolt_csv`, `passman_json`, `passwordboss_json`, `passworddepot_xml`, `protonpass_csv`, `protonpass_json`, `psono_json`, `pwsafe_xml`, `roboform_csv`, `safeincloud_xml`, `stickypassword_xml`, `truekey_csv`, `zohovault_csv`.

## Sign in on another computer {#login}

`beacon vault run` works away from Beacon's host, as an agent signed in there.

| Command | What it does |
| --- | --- |
| `beacon login https://beacon.example.com` | Sign this computer's command line in as an agent. You choose the agent in the browser, and for how long |
| `beacon login https://beacon.example.com -agent claude` | The same, with that agent chosen on the page |
| `beacon login https://beacon.example.com -no-browser` | Print the page's address and open nothing |
| `beacon logout` | End the sign-in. Give the address when there are several |

With `BEACON_URL` and an agent's token in `BEACON_TOKEN`, that token is used instead.

<CliHelp of="login logout" />

## Storage {#storage}

| Command | What it does |
| --- | --- |
| `beacon storage check` | Check the database |
| `beacon storage migrate -to postgres -postgres-dsn-file dsn` | Copy the SQLite database to PostgreSQL. Stop the service first |
| `beacon audit verify` | Check that the audit log and the sign-in log were not altered. Exits with 1 when either was |

<CliHelp of="storage audit" />

## Drill {#drill}

| Command | What it does |
| --- | --- |
| `beacon drill fail 15m` | Let the test address `/drill/healthz` fail, to see the alerts arrive |
| `beacon drill status` | Show whether a drill runs |
| `beacon drill off` | End it |
| `beacon healthcheck` | Exit with 0 when the service answers |
| `beacon version` | Print the version |

<CliHelp of="drill healthcheck version" />

## beacon serve {#serve}

The command the container runs when it starts. Every other setting is in the [console](config.md).

| Flag | Variable | Default | What it is |
| --- | --- | --- | --- |
| `-data-dir` | `BEACON_DATA_DIR` | `/var/lib/beacon` | The directory with the database, `master.key` and the recordings |
| `-listen` | `BEACON_LISTEN` | `:17001` | The console, the REST API and MCP |
| `-gateway-listen` | `BEACON_GATEWAY_LISTEN` | `:17006` | The [address for machines](api.md#the-gateway), or `off` |
| `-ssh-listen` | `BEACON_SSH_LISTEN` | `:17002` | SSH, or `off` |
| `-storage` | `BEACON_STORAGE_DRIVER` | `sqlite` | `sqlite` or `postgres` |
| `-postgres-dsn-file` | `BEACON_POSTGRES_DSN_FILE` | | The file with PostgreSQL's connection string |
| `-ha` | `BEACON_HA` | `false` | Share a lease with a standby, on PostgreSQL |
| `-ha-name` | `BEACON_HA_NAME` | `beacon` | The lease's name, the same on both |
| `-ha-id` | `BEACON_HA_ID` | Host name, process and a random part | This instance's name |

### First start {#first-start}

These set the first values of a new Beacon. After that, change them in the [console](config.md). The last four can also be read from a file, with `_FILE` after the name.

| Variable | What it sets |
| --- | --- |
| `BEACON_PUBLIC_URL` | `public_url` |
| `BEACON_SSH_PUBLIC_ADDRESS` | `ssh.public_address` |
| `BEACON_TRUSTED_PROXIES` | `trusted_proxies`, separated by commas |
| `BEACON_LANGUAGE` | `language` |
| `BEACON_TIMEZONE` | `timezone` |
| `BEACON_BUILTIN_PROBE` | `builtin_probe.enabled`, `on` or `off` |
| `BEACON_VM_URL` | `victoriametrics.url` |
| `BEACON_VM_USER` | `victoriametrics.username` |
| `BEACON_VM_PASSWORD` | `secrets.victoriametrics_password` |
| `BEACON_RULES_TOKEN` | The rule engine's token, at least 24 characters |
| `BEACON_SSH_HOST_KEY` | The SSH host key of an earlier installation |
| `BEACON_SSH_CA_KEY` | The key its machines trust |

## beacon-probe {#beacon-probe}

Runs at each [probe location](../guide/probes.md).

| Command | What it does |
| --- | --- |
| `beacon-probe agent -gateway https://metrics.example.com` | Check what Beacon asks for and send the results |
| `beacon-probe run -modules modules.yml http_2xx https://shop.example.com` | Check once and print the result |
| `beacon-probe check -modules modules.yml` | Check a module file |
| `beacon-probe serve -modules modules.yml` | Answer `/probe` and `/metrics`, for a Prometheus of your own |
| `beacon-probe version` | Print the version |

| Flag | Default | What it is |
| --- | --- | --- |
| `-gateway` | | Beacon's address for machines |
| `-token-file` | `/etc/beacon-probe/token` | The token from `beacon enroll probe` |
| `-interval` | `1m` | How often to check |
| `-state` | `/var/lib/beacon-probe` | What waits to be sent while Beacon cannot be reached, 64 MB at most |
| `-textfile` | `/var/lib/beacon-probe/textfile` | A folder of `*.prom` files to send along |
| `-secrets-dir` | `/etc/beacon-probe/secrets` | The files that modules name in `password_file` and the like |
| `-docker-host` | `unix:///var/run/docker.sock` | [Docker](monitors.md#docker). Also `BEACON_PROBE_DOCKER_HOST` |
| `-browser` | | [Chromium](monitors.md#browser). Also `BEACON_PROBE_BROWSER` |
| `-tailscale-socket` | Its usual place | [Tailscale](monitors.md#tailscale). Also `BEACON_PROBE_TAILSCALE_SOCKET` |
| `-listen` | `127.0.0.1:17009` | `/healthz` and `/metrics` of the probe |
| `-proc` | `/proc` | Where the host's metrics are read |
| `-modules` | `/etc/beacon-probe/modules.yml` | The module file of `run`, `check` and `serve` |
| `-screenshot` | | With `run`: the file for what the browser saw, a JPEG |

## beacon-oncall {#beacon-oncall}

Runs on the agent's computer and starts the agent when an alert fires. Its [flags](webhooks.md#beacon-oncall) are on the Webhooks page. `beacon-oncall check` tests its credentials before the first alert, and exits with 1 when one does not work.

| Flag of `check` | What it is |
| --- | --- |
| `-url` | Beacon's address |
| `-owner` | The person the agent acts for |
| `-agent` | The agent's name |
| `-agent-token-file` | The file with its token |
| `-machine` | A machine it may use |
| `-reporter` | The name of the token that reports how a run went |
| `-report-token-file` | The file with that token |
| `-hook` | A healing rule to check too |
| `-chat` | With `-hook`: where its alerts must go |
