# Monitor a service

By the end of this page, a service of yours is checked from every probe location you choose, Beacon judges whether it is down, and each failure carries its reason.

A monitor is the one thing you add and edit: what to check, how often, from where, when it counts as down and who hears of it. Monitors live in Beacon's database as versions. Every change is checked before it takes effect, reaches the probes at once (no probe to redeploy) and can be reverted. Jobs that report in and things that expire are on the next page: [Push monitors and expiring resources](heartbeats.md).

**You need:**

- A centre with at least one probe location reporting. A new install checks from itself ([Beacon's own location](../self-hosting/probes.md#beacons-own-location)); to add more, see [Probe locations](../self-hosting/probes.md).
- A console account or credential with `config:write`. Reads take `status:read`.

The reference deployment runs commands as `docker exec beacon beacon …`.

## Add a monitor {#add-an-http-monitor}

In the console, open **Monitors** and choose **Add monitor**. Choose its type, give it a target and a name (its URL's host, or its target, when left empty), and choose the probe locations, how often it is checked and how many failures in a row it takes to count as down. The form shows each type's own settings. Saving takes effect at once: the monitor's page fills with checks within an interval.

Through the API, with a `config:write` credential:

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  "https://status.example.com/api/v1/monitors?note=the+shop" \
  -d '{"name": "Shop", "type": "http", "target": "https://shop.example.com/healthz",
       "interval": 60, "retries": 2, "http": {"keyword": "ok"}}'
```

You will see the monitor, the new version and the change, which is echoed to the alert chat. Without an `id`, Beacon makes one from the name (`shop`). The id is the `service` label of everything about the monitor: its results, its alerts, status page components and silences. An agent does the same with the MCP tool `save_monitor`.

On the monitor's page you see its state, a bar of its latest checks, uptime over 24 hours, 30 days and a year, response times by location over an hour to a week, each location's latest result and reason, and its changes of state. Uptime is a share of time: each check speaks for the time since the one before it from the same location (or since the push before it), at most an interval, so a job that pushes more often than its interval, or a location that retries sooner while it fails, weighs no more than the time it covers. A clone is a paused copy to start from; several monitors can be paused, resumed or removed at once.

**Clear statistics** in the page's **…** menu starts the figures again from nothing, for example after you changed what the monitor checks. With `config:write`, it forgets what Beacon kept of the monitor: its uptime over 24 hours, 30 days and a year, its latest checks and their response times, and its changes of state. Its state now, each location's latest result and its alerts stay, so it pages nobody and resolves nothing. What the probes wrote to VictoriaMetrics stays too: the response-time chart reads it there when it can, and the status pages' 90-day history is made from it, so neither changes. The clearing cannot be undone. It is recorded in the audit log (`monitor_clear_stats`) and echoed to the alert chat, and is refused with `audit.not_recorded` when the audit log cannot be written. Through the API it is `DELETE /api/v1/monitors/{id}/stats`; it is not an MCP tool, so an agent cannot clear what people look back on.

If a service has one machine operators should open during an outage, set the monitor's designated machine (`machine`) to its enrolled SSH registration; this takes access to that machine. A new `ServiceDown` alert then links to the machine. SSH still takes the operator's own account and key.

## Monitor types {#types}

| Type | Target | What passes | Its settings |
| --- | --- | --- | --- |
| `http` | An `http` or `https` URL | An accepted status code (`200-299` by default), and the keyword or JSON query when set | `http`: `method`, `headers`, `body`, `accepted_status` (codes and ranges such as `200-299`, `301`), `keyword` (with `keyword_absent` it must not appear, with `keyword_regex` it is a regular expression), `json_query` (`path`, `operator` `==`, `!=`, `<`, `<=`, `>`, `>=` or `contains`, `value`), `basic_auth`, `bearer_token_file`, `max_redirects` (10 by default, 0 for none), `ignore_tls`, `require_tls`, and `proxy_url`, `proxy_auth`, `tls_config`, `oauth2` and `ntlm` ([Proxies, client certificates, OAuth 2 and NTLM](#http-options)) |
| `browser` | An `http` or `https` URL | The page loads in a real Chromium within the timeout, its main document answers with an accepted status (`200-299` by default), and the keyword is in its text once its scripts ran, when set | `browser`: `accepted_status`, `keyword` (with `keyword_absent` it must not appear, with `keyword_regex` it is a regular expression), `ignore_tls`, `viewport_width` and `viewport_height` (1280 by 720 by default); `locations` or `regions` whose probes have a browser ([Pages in a real browser](#browser)) |
| `tcp` | `host:port` | The port accepts a connection | `tcp`: `tls`, `ignore_tls`, `query_response` (lines to `send` and to `expect`, a regular expression, in turn) |
| `ping` | A host name or address | An ICMP echo is answered | `ping`: `packets` (1 to 10) |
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
| `docker` | A container's name or id | The container runs on the host of each location that checks it and, when it has a health check, is healthy | None of its own; `locations` names the locations whose hosts run it ([Docker containers](#docker)) |
| `snmp` | A host, or `host:port` (UDP 161 by default) | The agent gives the OID's value, which meets the condition when one is set | `snmp`: `version` (`1`, `2c` by default, or `3`), `community_file` (v1 and v2c; `public` without one), `oid`, `operator` (as for `json_query`) and `expected`; for v3, `username`, `auth_protocol` and `auth_password_file`, `priv_protocol` and `priv_password_file`, `context_name` ([SNMP](#more-services)) |
| `radius` | A host, or `host:port` (UDP 1812 by default) | The server answers an Access-Request with Access-Accept | `radius`: `username`, `password_file`, `secret_file` (the shared secret), `nas_identifier` (`beacon-probe` by default), `called_station_id`, `calling_station_id` ([RADIUS](#more-services)) |
| `game` | A host, or `host:port` | The game server answers its status query; the players online and the most it takes are shown on each check | `game`: `protocol`, `minecraft` (Java edition, TCP 25565 or the name's SRV record by default) or `source` (the Source engine's A2S_INFO, UDP 27015 by default) ([Game servers](#more-services)) |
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

**IPv4 or IPv6.** By default a probe connects to the target's IPv4 address, or to its IPv6 address when it has no IPv4 one. `ip_version: ip4` or `ip6` uses that family alone, so that a target without an address of it fails with `dns`. In the console's form it is **IP version**, under **From where**. A `dns` monitor asks its resolver whichever way it can, a `browser` monitor's browser resolves names itself, and `docker`, `push` and `group` monitors connect to nothing, so they take none.

**Passwords, tokens and keys** for HTTP authentication, proxies, client certificates, OAuth 2, databases, Redis, MQTT, RabbitMQ, Kafka, registries and Git, SNMP communities and v3 passwords, and RADIUS shared secrets are never in the monitor. `password_file`, `bearer_token_file` and the other `*_file` settings name a file in each probe's secrets directory (`/etc/beacon-probe/secrets` by default), by name only. A value with a path in it is refused with `config.invalid`, so `config:write` cannot have a probe read any file on its machine.

**Databases, brokers and mail servers** are checked in their own protocol, with no driver on the probe. Give the probe an account of its own that can do no more than sign in and run the query. A few things to know:

- **TLS.** With `tls`, PostgreSQL and MySQL ask for TLS in their protocol, as their clients do, and the check fails with `tls` when the server does not offer it. The certificate's expiry is a result, as for HTTPS, so `cert_expiry_days` warns of it.
- **PostgreSQL** signs in with SCRAM-SHA-256 or MD5. The probe sends a password in clear text only over TLS: a server that asks for it on a plain connection fails the check with `auth`.
- **MySQL and MariaDB** sign in with `mysql_native_password` or `caching_sha2_password`. When the server's cache does not hold the password, `caching_sha2_password` needs the password itself. The probe sends it over TLS, or, without TLS, encrypted with the RSA key it asks the server for, as `mysql --get-server-public-key` does. Use TLS where someone on the path could pose as the server.
- **MongoDB** asks `hello`, which needs no sign-in. With `username`, the probe then signs in to `auth_source` (`admin` by default) with SCRAM-SHA-256, or SCRAM-SHA-1 when the server offers only that for the user, and checks that the server knows the password too. A refusal, or a server that cannot prove it, fails with `auth`. A password outside ASCII is sent as written, without SASLprep.
  - With `command`, a JSON object whose first key is the command's name, such as `{"serverStatus": 1}`, the probe runs it on `database` (`admin` by default). An answer other than `ok: 1` fails with `banner`, with what the server said. The keys keep their order. Whole numbers become `int32`, or `int64` beyond it, and `{"$numberLong": "…"}` an `int64`.
  - `json_query` checks one value of the command's reply, or of `hello`'s without a command, as for HTTP, and fails with `json_query`. Dates read as RFC 3339 (`2026-12-03T09:30:00Z`), ObjectIds in hex, binary data in base64 and decimals as text. A document or array compared whole is written as JSON, up to 1 MiB.
  - The reply is read up to 16 MiB, MongoDB's own limit.
  - These settings are of the fifth probe protocol: an older probe skips a monitor that uses them ([Where it is checked from](#targets)).
- **SMTP** reads the greeting and says `EHLO`. It sends no mail and never signs in.
- **SQL Server, RabbitMQ, Kafka, SNMP, RADIUS and game servers** are described in [their own section](#more-services).
- **The monitor's page** says how the check is made: over TLS, as which user, the query and the value expected.

**gRPC** monitors call the standard health service, as `grpc_health_probe` does, with no gRPC library on the probe. The call goes over TLS, and the certificate's expiry is a result, so `cert_expiry_days` warns of it. With `plaintext`, it goes over HTTP/2 in clear text (h2c), which the server must accept without an upgrade. A server without the health service fails with `grpc_unimplemented`, and one that does not know the `service` asked about with `grpc_not_found`. Any other status than `OK` fails with `grpc_` and the status's name, and an answer other than `SERVING` with `not_serving`.

**Ping** needs no extra software on the probe. It uses an unprivileged ICMP socket where the system allows one (Linux within `net.ipv4.ping_group_range`, macOS, the BSDs), and a raw socket otherwise, which needs root or `CAP_NET_RAW`. Where neither opens, the check fails with the reason `config` and says why.

### Proxies, client certificates, OAuth 2 and NTLM {#http-options}

An `http` monitor can go through a proxy, present a client certificate, check the server against a CA of its own, and sign in with OAuth 2 or NTLM. The settings take the Prometheus Blackbox Exporter's names, and NTLM, which it does not have, names of its own. In the console's form they are under **Authentication** and **Proxy**, and the CA file and server name under **HTTP request**.

```json
"http": {
  "proxy_url": "socks5h://proxy.example.com:1080",
  "proxy_auth": {"username": "probe", "password_file": "proxy-password"},
  "tls_config": {"ca_file": "internal-ca.pem", "cert_file": "probe.pem", "key_file": "probe-key.pem", "server_name": "api.example.com"},
  "oauth2": {"client_id": "beacon", "client_secret_file": "oauth-secret", "token_url": "https://auth.example.com/oauth/token",
             "scopes": ["health:read"], "endpoint_params": {"audience": "https://api.example.com"}}
}
```

- **`proxy_url`** is an `http://`, `https://`, `socks5://` or `socks5h://` proxy. With SOCKS 5, the proxy resolves the target's name either way. The URL holds no user or password: `proxy_auth` gives the user, and its `password_file` the password. A proxy that cannot be reached, or that refuses the probe (a wrong password, a rule), fails the check with `proxy`. A proxy that cannot reach the target fails it with `connect`, as the target would directly. TLS to an `https://` proxy is checked against the probe's own roots: the monitor's TLS settings are the target's.
- **`tls_config`**: `cert_file` and `key_file` are the client certificate and its key in PEM, for a server that wants mutual TLS. Give both, or one file twice. `ca_file` is the CA the server's certificate must chain to, in place of the system's. `server_name` is the name the certificate must carry, also sent in SNI, when the URL names an address or another host. A server that refuses the client certificate, or whose own does not fit, fails the check with `tls`.
- **`oauth2`** is the client-credentials grant. The probe asks `token_url` for a token as `client_id`, with the secret in `client_secret_file`, and sends the token as the bearer token. It keeps the token until 30 seconds before it expires, or for 5 minutes when the answer does not say. The client signs in with HTTP Basic, then, if the server refuses that, with its id and secret in the request's body. Without `client_secret_file`, it sends its id alone, for a server that knows it by its certificate. `scopes` and `endpoint_params` (such as `audience`) go with the request. When the target refuses a kept token with 401, the probe gets a new one and asks once more.
- **A token endpoint that gives no token** fails the check with `oauth2`, and the target is not asked. The probe reaches the token endpoint through the monitor's proxy, checks its certificate against its own roots and the `ca_file`, and shows it the client certificate when it asks for one.
- **`ntlm`** signs in with NTLMv2, as Windows authentication in IIS, Exchange or SharePoint asks, in place of `basic_auth`, `bearer_token_file` and `oauth2`:

  ```json
  "http": {"ntlm": {"username": "probe", "password_file": "ntlm-password", "domain": "EXAMPLE", "workstation": "PROBE-FRA"}}
  ```

  `domain` may be left out when the username is written `EXAMPLE\probe`; `workstation`, the name the probe gives its machine, may be left out too. The probe sends NTLM's negotiation, reads the server's challenge from its 401, and answers it on the same connection, over HTTP/1.1, since NTLM signs in a connection rather than a request. The password never crosses the network. A redirect to the URL's own host signs in again; one to another host is followed without signing in there.
- **A refused NTLM sign-in** fails the check with `auth`, and so does a server that offers no NTLM (Basic alone, or Negotiate alone for Kerberos), or that closes the connection between its challenge and the answer; the probe's log says which. NTLMv1 and Kerberos are not supported, nor is a site that requires Extended Protection (channel binding), which IIS leaves off by default.
- **The files** are in each probe's secrets directory, by name, as for passwords. The probe reads them at each check, so a renewed certificate is used from the next check on.

These settings are of the fifth probe protocol: an older probe skips the monitors that use them ([Where it is checked from](#targets)).

### SQL Server, RabbitMQ, Kafka, SNMP, RADIUS and game servers {#more-services}

These types are of the fifth probe protocol too, so an older probe skips them ([Where it is checked from](#targets)). Each is spoken in its own protocol, with nothing added to the probe. SNMP, RADIUS and the Source engine's query go over UDP: the probe sends its request again every second until the timeout, and a closed port fails with `connect`.

- **SQL Server** speaks TDS 7.4 and signs in with SQL Server authentication. With `tls`, the probe asks for the whole connection to be encrypted and checks the certificate unless `ignore_tls` is set; its expiry is a result. Without `tls`, the probe does what the server answers: no encryption when the server cannot encrypt, the sign-in alone encrypted when the server has encryption off, everything when it requires encryption. In those cases the certificate is not checked, as SQL Server's own clients do with encryption off, since a server without a certificate of its own presents a self-signed one.
  - A refused sign-in fails with `auth`; a database that cannot be opened, and a failing query, with `banner`.
  - The query's first value is read for the common types: integers, `bit`, `real`, `float`, `decimal` and the character types. For another, with `expected`, the check fails with `protocol`: select it as text, such as `CAST(created AS nvarchar(30))`. With `expected` and no `query`, `SELECT 1` runs.
  - Windows and Microsoft Entra sign-in, named instances (give the instance's port instead) and TDS 8's strict encryption are not supported.
- **RabbitMQ** is checked as Uptime Kuma checks it, through the management plugin's HTTP API, as a user with the `monitoring` tag. The probe asks `/api/health/checks/alarms` and `/api/health/checks/local-alarms`: the target's node first, then each of `nodes` in turn while those before it fail, each with an equal share of the time left. The last node's failure is the result. A memory or disk alarm in effect fails with `alarm`; a user refused, or without the tag, with `auth`; a RabbitMQ older than 3.8.10, which has no health checks, with `http_status`.
- **Kafka** speaks Kafka's protocol: ApiVersions, then Metadata, version 4 when the broker speaks it, so that asking about a topic never creates it. The target is asked first, then `brokers` in turn, each with an equal share of the time left.
  - Without `topic`, a broker that answers is enough. With `topic`, the topic must exist with a leader for every partition, or the check fails with `topic`.
  - With `produce`, the probe also writes one record holding `message` (`beacon-probe` by default) to the topic's partition 0, on its leader, which must take it (Kafka 0.11 or later). Leave it off where nothing should write to the topic.
  - `username` signs in with SASL by `mechanism`: `plain` (the default), `scram-sha-256` or `scram-sha-512`, as the brokers' listener has them. With SCRAM the password never crosses the network, and the probe checks the broker's final message, which proves it knows the password too. A refusal, or a broker that cannot prove it, fails with `auth`. Use `plain` with `tls` unless the brokers are on a network of their own. OAUTHBEARER, AWS IAM and Kerberos (GSSAPI) are not supported.
- **SNMP** gets one OID with SNMP v1, v2c or v3. With v1 and v2c the community is read from `community_file`, and is `public` without one. An agent drops a request with a community it does not know without a word, so a wrong community shows as `timeout`.
  - With `version: 3`, the probe signs in as `username` with the User-based Security Model. `auth_protocol` (`MD5`, `SHA`, `SHA224`, `SHA256`, `SHA384` or `SHA512`) with the password in `auth_password_file` authenticates each message (authNoPriv). `priv_protocol` (`DES`, or `AES` for AES-128) with the password in `priv_password_file` also encrypts it (authPriv). With neither, noAuthNoPriv. `context_name` names a context other than the agent's default. Passwords are at least 8 characters.
  - The probe first learns the agent's engine ID, boots and time, as SNMP v3 does, and checks that the answer authenticates with the user's key. An unknown user, a wrong authentication password, a security level the user may not use and an answer that does not authenticate fail with `auth`; a context the agent does not know, with `banner`. A wrong privacy password garbles the request, which most agents drop, so it shows as `timeout`.
  - AES-192 and AES-256 are not supported: vendors extend their keys in two ways that do not agree.
  - With `operator`, or `expected` alone (meaning `==`), the value must meet the condition, compared as numbers when both are numbers, or the check fails with `value`. An OID the agent does not have fails with `no_such_object`.
  - Numbers are shown as numbers (`TimeTicks` in hundredths of a second), text as text and other bytes in hex. A number is also kept as `probe_snmp_value`, to chart or to write rules on.
- **RADIUS** sends an Access-Request with the password (PAP, hidden with the shared secret as RFC 2865 says), a Message-Authenticator, and `called_station_id` and `calling_station_id` when set, and wants Access-Accept. The server must know each probe location's address as a client with the secret in `secret_file`. Access-Reject, and an answer signed with another secret, fail with `auth`; Access-Challenge, when the server wants more than a password, with `banner`. Many servers drop a request whose Message-Authenticator does not check, so a wrong secret can also show as `timeout`.
- **Game servers** are asked for their status as the game's own server list asks: `minecraft` with Java edition's server list ping, `source` with the Source engine's A2S_INFO query, which Counter-Strike, Team Fortress 2, Garry's Mod, Rust and many others answer. The players online and the most the server takes are shown on each check, and kept as `probe_game_players` and `probe_game_max_players`. Minecraft's Bedrock edition and other games' own protocols are not supported.

### Docker containers {#docker}

A `docker` monitor asks whether a container runs on the probe location's own host. Each location in its `locations` asks the Docker Engine on its machine, with one request, `GET /containers/{name}/json`. It is up when the container is running (not paused or restarting) and, when the container has a health check, healthy. It fails with `not_found` when there is no such container, `not_running` when it is exited, paused or restarting, and `unhealthy` while its health check says `starting` or `unhealthy`. A docker monitor needs its `locations`, and takes no `regions`: a location whose host does not run the container would find it missing.

The monitor names only the container. Which Engine a probe asks is set on the probe, never from the centre: `beacon-probe -docker-host`, `unix:///var/run/docker.sock` by default, or `tcp://127.0.0.1:2375` for an Engine or a socket proxy listening on TCP without TLS. Without access, the check fails with `connect` (nothing at the address) or `config` (the probe may not open the socket).

**Before you give a probe the Docker socket**, know what it means:

- **Access to the socket is root on the host.** Whoever can write to it can start a privileged container. Putting the `beacon-probe` user in the `docker` group gives the probe, and anyone who takes it over, that power.
- **The probe only reads.** It sends no request but `GET /containers/{name}/json`, and the name is checked (letters, digits, dots, dashes and underscores), so a monitor cannot make it ask anything else. The answer holds the container's configuration, its environment included; the probe keeps only the state and sends nothing else to the centre.
- **Someone with `config:write`** can still learn whether a container of a given name exists and runs on that host.

So give the probe a **socket proxy that allows container inspection alone**, on the loopback interface, rather than the socket. With nginx, for example:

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

Then start the probe with `-docker-host tcp://127.0.0.1:2375`: with the reference unit, add `BEACON_PROBE_DOCKER_HOST=tcp://127.0.0.1:2375` to `/etc/beacon-probe/agent.env` and restart it. To read the Engine's own socket instead, the unit also needs the socket's group (`systemctl edit beacon-probe`, `SupplementaryGroups=docker`). A general-purpose proxy that allows every `GET` under `/containers` also serves logs and copies files out of containers; limit it to `/json`.

### Pages in a real browser {#browser}

A `browser` monitor loads its page as a person's browser does, scripts and all, in a real Chromium at each of its locations, as Uptime Kuma's browser engine monitor does. Use it for a page a plain HTTP request cannot judge: one that a script fills in, or one that says something is wrong only once its scripts ran.

```json
{"id": "shop", "name": "Shop", "type": "browser", "target": "https://shop.example.com/", "locations": ["edge-1", "edge-2"],
 "timeout": 30, "browser": {"keyword": "Add to basket", "viewport_width": 390, "viewport_height": 844}}
```

- **What passes.** The main document answers with an accepted status (`accepted_status`, as for `http`; `200-299` by default), the page fires its load event within the timeout and, with `keyword`, its text contains the keyword once its scripts ran. With `keyword_absent` the text must not contain it; with `keyword_regex` the keyword is a regular expression. After the load event the probe waits until the page's network has been quiet for half a second, at most five seconds, then reads the text. While a keyword that must appear is not there, it reads the text again every second until the time is up.
- **The response time** is the load time: from asking for the page to its load event.
- **Why a check failed.** `dns`, `connect`, `timeout`, `tls`, `redirects` and `proxy` come from the network error Chromium names. `timeout` also means the page did not finish loading in time. `http_status` means the status was not accepted. `body` means the keyword did not appear, and `keyword` that one that must be absent did. `browser` means the probe has no browser, or cannot reach or drive the one it was given, so a broken browser is never taken for a broken site.
- **Each check** opens a browser context of its own, without the last one's cookies or cache, at the viewport given (1280 by 720 by default, at most 1920 by 1080). `ignore_tls` accepts any certificate. A browser monitor takes no `ip_version`, headers, credentials or proxy of its own.
- **Where it is checked from.** A browser monitor names its `locations` or `regions`: those whose probes have a browser. A probe without one fails the check with `browser`.
- These monitors are of the sixth probe protocol: an older probe skips them ([Where it is checked from](#targets)).

**What the browser saw.** When a check fails, the probe sends Beacon a screenshot of the page as the browser left it: a JPEG of the viewport, at most 1 MiB. It sends another every five minutes while the check keeps failing, one when it passes again, and one every hour while it passes. For each location, Beacon keeps the latest of a failed check and the latest of a passed one, until a newer one replaces it, the monitor or the location no longer checks the page in a browser, or 30 days pass. Screenshots are evidence, not results: one that the gateway cannot take is not kept for later.

- **In the console**, the monitor's page shows them under **What the browser saw**, and an alert's page shows those taken within its window.
- **Through the API**, `GET /api/v1/monitors/{id}` lists them under `screenshots`, each with the `url` of its image: `GET /api/v1/monitors/{id}/screenshots/{location}/failure` (or `success`), with `status:read`.
- **In an alert's evidence**, `get_alert` lists those taken within its window, and its timeline has a `screenshot` event for each.
- **An agent sees one** with the MCP tool `get_monitor` and `screenshot: "failure"` (and `location` to choose whose): the answer carries the image.

**Give a probe a browser.** The probe runs no browser and links none: at about 15 MB resident it could not. It drives one it is given, over the DevTools protocol. Which one is set on the probe, never from the centre: `beacon-probe -browser`, or `BEACON_PROBE_BROWSER` in `/etc/beacon-probe/agent.env` with the reference unit. It is one of:

- `http://127.0.0.1:9222`, for a Chromium started with `--remote-debugging-port=9222`. Before each check, the probe asks it for its DevTools address (`/json/version`), which changes when the browser restarts. Chromium answers that only when asked by an IP address or `localhost`, not by a host name.
- `ws://…` or `wss://…`, a browser's DevTools WebSocket itself, such as a browser service's.

A browser needs far more memory than the probe: a few hundred MB, more for heavy pages. Run it beside the probe on a host with the memory to spare, or on another machine the probe reaches. With Docker, [browserless](https://github.com/browserless/browserless) runs one:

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

- **Keep the DevTools port to the probe.** Whoever reaches it drives the browser: it opens what the browser can reach and reads what the browser reads. Listen on the loopback interface, or on a network only the probe reaches, and set a token where the service takes one. The probe's log never shows the address's query, where a token goes.
- **Two pages at a time.** A probe has its browser load at most two pages at once. A check waits for its turn before its time starts.
- **What the probe holds.** For each page it holds at most one screenshot (1 MiB) and the page's text (a million characters), and it keeps no screenshot after sending it.

## When a monitor is down {#evaluation}

Beacon judges every monitor itself, from the results the probes push:

- **A location fails** a monitor once it has failed more times in a row than the monitor's `retries`. After a failure, the location checks again after `retry_interval` (the interval by default). Meanwhile the monitor is **pending**.
- **The monitor is down** when the locations failing are at least two and at least half of those reporting, or the only one reporting. One location's hiccup pages nobody.
- **It is degraded** when some locations fail it, but too few to call it down.
- **It is up again** on the first success that breaks that.
- A location that has reported nothing for three intervals (and at least two minutes) is not counted.
- **A push monitor** is down once its job has missed more intervals than its `retries`, or has reported `down` that many times in a row. Each interval missed is a beat, which its heartbeat bar and its uptime count.
- **A group** takes the worst state of its monitors; a degraded member makes the group down. It checks nothing itself: at each change, and every interval besides, it records a beat of that state, which its heartbeat bar and its uptime count.

The states are `up`, `down`, `pending`, `degraded`, `maintenance`, `paused` and `unknown` (no result yet).

| Alert | When | Severity |
| --- | --- | --- |
| `ServiceDown` | The monitor is down | The monitor's |
| `ServiceDegraded` | At least two locations fail it, fewer than half, for 5 minutes | `warning` |
| `MainlandPathDegraded` | Every mainland location fails it while the overseas ones succeed, for 5 minutes: most likely the path, not the service | `warning` |
| `CertificateExpiring` | The certificate expires within `cert_expiry_days` | `warning`, `critical` within 7 days |
| `DomainExpiring` | An `rdap` monitor's domain expires within `cert_expiry_days` | `warning`, `critical` within 7 days |

The alerts go to the on-call people, cards, agents' hooks and the [notification channels](#channels), and resolve when the monitor recovers. Each carries the reason and the failing locations, and [the evidence](on-call.md#the-evidence) shows each location's result. A group's names its monitors failing instead, with why in words (`Shop is down: Shop API (Connection failed), Shop web (Unexpected HTTP status).`), and in the annotation `members` by id with the reason (`shop-api: connect, shop-web: http_status`); its `reason` is that of its worst monitor. Its timeline has its members' changes of state beside its own, each marked with the group it is in (`member_of`). The alert's page and the channels say the same in the reader's language.

- **Upside-down** (`upside_down: true`) turns each check round: a failing check counts as up, a passing one as down. Use it for something that must stay unreachable. Its alert's page, in the console and the one a share link opens, and its locations say what each location's check found and what that makes of the monitor (*Reachable · Upside down: down when it is reachable*); the evidence keeps each check as it was made, so an agent reads `ok: true` with `upside_down: true` on the result, beside the alert's reason `upside_down`. A group has none of its own, since its state is its monitors': set it on the monitors in the group. A change that asks for it on a group is refused with `config.invalid`, and the console's form does not offer it.
- **Paused** monitors are not checked, and their alerts resolve.
- **Maintenance** a person planned keeps its monitors in the `maintenance` state and quiet ([Maintenance](#maintenance)).
- **Reminders**: with `resend_interval` set, the notification channels are told again every so many checks while the monitor stays down.

The rule engine keeps `ProbeLocationDown` (a probe location stops reporting) and `ResourceExpiring` ([expiring resources](heartbeats.md#watch-things-that-expire)), and any rules of your own.

## Where it is checked from {#targets}

- **`locations`** names probe locations by id.
- **`regions`** names regions, `overseas` or `mainland`: every location in them.
- With neither, every location checks the monitor.

A push or group monitor is not probed. The probes pick up a change on their next fetch, within a minute, and check each monitor at its own interval.

A probe skips the monitors it cannot check, and reports nothing for them. Probes of the first probe protocol keep checking the HTTP, TCP, registry, Git and RDAP monitors they can describe, at their own interval, and skip ping, DNS, keyword and JSON queries, request bodies, authentication and TLS options. Probes of the second also check those, and skip the database, broker and mail server monitors (`postgres`, `mysql`, `mongodb`, `redis`, `mqtt` and `smtp`). Probes of the third check those too, and skip `grpc` and `docker`. Probes of the fourth check those too, and skip HTTP monitors with a proxy, a client certificate, a `ca_file` or `server_name`, OAuth 2 or NTLM, the `sqlserver`, `rabbitmq`, `kafka`, `snmp`, `radius` and `game` monitors, MQTT monitors with a `topic`, and MongoDB monitors with a `username`, `command` or `json_query`. Probes of the fifth check those too, and skip `browser` monitors. Upgrade `beacon-probe` on a location to have it check them all.

## Add a probe location {#locations}

A location is one machine running `beacon-probe agent`. Add it to the catalogue first, then install the probe there. Enrolling an id that the catalogue lacks fails. Beacon's own location, `beacon`, is not added this way: it runs in Beacon, and **Settings › Checks from Beacon** turns it on and names it ([Beacon's own location](../self-hosting/probes.md#beacons-own-location)).

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  "https://status.example.com/api/v1/config/locations/edge-2?note=new+node" \
  -d '{"name": "Germany - Frankfurt", "region": "overseas", "network": "BGP", "probe": {"timeout": "30s"}}'
```

You will see the new version and the item, and the change is echoed to the alert chat. In the console, **Probe locations** lists each location with its region, network and how many monitors fail from it now. **Add location** does the same as the request above, and a location's drawer changes or removes it. With `machines:write` as well, its **Probe token** section has **Issue token** while the location has no token, and once it has one, **Make a new token** to replace it (confirmed: the probe stops pushing with the old one at once); the secret is shown once.

The gateway labels everything a probe writes with `location`, `region`, `network` and `host` from the catalogue, and `job="probe"`. These take the place of anything the probe says about itself.

- `region` (`overseas` or `mainland`) lets Beacon tell a path problem from an outage.
- `name` is public, shown on the [status pages](status-pages.md). Name locations by place and network, never by vendor.

Every field of the entry is in the catalogue reference: [The catalogue](../reference/catalogue.md).

## Why a check failed {#reasons}

Every failed check keeps its reason. The monitor's page, `get_alert` and `probe_failure_info{reason}` in VictoriaMetrics give it:

| Reason | What happened |
| --- | --- |
| `dns` | The name did not resolve |
| `dns_answer` | The name resolved, but not to what was expected |
| `connect` | The connection was refused or reset, or no Docker Engine answers at the probe's `-docker-host` |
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
| `no_reply` | No echo reply to a ping |
| `auth`, `manifest` | The credentials were refused (a database, Redis, an MQTT broker, RabbitMQ, Kafka, a RADIUS server, a registry, a Docker socket proxy, an NTLM sign-in) or a server offers no NTLM, or a registry has no such manifest |
| `alarm` | A RabbitMQ node has a memory or disk alarm in effect, in the cluster or on the node |
| `topic` | A Kafka topic is missing or in error, has a partition without a leader, or its leader refused the record written to it |
| `no_such_object`, `value` | An SNMP agent has no such OID; its value did not meet the condition |
| `oauth2` | The OAuth 2 token endpoint gave no token: it refused the client, gave something else or could not be reached. The target was not asked |
| `grpc_…` | A gRPC call failed with that status: `grpc_unimplemented` (no health service), `grpc_not_found` (the server does not know the service), `grpc_unavailable`, `grpc_unauthenticated` and the rest. An HTTP status from a proxy counts as gRPC clients take it: 502, 503 and 504 as `grpc_unavailable` |
| `not_serving` | The gRPC health service answered, but not `SERVING` |
| `not_found`, `not_running`, `unhealthy` | The Docker Engine has no such container; it is not running (the probe's log and `probe_docker_container_state` say whether exited, paused or restarting); its health check does not say `healthy` |
| `browser` | The probe has no browser (`-browser`), or cannot reach or drive the one it was given ([Pages in a real browser](#browser)) |
| `config` | The monitor or the probe cannot run the check |
| `no_push` | A push monitor's job did not report in time |
| `push_down` | A push monitor's job reported `down` |
| `upside_down` | The check passed, and the monitor is upside down |

To check a monitor again without waiting for its interval, choose **Check now** on its page, send `POST /api/v1/probe-now` with the monitor's id as `service` (`{"service": "shop"}`, with `alerts:write`), or use the MCP tool `probe_now`: every location checks it at once and answers within the wait (45 seconds by default, at most 90). A push, group or paused monitor is not probed (`monitor.not_probed`). When a monitor always fails from one location only, [A target always fails](../self-hosting/troubleshooting.md#a-target-always-fails) walks the reasons.

## Notification channels {#channels}

Besides the on-call people (cards, the incident chat, phone escalation), alerts can go to notification channels. In the console, open **Notification channels** and choose **Add channel**. **Send a test** sends a message at once with what the form says, before you save it. A channel is one of:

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

The email services send the title as the subject and the message, with its link, as plain text (Brevo also as HTML, which it requires), from the sender to every recipient. The SMS gateways send the title, the message and the link as one text message; give phone numbers in international format, such as `+15551234567`. Octopush's are sent as transactional alerts, which need no STOP mention.

The incident tools keep one incident per alert: firing opens it, reminders land on it, and recovery closes it. The incident is named after the alert and its episode, `beacon-<alert>-<episode>`, so the recovery closes what the firing opened, and the alert's next episode is a new incident:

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

PagerTree, SIGNL4 and Squadcast are sent no reminders, since another create there would open a second incident. A critical alert is PagerDuty's, Alerta's and Keep's `critical` and Opsgenie's and Squadcast's `P1`; a warning is `warning` and `P3`. **Send a test** opens an incident in each tool, which you close there: PagerDuty's and Keep's at severity `info`, Opsgenie's and Squadcast's at `P5`, Alerta's at `informational`. In Splunk On-Call a test is an `INFO` message on the timeline, which opens nothing.

- **Secrets** (URLs with tokens in them, passwords, bot tokens) are sealed with the master key and never shown again. The console shows only which are set. A change that leaves a secret out keeps it.
- **Which channels hear of an alert**: the monitor's `channels`. An alert of a monitor that names none, or of no monitor at all, goes to the default channels: those marked **Default: new monitors use this channel**. A new monitor gets the default channels unless it names its own. **Add it to every monitor now** adds a channel to every monitor when you save it, and **Off: send nothing** switches a channel off.
- **What they say**: firing and recovery, in the configured language, with the monitor, the reason in words, the failing locations by name and a link to the incident (`Critical · Unexpected HTTP status · from Germany - Frankfurt, Japan - Tokyo`; a group's, its monitors failing by name with why: `Critical · Shop API: Connection failed, Shop web: Unexpected HTTP status`); and reminders while the monitor stays down, when it asks for them. A channel can say it in its own words ([Message templates](#message-templates)).
- **Delivery**: messages wait in a queue in the database. One that fails is tried again after a minute, then after doubling pauses up to an hour, and given up after a day. A restart loses nothing. The list shows how many messages wait for each channel and whether its last delivery failed; the channel's drawer shows the last error.

Channels are changed by a person, or a standalone credential, with `config:write`; an agent cannot, since a channel sends alerts out of Beacon. The REST routes are in [Notification channels](../reference/api.md#notification-channels).

The notification webhook and Slack settings from before channels became default channels of their kind on the first start, with the same address and secret. While the older setting is still in force, Beacon keeps sending through it, and its channel stays quiet. Choose **Clear the older setting** in the channel's drawer, or clear the setting in the **Alerting** section of **Settings** (or `PATCH /api/v1/settings/alerting` with its secret as `""`), to let the channel take over.

### Act on alerts from the chat {#chat-actions}

A `telegram` or `slack` channel can carry the buttons of a Feishu card. Set **Actions from the chat** to `on` in its form (`"actions": "on"` in its `settings`; `off` by default). Its firing messages and reminders then carry **Acknowledge**, **Silence 1h**, **Silence 4h** and **Silence 24h**, as the alert stands when the message goes out, and the people on call press them in the chat.

- **Who may act**: only the people on call, those under **People on call** in **Settings › Alerting** (`feishu.on_call`). Telegram knows each by their user ID (`telegram_id`), Slack by their member ID (`slack_id`). Anyone else is told *Only the people on call can act on alerts*, and nothing is done.
- **What a press does**: what the card's button does, as that person. An acknowledgement stops escalation, and takes the alert over from whoever holds it. A silence mutes the alert's group until it ends. Each is in the audit log with the person and `via` `telegram` or `slack`. The Feishu card, when the alert has one, shows it, and the alert chat is told.
- **What the message then says**: who acknowledged, and until when the alert is silenced. It keeps the buttons that are left: **Acknowledge** goes once a person has acknowledged, the silences once a person has silenced. A button on the message of an earlier firing, or of an alert that has recovered, does nothing.
- **How the presses arrive**: without a public address. A Telegram bot's come by long polling (`getUpdates`), a Slack app's over Socket Mode. Only the leading instance receives them, so an HA deployment needs nothing more. When Beacon cannot receive them, the channel's drawer says why (`actions_state` and `actions_error` in `GET /api/v1/notification-channels/{id}`), and **Send a test** fails and says so.
- **What is left out**: a card's **Acknowledge with note**. Add the note on the alert's page in the console.

A channel whose actions are off sends as it always has.

#### Telegram

1. Make a bot with [@BotFather](https://t.me/BotFather) (`/newbot`) and keep its token. Give Beacon a bot of its own: Telegram hands a bot's updates to one reader, and a bot with a webhook set gives none to long polling. Beacon never removes a webhook. If the bot has one, delete it yourself (the Bot API's `deleteWebhook`), or make another bot.
2. Add the bot to the group that receives alerts, or to the channel as an administrator that may post. The chat's ID is a number: a group's begins with `-`, a supergroup's or a channel's with `-100`. A public chat may be named as `@name` instead.
3. Ask each responder for their Telegram user ID, a number. Bots such as @userinfobot tell anyone theirs. In **Settings › Alerting**, under **People on call**, give each their **Telegram user ID**.
4. In **Notification channels**, add a channel of type **Telegram** with the bot token and the chat ID, and set **Actions from the chat** to `on`. **Send a test**. It fails, and says why, when the bot has a webhook set.
5. Run a [drill](drills.md). Press **Acknowledge** as someone who is not on call, then as someone who is.

#### Slack

1. [Create a Slack app](https://api.slack.com/apps) from scratch, in your workspace.
2. In **Socket Mode**, turn it on and make an app-level token with the `connections:write` scope (`xapp-…`).
3. In **Interactivity & Shortcuts**, turn interactivity on. With Socket Mode on, Slack asks for no request URL.
4. In **OAuth & Permissions**, add the bot token scope `chat:write`. Install the app to the workspace and copy its **Bot User OAuth Token** (`xoxb-…`).
5. Invite the app to the alert channel (`/invite @your-app`), and copy the channel's ID from its details (`C…`).
6. Ask each responder for their member ID: in their Slack profile, **⋮** and **Copy member ID** (`U…`). In **Settings › Alerting**, under **People on call**, give each their **Slack member ID**.
7. In **Notification channels**, add a channel of type **Slack**. Set **Actions from the chat** to `on`, and give the bot token, the channel ID and the app-level token. The channel posts as the bot, so no incoming webhook is needed. **Send a test** posts a message and opens a Socket Mode connection.
8. Run a drill. Press **Acknowledge** as someone who is not on call (Slack shows them alone that only the people on call can act), then as someone who is.

Give Beacon a Slack app of its own too: Slack spreads an app's presses over every Socket Mode connection the app has, and Beacon's leading instance keeps one.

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

A channel can word its messages itself: a **Title** and a **Message body**, set under **Word the messages yourself** in its form (`title_template` and `body_template` through the API). They are used for firing, recovery and reminders. Left empty, the channel says what it always has. The form shows what they make of a firing and a recovery of a sample monitor as you type, and refuses to save what will not work.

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

Nothing else is allowed: no `range`, no other templates, and no `printf`, `call` or other functions, so a template is quick and says only what these values hold. The title is one line of at most 300 characters and makes at most 250; the body is at most 4000 characters and makes at most 4000. The body places the link itself: put `{url}` where it should go, and Beacon adds no link of its own to a plain-text message. Slack's button, Pushover's, Pushbullet's, Pushsafer's, Bark's, ntfy's and Techulus Push's links, PagerDuty's `client_url`, Grafana OnCall's `link_to_upstream_details`, Keep's `url`, and the signed webhook's JSON fields (`alert.url` and the rest), stay as they are. If a template fails when a message is sent, the channel says what it always has, and the failure is logged.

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

Recurring maintenance takes a time zone (UTC by default) and an end date, a year on when left out. Through the API:

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  https://status.example.com/api/v1/maintenance \
  -d '{"services": ["shop"], "title": "Weekly database backup", "description": "The shop is read-only for a few minutes.",
       "schedule": {"strategy": "weekly", "weekdays": [0], "start_time": "02:00", "minutes": 30, "timezone": "Europe/Berlin"}}'
```

While it is in force, its monitors are in the `maintenance` state and raise no alerts, and the [status pages](status-pages.md#maintenance) announce it ahead of time and show it. Ending it, or calling it off before it begins, brings the alerts back. Planning and ending are recorded in the audit log and echoed to the alert chat.

Maintenance an agent or a standalone token plans is announced but quiets nothing: people are still paged for what breaks meanwhile. Only a person's maintenance keeps monitors quiet.

## Badges {#badges}

A monitor that a public status page shows has badges for a README or a wiki:

```
https://status.example.com/status/public/monitors/shop/badge.svg?kind=uptime
```

`kind` is `status` (the default), `uptime` (24 hours), `uptime-7d`, `uptime-30d`, `uptime-1y`, `response` (the latest check's milliseconds), `avg-response` (the average over 24 hours), `cert` (days the certificate has left) or `domain` (days the domain has left). `uptime` and `avg-response` take a window of your own with `duration`: hours, as Uptime Kuma's badges take them (`720`), or hours or days (`72h`, `14d`), up to a year. A window longer than two days counts whole days, today's included. A badge says no more than the page does, so a monitor no public page shows has none. `?lang=zh` gives the words in Chinese. In the console, a component's **…** menu in the status page's editor has **Badges**: each kind, as it looks now, in the style, label and colour you choose, with its Markdown to copy.

The address also sets the badge's look, as [shields.io](https://shields.io/badges)'s badges and Uptime Kuma's take it:

| Parameter | What it sets |
| --- | --- |
| `style` | `flat` (the default), `flat-square`, `plastic` or `for-the-badge` |
| `label` | The text on the left, in place of the monitor's name; empty (`label=`) for none. At most 40 characters |
| `labelColor` | The left side's colour |
| `color` | The value's colour, in place of the state's |

A colour is hexadecimal (`dfb317`, `#dfb317` or `#abc`) or one of shields.io's names: `brightgreen`, `green`, `yellowgreen`, `yellow`, `orange`, `red`, `blue`, `grey`, `lightgrey`, `success`, `important`, `critical`, `informational` and `inactive`. The text on it is dark or white, whichever reads. What cannot be read is left as it would be, so a badge always draws:

```
https://status.example.com/status/public/monitors/shop/badge.svg?kind=uptime&style=for-the-badge&label=shop&color=blue
```

The page's and its components' badges (`/status/public/badge.svg`, [JSON, feed and badges](status-pages.md#json-feed-and-badges)) take the same parameters.

## Change it without stepping on anyone

Every change, whatever it comes through, is checked with the whole configuration. One that would not pass is refused with `config.invalid`, and nothing changes. Changes take `config:write`. Give it only to those you would let edit what Beacon monitors ([Scopes](../reference/api.md#scopes)).

1. **Say which version you are changing.** An agent that reads, thinks and then writes should pass `if_version`. It then never overwrites what someone changed meanwhile:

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

An import also reads the layout from before monitors: target sets (`targets/*.yaml`), the module file (`targets/modules.yml`) and heartbeats in the catalogue. It turns each target into a monitor of the type its module says, checked from the locations its set's name gives, and each heartbeat into a push monitor. A service with one target keeps its name as the monitor's id, so status pages, silences and alert history still find it. A service with several targets gets a monitor for each, and status page components follow. The first start of this release does the same once for what the database held, as one change in the history; starting again changes nothing.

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
