# Upgrade

## Upgrade to a new version {#new-version}

1. Read "Before you upgrade" in the [changelog](../changelog.md), then make a [backup](backup.md).

2. In the folder with `compose.yaml`, run:

   ```bash
   curl -fsSLO https://beacon.openlinkos.com/compose.yaml
   docker compose pull && docker compose up -d
   ```

3. Check the version to confirm the upgrade:

   ```bash
   docker compose exec beacon beacon version
   ```

Two things to deal with first, if they apply to you:

- If `.env` has a `BEACON_VERSION` line, delete it. Otherwise you stay on the old version.
- If you edited `compose.yaml`, the new file overwrites your changes. Keep them in `compose.override.yaml` instead.

Beacon restarts during the upgrade, which takes a few seconds and ends any open logins. Probe locations send the results from those seconds afterwards. A scheduled job that calls its push address with `curl --retry 5` will not raise a false alert because of the restart.

## Go back to the previous version {#go-back}

1. Put back the `compose.yaml` you had before the upgrade. The backup copied it into the `backup` folder.

2. [Restore the backup](backup.md#restore) you made before the upgrade.

::: warning
After going back, everything changed since the upgrade is lost.
:::

## Upgrade probe locations {#probes}

After Beacon is upgraded, older probe locations keep working, so there is no hurry. When you want to upgrade one:

1. Open **Monitoring › Probe locations**, open the location, click **Make a new token** and copy the command it shows.

2. On the location's machine, remove the old container, then run the command you copied:

   ```bash
   docker rm -f beacon-probe
   ```

## Next {#next}

- [Back up your data](backup.md)
- [Fix a problem after upgrading](troubleshooting.md)
