# Deployment

## Requirements {#requirements}

| | |
| --- | --- |
| System | Docker Engine on Linux, or Docker Desktop |
| Docker Compose | 2.24 or later, as `docker compose version` shows |
| Processor and memory | 2 CPUs, 4 GB. The containers' memory limits: Beacon 512 MB, VictoriaMetrics 1 GB, Caddy 128 MB |

Each [release](https://github.com/openlinkos/beacon/releases) carries `compose.yaml` too, with its checksum in `SHA256SUMS`.

## Variables {#variables}

Write them into `.env` beside `compose.yaml`, then run `docker compose up -d`.

| Variable | Default | For |
| --- | --- | --- |
| `BEACON_PUBLIC_URL` | `http://localhost:17001` | The address Beacon is opened at |
| `BEACON_SSH_PUBLIC_ADDRESS` | The host of `BEACON_PUBLIC_URL`, port 17002 | The address people's own ssh connects to |
| `BEACON_TRUSTED_PROXIES` | `docker` | [Trusted proxies](#trusted-proxies), separated by commas |
| `BEACON_BIND` | `127.0.0.1` | The address port 17001 listens on |
| `BEACON_VERSION` | The version `compose.yaml` was made for | The version of Beacon's image |
| `COMPOSE_PROFILES` | none | `https` starts the Caddy in the file |
| `CADDY_SITES` | `BEACON_PUBLIC_URL` | Every address Caddy serves, separated by commas, such as `https://beacon.example.com, https://status.example.com` |
| `BEACON_STORAGE_DRIVER` | `sqlite` | `sqlite` or `postgres` |
| `BEACON_POSTGRES_DSN_FILE` | none | The file with PostgreSQL's connection string |
| `BEACON_HA`, `BEACON_HA_ID`, `BEACON_HA_NAME` | off | [A standby](#standby) |

When one of the first three changes, the next start writes it into the system settings. What you change in the console stays until the variable changes again.

These are read on the first start only. Change them in the console afterwards:

| Variable | For |
| --- | --- |
| `BEACON_LANGUAGE`, `BEACON_TIMEZONE` | The language (`zh` or `en`) and time zone of alerts and messages. Without them, you choose when you make the first account |
| `BEACON_BUILTIN_PROBE` | `off`: Beacon itself checks no monitors |
| `BEACON_VM_URL`, `BEACON_VM_USER`, `BEACON_VM_PASSWORD` | The address, username and password of [VictoriaMetrics](#victoriametrics) |
| `BEACON_SSH_HOST_KEY`, `BEACON_SSH_CA_KEY` | An SSH host key and certificate authority key you have already. Give both |
| `BEACON_RULES_TOKEN` | A rule engine's token you have already |

Add `_FILE` to the name of a password, key or token to read it from a file.

## Ports {#ports}

| Port | Listens on | For |
| --- | --- | --- |
| 17001 | `127.0.0.1` | The console, API, MCP, kubectl, status pages, probe locations and push monitors |
| 17002 | Every address | SSH |
| 80, 443, 443/udp | Every address, with `https` | Caddy |
| 17006 | Not published | Metrics queries with a `metrics:read` token |
| 8428 | Not published | VictoriaMetrics |

Through a reverse proxy, `/metrics` returns 404 and `/readyz` gives no reasons. Requested directly at `http://127.0.0.1:17001` on the server, both answer in full.

## Trusted proxies {#trusted-proxies}

Beacon reads the visitor's real address from what a proxy forwards, and trusts only the proxies listed here. `docker` stands for the networks of Beacon's container, which includes a proxy on the same server.

For a proxy on another machine:

```bash
BEACON_BIND=10.0.0.5
BEACON_TRUSTED_PROXIES=docker, 10.0.0.9
```

`10.0.0.5` is this server's private address and `10.0.0.9` the proxy's. Do not open 17001 like this with Docker Desktop or rootless Docker: visitors could claim any address.

The proxy must pass `Host` unchanged, give the visitor's address in `X-Forwarded-For`, and allow WebSockets and request bodies of 32 MB.

## Volumes {#volumes}

| Volume | Holds |
| --- | --- |
| `beacon_beacon-data` | The database `beacon.db`, the key file `master.key`, recordings in `recordings/`, the vault's attachments in `vault-attachments/`. [Back it up](../guide/backup.md) |
| `beacon_victoriametrics-data` | 400 days of monitoring history |
| `beacon_caddy-data` | Certificates, obtained again if lost |

## PostgreSQL {#postgresql}

You need PostgreSQL 14 or later, with a database of its own for Beacon and the role that owns it.

1. Make `compose.override.yaml`:

   ```yaml
   services:
     beacon:
       environment:
         BEACON_STORAGE_DRIVER: postgres
         BEACON_POSTGRES_DSN_FILE: /run/secrets/postgres-dsn
       secrets: [postgres-dsn]
   secrets:
     postgres-dsn:
       environment: POSTGRES_DSN
   ```

2. Write the connection string into `.env`:

   ```bash
   POSTGRES_DSN=postgres://beacon:PASSWORD@db.example.com:5432/beacon?sslmode=verify-full
   ```

3. If Beacon already runs on SQLite, move its data first. The PostgreSQL database must be empty:

   ```bash
   docker compose stop beacon
   docker compose run --rm beacon storage migrate -to postgres -postgres-dsn-file /run/secrets/postgres-dsn
   ```

4. Run `docker compose up -d`.

Back up [the volume](../guide/backup.md) as before, with the key file and the recordings in it, and then the database with `pg_dump`. The vault does not open on a database older than the volume. To restore, stop Beacon, put the database back, then the volume.

## Standby {#standby}

Two servers share one PostgreSQL. About 15 seconds after the primary stops, the standby takes over.

| Both need | |
| --- | --- |
| The same `master.key` | Copied into the standby's volume |
| The same connection string | As above |
| The same bucket for recordings | Under **Bastion › SSH access**, keep recordings in S3-compatible storage |
| `BEACON_HA=true` | In `.env` |
| A `BEACON_HA_ID` of its own | Such as `a` and `b` |

Have the load balancer in front send requests to the server whose `/healthz` answers 200. Open sessions and tool calls end when the standby takes over; connect again. The vault cannot be used with a standby.

## External VictoriaMetrics {#victoriametrics}

Before the first start, make `compose.override.yaml`:

```yaml
services:
  beacon:
    environment:
      BEACON_VM_URL: https://metrics.example.com
    depends_on: !reset []
  victoriametrics: !reset null
```

Put the username and password into `.env` as `BEACON_VM_USER` and `BEACON_VM_PASSWORD`. After the first start, change them under **System settings › Storage**.

## vmalert {#vmalert}

Beacon evaluates [alert rules](alert-rules.md) itself, so an installation needs no vmalert. Add it to run the rules in `deploy/rules/`, or rules you already keep in rule files for it:

1. From the [deploy folder](https://github.com/openlinkos/beacon/tree/main/deploy), put `compose.vmalert.yaml`, `metrics/` and `rules/` beside `compose.yaml`. Your rules go into `rules/`.

2. Run `docker compose exec beacon beacon config rules-token` and write the token it prints into `.env`:

   ```bash
   BEACON_RULES_TOKEN=TOKEN
   COMPOSE_FILE=compose.yaml:compose.vmalert.yaml
   ```

3. Run `docker compose up -d`.

If you have a `compose.override.yaml`, add it to `COMPOSE_FILE` too. When you stop using vmalert, turn off **Warn when its Watchdog stops** under **System settings › Storage**.

## Binary deployment {#without-containers}

1. Download `beacon` from the [releases](https://github.com/openlinkos/beacon/releases), for Linux or macOS on x86_64 or arm64, and [VictoriaMetrics](https://github.com/VictoriaMetrics/VictoriaMetrics/releases).

2. Start VictoriaMetrics:

   ```bash
   victoria-metrics-prod -httpListenAddr=127.0.0.1:8428 -storageDataPath=./metrics -retentionPeriod=400d
   ```

3. Start Beacon:

   ```bash
   export BEACON_DATA_DIR="$PWD/data"
   BEACON_PUBLIC_URL=http://localhost:17001 BEACON_VM_URL=http://127.0.0.1:8428 beacon serve
   ```

4. In another terminal, set the same `BEACON_DATA_DIR` and run `beacon setup`.

With a proxy on the same machine, set `BEACON_TRUSTED_PROXIES` to `127.0.0.1`. Every flag is under [Command line](cli.md).

## Migrating from install.sh {#from-install-sh}

The old files keep working: change `BEACON_VERSION` in `.env` and run `docker compose pull && docker compose up -d`.

To move to the single `compose.yaml`, [back up](../guide/backup.md) first, then work in the same folder:

1. Put the old files aside:

   ```bash
   cd /opt/beacon
   mkdir old && mv .env compose.yaml Caddyfile install.sh rules metrics secrets catalog monitors old/
   curl -fsSLO https://beacon.openlinkos.com/compose.yaml
   ```

2. Make `.env` with the two domains you had:

   ```bash
   BEACON_PUBLIC_URL=https://status.example.com
   COMPOSE_PROFILES=https
   CADDY_SITES=https://status.example.com, https://metrics.example.com
   ```

3. Start it, then remove the old network:

   ```bash
   docker compose up -d --remove-orphans
   docker network rm beacon
   ```

4. Turn off **Warn when its Watchdog stops** under **System settings › Storage**.

Accounts, machines, probe locations and open alerts are kept.

## Secret storage {#secrets}

| What | How |
| --- | --- |
| Account passwords | argon2id hash |
| Tokens, sessions, one-time links, connection tokens | SHA-256 hash, shown once when made |
| Secrets of notification channels, email and object storage | Encrypted with `master.key`, never shown again |
| The SSH host key and certificate authority key | Encrypted with `master.key` |
| Logins of clusters, databases and Telnet devices | Encrypted with `master.key`, never shown again |
| The vault's items and attachments | AES-256-GCM, with a key derived from `master.key` |
| What a Send holds | Encrypted in the browser, the key only in the link |
| Session recordings | Not encrypted, readable by Beacon's system account only |

Whoever has both `master.key` and the database can read every secret, so keep them apart. Report a security problem privately, as the [security policy](https://github.com/openlinkos/beacon/blob/main/SECURITY.md) says.
