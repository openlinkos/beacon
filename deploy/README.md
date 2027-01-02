# Installing Beacon

`compose.yaml` is the whole installation: Beacon and VictoriaMetrics, its metrics store. Copy it into an empty directory; nothing else in this repository is needed.

```bash
docker compose up -d
docker compose exec beacon beacon setup    # prints the link that makes the first account
```

Beacon answers at `http://localhost:17001`. On a server, put its address into a file `.env` beside `compose.yaml`: `BEACON_PUBLIC_URL=https://beacon.example.com` with your own reverse proxy in front of port 17001, and `COMPOSE_PROFILES=https` too where there is none. [Install](../docs/guide/install.md) goes through it.

| Path | What |
| --- | --- |
| `compose.yaml` | The installation |
| `compose.vmalert.yaml` | vmalert beside it, for the rules in `rules/` and rule files of your own. Beacon evaluates its alert rules itself and needs it for nothing |
| `rules/`, `rules/tests/`, `metrics/scrape.yml` | The rules vmalert runs and what VictoriaMetrics scrapes for them: CDN rotations, Beacon's own parts. Test them with `vmalert-tool unittest --disableAlertgroupLabel --files 'rules/tests/*.yml'` |
| `probe/` | A probe location without Docker, or a machine's collector installed by hand (`install.sh -machine`): `install.sh`, the two systemd units, and `beacon-heartbeat` for scripts |
| `smoke-*.sh`, `smoke.sh`, `smoke/` | What the `deploy` workflow runs on a disposable machine with the image built from the branch: `smoke-install.sh` is a new installation, `smoke-upgrade.sh` one of `v0.3.0-rc.64` moved to `compose.yaml`, `smoke-docs.sh` the commands of the documentation as its pages give them, and `smoke.sh` an outage, a handover, a backup and its restore behind HTTPS |
