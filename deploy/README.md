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

`install.sh` copies `.env.example` to `.env`, puts your host names into the starter probe targets, validates the compose file, Caddyfile, rules and probe modules with their pinned images, starts Beacon (which generates and encrypts its SSH keys, credential custody key and rules token in its database), exports the rules token for `vmalert`, imports the starter catalogue and targets on first start, starts `vmalert` and Caddy, waits until all four containers are healthy and the rule engine's first alert has reached the gateway, and prints what to do next. Run it again after changing `BEACON_VERSION` in `.env` to update.

## Where things are

| Path | What |
| --- | --- |
| `compose.yaml`, `.env` | The four containers, pinned versions; Beacon's version and the host names |
| System settings (`/workspace/settings`, `/api/v1/settings`) | All runtime settings, notification channels, escalation policies and Agent wake hooks, stored encrypted in Beacon's database and hot-reloaded on save |
| `catalog/` | Starter probe locations, heartbeats, expiring resources ([docs/guide/monitoring.md](../docs/guide/monitoring.md)) and the public status page ([docs/guide/status-pages.md](../docs/guide/status-pages.md)); imported into Beacon's database on the first install |
| `targets/` | Starter probe targets (`all-web.yaml`, `all-drill.yaml`) and modules (`modules.yml`); imported likewise |
| `rules/`, `rules/tests/` | vmalert's rules and their unit tests (`vmalert-tool unittest --disableAlertgroupLabel --files 'rules/tests/*.yml'`) |
| `runbooks/` | One page per alert: what it means, what to check, how to fix, how to verify. The cards link here |
| `Caddyfile`, `metrics/scrape.yml` | The edge, and what VictoriaMetrics scrapes about the centre itself |
| `secrets/rules-token` | Exported automatically by `install.sh` from Beacon's database for `vmalert` (owner 65532, mode 0400) |
| `probe/` | For each probe machine: `install.sh`, the systemd unit, `beacon-heartbeat` |
| Docker volumes `beacon-data`, `victoriametrics-data`, `caddy-data` | Beacon's database, master encryption key and session recordings; the metrics; the certificates |

Everyday commands run inside the Beacon container: `docker exec beacon beacon token list`, `… enroll probe edge-1`, `… machine add NAME HOST`, `… silence list`, `… drill fail 15m`, `… config history`. VictoriaMetrics' own UI is at `http://127.0.0.1:8428/vmui` on the host (through an SSH tunnel from elsewhere), vmalert's at `:8880`.

Runtime settings, secrets, the catalogue and targets all live in Beacon's database and are changed through the console, REST API, MCP or `beacon config`; the files in `catalog/` and `targets/` are for `config import` and `config export` if you choose to export snapshots to git.
