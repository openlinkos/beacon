# Monitor types

How to add a monitor is in [Monitor a service](../guide/monitoring.md).

## Types {#types}

| Type | Target | What passes | Its settings |
| --- | --- | --- | --- |
| `http` | An `http` or `https` URL | An accepted status code (`200-299` by default), and the keyword or JSON query when set | `http`: `method`, `headers`, `body`, `accepted_status` (codes and ranges such as `200-299`, `301`), `keyword` (with `keyword_absent` it must not appear, with `keyword_regex` it is a regular expression), `json_query` (`path`, `operator` `==`, `!=`, `<`, `<=`, `>`, `>=` or `contains`, `value`), `basic_auth`, `bearer_token_file`, `max_redirects` (10 by default, 0 for none), `ignore_tls`, `require_tls`, and `proxy_url`, `proxy_auth`, `tls_config`, `oauth2` and `ntlm` ([Advanced HTTP options](#http-options)) |
| `browser` | An `http` or `https` URL | The page loads in a real Chromium within the timeout, its main document answers with an accepted status (`200-299` by default), and the keyword is in its text once its scripts ran, when set | `browser`: `accepted_status`, `keyword` (with `keyword_absent` it must not appear, with `keyword_regex` it is a regular expression), `ignore_tls`, `viewport_width` and `viewport_height` (1280 by 720 by default); `locations` or `regions` whose probes have a browser ([Pages in a real browser](#browser)) |
| `tcp` | `host:port` | The port accepts a connection | `tcp`: `tls`, `ignore_tls`, `query_response` (lines to `send` and to `expect`, a regular expression, in turn) |
| `ping` | A host name or address | An ICMP echo is answered | `ping`: `packets` (1 to 10, 1 by default) |
| `tailscale` | A tailnet node: its Tailscale address, MagicDNS name or host name | The node answers a ping through the tailnet, as `tailscale ping` sends it; the latency, and whether the path was direct or relayed through DERP, show on each check | None of its own; `locations` or `regions` whose hosts are in the tailnet ([Tailscale ping](#tailscale)) |
| `dns` | The name to resolve | The name resolves, to one of `expected` when given. It is asked for as written, never with the probe's search domains appended | `dns`: `record_type` (`A`, `AAAA`, `CNAME`, `MX`, `NS`, `TXT`, `SRV`, `PTR`, `CAA` or `SOA`; a CAA record matches `expected` as `0 issue "letsencrypt.org"`, `issue letsencrypt.org` or `letsencrypt.org`, a SOA record as its primary name server or in full), `resolver` (each probe's own by default), `expected` |
| `push` | None | A job reports in at least every interval | A token, shown once ([Push monitors](../guide/heartbeats.md)) |
| `postgres` | A host, or `host:port` (5432 by default) | Without `username`, the server answers the startup message, even by asking for a password. With it, the probe signs in and the query runs, returning `expected` when given | `postgres`: `tls`, `ignore_tls`, `username`, `database`, `password_file`, `query` (`SELECT 1` by default), `expected` (the first value of the first row) |
| `mysql` | A host, or `host:port` (3306 by default) | Without `username`, the server sends its handshake. With it, the probe signs in and a ping, or the query, succeeds, returning `expected` when given | `mysql`: as for `postgres`; with no `query`, a ping |
| `sqlserver` | A host, or `host:port` (1433 by default) | Without `username`, Microsoft SQL Server answers `PRELOGIN`. With it, the probe signs in with SQL Server authentication and, with `query`, the query runs, returning `expected` when given | `sqlserver`: as for `postgres`; with no `query`, signing in is enough ([SQL Server](#more-services)) |
| `mongodb` | A host, or `host:port` (27017 by default) | The server answers `hello` with `ok: 1`, and is the writable primary when `require_primary` is set; with `command`, the command answers `ok: 1`; `json_query` holds when set | `mongodb`: `tls`, `ignore_tls`, `require_primary`, `username`, `password_file` and `auth_source` (`admin` by default), `command` (a JSON object) and `database` (`admin` by default), `json_query` (as for `http`) |
| `redis` | A host, or `host:port` (6379 by default) | `PING` is answered with `PONG`, after signing in when `password_file` is set | `redis`: `tls`, `ignore_tls`, `username` (an ACL user, with `password_file`), `password_file` |
| `mqtt` | A host, or `host:port` (1883 by default, 8883 with TLS) | The broker accepts an MQTT 3.1.1 connection; with `topic`, a message comes on it within the timeout (a retained one at once), containing `keyword` or passing `json_query` when set | `mqtt`: `tls`, `ignore_tls`, `username`, `password_file`, `topic`, `keyword`, `json_query` |
| `rabbitmq` | The first node's management URL, such as `https://rabbit.example.com:15672` | A node's management API answers `ok` to its health checks: no alarm in the cluster or on the node | `rabbitmq`: `nodes` (further management URLs, asked in turn), `username` (with the `monitoring` tag), `password_file`, `ignore_tls` ([RabbitMQ](#more-services)) |
| `kafka` | A broker: a host, or `host:port` (9092 by default) | A broker answers; with `topic`, the topic exists with a leader for every partition; with `produce`, a record is written to it | `kafka`: `brokers` (further brokers, asked in turn), `topic`, `tls`, `ignore_tls`, `username`, `password_file` and `mechanism` (`plain` by default, `scram-sha-256` or `scram-sha-512`), `produce`, `message` ([Kafka](#more-services)) |
| `smtp` | A host, or `host:port` (25 by default, 465 with `tls`) | The server greets with 220 and answers `EHLO` with 2xx, after `STARTTLS` when asked | `smtp`: `starttls` (the server must offer it), `tls` (TLS from the start), `ignore_tls` |
| `grpc` | `host:port` | The standard health service, `grpc.health.v1.Health/Check`, answers `SERVING` | `grpc`: `service` (the server as a whole by default), `plaintext` (HTTP/2 in clear text, h2c, rather than over TLS), `ignore_tls`, `metadata` (request headers: lower-case keys, never `grpc-…`) |
| `docker` | A container's name or id | The container runs, on the host of each location that checks it or on the Docker host named, and, when it has a health check, is healthy | `docker`: `host`, a [Docker host](#docker-hosts); without one, `locations` names the locations whose hosts run it ([Docker containers](#docker)) |
| `snmp` | A host, or `host:port` (UDP 161 by default) | The agent gives the OID's value, which meets the condition when one is set | `snmp`: `version` (`1`, `2c` by default, or `3`), `community_file` (v1 and v2c; `public` without one), `oid`, `operator` (as for `json_query`) and `expected`; for v3, `username`, `auth_protocol` and `auth_password_file`, `priv_protocol` and `priv_password_file`, `context_name` ([SNMP](#more-services)) |
| `radius` | A host, or `host:port` (UDP 1812 by default) | The server answers an Access-Request with Access-Accept | `radius`: `username`, `password_file`, `secret_file` (the shared secret), `nas_identifier` (`beacon-probe` by default), `called_station_id`, `calling_station_id` ([RADIUS](#more-services)) |
| `game` | A host, or `host:port` | The game server answers its status query; the players online and the most it takes are shown on each check | `game`: `protocol`: `minecraft` (Java edition, TCP 25565 or the name's SRV record by default), `bedrock` (Minecraft Bedrock edition, UDP 19132), `source` (the Source engine's A2S_INFO, UDP 27015), `quake3` (id Tech 3's `getstatus`, UDP 27960) or `fivem` (FiveM and RedM, HTTP on TCP 30120) ([Game servers](#more-services)) |
| `registry` | The registry's `https` URL | The registry serves the image's manifest | `registry`: `repository`, `reference`, `username`, `password_file` |
| `git` | The repository's `https` URL | The repository answers with its refs | `git`: `username`, `password_file` |
| `rdap` | A domain | The domain is registered; its expiry is read | `rdap`: `server` (`https://rdap.org` by default) |
| `group` | None | Every monitor in the group (`parent`) is up | Down when one of its monitors is down or degraded |

Every type shares:

- `name`, `description` and `tags` (a name with an optional value, such as `team: web`; each tag's colour is set once for all monitors);
- `interval` (seconds between checks: 60 by default, 3,600 for a domain, 20 to 86,400, and up to 31 days for a push monitor), `timeout` (20 seconds by default, or four fifths of an interval shorter than 25; at most 120, and shorter than the interval), `retries` (0 to 10, 0 by default) and `retry_interval` (20 to 86,400, the interval by default);
- `locations` and `regions`: [where it is checked from](../guide/monitoring.md#targets);
- `severity` (`critical` by default, `warning` or `info`), `failure_domain` and `labels` for its alerts;
- `channels`, the [notification channels](../guide/monitoring.md#channels) that hear of it, and `resend_interval`, after how many checks they hear again while it stays down, with pauses that double after each, up to a day (0, the default, for no reminders);
- `cert_expiry_days`, how many days before the certificate or the domain expires to warn (up to 365; 0 for no warning). A new monitor that leaves it out gets 14 if its checks speak TLS and 30 if it is an `rdap` monitor. In a file, or on a monitor that has none, leaving it out means 30 for `rdap` and no warning for the others;
- `paused`, `upside_down`, `ip_version` and `parent`, the group it belongs to;
- `machine`, the [machine to open](../guide/monitoring.md#add-an-http-monitor) during an outage.

**IPv4 or IPv6** (`ip_version`; **IP version** under **From where**). A probe connects to the target's IPv4 address, or its IPv6 address when it has no IPv4 one. `ip4` or `ip6` uses that family alone: a target without such an address fails with `dns`. `dns`, `browser`, `tailscale`, `push` and `group` monitors take none, nor does `docker` on each location's own host.

**Secrets are never in the monitor.** Passwords, tokens, keys, SNMP communities and RADIUS shared secrets are files in each probe's secrets directory (`/etc/beacon-probe/secrets` by default). `password_file`, `bearer_token_file` and the other `*_file` settings give the file's name only. A value with a path in it is refused with `config.invalid`.

**Databases, brokers and mail servers** are checked in their own protocol. Give the probe an account of its own that can do no more than sign in and run the query.

- **TLS.** With `tls`, PostgreSQL and MySQL ask for TLS in their protocol; a server that does not offer it fails with `tls`. `cert_expiry_days` warns of the certificate's expiry.
- **PostgreSQL** signs in with SCRAM-SHA-256 or MD5. It sends a clear-text password only over TLS; a server asking for one on a plain connection fails with `auth`.
- **MySQL and MariaDB** sign in with `mysql_native_password` or `caching_sha2_password`. When the latter needs the password itself, the probe sends it over TLS or, without TLS, encrypted with the server's RSA key. Use TLS where someone on the path could pose as the server.
- **MongoDB** asks `hello`, which needs no sign-in. With `username`, the probe signs in to `auth_source` (`admin` by default) with SCRAM-SHA-256, or SCRAM-SHA-1 when that is all the server offers. A refusal, or a server that cannot prove it knows the password, fails with `auth`. Passwords are sent as written, without SASLprep.
  - `command`, a JSON object whose first key is the command (`{"serverStatus": 1}`), runs on `database` (`admin` by default). An answer other than `ok: 1` fails with `banner`. Keys keep their order; whole numbers are `int32`, or `int64` beyond it, as is `{"$numberLong": "…"}`.
  - `json_query` checks a value of the command's reply (or of `hello`'s), as for HTTP. Dates read as RFC 3339 (`2026-12-03T09:30:00Z`), ObjectIds in hex, binary data in base64, decimals as text. A document or array compared whole is JSON, up to 1 MiB. Replies are read up to 16 MiB.
- **SMTP** reads the greeting and says `EHLO`. It sends no mail and never signs in.

**gRPC** monitors call the standard health service. The call goes over TLS, and `cert_expiry_days` warns of the certificate's expiry; `plaintext` uses HTTP/2 in clear text (h2c), which the server must accept without an upgrade.

**Ping** uses an unprivileged ICMP socket where the system allows one (Linux within `net.ipv4.ping_group_range`, macOS, the BSDs), and otherwise a raw socket, which needs root or `CAP_NET_RAW`. Where neither opens, the check fails with `config`.

## Advanced HTTP options {#http-options}

An `http` monitor can go through a proxy, present a client certificate, trust a CA of its own, and sign in with OAuth 2 or NTLM. In the console's form they are under **Authentication** and **Proxy**, and the CA file and server name under **HTTP request**.

```json
"http": {
  "proxy_url": "socks5h://proxy.example.com:1080",
  "proxy_auth": {"username": "probe", "password_file": "proxy-password"},
  "tls_config": {"ca_file": "internal-ca.pem", "cert_file": "probe.pem", "key_file": "probe-key.pem", "server_name": "api.example.com"},
  "oauth2": {"client_id": "beacon", "client_secret_file": "oauth-secret", "token_url": "https://auth.example.com/oauth/token",
             "scopes": ["health:read"], "endpoint_params": {"audience": "https://api.example.com"}}
}
```

- **`proxy_url`**: an `http://`, `https://`, `socks5://` or `socks5h://` proxy; with SOCKS 5 the proxy resolves names either way. The user and password go in `proxy_auth` (`username`, `password_file`), never in the URL.
  - An unreachable proxy, or one that refuses the probe, fails with `proxy`. A proxy that cannot reach the target fails with `connect`.
  - An `https://` proxy's certificate is checked against the probe's own roots; the monitor's TLS settings are the target's.
- **`tls_config`**: `cert_file` and `key_file` are a client certificate and key in PEM for mutual TLS (both, or one file twice). `ca_file` replaces the system's CAs. `server_name` is the name the certificate must carry (also sent in SNI), for a URL that names an address or another host. A TLS failure either way fails with `tls`.
- **`oauth2`**: the client-credentials grant. The probe gets a token from `token_url` as `client_id`, with the secret in `client_secret_file`, and sends it as the bearer token.
  - It tries HTTP Basic, then the id and secret in the request's body. Without `client_secret_file`, it sends its id alone, for a server that knows it by its certificate. `scopes` and `endpoint_params` (such as `audience`) go with the request.
  - The token is kept until 30 seconds before it expires (5 minutes when the answer does not say), and renewed once when the target answers 401.
  - The token endpoint is reached through the monitor's proxy, trusting `ca_file` too, and is shown the client certificate when it asks. When it gives no token, the check fails with `oauth2`.
- **`ntlm`**: NTLMv2, the Windows authentication of IIS, Exchange or SharePoint, in place of `basic_auth`, `bearer_token_file` and `oauth2`:

  ```json
  "http": {"ntlm": {"username": "probe", "password_file": "ntlm-password", "domain": "EXAMPLE", "workstation": "PROBE-FRA"}}
  ```

  - `domain` may be left out when the username is `EXAMPLE\probe`; `workstation`, the machine name the probe gives, may be left out too.
  - The probe answers the server's challenge on the same HTTP/1.1 connection; the password never crosses the network. A redirect to the same host signs in again; one to another host is followed without signing in.
  - A refused sign-in, a server without NTLM (Basic or Negotiate alone) or a connection closed mid-handshake fails with `auth`; the probe's log says which. NTLMv1, Kerberos and Extended Protection (channel binding, off by default in IIS) are not supported.
- **The files** are in each probe's secrets directory, by name. The probe reads them at each check, so a renewed certificate is used from the next check on.

## How the other services are checked {#more-services}

SNMP, RADIUS and the Source engine's query go over UDP: the request is sent again every second until the timeout, and a closed port fails with `connect`.

- **SQL Server** speaks TDS 7.4 with SQL Server authentication.
  - With `tls`, the whole connection is encrypted and the certificate checked (unless `ignore_tls`); its expiry is a result. Without `tls`, the probe encrypts as the server asks (nothing, the sign-in alone, or everything) and checks no certificate.
  - A refused sign-in fails with `auth`; a database that cannot be opened, or a failing query, with `banner`.
  - The query's first value is read for integers, `bit`, `real`, `float`, `decimal` and the character types. Another type with `expected` fails with `protocol`: select it as text (`CAST(created AS nvarchar(30))`). `expected` without `query` runs `SELECT 1`.
  - Not supported: Windows and Microsoft Entra sign-in, named instances (give the instance's port) and TDS 8's strict encryption.
- **RabbitMQ** is checked through the management plugin's HTTP API, as a user with the `monitoring` tag.
  - The probe asks `/api/health/checks/alarms` and `/api/health/checks/local-alarms` on the target's node, then on each of `nodes` while those before fail, each with an equal share of the time left.
  - A memory or disk alarm fails with `alarm`; a refused user, or one without the tag, with `auth`; RabbitMQ before 3.8.10 (no health checks) with `http_status`.
- **Kafka**: the target, then each of `brokers`, is asked for metadata, each with an equal share of the time left. Asking about a topic never creates it.
  - With `topic`, the topic must exist with a leader for every partition, or the check fails with `topic`. Without it, a broker that answers is enough.
  - With `produce`, the probe also writes one record holding `message` (`beacon-probe` by default) to partition 0, which its leader must take (Kafka 0.11 or later). Leave it off where nothing should write to the topic.
  - `username` signs in with SASL by `mechanism`: `plain` (the default), `scram-sha-256` or `scram-sha-512`. With SCRAM the password never crosses the network and the broker must prove it knows it; a refusal fails with `auth`. Use `plain` only with `tls`, unless the brokers have a network of their own. OAUTHBEARER, AWS IAM and Kerberos are not supported.
- **SNMP** gets one OID with v1, v2c or v3.
  - v1 and v2c read the community from `community_file` (`public` without one). Agents drop requests with an unknown community, so a wrong one shows as `timeout`.
  - v3 signs in as `username`. `auth_protocol` (`MD5`, `SHA`, `SHA224`, `SHA256`, `SHA384` or `SHA512`) with `auth_password_file` authenticates (authNoPriv); `priv_protocol` (`DES`, or `AES` for AES-128) with `priv_password_file` also encrypts (authPriv); neither is noAuthNoPriv. `context_name` names a non-default context. Passwords are at least 8 characters; AES-192 and AES-256 are not supported.
  - An unknown user, a wrong authentication password, a security level the user may not use or an answer that does not authenticate fails with `auth`; an unknown context, with `banner`. A wrong privacy password usually shows as `timeout`.
  - With `operator`, or `expected` alone (`==`), the value must meet the condition (as numbers when both are), or the check fails with `value`. A missing OID fails with `no_such_object`.
  - Numbers show as numbers (`TimeTicks` in hundredths of a second), text as text, other bytes in hex. A number is also kept as `probe_snmp_value`, to chart or write rules on.
- **RADIUS** sends an Access-Request with the password (PAP, as RFC 2865 hides it), a Message-Authenticator, and `called_station_id` and `calling_station_id` when set, and wants Access-Accept. The server must know each probe location's address as a client, with the secret in `secret_file`.
  - Access-Reject, or an answer signed with another secret, fails with `auth`; Access-Challenge (more than a password wanted), with `banner`. A wrong secret can also show as `timeout`.
- **Game servers** are asked as the game's own server list asks: `minecraft` (Java edition's server list ping), `bedrock` (Bedrock edition's RakNet unconnected ping), `source` (A2S_INFO, which Counter-Strike, Team Fortress 2, Garry's Mod, Rust and many others answer), `quake3` (`getstatus`, which Quake III Arena, OpenArena, Urban Terror, Wolfenstein: Enemy Territory, Call of Duty 1 to 4 and other id Tech 3 games answer) or `fivem` (a FiveM or RedM server's `/info.json` and `/players.json`). Players online and the maximum are shown on each check and kept as `probe_game_players` and `probe_game_max_players`; a FiveM server that keeps its players to itself is up without them. Other games' own protocols are not supported.

## Docker containers {#docker}

A `docker` monitor asks a Docker Engine whether a container runs: the Engine on each probe location's own host, or a [Docker host](#docker-hosts), an Engine on TCP that Beacon keeps in its list.

On each location's own host, a monitor takes `locations` only, no `regions`. On a Docker host, it takes any locations or regions, or none for every location.

#### On each location's own host

Which Engine a probe asks of its own is set on the probe, never from the centre: `beacon-probe -docker-host`, `unix:///var/run/docker.sock` by default, or `tcp://127.0.0.1:2375` for an Engine or socket proxy on TCP without TLS. Without access, the check fails with `connect` (nothing at the address) or `config` (the probe may not open the socket).

**Before you give a probe the Docker socket**, know what it means:

- **Access to the socket is root on the host.** Whoever can write to it can start a privileged container. Putting the `beacon-probe` user in the `docker` group gives the probe, and anyone who takes it over, that power.
- **The probe only reads.** It sends nothing but `GET /containers/{name}/json`. The answer includes the container's environment; the probe keeps only the state and sends nothing else to the centre.
- **Someone with `config:write`** can still learn whether a container of a given name exists and runs on that host.

So give the probe a **socket proxy that allows container inspection alone**, on the loopback interface. With nginx, for example:

```nginx
server {
  listen 127.0.0.1:2375;
  location ~ ^(/v[0-9.]+)?/containers/[A-Za-z0-9][A-Za-z0-9_.-]*/json$ {
    limit_except GET { deny all; }
    proxy_pass http://unix:/var/run/docker.sock;
  }
  location / { return 403; }
}
```

Then start the probe with `-docker-host tcp://127.0.0.1:2375` (with the reference unit, `BEACON_PROBE_DOCKER_HOST=tcp://127.0.0.1:2375` in `/etc/beacon-probe/agent.env`) and restart it. A general-purpose proxy that allows every `GET` under `/containers` also serves logs and copies files out; limit it to `/json`. To read the Engine's own socket instead, the unit needs the socket's group (`systemctl edit beacon-probe`, `SupplementaryGroups=docker`).

#### On a Docker host {#docker-hosts}

A Docker host is an Engine that listens on TCP, as `DOCKER_HOST=tcp://…` names it, usually behind TLS with client certificates (`dockerd --tlsverify`). Add it in **Monitoring › Docker hosts** in the console, through `PUT /api/v1/config/docker_hosts/{name}`, or in the catalogue's files:

```yaml
docker_hosts:
  - name: build-1
    address: tcp://docker-1.example.com:2376
    tls: true
    ca_file: docker-ca.pem       # files in each probe's secrets directory, by name
    cert_file: docker-cert.pem
    key_file: docker-key.pem
```

Then choose it under **Docker host** in the monitor's form (`docker: {host: build-1}`). Every location that checks the monitor asks that Engine.

- **TLS works as `docker --tlsverify` does.** The probe checks the Engine's certificate against `ca_file` (its own roots without one) for `server_name` (the address's host without one), or not at all with `ignore_tls`, and presents the client certificate in `cert_file` and `key_file`. These are file names in each probe's [secrets directory](catalogue.md#probe-results). Copy the three files Docker's client uses (`ca.pem`, `cert.pem`, `key.pem`) to every location that checks the monitor. The keys stay on the probes' machines, and Beacon keeps only the names.
- **A Docker host is never a Unix socket.**
- **Changing a Docker host** changes every monitor that names it, at once. Beacon refuses to remove one while a monitor names it.
- **A client certificate the Engine trusts can do anything on it**, as the socket can. Where you can, put the inspection-only proxy above in front of the Engine instead, listening with TLS and `ssl_verify_client on`, and make that the Docker host.

When a probe cannot ask the Engine, the check fails and says why: `dns` or `connect` (no Engine at the address, which the detail names), `timeout`, `tls` (the Engine's certificate does not check out, or the Engine refused the probe's), `config` (a file missing from the secrets directory, or not a certificate and its key in PEM), `http_status` (an Engine behind TLS asked without it). `cert_expiry_days` warns before the Engine's certificate expires. A probe older than protocol 7 is not given the monitor, and reports nothing for it.

## Tailscale ping {#tailscale}

A `tailscale` monitor pings a node of your tailnet as `tailscale ping` does, from each of its locations, whatever the node's firewall lets in. The locations' hosts must be in the tailnet.

- **Up**: a pong within the timeout. Its latency is the response time, and each check says whether the pong came **direct** or **relayed** (through DERP or a peer relay); `probe_tailscale_direct` is 1 or 0 for alert rules, `probe_tailscale_latency_seconds` the latency. While the path is relayed, the probe pings up to twice more, a second apart.
- **Down**: `no_reply` (no pong in time), `dns` (no node of that name), `connect` (no node with that address) or `tailscale` (the probe's host has no Tailscale, it is not running, or it refused the probe).
- **Where**: `locations` or `regions` whose hosts are in the tailnet. Beacon's own location counts when the centre's host is.

The probe talks to the local API of its own host's `tailscaled` on its Unix socket, `/var/run/tailscale/tailscaled.sock` on Linux and `/var/run/tailscaled.socket` for the open-source `tailscaled` on macOS, or the one `beacon-probe -tailscale-socket` names (with the reference unit, `BEACON_PROBE_TAILSCALE_SOCKET` in `/etc/beacon-probe/agent.env`). The probe needs no root, no group and no key; a probe in a container needs the socket mounted in. Where there is no socket, as on Windows or with the macOS app, the probe runs the `tailscale` command it finds on its path instead.

## Pages in a real browser {#browser}

A `browser` monitor loads its page in a real Chromium at each of its locations and runs its scripts. Use it for a page a plain HTTP request cannot judge.

```json
{"id": "shop", "name": "Shop", "type": "browser", "target": "https://shop.example.com/", "locations": ["edge-1", "edge-2"],
 "timeout": 30, "browser": {"keyword": "Add to basket", "viewport_width": 390, "viewport_height": 844}}
```

- **When the text is read**: once the page's network has been quiet for half a second after the load event (at most five seconds), then every second while a keyword that must appear is missing.
- **The response time** is the load time, from asking for the page to its load event.
- **Each check** opens a fresh browser context, without cookies or cache, at the viewport given (1280 by 720 by default, at most 1920 by 1080). `ignore_tls` accepts any certificate. There is no `ip_version`, and no headers, credentials or proxy of its own.
- **Where**: the `locations` or `regions` whose probes have a browser.

**What the browser saw.** A failed check sends Beacon a screenshot of the viewport as the browser left it (JPEG, at most 1 MiB). Another follows every five minutes while it keeps failing, one when it passes again, and one every hour while it passes.

For each location, Beacon keeps the latest failed and the latest passed one, for up to 30 days, while the monitor and location still check the page in a browser. A screenshot the gateway cannot take is not kept for later. Find them:

- **In the console**: the monitor's page, under **What the browser saw**; an alert's page shows those taken within its window.
- **Through the API**: `GET /api/v1/monitors/{id}` lists them under `screenshots`, each with the `url` of its image, `GET /api/v1/monitors/{id}/screenshots/{location}/failure` (or `success`), with `status:read`.
- **In an alert's evidence**: `get_alert` lists those within its window, and its timeline has a `screenshot` event for each.
- **As an agent**: the MCP tool `get_monitor` with `screenshot: "failure"` (and `location` to choose whose) answers with the image.

**Give a probe a browser.** The probe has no browser of its own; it drives one over the DevTools protocol. Set it on the probe, never from the centre: `beacon-probe -browser`, or `BEACON_PROBE_BROWSER` in `/etc/beacon-probe/agent.env` with the reference unit. It is one of:

- `http://127.0.0.1:9222`, a Chromium started with `--remote-debugging-port=9222`. The probe asks it for its DevTools address (`/json/version`) before each check. Chromium answers only when asked by an IP address or `localhost`, not a host name.
- `ws://…` or `wss://…`, a browser's DevTools WebSocket itself, such as a browser service's.

A browser needs a few hundred MB of memory, more for heavy pages: run it on a host with memory to spare, beside the probe or on a machine it reaches. With Docker, [browserless](https://github.com/browserless/browserless) runs one:

```bash
docker run -d --name chromium --restart unless-stopped -p 127.0.0.1:3000:3000 \
  -e TOKEN=a-long-random-token -e CONCURRENT=4 ghcr.io/browserless/chromium
```

and the probe takes `BEACON_PROBE_BROWSER=ws://127.0.0.1:3000?token=a-long-random-token`. Or run Chromium itself, headless:

```bash
chromium --headless=new --remote-debugging-address=127.0.0.1 --remote-debugging-port=9222 \
  --user-data-dir=/var/lib/beacon-chromium
```

and the probe takes `BEACON_PROBE_BROWSER=http://127.0.0.1:9222`. Then restart the probe.

- **Keep the DevTools port to the probe.** Whoever reaches it drives the browser, and opens and reads what the browser can. Listen on the loopback interface or a network only the probe reaches, and set a token where the service takes one; the probe's log never shows it.
- **Two pages at a time.** Other checks wait, and a check's time starts on its turn.
- **Memory on the probe**: per page, at most one screenshot (1 MiB, dropped once sent) and the page's text (a million characters).

## Reasons of failure {#reasons}

Every failed check keeps its reason. The monitor's page, `get_alert` and `probe_failure_info{reason}` in VictoriaMetrics give it. For `http_status`, `body`, `keyword`, `dns_answer`, `json_query`, `value` and an expired certificate, `seen` and `expected` beside it give what the check saw and what the monitor expects (`502`, `2xx`), in the monitor's state and changes, in the alert's annotations and in the messages:

| Reason | What happened |
| --- | --- |
| `dns` | The name did not resolve |
| `dns_answer` | The name resolved, but not to what was expected |
| `connect` | The connection was refused or reset, or no Docker Engine answers at the probe's `-docker-host` or at a Docker host's address |
| `proxy` | The monitor's proxy could not be reached, or refused the probe (its password, its rules) |
| `timeout` | No answer in time |
| `tls` | The TLS handshake or the certificate failed |
| `not_ssl` | Plain HTTP where HTTPS was required |
| `redirects` | More redirects than allowed |
| `http_status` | A status code the monitor does not accept |
| `body`, `keyword` | The keyword is missing, or one that must be absent is there |
| `json_query` | The JSON query did not hold |
| `protocol` | An answer of the wrong kind: not JSON, not the protocol of the database, broker, mail server, SNMP agent, RADIUS or game server, or not gRPC over HTTP/2 |
| `banner` | A server did not say what was expected: a TCP line, an error, a refusal, or a value other than `expected` |
| `no_reply` | No echo reply to a ping, or no pong to a Tailscale ping |
| `auth`, `manifest` | The credentials were refused (a database, Redis, an MQTT broker, RabbitMQ, Kafka, a RADIUS server, a registry, a Docker socket proxy, an NTLM sign-in) or a server offers no NTLM, or a registry has no such manifest |
| `alarm` | A RabbitMQ node has a memory or disk alarm in effect, in the cluster or on the node |
| `topic` | A Kafka topic is missing or in error, has a partition without a leader, or its leader refused the record written to it |
| `no_such_object`, `value` | An SNMP agent has no such OID; its value did not meet the condition |
| `oauth2` | The OAuth 2 token endpoint gave no token: it refused the client, gave something else or could not be reached. The target was not asked |
| `grpc_…` | A gRPC call failed with that status: `grpc_unimplemented` (no health service), `grpc_not_found` (the server does not know the service), `grpc_unavailable`, `grpc_unauthenticated` and the rest. An HTTP status from a proxy counts as gRPC clients take it: 502, 503 and 504 as `grpc_unavailable` |
| `not_serving` | The gRPC health service answered, but not `SERVING` |
| `not_found`, `not_running`, `unhealthy` | The Docker Engine has no such container; it is not running (the probe's log and `probe_docker_container_state` say whether exited, paused or restarting); its health check does not say `healthy` |
| `browser` | The probe has no browser (`-browser`), or cannot reach or drive the one it was given ([Pages in a real browser](#browser)) |
| `tailscale` | The probe's host has no Tailscale (no local API socket, no `tailscale` command), it is not running, or it refused the probe ([Tailscale ping](#tailscale)) |
| `config` | The monitor or the probe cannot run the check |
| `no_push` | A push monitor's job did not report in time |
| `push_down` | A push monitor's job reported `down` |
| `upside_down` | The check passed, and the monitor is upside down |

**Check now.** To check a monitor without waiting for its interval, choose **Check now** on its page, send `POST /api/v1/probe-now` with its id as `service` (`{"service": "shop"}`, with `alerts:write`), or use the MCP tool `probe_now`. Every location checks it at once and answers within the wait (45 seconds by default, at most 90). Push, group and paused monitors are not probed (`monitor.not_probed`).

When a monitor always fails from one location only, see [A target always fails](../self-hosting/troubleshooting.md#a-target-always-fails).
