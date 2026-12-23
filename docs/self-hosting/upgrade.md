# Upgrades

Upgrading and rolling back are both a change to the version in `.env` and a run of `install.sh`.

The examples assume the reference deployment from [On a server](install.md), run from `/opt/beacon` on the centre.

## What an upgrade touches, what it keeps

| Changes | Stays |
| --- | --- |
| The `beacon` container, recreated on the image named by `BEACON_VERSION` in `.env` (`ghcr.io/openlinkos/beacon:vX.Y.Z`) | `master.key`, `beacon.db`, `recordings/` and `vault-attachments/` in the `beacon-data` volume: accounts, agents and tokens, settings and their secrets, the catalogue and the monitors (they live in that database), alert groups, the vault, the audit log |
| VictoriaMetrics, vmalert and Caddy, only when you take a new `compose.yaml`: their images are pinned by digest and move with the repository | `/opt/beacon`: `.env`, `secrets/`, `catalog/`, `monitors/` are yours; the upgrade does not write them |
| | The `victoriametrics-data` and `caddy-data` volumes |

The first start of a new version migrates the database. There is nothing to run by hand.

While it upgrades:

- **The interruption is the container being recreated.** That takes seconds, and ends open SSH sessions. What they did up to that point is on record.
- **No probe results are lost.** While the gateway is down, each probe queues its results on disk, up to 64 MB, and sends them when it answers again.
- **Alert groups survive the restart.** Firing alerts are still in `list_alerts` after it.

### From a version before the SQL database

0.3.0-rc.16 and earlier keep their state in a bbolt file, `status.db`. The first start of a newer version moves that file into `beacon.db`, in one transaction. It checks every bucket's count before it commits, and renames the old file `status.db.pre-sql`.

To go back:

1. Stop Beacon.
2. Rename `status.db.pre-sql` to `status.db`.
3. Delete `beacon.db` with its `-wal` and `-shm` files.
4. Start the older version.

Nothing written after the upgrade is kept.

### To a compose file with a fixed subnet {#to-a-compose-file-with-a-fixed-subnet}

The reference `compose.yaml` gives its network a fixed subnet. The first run of `install.sh` with that file finds the older network without it and recreates it. The four containers stop for that moment, and the volumes stay. Set the `trusted_proxies` setting to `172.30.17.10` with it (**Trusted proxies** in **System settings › General**, or `PATCH /api/v1/settings/general`); a centre still trusting `172.16.0.0/12` trusts every container on the network.

### From 0.3.0-rc.51 or earlier {#to-database-settings}

From 0.3.0-rc.52, Beacon reads no `config.yaml`, no `*_file` secrets and no `-config` flag: its settings and secrets live in its database. The old file's settings do not move by themselves. The first start that finds no settings in the database takes its first values from `BEACON_*` environment variables ([Startup flags](configuration.md#startup-flags-and-seed-variables)), and makes what it is not given: the SSH channel's keys and the rules token among them.

What you do:

1. **Keep the SSH channel's keys and the rules token.** Otherwise Beacon makes new ones, and every machine has to be given the new certificate authority. Before the first start of the new release, give the `beacon` service in the new `compose.yaml` the old secret files, and name them:

   ```yaml
       environment:
         BEACON_SSH_HOST_KEY_FILE: /etc/beacon/secrets/ssh-host-key
         BEACON_SSH_CA_KEY_FILE: /etc/beacon/secrets/ssh-ca-key
         BEACON_RULES_TOKEN_FILE: /etc/beacon/secrets/rules-token
       volumes:
         - ./secrets:/etc/beacon/secrets:ro
   ```

   Use the files your `config.yaml` named in `ssh.host_key_file`, `ssh.ca_key_file` and `rules.token_file`. The two SSH keys are taken only together. With a password on VictoriaMetrics, add `BEACON_VM_USER` and `BEACON_VM_PASSWORD_FILE`. These are read on that first start only.
