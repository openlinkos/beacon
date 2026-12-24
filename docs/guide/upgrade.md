# Upgrade

## Upgrade to a new version {#new-version}

Check two things before you upgrade:

- If `.env` has a `BEACON_VERSION` line, delete it, or you stay on the old version.
- The new `compose.yaml` overwrites any changes you made to the old one. Keep them in `compose.override.yaml`.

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

Beacon restarts for a few seconds during the upgrade, which ends any open sessions on machines. Probe locations send the results from those seconds afterwards. A scheduled job that calls its push address with `curl --retry 5` raises no false alert because of this restart.

## Go back to the previous version {#go-back}

1. Put back the `compose.yaml` from before the upgrade. The backup copied it into the `backup` folder.

2. [Restore the backup](backup.md#restore) you made before the upgrade.

::: warning
Everything changed since the upgrade is lost.
:::

## Upgrade probe locations {#probes}

Older probe locations keep working after Beacon is upgraded, so they need not be upgraded at the same time. To upgrade one:

1. Open **Monitoring › Probe locations**, open the location, click **Make a new token** and copy the command it shows.

2. On the location's machine, remove the old container, then run the command you copied:

   ```bash
   docker rm -f beacon-probe
   ```

## Next {#next}

- [Back up your data](backup.md)
- [Fix a problem after upgrading](troubleshooting.md)
