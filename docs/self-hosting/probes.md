# Probe locations

A probe location is a small machine running `beacon-probe`, placed where your users are. What the locations check, and how, is in [Monitor a service](../guide/monitoring.md).

The examples assume the reference deployment from [On a server](install.md), where commands on the centre run through `docker exec beacon beacon …`.

## Where to put them {#why-two-and-why-apart}

Use at least two locations. With several reporting, one location's failure is not an outage ([When a monitor is down](../guide/monitoring.md#evaluation)).

Put the locations where your users are, on networks they use. Two locations on the same network share that network's failures, so spread them across networks and, if your users are in more than one country, across countries.

The catalogue gives every location a `region`: `overseas` or `mainland`. A service unreachable only from mainland China is alerted as a path problem, not as an outage.

Name locations by place and network, never by vendor, as in `Germany - Frankfurt` on network `BGP`. The name is public: it is shown on the status page and the cards.

## Beacon's own location

A new install has a location of its own, `beacon`, which checks every monitor from the centre's network. It needs no install and no token. It is in the list of locations under the name **Beacon**. The reference deployment and the trial start with it off (`BEACON_BUILTIN_PROBE: "off"` in `compose.yaml`).

Open `beacon` in **Monitoring › Probe locations** to turn it off or change its public name and region ([System settings](../reference/config.md#beacons-own-probe-location)). While it is off, turn it on with **Checks from Beacon** in the page's **…** menu. An install upgraded from a release without it keeps it off. If a probe already runs on the centre's host, use one of the two, so that one place does not count twice.

Its monitors reach whatever the centre's network reaches. When the centre is down, so is this location: put the others elsewhere.

## What the machine needs

- **The system**: any Linux with systemd, on x86_64 or arm64.
- **Memory**: 64 MB to spare. The agent is about 15 to 20 MB resident. Its unit file sets a soft limit of 40 MB and a hard limit of 64 MB. When memory runs short, the kernel ends the agent first.
- **The network**: outbound HTTPS connections to the gateway. The agent opens no ports. It shows its own state on `127.0.0.1:17009/metrics`.
- **A synchronised clock** (chrony, or systemd-timesyncd). Results carry timestamps, and the install script warns when NTP is off.

## Install a location

**Put the location in the catalogue first.** Enrolling an id the catalogue lacks fails with `location edge-2 is not in the catalogue`. The catalogue ships one location, `edge-1`. Add more with **Add location** in **Monitoring › Probe locations**, through the API, or in `catalog/locations.yaml`, which you then import ([Monitor a service](../guide/monitoring.md#locations)).

**Enrol the location**, on the centre. The token is printed once:

```bash
docker exec beacon beacon enroll probe edge-1 > edge-1.token
```

You should see `enrolled probe-edge-1 (probe:write, expires …); the token above is not shown again`. `edge-1.token` holds a line starting with `lbt_`.

**Install the agent.** Copy `/opt/beacon/probe/` and `edge-1.token` to the probe machine, and run there, as root:

```bash
sh probe/install.sh -gateway https://metrics.example.com -token-file edge-1.token
```

The script installs the release of `beacon-probe` that matches this copy of the reference deployment. Two flags change that:

- `-version` picks another release;
- `-binary FILE` installs one you fetched yourself, for a machine that cannot reach GitHub.

The script creates the `beacon-probe` user, downloads the binary and checks it against the release's `SHA256SUMS`, installs the token, the systemd unit `beacon-probe` and the `beacon-heartbeat` helper, and waits until the gateway has accepted the first push. It ends with:

```
edge-1: beacon-probe beacon …; installed: token agent.env beacon-probe beacon-probe.service beacon-heartbeat; 13 MB resident
the gateway at https://metrics.example.com accepted the first push; the location's results arrive every minute
```

### When it does not end like that

If the script ends with `no push accepted by … within 150 seconds`, run `journalctl -u beacon-probe -n 50` on the probe machine:

- **A `401`**: the token file is not the one `enroll` printed. Enrol again and copy the new file.
- **A `403` with `location.inactive`**: the location is not in the catalogue, or is bounded by a `vps` resource whose date has passed. Add it and import.
- **A connection error**: the machine cannot reach the gateway's host on port 443.

## After the install

- **To change what is checked**, change the monitors at the centre. The agent fetches them every minute.
- **To update the agent**, copy a fresh `probe/` directory and run the same command again, with `-version vX.Y.Z` to pick a release. The script is idempotent and replaces only what changed.
- **Monitors that need setting up on the probe**: [Docker containers](../reference/monitors.md#docker), [containers on a Docker host](../reference/monitors.md#docker-hosts), [Tailscale ping](../reference/monitors.md#tailscale) and [pages in a real browser](../reference/monitors.md#browser). Access to the Docker socket is root on the host, so give the probe a socket proxy limited to container inspection.
- **Slow or flaky paths**: the catalogue's `probe.timeout` lengthens every monitor's timeout for that location alone. `probe.retries` has a probe that failed without an answer tried again at once ([Locations](../guide/monitoring.md#locations)).
- **Jobs on the machine** that must report in, backups say, end with `beacon-heartbeat <name>`, for a push monitor whose `machine` is this location. See [Push monitors](../guide/heartbeats.md).
- **The agent's own state** is on `127.0.0.1:17009/metrics` of the probe machine: the last push, failures, and the queue on disk that holds results while the gateway is out of reach.
