# Back up

## Back up {#steps}

Run these in the folder with `compose.yaml`.

1. Take the key file out, once:

   ```bash
   docker compose cp beacon:/var/lib/beacon/master.key .
   ```

   Keep `master.key` somewhere else, never beside the backups. Without it a backup cannot be opened.

2. Back up:

   ```bash
   mkdir -p -m 700 backup && cp compose.yaml backup/
   docker compose stop beacon
   docker run --rm --volumes-from beacon -v "$PWD/backup":/backup alpine \
     tar -czf /backup/beacon-$(date +%F).tgz --exclude=master.key -C /var/lib/beacon .
   docker compose start beacon
   ```

3. Copy the folder `backup` and `.env` to another machine.

A backup holds the accounts, settings, monitors, machines, vault and recordings. Beacon stops for a few seconds, which ends open logins.

## Restore {#restore}

1. In a new folder, put `compose.yaml`, `.env`, `master.key` and the backup, renamed `beacon.tgz`.

   On the server it came from, delete the present data first:

   ```bash
   docker compose down && docker volume rm beacon_beacon-data
   ```

2. Restore and start:

   ```bash
   docker compose up --no-start
   docker run --rm --volumes-from beacon -v "$PWD":/backup alpine sh -c '
     cd /var/lib/beacon && tar -xzf /backup/beacon.tgz &&
     cp /backup/master.key . && chown -R 65532:65532 .'
   docker compose up -d
   ```

## Check it {#check}

```bash
docker compose exec beacon beacon storage check
```

Then sign in with the account you had, open an item in the vault and replay a session. If all three work, the backup is good.

When you try a restore on another machine while the first Beacon still runs, both send alerts. Run `docker compose down` there when you have finished.

## Monitoring history {#metrics}

Uptime and response times are in a volume of their own. Without a backup of it, they start afresh after a restore.

```bash
docker compose stop victoriametrics
docker run --rm -v beacon_victoriametrics-data:/storage -v "$PWD/backup":/backup alpine \
  tar -czf /backup/metrics-$(date +%F).tgz -C /storage .
docker compose start victoriametrics
```

## Next {#next}

- [Watch the nightly backup](monitors.md#push)
- [Upgrade](upgrade.md)
