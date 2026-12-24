# Back up

There are two things to back up: Beacon's data, and `master.key`, the key file that unlocks it. Keep them apart.

## Make a backup {#steps}

Run all of these commands in the folder that holds `compose.yaml`.

1. Copy the key file out. You only need to do this once:

   ```bash
   docker compose cp beacon:/var/lib/beacon/master.key .
   ```

   ::: warning
   Keep `master.key` somewhere else, never beside the backups. If you lose it, none of the backups can be opened.
   :::

2. Back up the data:

   ```bash
   mkdir -p -m 700 backup && cp compose.yaml backup/
   docker compose stop beacon
   docker run --rm --volumes-from beacon -v "$PWD/backup":/backup alpine \
     tar -czf /backup/beacon-$(date +%F).tgz --exclude=master.key -C /var/lib/beacon .
   docker compose start beacon
   ```

3. Copy the `backup` folder to another machine. If you have a `.env`, copy that too.

The backup holds the accounts, settings, monitors, machines, vault and recordings. Beacon stops for a few seconds while it is made, which ends any open logins, so choose a quiet moment.

## Restore {#restore}

::: warning
Restoring replaces all the data Beacon has on this server with what is in the backup.
:::

1. Create a new folder and put `compose.yaml`, `.env`, `master.key` and the backup file in it. Rename the backup file to `beacon.tgz`.

2. Restore and start:

   ```bash
   docker compose up --no-start && docker compose stop beacon
   docker run --rm --volumes-from beacon -v "$PWD":/backup alpine sh -c '
     cd /var/lib/beacon && test -s /backup/master.key && tar -tzf /backup/beacon.tgz >/dev/null &&
     rm -rf ./* && tar -xzf /backup/beacon.tgz && cp /backup/master.key . && chown -R 65532:65532 .'
   docker compose up -d
   ```

If Beacon does not start and its log says `master key is invalid`, this `master.key` does not belong to this backup. Replace it with the right one and run step 2 again.

## Check that a backup works {#check}

Having a backup does not mean it works. It is worth restoring one on another machine to find out. After the restore, check the database first:

```bash
docker compose exec beacon beacon storage check
```

Then sign in with your usual account, open an item in the vault and replay a session. If all three work, the backup is good.

While you test, the original Beacon is still running, so both of them check your services and both send alerts. Run `docker compose down` on the test machine as soon as you have finished.

## Monitoring history {#metrics}

The history of uptime and response times is kept in a separate volume, which the backup above does not include. Beacon works without it, but after a restore those figures start from zero. To keep them, back up that volume as well:

```bash
docker compose stop victoriametrics
docker run --rm -v beacon_victoriametrics-data:/storage -v "$PWD/backup":/backup alpine \
  tar -czf /backup/metrics-$(date +%F).tgz -C /storage .
docker compose start victoriametrics
```

To restore it, rename that file to `metrics.tgz`, put it in the folder that holds `compose.yaml`, and run:

```bash
docker compose stop victoriametrics
docker run --rm -v beacon_victoriametrics-data:/storage -v "$PWD":/backup alpine \
  sh -c 'rm -rf /storage/* && tar -xzf /backup/metrics.tgz -C /storage'
docker compose start victoriametrics
```

## Next {#next}

- [Monitor whether the nightly backup ran](monitors.md#push)
- [Upgrade to a new version](upgrade.md)
