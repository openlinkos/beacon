# Run on PostgreSQL

Beacon keeps its state in SQLite by default. Move it to PostgreSQL when:

- you already run PostgreSQL and want Beacon's state with the rest;
- you want a managed database or point-in-time recovery;
- you want the [primary/standby pair](#a-primary-and-a-standby).

`master.key` and the recordings stay in the data directory.

The examples assume the reference deployment from [On a server](install.md), run from `/opt/beacon` as root.

## Prepare the database {#prepare-the-database}

Beacon needs PostgreSQL 14 or later, and a database and a role of its own. It makes its tables itself on the first start.

```sql
CREATE ROLE beacon LOGIN PASSWORD 'a long random password';
CREATE DATABASE beacon OWNER beacon;
```

**If you have no PostgreSQL yet**, one beside Beacon in the same compose file does. Its port stays on the compose network, and its data gets a volume of its own:

```yaml
services:
  postgres:
    container_name: beacon-postgres
    image: postgres:17-alpine
    restart: unless-stopped
    environment:
      POSTGRES_USER: beacon
      POSTGRES_DB: beacon
      POSTGRES_PASSWORD_FILE: /run/secrets/postgres-password
    volumes:
      - postgres-data:/var/lib/postgresql/data
      - ./secrets/postgres-password:/run/secrets/postgres-password:ro
    healthcheck:
      test: [CMD, pg_isready, -U, beacon, -d, beacon]
      interval: 10s
    mem_limit: 512m

volumes:
  postgres-data:
```

Write its password to a file, then start it:

```bash
cd /opt/beacon
PASSWORD=$(openssl rand -hex 32)
(umask 077 && printf '%s' "$PASSWORD" > secrets/postgres-password)
docker compose up -d postgres
```

**Put the connection string in a file.** Beacon reads it from a file, never from an argument or the database, and never writes it to a log or an error. Put it in the secrets directory, readable by Beacon's user (uid 65532) alone. `$PASSWORD` is the role's password:

```bash
cd /opt/beacon
printf 'postgres://beacon:%s@postgres:5432/beacon?sslmode=disable\n' "$PASSWORD" > secrets/postgres-dsn
chown 65532:65532 secrets/postgres-dsn && chmod 0400 secrets/postgres-dsn
```

`sslmode=disable` suits a database on the same compose network, whose traffic never leaves the machine. A database elsewhere takes `sslmode=verify-full`.

## Move the state {#move-the-state}

The move copies the SQLite database into the empty PostgreSQL one, in a single transaction. It checks the counts before it commits, and adds a record to the audit chain noting the import. The SQLite file is left as it was.

Stop Beacon for the move. While it is down, each probe queues its results on disk and sends them when the gateway answers again.

1. **Give Beacon the file.** In `compose.yaml`, mount it into the `beacon` service, beside the data volume:

   ```yaml
       volumes:
         - ./secrets/postgres-dsn:/run/secrets/postgres-dsn:ro
   ```

2. **Stop Beacon and move:**

   ```bash
   docker compose stop beacon
   docker compose run --rm --no-deps beacon storage migrate -to postgres -postgres-dsn-file /run/secrets/postgres-dsn
   ```

   It answers `moved /var/lib/beacon/beacon.db into postgres postgres:5432/beacon: N entries across the buckets, the audit log newest …`. A PostgreSQL database that holds anything already is refused.

3. **Switch the driver** with two lines in the `beacon` service's `environment` in `compose.yaml`, and start Beacon:

   ```yaml
         BEACON_STORAGE_DRIVER: postgres
         BEACON_POSTGRES_DSN_FILE: /run/secrets/postgres-dsn
   ```

   ```bash
   docker compose up -d beacon
   ```

## Check it {#check-it}

```bash
docker exec beacon beacon storage check
docker exec beacon beacon audit verify
```

The first command reads every table and verifies the audit chain. The second walks the chain. Both should report it whole, with the import's record the newest.

## Roll back {#roll-back}

Remove the two variables from `compose.yaml` and run `docker compose up -d beacon`. Beacon serves the SQLite file as it was at the move. What was written to PostgreSQL since is not in it.

## Back up {#back-up}

Take a dump with `pg_dump` instead of the SQLite file of [Backup and restore](backup.md). Beacon keeps running:

```bash
docker compose exec -T postgres pg_dump -U beacon -Fc beacon > /opt/beacon-backups/beacon-$(date +%F).dump
```

The `beacon-data` volume still holds `master.key`, and the sessions' recordings unless they are in a bucket (`ssh.recordings: s3`). Back it up as before.

To restore:

1. Start Beacon's PostgreSQL empty.
2. `pg_restore -U beacon -d beacon` the dump into it.
3. Start Beacon.

## A primary and a standby {#a-primary-and-a-standby}

On PostgreSQL, two Beacon instances on two machines can share the state. The one holding a lease in the database is the primary. The other takes over when the lease expires, about 15 seconds after the primary stops renewing it. An instance that loses the lease closes every SSH session and tool call it has open; they have to connect again. Sessions that were open on an instance that crashed get their end on record when that instance is the primary again.

Both instances need:

- the same `master.key`, which seals the settings in the shared database;
- the same connection string;
- the recordings in one bucket.

Each runs `beacon serve` with `-ha` (or `BEACON_HA=true`) and an `-ha-id` of its own. The bucket is set once, in the shared settings: **Recordings go to** S3-compatible storage in **Bastion › SSH access**, or `ssh.recordings: s3` with `PATCH /api/v1/settings/ssh` ([System settings](../reference/config.md#the-ssh-channel)).

The load balancer in front sends traffic to whichever answers `/healthz` with 200. A token revoked or changed on the primary takes effect on the standby at once.

The [vault](../guide/vault.md) is not available with `-ha`. Export what it holds first.

## What next {#what-next}

- [Backup and restore](backup.md)
- [Upgrades](upgrade.md)
