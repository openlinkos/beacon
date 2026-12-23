# Back up

## Back up {#steps}

Run these in the folder with `compose.yaml`.

1. Take the key file out, once:

   ```bash
   docker compose cp beacon:/var/lib/beacon/master.key .
   ```

   ::: warning
   Keep `master.key` somewhere else, never beside the backups. Without it a backup cannot be opened.
   :::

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

2. Restore and start. This replaces any data Beacon has on the server:

   ```bash
   docker compose up --no-start && docker compose stop beacon
   docker run --rm --volumes-from beacon -v "$PWD":/backup alpine sh -c '
     cd /var/lib/beacon && test -s /backup/master.key && tar -tzf /backup/beacon.tgz >/dev/null &&
     rm -rf ./* && tar -xzf /backup/beacon.tgz && cp /backup/master.key . && chown -R 65532:65532 .'
   docker compose up -d
   ```

If Beacon does not start and its log says `master key is invalid`, `master.key` does not belong to this backup. Put the right file there and run step 2 again.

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

To put it back, name that file `metrics.tgz`, put it in the folder with `compose.yaml`, and run:

```bash
docker compose stop victoriametrics
docker run --rm -v beacon_victoriametrics-data:/storage -v "$PWD":/backup alpine \
  sh -c 'rm -rf /storage/* && tar -xzf /backup/metrics.tgz -C /storage'
docker compose start victoriametrics
```

## Next {#next}

- [Watch the nightly backup](monitors.md#push)
- [Upgrade](upgrade.md)
