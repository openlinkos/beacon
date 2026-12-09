# Monitor a service

By the end of this page, a service of yours is checked from every probe location you choose, Beacon judges whether it is down, and each failure carries its reason.

A monitor says what to check, how often, from where, when it counts as down and who hears of it. Each change is checked first, reaches the probes at once (no probe to redeploy) and can be reverted. Jobs that report in and things that expire are on the next page, [Push monitors and expiring resources](heartbeats.md).

**You need:**

- A centre with at least one probe location reporting. A new install checks from itself ([Beacon's own location](../self-hosting/probes.md#beacons-own-location)); to add more, see [Probe locations](../self-hosting/probes.md).
- A console account or credential with `config:write`. Reads take `status:read`.

The reference deployment runs commands as `docker exec beacon beacon …`.

## Add a monitor {#add-an-http-monitor}

1. **Open Monitors** in the console and choose **Add monitor**.
2. **Choose the type, a target and a name.** Left empty, the name is the URL's host, or the target.
3. **Choose where and how often**: the probe locations, the interval, and how many failures in a row count as down. The form also shows the type's own settings.
4. **Save.** It takes effect at once: the monitor's page fills with checks within an interval.

Through the API, with a `config:write` credential:

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  "https://status.example.com/api/v1/monitors?note=the+shop" \
  -d '{"name": "Shop", "type": "http", "target": "https://shop.example.com/healthz",
       "interval": 60, "retries": 2, "http": {"keyword": "ok"}}'
```

The answer holds the monitor, the new version and the change, which is echoed to the alert chat. An agent uses the MCP tool `save_monitor`. Without an `id`, Beacon makes one from the name (`shop`). The id is the `service` label of the monitor's results, alerts, status page components and silences.

**The monitor's page** shows its state, a bar of its latest checks, uptime over 24 hours, 30 days and a year, response times by location (an hour to a week), each location's latest result and reason, and its changes of state.

- **Uptime is a share of time.** Each check stands for the time since the one before it from the same location (or the push before it), at most an interval. Frequent pushes or quick retries weigh no more than the time they cover.
- **Clone** makes a paused copy to start from. Several monitors can be paused, resumed or removed at once.
- **Clear statistics** (the **…** menu, `config:write`) starts the figures again, for example after you changed what the monitor checks. It clears the uptime, the latest checks and their response times, and the changes of state.

Clearing keeps the state now, each location's latest result and the alerts, so it pages nobody and resolves nothing. It keeps what the probes wrote to VictoriaMetrics, so the response-time chart (read there when it can be) and the status pages' 90-day history do not change. It cannot be undone.

Clearing is recorded in the audit log (`monitor_clear_stats`) and echoed to the alert chat; it is refused with `audit.not_recorded` when the audit log cannot be written. Through the API it is `DELETE /api/v1/monitors/{id}/stats`. There is no MCP tool, so an agent cannot clear what people look back on.

**A machine to open.** If operators should open one machine during an outage, set the monitor's designated machine (`machine`) to its enrolled SSH registration; this takes access to that machine. A new `ServiceDown` alert then links to it. SSH still takes the operator's own account and key.

## Monitor types {#types}

| Type | Target | What passes | Its settings |
| --- | --- | --- | --- |
| `http` | An `http` or `https` URL | An accepted status code (`200-299` by default), and the keyword or JSON query when set | `http`: `method`, `headers`, `body`, `accepted_status` (codes and ranges such as `200-299`, `301`), `keyword` (with `keyword_absent` it must not appear, with `keyword_regex` it is a regular expression), `json_query` (`path`, `operator` `==`, `!=`, `<`, `<=`, `>`, `>=` or `contains`, `value`), `basic_auth`, `bearer_token_file`, `max_redirects` (10 by default, 0 for none), `ignore_tls`, `require_tls`, and `proxy_url`, `proxy_auth`, `tls_config`, `oauth2` and `ntlm` ([Proxies, client certificates, OAuth 2 and NTLM](#http-options)) |
| `browser` | An `http` or `https` URL | The page loads in a real Chromium within the timeout, its main document answers with an accepted status (`200-299` by default), and the keyword is in its text once its scripts ran, when set | `browser`: `accepted_status`, `keyword` (with `keyword_absent` it must not appear, with `keyword_regex` it is a regular expression), `ignore_tls`, `viewport_width` and `viewport_height` (1280 by 720 by default); `locations` or `regions` whose probes have a browser ([Pages in a real browser](#browser)) |
| `tcp` | `host:port` | The port accepts a connection | `tcp`: `tls`, `ignore_tls`, `query_response` (lines to `send` and to `expect`, a regular expression, in turn) |
| `ping` | A host name or address | An ICMP echo is answered | `ping`: `packets` (1 to 10) |
| `tailscale` | A tailnet node: its Tailscale address, MagicDNS name or host name | The node answers a ping through the tailnet, as `tailscale ping` sends it; the latency, and whether the path was direct or relayed through DERP, show on each check | None of its own; `locations` or `regions` whose hosts are in the tailnet ([Tailscale ping](#tailscale)) |
| `dns` | The name to resolve | The name resolves, to one of `expected` when given. It is asked for as written, never with the probe's search domains appended | `dns`: `record_type` (`A`, `AAAA`, `CNAME`, `MX`, `NS`, `TXT`, `SRV`, `PTR`, `CAA` or `SOA`; a CAA record matches `expected` as `0 issue "letsencrypt.org"`, `issue letsencrypt.org` or `letsencrypt.org`, a SOA record as its primary name server or in full), `resolver` (each probe's own by default), `expected` |
| `push` | None | A job reports in at least every interval | A token, shown once ([Push monitors](heartbeats.md)) |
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
- `interval` (seconds between checks, 60 by default, at least 20), `timeout` (20 seconds by default, shorter than the interval), `retries` and `retry_interval`;
- `locations` and `regions`: [where it is checked from](#targets);
- `severity` (`critical` by default, `warning` or `info`), `failure_domain` and `labels` for its alerts;
- `channels`, the [notification channels](#channels) that hear of it, and `resend_interval`;
- `paused`, `upside_down`, `cert_expiry_days`, `ip_version` and `parent`, the group it belongs to.

**IPv4 or IPv6** (`ip_version`; **IP version** under **From where**). A probe connects to the target's IPv4 address, or its IPv6 address when it has no IPv4 one. `ip4` or `ip6` uses that family alone: a target without such an address fails with `dns`. `dns`, `browser`, `tailscale`, `push` and `group` monitors take none, nor does `docker` on each location's own host.

**Secrets are never in the monitor.** Passwords, tokens, keys, SNMP communities and RADIUS shared secrets are files in each probe's secrets directory (`/etc/beacon-probe/secrets` by default). `password_file`, `bearer_token_file` and the other `*_file` settings give the file's name only. A value with a path in it is refused with `config.invalid`, so `config:write` cannot have a probe read any other file.

**Databases, brokers and mail servers** are checked in their own protocol, with no driver on the probe. Give the probe an account of its own that can do no more than sign in and run the query.

- **TLS.** With `tls`, PostgreSQL and MySQL ask for TLS in their protocol; a server that does not offer it fails with `tls`. `cert_expiry_days` warns of the certificate's expiry, as for HTTPS.
- **PostgreSQL** signs in with SCRAM-SHA-256 or MD5. It sends a clear-text password only over TLS; a server asking for one on a plain connection fails with `auth`.
- **MySQL and MariaDB** sign in with `mysql_native_password` or `caching_sha2_password`. When the latter needs the password itself, the probe sends it over TLS or, without TLS, encrypted with the server's RSA key (as `mysql --get-server-public-key` does). Use TLS where someone on the path could pose as the server.
- **MongoDB** asks `hello`, which needs no sign-in. With `username`, the probe signs in to `auth_source` (`admin` by default) with SCRAM-SHA-256, or SCRAM-SHA-1 when that is all the server offers. A refusal, or a server that cannot prove it knows the password, fails with `auth`. Passwords are sent as written, without SASLprep.
  - `command`, a JSON object whose first key is the command (`{"serverStatus": 1}`), runs on `database` (`admin` by default). An answer other than `ok: 1` fails with `banner`. Keys keep their order; whole numbers are `int32`, or `int64` beyond it, as is `{"$numberLong": "…"}`.
  - `json_query` checks a value of the command's reply (or of `hello`'s), as for HTTP. Dates read as RFC 3339 (`2026-12-03T09:30:00Z`), ObjectIds in hex, binary data in base64, decimals as text. A document or array compared whole is JSON, up to 1 MiB. Replies are read up to 16 MiB.
  - `username`, `command` and `json_query` need probe protocol 5 ([Where it is checked from](#targets)).
- **SMTP** reads the greeting and says `EHLO`. It sends no mail and never signs in.
- **SQL Server, RabbitMQ, Kafka, SNMP, RADIUS and game servers** have [their own section](#more-services).
- **The monitor's page** says how the check is made: over TLS, as which user, the query and the value expected.

**gRPC** monitors call the standard health service, as `grpc_health_probe` does. The call goes over TLS, and `cert_expiry_days` warns of the certificate's expiry; `plaintext` uses HTTP/2 in clear text (h2c), which the server must accept without an upgrade.

- No health service fails with `grpc_unimplemented`; a `service` the server does not know, with `grpc_not_found`.
- Any other status than `OK` fails with `grpc_` and the status's name; an answer other than `SERVING`, with `not_serving`.

**Ping** needs no extra software. It uses an unprivileged ICMP socket where the system allows one (Linux within `net.ipv4.ping_group_range`, macOS, the BSDs), and otherwise a raw socket, which needs root or `CAP_NET_RAW`. Where neither opens, the check fails with `config` and says why.

### Proxies, client certificates, OAuth 2 and NTLM {#http-options}

An `http` monitor can go through a proxy, present a client certificate, trust a CA of its own, and sign in with OAuth 2 or NTLM. The settings take the Prometheus Blackbox Exporter's names. In the console's form they are under **Authentication** and **Proxy**, and the CA file and server name under **HTTP request**.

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
  - The token endpoint is reached through the monitor's proxy, trusting `ca_file` too, and is shown the client certificate when it asks. When it gives no token, the check fails with `oauth2` and the target is not asked.
- **`ntlm`**: NTLMv2, the Windows authentication of IIS, Exchange or SharePoint, in place of `basic_auth`, `bearer_token_file` and `oauth2`:

  ```json
  "http": {"ntlm": {"username": "probe", "password_file": "ntlm-password", "domain": "EXAMPLE", "workstation": "PROBE-FRA"}}
  ```

  - `domain` may be left out when the username is `EXAMPLE\probe`; `workstation`, the machine name the probe gives, may be left out too.
  - The probe answers the server's challenge on the same HTTP/1.1 connection; the password never crosses the network. A redirect to the same host signs in again; one to another host is followed without signing in.
  - A refused sign-in, a server without NTLM (Basic or Negotiate alone) or a connection closed mid-handshake fails with `auth`; the probe's log says which. NTLMv1, Kerberos and Extended Protection (channel binding, off by default in IIS) are not supported.
- **The files** are in each probe's secrets directory, by name. The probe reads them at each check, so a renewed certificate is used from the next check on.

These settings need probe protocol 5 ([Where it is checked from](#targets)).

### SQL Server, RabbitMQ, Kafka, SNMP, RADIUS and game servers {#more-services}

These types need probe protocol 5 ([Where it is checked from](#targets)), and add nothing to the probe. SNMP, RADIUS and the Source engine's query go over UDP: the request is sent again every second until the timeout, and a closed port fails with `connect`.

- **SQL Server** speaks TDS 7.4 with SQL Server authentication.
  - With `tls`, the whole connection is encrypted and the certificate checked (unless `ignore_tls`); its expiry is a result. Without `tls`, the probe encrypts as the server asks (nothing, the sign-in alone, or everything) and checks no certificate, as SQL Server's own clients do.
  - A refused sign-in fails with `auth`; a database that cannot be opened, or a failing query, with `banner`.
  - The query's first value is read for integers, `bit`, `real`, `float`, `decimal` and the character types. Another type with `expected` fails with `protocol`: select it as text (`CAST(created AS nvarchar(30))`). `expected` without `query` runs `SELECT 1`.
  - Not supported: Windows and Microsoft Entra sign-in, named instances (give the instance's port) and TDS 8's strict encryption.
- **RabbitMQ** is checked through the management plugin's HTTP API, as a user with the `monitoring` tag, as Uptime Kuma does.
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
- **Game servers** are asked as the game's own server list asks: `minecraft` (Java edition's server list ping), `bedrock` (Bedrock edition's RakNet unconnected ping), `source` (A2S_INFO, which Counter-Strike, Team Fortress 2, Garry's Mod, Rust and many others answer), `quake3` (`getstatus`, which Quake III Arena, OpenArena, Urban Terror, Wolfenstein: Enemy Territory, Call of Duty 1 to 4 and other id Tech 3 games answer) or `fivem` (a FiveM or RedM server's `/info.json` and `/players.json`). Players online and the maximum are shown on each check and kept as `probe_game_players` and `probe_game_max_players`; a FiveM server that keeps its players to itself is up without them. Other games' own protocols are not supported. `bedrock`, `quake3` and `fivem` need probe protocol 7 ([Where it is checked from](#targets)).

### Docker containers {#docker}

A `docker` monitor asks a Docker Engine whether a container runs: the Engine on each probe location's own host, or a [Docker host](#docker-hosts), an Engine on TCP that Beacon keeps in its list. Either way the probe sends one request, `GET /containers/{name}/json`.

- **Up**: the container is running (not paused or restarting) and, when it has a health check, healthy.
- **Down**: `not_found` (no such container), `not_running` (exited, paused or restarting) or `unhealthy` (its health check says `starting` or `unhealthy`).
- **Where**: on each location's own host, `locations` only, no `regions`, since a host that does not run the container would find it missing. On a Docker host, any locations or regions, or every location.

#### On each location's own host

Which Engine a probe asks of its own is set on the probe, never from the centre: `beacon-probe -docker-host`, `unix:///var/run/docker.sock` by default, or `tcp://127.0.0.1:2375` for an Engine or socket proxy on TCP without TLS. Without access, the check fails with `connect` (nothing at the address) or `config` (the probe may not open the socket).

**Before you give a probe the Docker socket**, know what it means:

- **Access to the socket is root on the host.** Whoever can write to it can start a privileged container. Putting the `beacon-probe` user in the `docker` group gives the probe, and anyone who takes it over, that power.
- **The probe only reads.** It sends nothing but `GET /containers/{name}/json`, with the name checked (letters, digits, dots, dashes and underscores). The answer includes the container's environment; the probe keeps only the state and sends nothing else to the centre.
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

A Docker host is an Engine that listens on TCP, as `DOCKER_HOST=tcp://…` names it, usually behind TLS with client certificates (`dockerd --tlsverify`). Add it on **Docker hosts** in the console, through `PUT /api/v1/config/docker_hosts/{name}`, or in the catalogue's files:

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

- **TLS works as `docker --tlsverify` does.** The probe checks the Engine's certificate against `ca_file` (its own roots without one) for `server_name` (the address's host without one), or not at all with `ignore_tls`, and presents the client certificate in `cert_file` and `key_file`. These are file names in each probe's [secrets directory](../reference/catalogue.md#probe-results), as an HTTP monitor's client certificate is: copy the three files Docker's client uses (`ca.pem`, `cert.pem`, `key.pem`) to every location that checks the monitor. The keys stay on the probes' machines; Beacon's database holds only the names, and no answer or log shows what the files hold.
- **A Docker host is never a Unix socket.** The socket a probe opens stays its operator's choice, so whoever has `config:write` cannot have a probe open a socket on its machine.
- **Changing a Docker host** changes every monitor that names it, at once. Beacon refuses to remove one while a monitor names it.
- **A client certificate the Engine trusts can do anything on it**, as the socket can. Where you can, put the inspection-only proxy above in front of the Engine instead, listening with TLS and `ssl_verify_client on`, and make that the Docker host.

