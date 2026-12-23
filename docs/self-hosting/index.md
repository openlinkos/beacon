# Deployment options

A deployment has three kinds of part:

- **The centre**, which people, agents and machines talk to.
- **Probe locations**, placed where your users are.
- **Machines**, which people and agents sign in to through Beacon.

| Shape | What it is for | How |
| --- | --- | --- |
| [Try it on your laptop](../guide/quickstart.md) | A trial | `deploy/try/`: one compose file with Beacon, VictoriaMetrics, vmalert, a probe and a demo machine. No domain, no certificates, `http://localhost:17001` |
| [On a server](install.md) | Production | `deploy/`: `install.sh` starts Beacon, VictoriaMetrics, vmalert and Caddy behind two DNS names, with certificates from Let's Encrypt |
| [Probe locations](probes.md) | Extending it | `deploy/probe/install.sh` on any small Linux where your users are |

Without Docker, the centre runs from its binaries: [Without Docker](install.md#without-docker).

## What each part needs

| Part | Needs |
| --- | --- |
| The centre | Linux with 2 CPUs, 4 GB of memory and 40 GB of disk. Docker Engine with Compose v2. The OpenSSH client (`ssh-keygen`) |
| A probe location | Any Linux with systemd on x86_64 or arm64, with 64 MB of memory to spare |
| A machine | Any server the centre can reach on its SSH port; otherwise see [Machines behind NAT](../guide/machines.md#machines-behind-nat) |
| A trial | A laptop with Docker |

The centre uses about 200 MB of memory when idle. The reference compose file caps its four containers at 256 MB (Beacon), 1 GB (VictoriaMetrics), 256 MB (vmalert) and 128 MB (Caddy).

## Ports

| Port | What answers there | Reachable from | In the reference deployment |
| --- | --- | --- | --- |
| 80 and 443, TCP (443 also UDP, for HTTP/3) | Caddy: the certificates, and HTTPS for both host names | the Internet | published |
| 17001 | Beacon itself: the public status pages, the console at `/workspace`, the API `/api/v1`, MCP `/mcp`, `kubectl`'s way to clusters `/k8s/CLUSTER`, `/healthz` | people and agents, through Caddy on the people's host name | bound to 127.0.0.1 |
| 17002 | The SSH channel: `ssh`, `scp`, `sftp`, `rsync` | wherever your people and agents are | published as it is, plain SSH |
| 17006 | The gateway for machines: probes push results and fetch what to check, jobs report to push monitors, the rule engine and Flux send alerts and change events | machines, through Caddy on the machines' host name; a probe running on the centre itself uses `127.0.0.1:17006` | bound to 127.0.0.1 |
| 8428 | VictoriaMetrics, its own UI at `/vmui` | the centre only | bound to 127.0.0.1 |
| 8880 | vmalert, the rule engine's UI | the centre only | bound to 127.0.0.1 |

All three of Beacon's own addresses are flags of `beacon serve`: `-listen`, `-gateway-listen` and `-ssh-listen` ([Configuration](configuration.md#startup-flags-and-seed-variables)).

Beacon takes a client's address from `X-Forwarded-For` only when Caddy sends it. The compose network has the fixed subnet `172.30.17.0/24`, Caddy has the fixed address `172.30.17.10`, and the `trusted_proxies` setting names that address alone (`compose.yaml` seeds it with `BEACON_TRUSTED_PROXIES`). No other container, and no process on the machine, can claim another client's address. If the subnet is already taken on the machine, change it in `compose.yaml` and in the `trusted_proxies` setting together.

## Where to go from here

- [Try it on your laptop](../guide/quickstart.md)
- [On a server](install.md)
- [Probe locations](probes.md)
- [Configuration](configuration.md)
- [Upgrades](upgrade.md)
- [Run on PostgreSQL](postgres.md)
- [Backup and restore](backup.md)
- [Security model](security.md)
- [Troubleshooting](troubleshooting.md)