2. **Upgrade** as [below](#upgrade-the-centre). `beacon ssh status` then names the host key your machines already pin.
3. **Enter the rest of `config.yaml` in the settings**:
   - the recipients (`feishu.on_call`) and escalation in **Monitoring › Notification rules**;
   - the Feishu app and group bot, Pushover and Bark in **Monitoring › Notification channels**;
   - the healing rules (`agents`) in **Monitoring › Self-healing**;
   - branding and healthchecks.io in **System settings › General**;
   - the SSH channel's retention and recordings in **Bastion › SSH access**.

   Keys the forms do not show, such as `links`, `routing` and the rest of `feishu`, go in with `PATCH /api/v1/settings/{section}` or `PUT /api/v1/settings` ([System settings](../reference/config.md) lists every key and its section). Add the old notification webhook and Slack destinations as [notification channels](../guide/monitoring.md#channels).
4. **Tidy up** once the settings are in: remove the three variables and the `secrets` mount from the `beacon` service, and keep `config.yaml` and the old secret files only as long as you need them. vmalert keeps reading `secrets/rules-token`, which `install.sh` writes.

### From 0.3.0-rc.53 or earlier {#to-monitors}

The first start of a release with monitors changes the configuration once. What moves by itself:

- **Target sets, the module file and heartbeats become monitors**, as one change in `beacon config history` (`heartbeats, target sets and modules became monitors`). A service with one target keeps its name as the monitor's id, so status pages, silences and alert history still find it. A heartbeat becomes a push monitor of its name ([Push monitors](../guide/heartbeats.md#heartbeats)).
- **The notification webhook and Slack settings become default [notification channels](../guide/monitoring.md#channels)** with the same address and secret. While the older setting is still set, Beacon keeps sending through it and the channel stays quiet.

  Clear the setting (**Clear old setting** on the channel, under **Monitoring › Notification channels**, or `PATCH /api/v1/settings/alerting` with its secrets as `""`) to let the channel take over. Receivers of the signed webhook then get the channel's payload, `version` 2: `delivery`, `event`, `at`, `title`, `text` and `alert` (`id`, `episode`, `severity`, `monitor`, `service`, `reason`, `url`). Update them before you clear the setting.
- **Team credentials become vault items**, keeping their ids and their agents' grants, each in a collection named after its old vault ([The vault](../guide/vault.md)). The rollback anchor stays at `team-credentials/epochs` in the data directory.
- **Each token's, agent's and person's own machine list becomes an access rule of its own** ([Access rules](../reference/permissions.md#access-rules)). `-machines` on `beacon agent add` and `beacon token create` still sets it.

What you do:

1. **Take the new deployment files, `rules/` above all** (step 2 below). Beacon now raises `ServiceDown`, `ServiceDegraded`, `MainlandPathDegraded`, `CertificateExpiring` and `DomainExpiring` itself, and older rules left in `rules/` would raise the same alerts a second time. The new `compose.yaml` mounts `monitors/` where it mounted `targets/`.
2. **Keep the configuration as files**, if you keep it in git: export it once the upgrade is done, and replace `catalog/` and `targets/` with what it writes.

   ```bash
   docker exec beacon beacon config export /var/lib/beacon/export
   sudo docker cp beacon:/var/lib/beacon/export/. /opt/beacon/
   sudo mv /opt/beacon/targets /opt/beacon/targets.pre-monitors
   ```

3. **Move jobs to push monitors' tokens** when convenient (`POST /api/v1/monitors/{id}/push-token`). Heartbeat tokens and `beacon-heartbeat` keep working meanwhile.

To go back across this release, [restore the backup](backup.md#restore) taken before it: an older release does not read monitors, channels, vault items or access rules.

### To explicit machine access {#to-explicit-machine-access}

The first start of a version with explicit machine access moves every credential to it, once: [Machine access](../reference/permissions.md#machine-access) says what each keeps. A version from before, started on this database afterwards, reaches no machine with any token, agent or OAuth sign-in. People there reach machines as their role allows.

With high availability, run both instances of a primary/standby pair on the same version, and upgrade them together. An older instance that takes the lease afterwards reaches no machine with any credential.

## Pick a version

- The [changelog](../changelog.md) says what each release changes. The [releases page](https://github.com/openlinkos/beacon/releases) lists the tags. Pre-releases carry `-rc.N`.
- Only the latest minor release and its release candidates receive fixes, as the [security policy](https://github.com/openlinkos/beacon/blob/main/SECURITY.md) says. Move to the newest tag rather than an older minor.

## Upgrade the centre

1. **Back up the state first**: the four steps in [Backup and restore](backup.md#back-up).

2. **Take the deployment files of the release.** This is recommended. Keep a copy of `/opt/beacon` for the way back. Then, in the clone you installed from:

   ```bash
   sudo cp -a /opt/beacon /opt/beacon.bak
   cd beacon/deploy
   git fetch --tags && git checkout vX.Y.Z        # or: git pull, to follow main
   sudo cp -a install.sh compose.yaml Caddyfile .env.example /opt/beacon/
   sudo cp -a metrics rules runbooks probe /opt/beacon/
   ```

   `catalog/` and `monitors/` are not copied over. `git diff vOLD..vX.Y.Z -- catalog monitors` shows what changed in the starter files, should you want to carry it into yours.

3. **Raise the version** in `.env`:

   ```bash
   cd /opt/beacon
   sudo sed -i 's/^BEACON_VERSION=.*/BEACON_VERSION=vX.Y.Z/' .env
   ```

4. **Run the installer**, which is safe at any time:

   ```bash
   sudo ./install.sh
   ```

   It pulls the new image, validates the compose file, the Caddyfile and the rules, and recreates the Beacon container. A file that does not validate stops the upgrade before the running service is touched. You should see it end with `Beacon is up (…s)`.

5. **Check** the version, the containers and the state:

   ```bash
   docker exec beacon beacon version   # beacon X.Y.Z (…)
   docker compose ps                   # four containers, healthy
   docker exec beacon beacon config history
   ```

   `config history` should list the versions from before the upgrade. To check that alerts are delivered, run a drill: `docker exec beacon beacon drill fail 15m` ([Rehearse an outage](../guide/drills.md)).

## Centre first, then the probes

Upgrade the centre first, and the probe locations whenever convenient: an older `beacon-probe` keeps working against a newer centre.

On the probe machine, run `sh probe/install.sh -gateway … -version vX.Y.Z` ([Probe locations](probes.md)). It is idempotent, and restarts the service only if the binary changed.

## Roll back

1. **Put the previous tag back** and run the installer again:

   ```bash
   sudo sed -i 's/^BEACON_VERSION=.*/BEACON_VERSION=vOLD/' .env
   sudo ./install.sh
   ```

2. **Check whether the database can be used as it is.** An older release ignores the fields a newer one wrote, so usually nothing is needed. Two exceptions:
   - going back to a version from before monitors ([From 0.3.0-rc.53 or earlier](#to-monitors)) needs the backup;
   - going back to a version from before explicit machine access leaves every token, agent and OAuth sign-in without SSH machines until you upgrade again ([To explicit machine access](#to-explicit-machine-access)). Credentials that version creates or changes reach no machine after the next upgrade until they are given access again.
3. **Put back the deployment files**, if you took new ones in step 2 of [Upgrade the centre](#upgrade-the-centre), and run the installer again: `sudo cp -a /opt/beacon.bak/. /opt/beacon/`, then `sudo ./install.sh`.
4. **Beyond that**, [restore from the backup](backup.md#restore).

## What next

- [Backup and restore](backup.md)
- [Troubleshooting](troubleshooting.md)
