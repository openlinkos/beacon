# The reference deployment

Beacon on one machine with Docker Compose: `beacon`, VictoriaMetrics, vmalert and Caddy, with generic alert rules and their runbooks, and the probe agent's systemd unit for the machines that probe. It is what [docs/self-hosting/install.md](../docs/self-hosting/install.md) walks through in half an hour, and what the makers' own deployment is built from.

## Prerequisites

- A machine with 2 CPUs, 4 GB of memory and 40 GB of disk, Linux, with Docker Engine and Docker Compose v2 installed.
- Two DNS names pointing at it, say `status.example.com` (people and agents: the console, REST API, MCP, status pages, and the SSH channel on port 17002) and `metrics.example.com` (machines: the gateway). Ports 80 and 443 open from the Internet for Caddy's certificates and the traffic, 17002 for the SSH channel.
- An address Let's Encrypt can write to.

## The one command

```bash
git clone https://github.com/openlinkos/beacon.git && sudo cp -r beacon/deploy /opt/beacon && cd /opt/beacon
sudo ./install.sh        # asks for the two names and the address; or sudo env STATUS_HOST=… METRICS_HOST=… ACME_EMAIL=… ./install.sh
```

`install.sh` copies `.env.example` to `.env`, puts your host names into the starter monitors, validates the compose file, Caddyfile and rules with their pinned images, starts Beacon (which generates and encrypts its SSH keys, vault keys and rules token in its database), exports the rules token for `vmalert`, checks and imports the starter catalogue and monitors on first start, starts `vmalert` and Caddy, waits until all four containers are healthy and the rule engine's first alert has reached the gateway, and prints what to do next. Run it again after changing `BEACON_VERSION` in `.env` to update.

## Where things are

| Path | What |
| --- | --- |
| `compose.yaml`, `.env` | The four containers, pinned versions; Beacon's version and the host names |
| System settings (`/workspace/settings`, `/api/v1/settings`), notification channels (`/api/v1/notification-channels`) | All runtime settings, escalation policies, Agent wake hooks and the channels alerts go to, stored encrypted in Beacon's database and hot-reloaded on save |
| `catalog/` | Starter probe locations, expiring resources ([docs/guide/heartbeats.md](../docs/guide/heartbeats.md)) and the public status page ([docs/guide/status-pages.md](../docs/guide/status-pages.md)); imported into Beacon's database on the first install |
| `monitors/` | The starter monitors (`monitors.yaml`: Beacon itself, the drill and a service of yours to replace, with commented examples of other types; [docs/guide/monitoring.md](../docs/guide/monitoring.md)); imported likewise. Beacon judges them itself |
| `rules/`, `rules/tests/` | vmalert's rules for what only the metrics show (a probe location gone quiet, resources about to expire, CDN rotations, the pipeline itself) and their unit tests (`vmalert-tool unittest --disableAlertgroupLabel --files 'rules/tests/*.yml'`) |
| `runbooks/` | One page per alert: what it means, what to check, how to fix, how to verify. The cards link here |
| `Caddyfile`, `metrics/scrape.yml` | The edge, and what VictoriaMetrics scrapes about the centre itself |
| `secrets/rules-token` | Exported automatically by `install.sh` from Beacon's database for `vmalert` (owner 65532, mode 0400) |
| `probe/` | For each probe machine: `install.sh`, the systemd unit, `beacon-heartbeat` |
| Docker volumes `beacon-data`, `victoriametrics-data`, `caddy-data` | Beacon's database, master encryption key and session recordings; the metrics; the certificates |

Everyday commands run inside the Beacon container: `docker exec beacon beacon token list`, `… enroll probe edge-1`, `… machine add NAME HOST`, `… silence list`, `… drill fail 15m`, `… config history`. VictoriaMetrics' own UI is at `http://127.0.0.1:8428/vmui` on the host (through an SSH tunnel from elsewhere), vmalert's at `:8880`.

Runtime settings, secrets, the catalogue and the monitors all live in Beacon's database and are changed through the console, REST API, MCP or `beacon config`; the files in `catalog/` and `monitors/` are for `config import` and `config export` if you choose to export snapshots to git. An import still reads `targets/` and heartbeats from before monitors, and turns them into monitors.

`smoke.sh` rehearses all of this on a disposable runner (the `deploy` workflow): a fresh installation, the drill through Beacon's own judgement to a signed agent wake, recovery, sessions, page links, the vault, a cold backup and restore, and a handover between two people. With `BEACON_SMOKE_FROM_CHECKOUT=1` it builds the pinned version from the checkout instead of pulling it, until that release is published.