When a probe cannot ask the Engine, the check fails and says why: `dns` or `connect` (no Engine at the address, which the detail names), `timeout`, `tls` (the Engine's certificate does not check out, or the Engine refused the probe's), `config` (a file missing from the secrets directory, or not a certificate and its key in PEM), `http_status` (an Engine behind TLS asked without it). The Engine's certificate's expiry is kept as for HTTPS, so `cert_expiry_days` warns before it runs out. A probe older than protocol 7 is not given the monitor, and reports nothing for it.

### Tailscale ping {#tailscale}

A `tailscale` monitor pings a node of your tailnet as `tailscale ping` does, from each of its locations, whose hosts are in the tailnet. The ping is Tailscale's own, which the node's `tailscaled` answers itself, so it says whether the node is reachable over the tailnet whatever its firewall lets in.

- **Target**: the node's Tailscale address (`100.101.102.103`), its MagicDNS name (`nas.tail1234.ts.net`) or its host name (`nas`), as `tailscale status` lists them.
- **Up**: a pong within the timeout. Its latency is the response time, and each check says whether the pong came **direct** or **relayed** (through DERP or a peer relay); `probe_tailscale_direct` is 1 or 0 for alert rules, `probe_tailscale_latency_seconds` the latency. While the path is relayed, the probe pings up to twice more, a second apart, as `tailscale ping` does until the path is direct.
- **Down**: `no_reply` (no pong in time), `dns` (no node of that name), `connect` (no node with that address) or `tailscale` (the probe's host has no Tailscale, it is not running, or it refused the probe).
- **Where**: `locations` or `regions` whose hosts are in the tailnet. Beacon's own location counts when the centre's host is.

Nothing about Tailscale is set in Beacon: each probe asks the Tailscale on its own host. It talks to `tailscaled`'s local API on its Unix socket, `/var/run/tailscale/tailscaled.sock` on Linux and `/var/run/tailscaled.socket` for the open-source `tailscaled` on macOS, or the one `beacon-probe -tailscale-socket` names (with the reference unit, `BEACON_PROBE_TAILSCALE_SOCKET` in `/etc/beacon-probe/agent.env`). `tailscaled` lets any local user ping and read its status, so the probe needs no root, no group and no key of its own; a probe in a container needs the socket mounted in. Where there is no socket, as on Windows or with the macOS app, the probe runs the `tailscale` command it finds on its path instead, with the same pings. The probe only pings: it changes nothing in Tailscale.

### Pages in a real browser {#browser}

A `browser` monitor loads its page in a real Chromium at each of its locations, scripts and all, as Uptime Kuma's browser engine monitor does. Use it for a page a plain HTTP request cannot judge: one a script fills in, or one that shows an error only once its scripts ran.

```json
{"id": "shop", "name": "Shop", "type": "browser", "target": "https://shop.example.com/", "locations": ["edge-1", "edge-2"],
 "timeout": 30, "browser": {"keyword": "Add to basket", "viewport_width": 390, "viewport_height": 844}}
```

- **What passes.** The main document answers with an accepted status (`200-299` by default), the page fires its load event within the timeout and, with `keyword`, its text contains the keyword once its scripts ran. `keyword_absent` and `keyword_regex` work as for `http`.
- **When the text is read**: once the page's network has been quiet for half a second after the load event (at most five seconds), then every second while a keyword that must appear is missing.
- **The response time** is the load time, from asking for the page to its load event.
- **Each check** opens a fresh browser context, without cookies or cache, at the viewport given (1280 by 720 by default, at most 1920 by 1080). `ignore_tls` accepts any certificate. There is no `ip_version`, and no headers, credentials or proxy of its own.
- **Where**: the `locations` or `regions` whose probes have a browser. It needs probe protocol 6 ([Where it is checked from](#targets)).

Its failures: `dns`, `connect`, `timeout`, `tls`, `redirects` and `proxy` come from Chromium's network error, and `timeout` also means the page did not finish loading. `http_status` is a status not accepted; `body`, a keyword missing; `keyword`, one present that must be absent. `browser` means the probe has no browser, or cannot reach or drive it, so a broken browser is never taken for a broken site.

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
- **Two pages at a time.** A probe's browser loads at most two pages at once; a check's time starts on its turn.
- **Memory on the probe**: per page, at most one screenshot (1 MiB, dropped once sent) and the page's text (a million characters).

## When a monitor is down {#evaluation}

Beacon judges every monitor itself, from the results the probes push:

- **A location fails** a monitor once it has failed more times in a row than the monitor's `retries`. After a failure, the location checks again after `retry_interval` (the interval by default). Meanwhile the monitor is **pending**.
- **The monitor is down** when the locations failing are at least two and at least half of those reporting, or the only one reporting. One location's hiccup pages nobody.
- **It is degraded** when some locations fail it, but too few to call it down.
- **It is up again** on the first success that breaks that.
- A location that has reported nothing for three intervals (and at least two minutes) is not counted.
- **A push monitor** is down once its job has missed more intervals than its `retries`, or reported `down` that many times in a row. Each interval missed is a beat, which its heartbeat bar and uptime count.
- **A group** takes the worst state of its monitors; a degraded member makes the group down. It checks nothing itself: at each change, and every interval besides, it records a beat of that state, which its heartbeat bar and uptime count.

The states are `up`, `down`, `pending`, `degraded`, `maintenance`, `paused` and `unknown` (no result yet).

| Alert | When | Severity |
| --- | --- | --- |
| `ServiceDown` | The monitor is down | The monitor's |
| `ServiceDegraded` | At least two locations fail it, fewer than half, for 5 minutes | `warning` |
| `MainlandPathDegraded` | Every mainland location fails it while the overseas ones succeed, for 5 minutes: most likely the path, not the service | `warning` |
| `CertificateExpiring` | The certificate expires within `cert_expiry_days` | `warning`, `critical` within 7 days |
| `DomainExpiring` | An `rdap` monitor's domain expires within `cert_expiry_days` | `warning`, `critical` within 7 days |

The alerts go to the on-call people, cards, agents' hooks and the [notification channels](#channels), and resolve when the monitor recovers. Each carries the reason and the failing locations; [the evidence](on-call.md#the-evidence) shows each location's result. The alert's page and the channels say it in the reader's language.

**A group's alert** names its failing monitors with why (`Shop is down: Shop API (Connection failed), Shop web (Unexpected HTTP status).`). Its annotation `members` lists them by id with the reason (`shop-api: connect, shop-web: http_status`), and its `reason` is its worst monitor's. Its timeline shows its members' changes of state beside its own, each marked `member_of` the group.

- **Upside-down** (`upside_down: true`) turns each check round: failing counts as up, passing as down. Use it for something that must stay unreachable.
  - The alert's page (in the console and behind a share link) says what each location found and what that makes of the monitor (*Reachable · Upside down: down when it is reachable*).
  - The evidence keeps each check as made: an agent reads `ok: true` with `upside_down: true`, beside the alert's reason `upside_down`.
  - A group cannot be upside down; set it on its monitors. Asking for it on a group is refused with `config.invalid`, and the form does not offer it.
- **Paused** monitors are not checked, and their alerts resolve.
- **Maintenance** a person planned keeps its monitors in the `maintenance` state and quiet ([Maintenance](#maintenance)).
- **Reminders**: with `resend_interval` set, the notification channels are told again every so many checks while the monitor stays down.

The rule engine keeps `ProbeLocationDown` (a probe location stops reporting) and `ResourceExpiring` ([expiring resources](heartbeats.md#watch-things-that-expire)), and any rules of your own.

## Where it is checked from {#targets}

- **`locations`** names probe locations by id.
- **`regions`** names regions, `overseas` or `mainland`: every location in them.
- With neither, every location checks the monitor.

A push or group monitor is not probed. The probes pick up a change on their next fetch, within a minute, and check each monitor at its own interval.

A probe skips the monitors it cannot check, and reports nothing for them. Each probe protocol checks what the one before it did, and adds:

| Probe protocol | Adds |
| --- | --- |
| 1 | The `http`, `tcp`, `registry`, `git` and `rdap` monitors it can describe, at the probe's own interval rather than the monitor's |
| 2 | `ping` and `dns`; keywords and JSON queries, request bodies, authentication and TLS options |
| 3 | `postgres`, `mysql`, `mongodb`, `redis`, `mqtt` and `smtp` |
| 4 | `grpc` and `docker` |
| 5 | HTTP with a proxy, a client certificate, a `ca_file` or `server_name`, OAuth 2 or NTLM; `sqlserver`, `rabbitmq`, `kafka`, `snmp`, `radius` and `game`; MQTT with a `topic`; MongoDB with a `username`, `command` or `json_query` |
| 6 | `browser` |
| 7 | `docker` on a Docker host; `tailscale`; `game` with `bedrock`, `quake3` or `fivem` |

Upgrade `beacon-probe` on a location to have it check them all.

## Add a probe location {#locations}

A location is one machine running `beacon-probe agent`. Add it to the catalogue first, then install the probe there; enrolling an id the catalogue lacks fails. Beacon's own location, `beacon`, runs in Beacon instead: **Settings › Checks from Beacon** turns it on and names it ([Beacon's own location](../self-hosting/probes.md#beacons-own-location)).

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  "https://status.example.com/api/v1/config/locations/edge-2?note=new+node" \
  -d '{"name": "Germany - Frankfurt", "region": "overseas", "network": "BGP", "probe": {"timeout": "30s"}}'
```

The answer holds the new version and the item, and the change is echoed to the alert chat.

In the console, **Probe locations** lists each location with its region, network and how many monitors fail from it now. **Add location** does what the request above does; a location's drawer changes or removes it. With `machines:write` as well, the drawer's **Probe token** section offers **Issue token**, or **Make a new token** once it has one: after you confirm, the probe can no longer push with the old one. The secret is shown once.

The gateway labels everything a probe writes with `location`, `region`, `network` and `host` from the catalogue, and `job="probe"`, in place of anything the probe says about itself.

- `region` (`overseas` or `mainland`) lets Beacon tell a path problem from an outage.
- `name` is public, shown on the [status pages](status-pages.md). Name locations by place and network, never by vendor.

Every field of the entry is in the catalogue reference: [The catalogue](../reference/catalogue.md).

## Why a check failed {#reasons}

Every failed check keeps its reason. The monitor's page, `get_alert` and `probe_failure_info{reason}` in VictoriaMetrics give it:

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

When a monitor always fails from one location only, [A target always fails](../self-hosting/troubleshooting.md#a-target-always-fails) walks the reasons.

## Notification channels {#channels}

Besides the on-call people (cards, the incident chat, phone escalation), alerts can go to notification channels. In the console, open **Notification channels** and choose **Add channel**. **Send a test** sends a message at once with what the form says, before you save it. A saved channel's secrets go only where it was saved to send them: when you change its URL, or a mail server's host, port or security, give its secrets again to test or save it (a signing secret, which never leaves Beacon, stays). A channel is one of:

| Type | What it needs |
| --- | --- |
| `webhook` | A URL and a signing secret: signed JSON like the [notification webhook](../integrations/notification-webhook.md)'s, at `version` 2, with `title`, `text` and the alert's `monitor`, `service` and `reason` |
| `slack` | The incoming webhook URL; or, with actions from the chat on, a bot token, the channel's ID and an app-level token ([Act on alerts from the chat](#chat-actions)) |
| `discord`, `teams`, `google_chat`, `rocket_chat`, `flock`, `wecom` | The incoming webhook URL |
| `stackfield` | The URL of a room's Chat Message webhook |
| `bitrix24` | An inbound webhook's URL with the `im` scope, such as `https://example.bitrix24.com/rest/1/abc123/`, and the chat: `chat` and a group chat's number, such as `chat42`, or a user's number for a personal chat |
| `mattermost` | The incoming webhook URL, and a channel and a username to post as when you want others than the webhook's (the username only when the server lets integrations override it) |
| `zulip` | The Zulip site, a bot's email address and API key, and either a channel and a topic (each monitor's own topic when none is given) or the recipients of a direct message: users' email addresses, comma-separated |
| `webex` | A bot's access token and the id of a space the bot is in |
| `feishu`, `dingtalk` | The group bot's webhook URL, and its signing secret when set. A Lark custom bot's webhook (`open.larksuite.com`) works as `feishu` |
| `kook` | A bot token and the id of a text channel the bot may post in |
| `telegram` | A bot token and a chat id; with actions from the chat on, its messages carry buttons ([Act on alerts from the chat](#chat-actions)) |
| `email` | An SMTP host, port, security (`starttls`, `tls` or `none`), username, password, sender and recipients |
| `mailgun` | An API key (or the domain's sending key), the sending domain, a sender, the recipients (comma-separated) and the region (`us` or `eu`) |
| `sendgrid` | An API key, a verified sender, the recipients and the region (`us`, or `eu` for a subuser in the European region) |
| `resend` | An API key, a sender on a verified domain and up to 50 recipients |
| `brevo` | An API key, a verified sender and the recipients |
| `serverchan` | A ServerChan Turbo SendKey (`SCT…`); ServerChan³ keys (`sctp…`) are refused |
| `pushplus` | A PushPlus token |
| `pushdeer` | A push key, and the server when you run your own (`https://api2.pushdeer.com` by default) |
| `pushover` | A user key, an application token and a priority |
| `pushbullet` | An access token; the push goes to all your devices |
| `pushsafer` | A private or alias key, and the device: a device id, a device group id (`gs…`), or `a` for all your devices (the default) |
| `bark` | The device URL |
| `ntfy` | A server (`https://ntfy.sh` by default), a topic, a token when needed and a priority |
| `gotify` | A server, an application token and a priority |
| `gorush` | A [gorush](https://github.com/appleboy/gorush) server, the device tokens (comma-separated), the platform (`ios` or `android`) and, for iOS, the app's bundle id when your server needs it |
| `techulus_push` | An account or team API key, and a channel when you want another than the feed |
| `apprise_api` | An [Apprise API](https://github.com/caronc/apprise-api) server, and either the key of a configuration saved there or Apprise URLs; tags to choose among the configuration's URLs, and a user and password when the server asks for them |
| `home_assistant` | The Home Assistant server, a long-lived access token and the notify action, such as `mobile_app_my_phone` |
| `matrix` | A homeserver, a room id and an access token |
| `signal` | A [signal-cli-rest-api](https://github.com/bbernhard/signal-cli-rest-api) server, the number it sends from and the recipients: phone numbers or group ids, comma-separated |
| `threema` | A Threema Gateway ID in basic mode (`*…`), its API secret and the recipient's Threema ID |
| `line` | A LINE Messaging API channel access token and the user, group or room id to push to |
| `onebot` | A [OneBot v11](https://github.com/botuniverse/onebot-11) server's HTTP address, its access token when it has one, and a QQ user's or group's number (`message_type` `private` or `group`) |
| `whapi` | A [Whapi.Cloud](https://whapi.cloud) channel's API token and the recipient: a phone number without `+`, or a chat id ending in `@s.whatsapp.net` or `@g.us` |
| `waha` | A [WAHA](https://waha.devlike.pro) server, its API key, the session (`default` by default) and a chat id, such as `15551234567@c.us`, or a group's ending in `@g.us` |
| `pagerduty` | The integration key of an Events API v2 integration, and the region (`us` or `eu`) |
| `opsgenie` | The key of an API integration, and the region (`us` or `eu`) |
| `splunk_oncall` | The REST endpoint URL, with the routing key at its end |
| `grafana_oncall` | The URL of a Formatted Webhook integration in Grafana OnCall or Grafana IRM |
| `goalert` | The URL of a Generic API integration key, with its token |
| `pagertree` | The URL of a Webhook integration |
| `signl4` | The team's webhook URL, with the team secret at its end |
| `squadcast` | The webhook URL of an Incident Webhook alert source |
| `alerta` | The API's address, such as `https://alerta.example.com/api`, an API key and the environment (`Production` by default) |
| `keep` | Keep's API (`https://api.keephq.dev` by default, or your own Keep backend) and an API key with the `write:alert` scope |
| `twilio` | An account SID, an auth token, the Twilio number to send from and the number to send to: a text message |
| `sevenio` | A seven.io API key, the recipients (comma-separated) and a sender name or number when you want another than the account's |
| `46elks` | The API username and password, a sender (a name of 3 to 11 letters and digits, or a number) and the number to send to |
| `octopush` | The account's email address and API key, the recipients, a sender name where the operator allows one, and the type (`sms_premium` or `sms_low_cost`) |
| `smsc` | The SMSC login and password, the recipients, a registered sender name if you want one, and the site (`https://smsc.ru` by default, or your country's, such as `https://smsc.kz`) |
| `smseagle` | An [SMSEagle](https://www.smseagle.eu) device's address, an API access token allowed to send SMS (API v2) and the recipients |

- **Email services** send the title as the subject and the message, with its link, as plain text (Brevo also as HTML, which it requires), from the sender to every recipient.
- **SMS gateways** send the title, the message and the link as one text message. Give phone numbers in international format, such as `+15551234567`. Octopush's go as transactional alerts, which need no STOP mention.

**Incident tools** keep one incident per alert: firing opens it, reminders land on it, and recovery closes it. Its key is `beacon-<alert>-<episode>`, so the alert's next episode is a new incident:

| Tool | Firing | Recovery | The key, as |
| --- | --- | --- | --- |
| `pagerduty` | `trigger` | `resolve` | `dedup_key` |
| `opsgenie` | A new alert | Closing the alert | `alias` |
| `splunk_oncall` | `CRITICAL` | `RECOVERY` | `entity_id` |
| `grafana_oncall` | `state` `alerting` | `state` `ok` | `alert_uid` |
| `goalert` | A new alert | `action` `close` | `dedup` |
| `pagertree` | `create` | `resolve` | `Id` |
| `signl4` | `X-S4-Status` `new` | `X-S4-Status` `resolved` | `X-S4-ExternalID` |
| `squadcast` | `trigger` | `resolve` | `event_id` |
| `alerta` | A new alert, with the monitor as its `resource` | Severity `normal` and status `closed` | `event` |
| `keep` | `status` `firing` | `status` `resolved` | `fingerprint` |

- **Reminders**: PagerTree, SIGNL4 and Squadcast get none, since another create there would open a second incident.
- **Severity**: critical is PagerDuty's, Alerta's and Keep's `critical` and Opsgenie's and Squadcast's `P1`; a warning is `warning` and `P3`.
- **Tests**: **Send a test** opens an incident that you close in the tool: PagerDuty's and Keep's at severity `info`, Opsgenie's and Squadcast's at `P5`, Alerta's at `informational`. In Splunk On-Call it is an `INFO` message on the timeline, which opens nothing.

For every channel:

- **Secrets** (URLs with tokens in them, passwords, bot tokens) are sealed with the master key and never shown again; the console shows only which are set. A change that leaves a secret out keeps it.
- **Which channels hear of an alert**: the monitor's `channels`. An alert of a monitor that names none, or of no monitor, goes to the default channels, those marked **Default: new monitors use this channel**; a new monitor gets them unless it names its own. **Add it to every monitor now** adds a channel to every monitor on save, and **Off: send nothing** switches a channel off.
- **What they say**: firing, recovery and, when the monitor asks, reminders, in the configured language. Each names the monitor, the reason in words and the failing locations, with a link to the incident (`Critical · Unexpected HTTP status · from Germany - Frankfurt, Japan - Tokyo`). A group's names its failing monitors with why (`Critical · Shop API: Connection failed, Shop web: Unexpected HTTP status`). A channel can use its own words ([Message templates](#message-templates)).
- **Delivery**: messages wait in a queue in the database, so a restart loses nothing. A failed one is tried again after a minute, then after doubling pauses up to an hour, and given up after a day. The list shows how many wait for each channel and whether its last delivery failed; the drawer shows the last error.

Channels are changed by a person, or a standalone credential, with `config:write`. An agent cannot change them, since a channel sends alerts out of Beacon. The REST routes are in [Notification channels](../reference/api.md#notification-channels).

**Settings from before channels.** The older notification webhook and Slack settings became default channels of their kind on the first start, with the same address and secret. While an older setting is in force, Beacon sends through it and its channel stays quiet. To let the channel take over, choose **Clear the older setting** in its drawer, or clear the setting under **Alerting** in **Settings** (or `PATCH /api/v1/settings/alerting` with its secret as `""`).

### Act on alerts from the chat {#chat-actions}

A `telegram` or `slack` channel can carry a Feishu card's buttons. Set **Actions from the chat** to `on` in its form (`"actions": "on"` in its `settings`; `off` by default). Its firing messages and reminders then carry **Acknowledge**, **Silence 1h**, **Silence 4h** and **Silence 24h**, as the alert stands when the message goes out, for the people on call to press in the chat.

- **Who may act**: only the people under **People on call** in **Settings › Alerting** (`feishu.on_call`). Telegram knows each by their user ID (`telegram_id`), Slack by their member ID (`slack_id`). Anyone else is told *Only the people on call can act on alerts*, and nothing is done.
- **What a press does**: what the card's button does, as that person. An acknowledgement stops escalation and takes the alert over; a silence mutes the alert's group until it ends. Each is audited with the person and `via` `telegram` or `slack`, shown on the Feishu card when there is one, and told to the alert chat.
- **What the message then says**: who acknowledged, and until when the alert is silenced. **Acknowledge** goes once someone has acknowledged, the silences once someone has silenced. Buttons on an earlier firing's message, or a recovered alert's, do nothing.
- **How the presses arrive**: without a public address, by long polling (`getUpdates`) for Telegram and Socket Mode for Slack. Only the leading instance receives them, so an HA deployment needs nothing more. When Beacon cannot receive them, the drawer says why (`actions_state` and `actions_error` in `GET /api/v1/notification-channels/{id}`), and **Send a test** fails and says so.
- **What is left out**: the card's **Acknowledge with note**. Add the note on the alert's page in the console.

A channel whose actions are off sends as it always has.

#### Telegram

1. **Make a bot** with [@BotFather](https://t.me/BotFather) (`/newbot`) and keep its token. Give Beacon a bot of its own: Telegram hands a bot's updates to one reader, and a bot with a webhook gives none to long polling. Beacon never removes a webhook: delete it yourself (`deleteWebhook`), or make another bot.
2. **Add the bot** to the group that receives alerts, or to the channel as an administrator that may post. The chat's ID is a number: a group's begins with `-`, a supergroup's or a channel's with `-100`. A public chat may be named `@name` instead.
3. **Enter each responder's Telegram user ID**, a number that bots such as @userinfobot tell anyone, under **People on call** in **Settings › Alerting**.
4. **Add the channel**: in **Notification channels**, type **Telegram**, with the bot token, the chat ID and **Actions from the chat** `on`. **Send a test**; it fails, saying why, when the bot has a webhook.
5. **Run a [drill](drills.md).** Press **Acknowledge** as someone who is not on call, then as someone who is.

#### Slack

1. **[Create a Slack app](https://api.slack.com/apps)** from scratch, in your workspace.
2. **In Socket Mode**, turn it on and make an app-level token with the `connections:write` scope (`xapp-…`).
3. **In Interactivity & Shortcuts**, turn interactivity on. With Socket Mode on, Slack asks for no request URL.
4. **In OAuth & Permissions**, add the bot token scope `chat:write`. Install the app to the workspace and copy its **Bot User OAuth Token** (`xoxb-…`).
5. **Invite the app** to the alert channel (`/invite @your-app`), and copy the channel's ID from its details (`C…`).
6. **Enter each responder's member ID** (in their Slack profile, **⋮** › **Copy member ID**, `U…`) as their **Slack member ID** under **People on call** in **Settings › Alerting**.
7. **Add the channel**: in **Notification channels**, type **Slack**, with **Actions from the chat** `on`, the bot token, the channel ID and the app-level token. It posts as the bot, so no incoming webhook is needed. **Send a test** posts a message and opens a Socket Mode connection.
8. **Run a drill.** Press **Acknowledge** as someone who is not on call (Slack shows them alone that only the people on call can act), then as someone who is.

Give Beacon a Slack app of its own too: Slack spreads an app's presses over all its Socket Mode connections, and Beacon keeps one.

The same channels through the REST API:

```bash
curl -fsS -X POST https://status.example.com/api/v1/notification-channels \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name": "Ops in Telegram", "type": "telegram", "default": true,
       "settings": {"chat_id": "-1001234567890", "actions": "on"},
       "secrets": {"bot_token": "123456:…"}}'
curl -fsS -X POST https://status.example.com/api/v1/notification-channels \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name": "Ops in Slack", "type": "slack", "default": true,
       "settings": {"channel_id": "C0123ABCD", "actions": "on"},
       "secrets": {"bot_token": "xoxb-…", "app_token": "xapp-…"}}'
```

### Message templates {#message-templates}

A channel can word its messages itself: a **Title** and a **Message body**, under **Word the messages yourself** in its form (`title_template` and `body_template` through the API). They are used for firing, recovery and reminders; left empty, the channel says what it always has. The form previews a sample firing and recovery as you type, and refuses to save what will not work.

A placeholder in braces is replaced by its value:

| Placeholder | What it holds |
| --- | --- |
| `{monitor}` | The monitor's name; for an alert of no monitor, the alert's title |
| `{status}` | Firing, Resolved or Still firing, in the configured language |
| `{event}` | `firing`, `resolved` or `reminder`, for conditions |
| `{reason}` | Why it fails, such as `http_status` ([Why a check failed](#reasons)) |
| `{locations}` | The probe locations failing it, by name |
| `{url}` | The incident's page |
| `{time}` | When it fired, recovered or was reminded of, such as `2026-12-02 15:04 UTC` |
| `{severity}` | Critical, Warning or Info |
| `{title}` | Beacon's own title, such as `[Firing] Shop is down` |

::: v-pre
Both are Go templates ([`text/template`](https://pkg.go.dev/text/template)), so `{monitor}` can also be written `{{.Monitor}}` (and `{url}` `{{.URL}}`). A template can choose with `if`, `else` and `with`, compare with `eq`, `ne`, `lt`, `le`, `gt`, `ge`, `and`, `or`, `not` and `len`, and change a value with `upper`, `lower`, `trim` and `default`:
:::

```
{{if eq .Event "resolved"}}✅ {monitor} is back{{else}}🔥 {monitor} is down: {{default "no reason" .Reason}}{{end}}
From: {locations}
{url}
```

- **Nothing else is allowed**: no `range`, no other templates, no `printf`, `call` or other functions.
- **Lengths**: the title is one line of at most 300 characters and makes at most 250; the body is at most 4000 characters and makes at most 4000.
- **The link**: put `{url}` in the body where it should go; Beacon adds none of its own to a plain-text message. Links outside the text stay: Slack's button, Pushover's, Pushbullet's, Pushsafer's, Bark's, ntfy's and Techulus Push's links, PagerDuty's `client_url`, Grafana OnCall's `link_to_upstream_details`, Keep's `url`, and the signed webhook's JSON fields (`alert.url` and the rest).
- **A failing template**: the channel says what it always has, and the failure is logged.

## Maintenance {#maintenance}

Maintenance is planned work on some monitors. In the console, open **Maintenance**, choose the monitors and a strategy:

| Strategy | When it is in force |
| --- | --- |
| `once` | One window, at most 7 days long, starting within 90 days |
| `manual` | From its start (now, when the console's form is given none) until someone ends it |
| `interval` | Every so many days (`interval_days`, 1 to 365), counted from the day it starts, from a time of day, for so many minutes |
| `weekly` | On the chosen weekdays, from a time of day, for so many minutes |
| `monthly` | On the chosen days of the month (or the last day), from a time of day, for so many minutes |
| `cron` | At the times a cron expression of five fields gives, for so many minutes |

Recurring maintenance takes a time zone (UTC by default) and an end date (a year on, when left out). Through the API:

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  https://status.example.com/api/v1/maintenance \
  -d '{"services": ["shop"], "title": "Weekly database backup", "description": "The shop is read-only for a few minutes.",
       "schedule": {"strategy": "weekly", "weekdays": [0], "start_time": "02:00", "minutes": 30, "timezone": "Europe/Berlin"}}'
```

- **While it is in force**, its monitors are in the `maintenance` state and raise no alerts. The [status pages](status-pages.md#maintenance) announce it ahead of time and show it.
- **Ending it**, or calling it off before it begins, brings the alerts back. Planning and ending are recorded in the audit log and echoed to the alert chat.
- **Only a person's maintenance keeps monitors quiet.** Maintenance an agent or a standalone token plans is announced, but people are still paged for what breaks meanwhile.

## Badges {#badges}

A monitor that a public status page shows has badges for a README or a wiki:

```
https://status.example.com/status/public/monitors/shop/badge.svg?kind=uptime
```

- **`kind`**: `status` (the default), `uptime` (24 hours), `uptime-7d`, `uptime-30d`, `uptime-1y`, `response` (the latest check's milliseconds), `avg-response` (the average over 24 hours), `cert` (days the certificate has left) or `domain` (days the domain has left).
- **`duration`** gives `uptime` and `avg-response` a window of your own: hours, as Uptime Kuma's badges take them (`720`), or hours or days (`72h`, `14d`), up to a year. A window longer than two days counts whole days, today's included.
- **`lang=zh`** gives the words in Chinese.

A badge says no more than the page does, so a monitor no public page shows has none. In the console, a component's **…** menu in the status page's editor has **Badges**: each kind as it looks now, in the style, label and colour you choose, with its Markdown to copy.

The address also sets the badge's look, as [shields.io](https://shields.io/badges)'s badges and Uptime Kuma's take it:

| Parameter | What it sets |
| --- | --- |
| `style` | `flat` (the default), `flat-square`, `plastic` or `for-the-badge` |
| `label` | The text on the left, in place of the monitor's name; empty (`label=`) for none. At most 40 characters |
| `labelColor` | The left side's colour |
| `color` | The value's colour, in place of the state's |

A colour is hexadecimal (`dfb317`, `#dfb317` or `#abc`) or one of shields.io's names: `brightgreen`, `green`, `yellowgreen`, `yellow`, `orange`, `red`, `blue`, `grey`, `lightgrey`, `success`, `important`, `critical`, `informational` and `inactive`. The text on it is dark or white, whichever reads. A value that cannot be read is ignored, so a badge always draws:

```
https://status.example.com/status/public/monitors/shop/badge.svg?kind=uptime&style=for-the-badge&label=shop&color=blue
```

The page's and its components' badges (`/status/public/badge.svg`, [JSON, feed and badges](status-pages.md#json-feed-and-badges)) take the same parameters.

## Change it without stepping on anyone

Every change, whatever it comes through, is checked with the whole configuration. One that would not pass is refused with `config.invalid`, and nothing changes. Changes take `config:write`: give it only to those you would let edit what Beacon monitors ([Scopes](../reference/api.md#scopes)).

1. **Say which version you are changing.** An agent that reads, thinks and then writes should pass `if_version`, so it never overwrites what someone changed meanwhile:

   ```bash
   curl -X PATCH -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
     "https://status.example.com/api/v1/monitors/shop?if_version=12" \
     -d '{"retries": 3}'
   ```

   If a later version is in force, the change is refused with `config.conflict`. Read again and decide afresh.

2. **Read the history, revert a change.** Every change is a version, with who made it, through what, and the note. The latest 10,000 are kept:

   ```bash
   docker exec beacon beacon config history
   docker exec beacon beacon config revert 12
   ```

   A revert is refused with `config.conflict` when a later change touched one of the same items. Revert that one first.

## Files, import and export

The configuration also exists as files, for import and export: `catalog/*.yaml` (probe locations, resources and status pages) and `monitors/*.yaml` (monitors and tags, under the keys `monitors` and `tags`). An export writes `monitors/monitors.yaml`.

An import makes the files the whole configuration. **Items the files do not hold are removed**, so always look first:

```bash
docker exec beacon beacon config import /etc/beacon -dry-run
docker exec beacon beacon config import /etc/beacon -note "ops repository at 4f2c1e0"
```

`config export DIR` writes what is in force back into a directory. Pick one way of working and keep to it:

- either the files are the source, and every change is an import;
- or Beacon is the source, and the files are an export.

**The layout from before monitors** imports too: target sets (`targets/*.yaml`), the module file (`targets/modules.yml`) and heartbeats in the catalogue.

Each target becomes a monitor of its module's type, checked from the locations its set's name gives, and each heartbeat a push monitor. A service with one target keeps its name as the monitor's id, so status pages, silences and alert history still find it; one with several targets gets a monitor for each, and status page components follow. The first start of this release converted what the database held once, as one change in the history.

When Beacon starts with an empty database, it imports the files once. After that, a `SIGHUP` imports them only when nothing was changed through Beacon since the last import ([Configuration](../self-hosting/configuration.md)).

## Check it

A minute after adding a monitor, open its page. Each location you chose shows a result, and the monitor is **Up**. Or ask the API:

```bash
curl -H "Authorization: Bearer $TOKEN" "https://status.example.com/api/v1/monitors/shop?beats=5"
```

You will see `"status": "up"` in `state`, and one entry per location in `location_results`.

To see the alert side work, point a monitor at a URL that answers 503, or use [Rehearse an outage](drills.md). After its retries, the monitor is down from every location, `ServiceDown` fires with the reason `http_status`, and its channels hear of it.

When it does not work:

- [A probe location shows no data](../self-hosting/troubleshooting.md#a-probe-location-shows-no-data)
- [A target always fails](../self-hosting/troubleshooting.md#a-target-always-fails)
- [An import or SIGHUP did not change the configuration](../self-hosting/troubleshooting.md#an-import-or-sighup-did-not-change-the-configuration)
- [A change is refused with config.conflict or config.invalid](../self-hosting/troubleshooting.md#a-change-is-refused-with-configconflict-or-configinvalid)

## Next

- [Push monitors and expiring resources](heartbeats.md): the jobs that report in, and the dates Beacon watches.
- [Publish a status page](status-pages.md): what the probes agree on, public.
- [Put an agent on call](on-call.md): who the resulting alerts wake.
