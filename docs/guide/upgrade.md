# Upgrade

## To a new version {#new-version}

1. Read the [changelog](../changelog.md), then [back up](backup.md).

2. In the folder with `compose.yaml`, run:

   ```bash
   curl -fsSLO https://beacon.openlinkos.com/compose.yaml
   docker compose pull && docker compose up -d
   ```

3. See the version:

   ```bash
   docker compose exec beacon beacon version
   ```

If `.env` has a line with `BEACON_VERSION`, delete it first. Keep changes of your own in `compose.override.yaml`: the new file replaces `compose.yaml`.

The restart takes seconds and ends open logins. Probe locations send their results of that time afterwards. A scheduled job that calls its push address with `curl --retry 5` raises no false alert.

## Back to the version before {#go-back}

1. Put the old `compose.yaml` back. It is beside the backup.

2. [Restore the backup](backup.md#restore) from before the upgrade. What changed since then is lost.

## Probe locations {#probes}

Older probe locations go on working. To upgrade one:

1. Under **Monitoring › Probe locations**, open it, press **Make a new token** and copy the command.

2. On its machine, remove the old container, then run the command you copied:

   ```bash
   docker rm -f beacon-probe
   ```

## Next {#next}

- [Back up](backup.md)
- [Troubleshooting](troubleshooting.md)
