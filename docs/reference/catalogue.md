# The catalogue

The shapes of the catalogue and monitor files, field by field, and the checks every change passes, whatever it comes through.

What Beacon watches is held in its database and changed in the console, through the API, MCP and the command line. The files are for import and export, and for the first start ([Monitor a service](../guide/monitoring.md#files-import-and-export)).

The API and MCP take and return the same shapes, as JSON. A change that would not pass is refused with `config.invalid` and the reason, and nothing changes.

| Files | Hold |
| --- | --- |
| `catalog/*.yaml` | The catalogue: probe locations, expiring resources, status pages, Docker hosts |
| `monitors/*.yaml` | The monitors and the tags' colours, under `monitors` and `tags` |
| `targets/*.yaml`, `targets/modules.yml` | Read by an import only: target sets and modules from before monitors, turned into monitors ([Before monitors](#before-monitors)) |

Three rules hold the files together:

- **No unknown fields.** The files are read strictly: a field the tables below do not list fails the file, so a typo does not go unnoticed. Through the API the same check refuses unknown fields of the JSON body.
- **A directory may hold several files.** Every `*.yaml` in it is read and their lists are joined, in file name order. `catalog/locations.yaml` and `monitors/monitors.yaml` are conventions, not requirements.
- **Import is whole.** `beacon config import DIR` makes the directory's files the entire configuration, and items the files do not hold are removed. `-dry-run` says what would change first ([Command line](cli.md#beacon-config)).

## Locations

```yaml
locations:
  - id: edge-1                         # internal: metrics, cards, configuration; the machine's name
    name: United States - Los Angeles  # public, for the status page: where and on which network, never which vendor
    region: overseas                   # overseas or mainland
    network: CN2 GIA
    address: edge-1.example.net        # CDN nodes: the node's address (a name or an IP) ...
    rotation: cdn.example.com          # ... and its cluster's DNS name
    standby: false                     # true: the node joins the rotation only when another fails
    probe:
      timeout: 30s                     # every probe here gets at least this long (at most 1m)
      retries: 1                       # a probe that fails without an answer is tried again at once (at most 2)
```

| Field | Type | Rules |
| --- | --- | --- |
| `id` | string | Lower-case letters, digits and dashes, at most 63 characters; unique. When the resources list a `vps` of the same name, the location is expected to report only until that date, and the whole expiry day still counts. Its token can no longer write once the date passes |
| `name` | string | Required, public: where and on which network, never which vendor |
| `region` | `overseas` or `mainland` | Required; the rules compare the two |
| `network` | string | Free text, shown with the name |
| `address` | string | For CDN nodes; a `rotation` needs it |
| `rotation` | string | The cluster's DNS name, resolved every minute ([Metrics and alert rules](metrics.md)) |
| `standby` | bool | True: the node joins the rotation only when another fails; needs a `rotation` |
| `probe.timeout` | duration | The least time any probe gets at this location, 0 to `1m` (the agent's interval); zero keeps the modules' timeouts |
| `probe.retries` | 0, 1 or 2 | How many more times a probe that fails without an answer (`dns`, `connect`, `timeout`) is tried at once; a failure with an answer is never retried |

## Monitors

```yaml
monitors:
  - id: shop                    # lower-case letters, digits, dots, underscores and dashes
    name: Shop
    type: http                  # http, browser, tcp, ping, tailscale, dns, push, postgres, mysql, sqlserver, mongodb, redis, mqtt, rabbitmq, kafka, smtp, grpc, docker, snmp, radius, game, registry, git, rdap or group
    target: https://shop.example.com/healthz
    interval: 60                # seconds between checks
    retries: 2                  # failed checks in a row before a location fails it
    regions: [overseas]         # or locations: [edge-1, edge-2]; neither is every location
    severity: critical
    tags: [{name: team, value: web}]
    channels: [ops-slack]
    cert_expiry_days: 14
    http:
      accepted_status: ["200-299"]
      keyword: ok
tags:
  - {name: team, color: "#2563eb"}
```

| Field | Type | Rules |
| --- | --- | --- |
| `id` | string | Lower-case letters, digits, dots, underscores and dashes, at most 63 characters; unique. Made from the name when left out. The `service` label of the monitor's results and alerts |
| `name`, `description` | string | What people read; at most 150 and 2000 characters |
| `type` | string | Required: `http`, `browser`, `tcp`, `ping`, `tailscale`, `dns`, `push`, `postgres`, `mysql`, `sqlserver`, `mongodb`, `redis`, `mqtt`, `rabbitmq`, `kafka`, `smtp`, `grpc`, `docker`, `snmp`, `radius`, `game`, `registry`, `git`, `rdap` or `group` |
| `target` | string | An `http` or `https` URL (`http`, `browser`, `registry`, `git`; `rabbitmq`: the first node's management URL), `host:port` (`tcp`, `grpc`), a host (`ping`), a tailnet node's address, MagicDNS name or host name (`tailscale`), a name (`dns`), a host or `host:port` (`postgres`, `mysql`, `sqlserver`, `mongodb`, `redis`, `mqtt`, `kafka`, `smtp`, `snmp`, `radius`, `game`; each has its usual port), a container's name or id (`docker`) or a domain (`rdap`); none for `push` and `group` |
| `parent` | string | The `group` monitor it belongs to; groups may not loop |
| `interval` | seconds | 60 by default; at least 20, at most a day (a `push` monitor's, 31 days) |
| `timeout` | seconds | 20 by default, shorter than the interval, at most 120 |
| `retries`, `retry_interval` | integer, seconds | At most 10 retries; the retry interval is the interval by default |
| `resend_interval` | integer | Remind the channels every so many checks while down; 0 does not |
| `locations`, `regions` | lists | Probe location ids, and `overseas` or `mainland`; neither is every location. A `docker` monitor that names no Docker host needs `locations`, those whose hosts run the container, and takes no `regions` |
| `tags` | list | At most 20, each a `name` and an optional `value` |
| `channels` | list | Notification channel ids |
| `paused`, `upside_down` | bool | Not checked; a failing check counts as up |
| `cert_expiry_days` | integer | Warn this many days before the certificate (`rdap`: the domain) expires, at most 365; 0 does not |
| `severity` | `critical`, `warning` or `info` | The alert's level; `critical` by default |
| `failure_domain`, `labels` | string, map | More labels on its results and alerts, such as `page` and `visibility`; at most 20, never one Beacon sets |
| `machine` | `name`, `registration` | The designated machine; `registration` is needed except for `push` |
| `ip_version` | `ip4` or `ip6` | Which address family to use |
| `http`, `tcp`, `ping`, `dns`, `postgres`, `mysql`, `sqlserver`, `mongodb`, `redis`, `mqtt`, `rabbitmq`, `kafka`, `smtp`, `grpc`, `docker`, `snmp`, `radius`, `game`, `registry`, `git`, `rdap` | maps | The type's settings, as [Monitor types](../guide/monitoring.md#types) lists them; those of another type are dropped |

A tag's `color` is `#rrggbb`. Every monitor compiles to what the probes read: a target and a module `monitor-<id>`, in the target sets `all-monitors`, `<region>-monitors` or `<location>-monitors`.

## Resources

Things that expire. Names, kinds and dates only; no prices.

```yaml
resources:
  - {name: edge-1, kind: vps, expires: 2027-04-02}
  - {name: example.com, kind: domain, expires: 2027-01-15, note: renews automatically}
```

| Field | Type | Rules |
| --- | --- | --- |
| `name` | string | Required, unique |
| `kind` | `vps`, `domain`, `cert`, `token` or `service` | Required |
| `expires` | date | `YYYY-MM-DD` |
| `note` | string | Free text |

Exported as `beacon_resource_expiry_timestamp_seconds{resource, kind}`. `ResourceExpiring` warns 30 days ahead and goes critical 7 days ahead. A `vps` named like a location also bounds that location ([Locations](#locations)).

## Status pages

A status page is part of the catalogue, under `status_pages`, so it is changed, versioned and imported like the rest. This is the shape. What a page shows, and the full example, are in [Status pages](../guide/status-pages.md#define-your-own-page).

| Field | Type | Rules |
| --- | --- | --- |
| `name` | string | Lower-case letters, digits and dashes; unique; the page's address `/status/<name>` |
| `title`, `description`, `footer` | text | One string, or one per language (`{en: …, zh: …}`); title required, at most 120 characters; description at most 1000; footer at most 500 |
| `logo` | URL | Optional; an `https` address of an image for the header |
| `show_cert_expiry` | bool | Optional; each component shows how many days the soonest certificate of its monitors has left |
| `pinned` | announcement | Optional; `title` (at most 200 characters), `body` (at most 4000) and `style`: `info` (the default), `warning`, `danger` or `success` |
| `refresh_seconds` | integer | Optional; how often the page, open in a browser, reads itself again without reloading: 30 to 86400, 300 by default |
| `noindex` | bool | Optional; asks search engines to leave out the page, its incidents, JSON and feed (`X-Robots-Tag` and a `robots` meta tag) |
| `css` | text | Optional; the page's own stylesheet, at most 16 KiB, that loads nothing: no `url(`, `image-set(`, `@import`, `@font-face`, backslash or `<` ([In the browser](../guide/status-pages.md#in-the-browser)) |
| `host` | host name | Optional; served at `/` on this host too; no port, no scheme, no other page's |
| `default` | bool | At most one page is `default` |
| `brand` | `beacon`, `linkos`, `linkos-status`, `linkos-mirrors`, `openlinkos` | The design system's brand it wears |
| `languages` | list | `en` and `zh`, each once, the default first |
| `components` | list | At least one; each needs a `name` and `title`, and `services` (monitor ids) or `page` (a `page` label on monitors) |
| `groups` | list | Optional headings; each names the page's own components, each component in one group at most |
| `alerts` | list of alert names | The alerts that count as incidents; the availability alerts by default |
| `notes` | `public` or `all` | Which notes are published as updates: those that begin with `public:` (the default), or all |
| `links`, `menu` | links | `https`, `http` or `mailto` links only |

## Docker hosts

Docker Engines on TCP that `docker` monitors may name (`docker: {host: build-1}`), in place of the Engine on each location's own host ([On a Docker host](../guide/monitoring.md#docker-hosts)).

```yaml
docker_hosts:
  - name: build-1
    address: tcp://docker-1.example.com:2376
    tls: true
    ca_file: docker-ca.pem
    cert_file: docker-cert.pem
    key_file: docker-key.pem
```

| Field | Type | Rules |
| --- | --- | --- |
| `name` | string | Lower-case letters, digits and dashes, at most 63 characters; unique |
| `address` | `tcp://host:port` | Required; never a Unix socket |
| `tls` | bool | Speak TLS to the Engine, as `docker --tlsverify` does |
| `ca_file`, `cert_file`, `key_file` | file names | With `tls`: the CA, client certificate and key, in PEM, in each probe's secrets directory; `cert_file` and `key_file` together |
| `server_name` | host name | With `tls`: the name the Engine's certificate must carry; the address's host by default |
| `ignore_tls` | bool | With `tls`: do not check the Engine's certificate; takes no `ca_file` |

A monitor that names a Docker host compiles to a module of probe protocol 7 with the host's address and files.

## Probe results

Results use the Blackbox Exporter's metric names (`probe_success`, `probe_duration_seconds`, `probe_http_status_code`, `probe_ssl_earliest_cert_expiry`). Two more say why a check failed (`probe_failure_info{reason}`) and how many tries it took (`beacon_probe_attempts`). The reasons are in [Why a check failed](../guide/monitoring.md#reasons).

A `grpc` check also gives `probe_grpc_status_code` and `probe_grpc_healthcheck_response{serving_status}`, as the Blackbox Exporter does, and a `docker` check `probe_docker_container_state{state}`. An `snmp` check whose value is a number gives it as `probe_snmp_value`, a `game` check gives `probe_game_players` and `probe_game_max_players`, and a `tailscale` check `probe_tailscale_latency_seconds` and `probe_tailscale_direct` (1 for a direct path, 0 for one relayed through DERP).

`password_file`, `bearer_token_file` and the other `*_file` fields (an HTTP module's `tls_config` `ca_file`, `cert_file` and `key_file`, `oauth2` `client_secret_file`, and a Docker host's `ca_file`, `cert_file` and `key_file`) name a file in the probe's secrets directory: a name such as `git-password`, never a path. The directory is `/etc/beacon-probe/secrets`, unless `beacon-probe` is started with `-secrets-dir`. A value with a path separator or `..`, an absolute path, or a control character is refused (`config.invalid`). So `config:write` cannot have a probe read any file on its machine. A probe handed such a module by an older Beacon refuses each probe that would read it, and reads nothing.

## Before monitors {#before-monitors}

Before monitors, Beacon read target sets (`targets/*.yaml`, Prometheus file service discovery groups whose set name said which locations probe them), a module file in the Blackbox Exporter's format (`targets/modules.yml`) and heartbeats in the catalogue. An import still reads that layout, and the first start of a release with monitors converts what the database held, once:

- each target becomes a monitor of the type its module says (`http`, `tcp`, `registry`, `git` or `rdap`), with its settings, checked from the locations its set's name gave (`all-…`, a region or a location id);
- a service with one target keeps its name as the monitor's id; one with several gets a monitor for each, and status page components name them all;
- each heartbeat becomes a `push` monitor with its name as the id, its `max_age` as the interval, and its severity, description and machine.

Converting the same files again changes nothing. A note in the change says what could not be carried over exactly.

## The checks

Every change passes these checks, whatever it comes through: a put, a delete, an import or a revert.

| Check | Outcome |
| --- | --- |
| An unknown field in a file or a body | Refused, `config.invalid`, nothing changes |
| A location, monitor, resource or status page listed twice | Refused, `config.invalid` |
| A monitor's target that does not fit its type, or a setting out of range | Refused, `config.invalid`, with the field |
| A monitor naming a location, a group or a Docker host that does not exist, or a Docker host removed while a monitor names it | Refused, `config.invalid` |
| A `password_file`, `bearer_token_file` or other `*_file` field that is not a plain file name | Refused, `config.invalid` |
| A proxy's URL with a user or password in it | Refused, `config.invalid`, without repeating the URL |
| A designated machine the SSH channel does not have (a put; an import and a revert take one) | Refused for a put, a warning for an import or a revert |

A change that passes takes effect at once, with nothing to reload and no probe to redeploy. It becomes a version in the history, with who changed what, when, through what and why. The version can be reverted.

Warnings stop no change: a designated machine that is not enrolled, a status page component whose monitors do not exist. A change answers with both kinds in its `warnings`, and `beacon config import DIR -dry-run` prints them without changing anything.
