---
description: "The collector Beacon installs on a machine: what it needs, what it leaves there, its account, the collection configuration and its measured cost."
pageClass: rf-page
---

# Collector

The collector is beacon-probe running on a machine. It sends the machine's [metrics](metrics.md#collector) and [security events](security-events.md) to Beacon, which installs it over the bastion's SSH and sets what it collects. The [built-in alert rules](alert-rules.md#builtin) and `MachineDown` work for every machine that has one.

The routes are under [Collectors](api.md#collectors) in the REST API.

## Requirements {#requirements}

| What | Needed |
| --- | --- |
| System | Linux with systemd, on x86_64 or aarch64 |
| Account | The machine's account in Beacon is root, or runs `sudo` without a password |
| Tools on the machine | `sha256sum`, `useradd`, `install`, `mktemp` |
| Network | The machine reaches Beacon at `gateway.public_url`, or at `public_url` when that is empty |
| In Beacon | `machines:write` with `machines:ssh`, and an access rule for the machine |

::: warning
Set `gateway.public_url` or `public_url` before the first installation. Without an address the installation answers `collector.no_address`.
:::

## Installing {#install}

`POST /machines/{name}/collector` installs the collector on one machine, and `POST /machines/collectors` with `action: install` on up to 100. Each call is a [job](api.md#jobs) that answers `202` at once. `GET /jobs/{id}` has each machine's outcome.

| Step | What Beacon does |
| --- | --- |
| 1 | Looks at the system, the architecture, systemd and root. A machine that fails here is left untouched |
| 2 | Sends the binary over SFTP to a directory of the account's own under `/tmp` |
| 3 | Copies it to `/opt/beacon-probe`, where only root writes, and checks its SHA-256 there |
| 4 | Creates the account `beacon-probe` and runs the binary once as that account |
| 5 | Asks Beacon's address from the machine, with the collector's token |
| 6 | Puts the files in place, then enables and starts `beacon-probe.service` |
| 7 | Waits five seconds to see that the service stays up |

A step that fails puts back what was there before. A machine that had no collector then has none: no service, no file and no account.

The binary is beacon-probe of Beacon's own version. For a machine of Beacon's own architecture it comes from Beacon's image. For the other architecture Beacon downloads the release over HTTPS and checks it against the release's `SHA256SUMS`.

Installing again upgrades the collector to Beacon's version. A machine whose token still works keeps it.

| Outcome of a machine | Meaning |
| --- | --- |
| `collector.no_root` | The account is not root and has no `sudo` without a password |
| `collector.unsupported` | Not Linux on x86_64 or aarch64, or no systemd |
| `collector.probe_location` | The machine runs a probe location already |
| `collector.busy` | Its collector is being installed or removed now |
| `collector.binary` | Beacon could not get or verify the binary |
| `collector.failed` | A step failed on the machine. The job's output says which |

### On the machine {#files}

| Path | What it is |
| --- | --- |
| `/opt/beacon-probe/bin/beacon-probe` | The binary, owned by root |
| `/etc/beacon-probe/token` | The collector's token, mode `0600`, owned by `beacon-probe` |
| `/etc/beacon-probe/agent.env` | Beacon's address, as `GATEWAY=` |
| `/var/lib/beacon-probe` | The queue of what is not yet sent, and the textfile directory |
| `/etc/systemd/system/beacon-probe.service` | The unit |
| The account `beacon-probe` | A system account without a home directory or a login shell |
| `127.0.0.1:17009/metrics` | The collector's own state: the last push, failures, the queue |

The token is a host token whose subject is the machine's name. It writes metrics and security events as that machine and reads its collection configuration. It is never part of a command line, an output or a record. A new token revokes the one before.

### Removing {#remove}

`DELETE /machines/{name}/collector` stops the service, deletes the unit, the files and the account, then revokes the token. The machine's `MachineDown` ends. With `forget=true` Beacon revokes the token and drops its record, and the machine is not touched.

### By hand {#manual}

A machine the bastion does not reach takes the collector from `deploy/probe/install.sh`, with a token from `beacon enroll host NAME`. The layout is the same, so either way upgrades the other's installation.

```bash
docker compose exec beacon beacon enroll host web-1 > web-1.token
sudo sh install.sh -machine -gateway https://beacon.example.com -token-file web-1.token
```

`MachineDown` is judged only for collectors Beacon installed.

## Account and capabilities {#capabilities}

The collector runs as `beacon-probe`, not as root. The unit gives it three capabilities, each of which only reads.

| Capability | Why |
| --- | --- |
| `CAP_DAC_READ_SEARCH` | Reads what only root may read: the journal or the auth log for logins, `/etc/shadow`, `/etc/sudoers`, root's `authorized_keys` and the crontabs for their hashes, and the open files of other accounts' processes |
| `CAP_SYS_PTRACE` | Reads from `/proc` which program another account's process runs and which sockets it holds, for a process start and for the process behind a listening port. Nothing is attached to or traced |
| `CAP_NET_ADMIN` | Listens to the kernel's proc connector, which reports each process start as it happens. Without it process starts are read from `/proc` once a collection cycle |

When a capability is taken away, the collector goes on with the rest. `beacon_probe_security_collecting` and its log say what it no longer collects.

| In the unit | Effect |
| --- | --- |
| `NoNewPrivileges=yes` | The collector gains no further rights |
| `ProtectSystem=strict` | The file system is read-only to it, except its state directory |
| `ProtectHome=read-only` | Home directories are read-only |
| `RestrictAddressFamilies` | IPv4, IPv6, Unix sockets and netlink only |
| `OOMScoreAdjust=500` | When memory runs short, the collector goes before what the machine serves |
| `Environment=GOGC=50` | A smaller heap for a little more CPU. The unit sets no memory limit |

## State {#state}

`collector` in `GET /machines` and `GET /machines/{name}` is read from the collector's own pushes, not from VictoriaMetrics.

| Field | Meaning |
| --- | --- |
| `state` | `none`, `installing`, `reporting` or `silent` |
| `version`, `last_seen`, `installed` | The collector's version, when it last wrote and when Beacon installed it |
| `cpu`, `memory`, `disk` | Percent of CPU time not idle, of memory not available, and of the root file system used |
| `load1` | The 1-minute load |
| `interval_seconds` | The collection interval in force |
| `pending`, `job` | An installation or removal that runs now, and its job |

A collector is `silent` after three collection intervals without a push, and at least 60 seconds. For a collector Beacon installed this raises [`MachineDown`](metrics.md#alert-rules), a `warning` that is notified at once and ends when the machine writes again.

## Collection configuration {#collection}

| Field | Default | Values | What it does |
| --- | --- | --- | --- |
| `interval_seconds` | `15` | `5`–`300` | The collection interval |
| `plugins` | All but `systemd` | A map of [plugin](metrics.md#collector) to `true` or `false` | Which collector plugins run. One left out keeps its default |
| `processes` | `[]` | At most 50 | The processes followed by name, each a group of `namedprocess_namegroup_*` |
| `processes.name` | | 1–64 letters, digits, dots, dashes and underscores | The group's `groupname` |
| `processes.comm` | | At most 64 bytes | The program's name as the kernel has it, compared whole |
| `processes.cmdline` | | At most 256 bytes | A part of the command line. With `comm`, both must match |
| `security.logins` | `true` | | Accepted and failed logins |
| `security.processes` | `true` | | Process starts |
| `security.ports` | `true` | | Listening ports that open or close |
| `security.files` | Nine paths | At most 64 absolute paths | Watched files and directories. Their content is never sent |

The default watched paths are `/root/.ssh/authorized_keys`, `/etc/passwd`, `/etc/shadow`, `/etc/sudoers`, `/etc/sudoers.d`, `/etc/crontab`, `/etc/cron.d`, `/var/spool/cron` and `/etc/systemd/system`.

### Levels {#levels}

The narrowest configuration wins, and each is a whole object.

| Level | Route | Applies to |
| --- | --- | --- |
| A machine | `/machines/{name}/collection` | That machine |
| A machine group | `/machine-groups/{id}/collection` | Its machines and those of the groups under it. Of several groups the nearest wins |
| All machines | `/collection` | Every machine without one of the above |

`GET` on a machine or a group answers its own configuration as `override` and what is in force as `in_force`, with where that comes from. `PUT` sets one, and `DELETE` removes it. Reading needs `status:read` or `machines:ssh`. Changing needs `machines:write` and access to all machines.

A collector takes a change within a minute. Each level keeps its changes under `…/collection/history`, and setting an earlier one again goes back to it.

## Measured cost {#cost}

This is one measurement, not a limit the collector is held to. It was taken on an x86_64 Linux runner at a collection interval of 5 seconds, with every plugin and every kind of security event on.

| Measure | Result |
| --- | --- |
| Resident memory, average | 12.8 MB |
| Resident memory, peak | 13.3 MB |
| CPU | 1.2 % of one core |
| Series in one push | 308 |
| Size of one push | About 3 KB |

The figures change with the machine: more disks, network devices and followed processes mean more series. `sh scripts/collector-measure.sh` in the repository repeats the measurement on a Linux machine with Docker.
