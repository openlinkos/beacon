---
description: "The fields, defaults and limits of every type of monitor, and the reasons a check fails."
outline: [2, 3]
pageClass: rf-page rf-fields-page
---

<script setup>
import "../.vitepress/reference/ref.css"
</script>

# Monitor types

The names are those of the API and of `beacon config export`. A type's own fields go under the key named after it: `"http": {"keyword": "ok"}`.

## Common fields {#common}

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `name` |  | Up to 150 characters |  |
| `id` | Made from the name | Up to 63 of `a-z0-9._-` | Its `service` label in metrics and alerts. It does not change |
| `description` |  | Up to 2000 characters |  |
| `type` |  | One of the [types](#types) |  |
| `target` |  |  | See each type |
| `interval` | 60 | 20–86400; push: to 2678400 | Seconds between checks |
| `timeout` | 20 | 1–120, less than `interval` | Seconds. With an interval under 25, the default is four fifths of it |
| `retries` | 0 | 0–10 | Failed checks allowed in a row before it is down |
| `retry_interval` | `interval` | 20–86400 | Seconds to the next check after a failure |
| `resend_interval` | 0 | 0–1000 | Notify again after this many checks while down, then ever more rarely, up to once a day. `0`: never |
| `locations` | All | Location IDs | Where to check from |
| `regions` |  | `overseas`, `mainland` | All locations of a region |
| `ip_version` | IPv4, else IPv6 | `ip4`, `ip6` | Not for `dns`, `browser`, `tailscale`, `push`, `group` |
| `cert_expiry_days` | 0 | 0–365 | Warn this many days before the certificate, or the domain, expires. `0`: no alert |
| `channels` |  | Channel IDs | The notification channels to tell |
| `severity` | `critical` | `critical`, `warning`, `info` |  |
| `tags` |  | Up to 20; name 40, value 100 characters |  |
| `labels` |  | Up to 20; values 128 characters | More labels on its metrics and alerts |
| `failure_domain` |  | Up to 128 characters | Monitors that fail together, such as `fra-dc1` |
| `machine` |  | `name`, `registration` | The machine to log in to when it is down |
| `parent` |  | A group's ID | The group it is in |
| `paused` | `false` |  | Not checked |
| `upside_down` | `false` |  | Up when the check fails |

## Types {#types}

### HTTP(s) {#http}

`http` · Target: a URL · Up when the status is accepted, and the keyword or the JSON query matches.

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `method` | `GET` | `GET`, `HEAD`, `POST`, `PUT`, `PATCH`, `DELETE`, `OPTIONS` |  |
| `headers` |  | Up to 30 |  |
| `body` |  | Up to 16 KiB |  |
| `accepted_status` | `200-299` | Codes, ranges | Such as `["200-299", "401"]` |
| `keyword` |  | Up to 1000 characters | Must be in the answer |
| `keyword_absent` | `false` |  | The keyword must not be there |
| `keyword_regex` | `false` |  | The keyword is a regular expression |
| `json_query.path` |  |  | A path in the JSON answer, such as `data.status` |
| `json_query.operator` | `==` | `==`, `!=`, `<`, `<=`, `>`, `>=`, `contains` |  |
| `json_query.value` |  |  |  |
| `max_redirects` | 10 | 0–30 |  |
| `require_tls` | `false` |  | Fail over plain HTTP |
| `ignore_tls` | `false` |  | Do not check the certificate |

#### Advanced fields {#http-options}

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `basic_auth.username` |  |  |  |
| `basic_auth.password_file` |  |  | A file in the [secrets directory](#secrets) |
| `bearer_token_file` |  |  | A file in the [secrets directory](#secrets) |
| `ntlm.username` |  |  | NTLMv2, for IIS, Exchange and SharePoint |
| `ntlm.password_file` |  |  | A file in the [secrets directory](#secrets) |
| `ntlm.domain` |  |  | Or in the username: `EXAMPLE\probe` |
| `ntlm.workstation` |  |  |  |
| `oauth2.token_url` |  |  | Client credentials. The token is kept until it expires |
| `oauth2.client_id` |  |  |  |
| `oauth2.client_secret_file` |  |  | A file in the [secrets directory](#secrets) |
| `oauth2.scopes` |  | Up to 20 |  |
| `oauth2.endpoint_params` |  | Up to 20 | Such as `audience` |
| `proxy_url` |  | `http://`, `https://`, `socks5://`, `socks5h://` | Without a user in it |
| `proxy_auth.username` |  |  |  |
| `proxy_auth.password_file` |  |  | A file in the [secrets directory](#secrets) |
| `tls_config.ca_file` | The system's |  | The CA to trust, PEM |
| `tls_config.cert_file` |  |  | The client certificate, PEM |
| `tls_config.key_file` |  |  | Its key |
| `tls_config.server_name` | The URL's host |  | The name the certificate must carry |

### Browser (Chromium) {#browser}

`browser` · Target: a URL · Up when the page loads in a real Chromium with an accepted status and the keyword.

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `accepted_status` | `200-299` | Codes, ranges |  |
| `keyword` |  | Up to 1000 characters | Must be in the page's text once its scripts ran |
| `keyword_absent` | `false` |  |  |
| `keyword_regex` | `false` |  |  |
| `viewport_width` | 1280 | 200–1920 | Give both, or neither |
| `viewport_height` | 720 | 200–1080 |  |
| `ignore_tls` | `false` |  | Do not check the certificate |

Name locations or regions whose probes have a browser. To give a probe one, start it with `-browser` (`BEACON_PROBE_BROWSER`):

```bash
docker run -d --name chromium --restart unless-stopped -p 127.0.0.1:3000:3000 \
  -e TOKEN=a-long-random-token -e CONCURRENT=4 ghcr.io/browserless/chromium
beacon-probe agent -browser 'ws://127.0.0.1:3000?token=a-long-random-token' …
```

A Chromium started with `--remote-debugging-port=9222` works too, as `http://127.0.0.1:9222`. Open the port to the probe only, because whoever reaches it controls the browser.

A probe opens two pages at a time. The probe uploads a screenshot (at most 1 MiB) at the first failure, every five minutes while the check keeps failing, on recovery, and hourly while up. The latest failed and the latest passed one of each location are kept, for 30 days at most.

### TCP port {#tcp}

`tcp` · Target: `host:port` · Up when the port accepts a connection.

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `tls` | `false` |  | Connect over TLS |
| `ignore_tls` | `false` |  | Do not check the certificate |
| `query_response.send` |  |  | A line to send |
| `query_response.expect` |  | A regular expression | What a line of the answer must match. Steps run in order |

### Ping {#ping}

`ping` · Target: a host · Up when an ICMP echo is answered.

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `packets` | 1 | 1–10 |  |

Linux needs the probe's group within `net.ipv4.ping_group_range`, or `CAP_NET_RAW`. Otherwise the check fails with `config`.

### Tailscale ping {#tailscale}

`tailscale` · Target: a node's Tailscale address, MagicDNS name or host name · Up when the node answers a ping through the tailnet.

Name locations or regions whose hosts are in the tailnet. The probe asks its host's `tailscaled` on `/var/run/tailscale/tailscaled.sock`; `-tailscale-socket` (`BEACON_PROBE_TAILSCALE_SOCKET`) names another, and a probe in a container needs the socket mounted. Each check says whether the path was direct or relayed.

### DNS {#dns}

`dns` · Target: a name; an address for `PTR` · Up when the name resolves, to an expected answer.

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `record_type` | `A` | `A`, `AAAA`, `CNAME`, `MX`, `NS`, `TXT`, `SRV`, `PTR`, `CAA`, `SOA` |  |
| `resolver` | The probe's | `host`, `host:port` |  |
| `expected` |  |  | One of these must be among the answers |

### Push {#push}

`push` · Target: none · Up when the job reports in within `interval`.

The job requests its **Push address** with `GET` or `POST`:

```bash
curl -fsS "PUSH_ADDRESS?status=up&msg=done&ping=120"
```

`status` is `up` (the default) or `down`, `msg` a short text, `ping` how long the job took, in milliseconds. The address is shown once. If you lose it, **New push token** in the monitor's menu replaces it.

### PostgreSQL {#postgres}

`postgres` · Target: `host[:5432]` · Up when the server answers, and with a user the query returns what is expected.

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `tls` | `false` |  | Connect over TLS |
| `ignore_tls` | `false` |  | Do not check the certificate |
| `username` |  | Up to 128 characters | Empty: only the server's greeting is read |
| `password_file` |  |  | A file in the [secrets directory](#secrets) |
| `database` |  | Up to 128 characters |  |
| `query` | `SELECT 1` | Up to 4096 characters |  |
| `expected` |  | Up to 1024 characters | What the first value of the first row must be |

Give the probe an account that can do nothing else. Without TLS, the password is still not sent in clear text.

### MySQL / MariaDB {#mysql}

`mysql` · Target: `host[:3306]` · Up when as for PostgreSQL.

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `tls` | `false` |  | Connect over TLS |
| `ignore_tls` | `false` |  | Do not check the certificate |
| `username` |  | Up to 128 characters | Empty: only the server's greeting is read |
| `password_file` |  |  | A file in the [secrets directory](#secrets) |
| `database` |  | Up to 128 characters |  |
| `query` | A ping | Up to 4096 characters |  |
| `expected` |  | Up to 1024 characters | What the first value of the first row must be |

### Microsoft SQL Server {#sqlserver}

`sqlserver` · Target: `host[:1433]` · Up when as for PostgreSQL.

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `tls` | `false` |  | Connect over TLS |
| `ignore_tls` | `false` |  | Do not check the certificate |
| `username` |  | Up to 128 characters | Empty: only the server's greeting is read |
| `password_file` |  |  | A file in the [secrets directory](#secrets) |
| `database` |  | Up to 128 characters |  |
| `query` | The sign-in alone | Up to 4096 characters |  |
| `expected` |  | Up to 1024 characters | What the first value of the first row must be |

SQL Server authentication only. For a named instance, give its port. `expected` reads numbers, `bit` and text: cast other types.

### MongoDB {#mongodb}

`mongodb` · Target: `host[:27017]` · Up when `hello`, or the command, answers `ok: 1`.

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `tls` | `false` |  | Connect over TLS |
| `ignore_tls` | `false` |  | Do not check the certificate |
| `username` |  | Up to 128 characters | Not needed for `hello` |
| `password_file` |  |  | A file in the [secrets directory](#secrets) |
| `auth_source` | `admin` |  | The database the user is defined in |
| `require_primary` | `false` |  | Up only as the writable primary |
| `command` |  | A JSON object | Such as `{"serverStatus": 1}` |
| `database` | `admin` |  | Where the command runs |
| `json_query.path` |  |  | A path in the reply |
| `json_query.operator` | `==` | `==`, `!=`, `<`, `<=`, `>`, `>=`, `contains` |  |
| `json_query.value` |  |  |  |

### Redis {#redis}

`redis` · Target: `host[:6379]` · Up when `PING` is answered with `PONG`.

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `tls` | `false` |  | Connect over TLS |
| `ignore_tls` | `false` |  | Do not check the certificate |
| `username` |  | Up to 128 characters | An ACL user, with a password |
| `password_file` |  |  | A file in the [secrets directory](#secrets) |

### MQTT {#mqtt}

`mqtt` · Target: `host[:1883]`, `8883` with TLS · Up when the broker accepts the connection, and a message comes on the topic.

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `tls` | `false` |  | Connect over TLS |
| `ignore_tls` | `false` |  | Do not check the certificate |
| `username` |  | Up to 128 characters |  |
| `password_file` |  |  | A file in the [secrets directory](#secrets) |
| `topic` |  |  | May have wildcards. A retained message counts |
| `keyword` |  | Up to 500 characters | Must be in the message |
| `json_query.path` |  |  | A path in the message |
| `json_query.operator` | `==` | `==`, `!=`, `<`, `<=`, `>`, `>=`, `contains` |  |
| `json_query.value` |  |  |  |

### RabbitMQ {#rabbitmq}

`rabbitmq` · Target: the management URL, such as `https://rabbit.example.com:15672` · Up when a node's health checks find no alarm.

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `nodes` |  | Up to 20 URLs | More nodes, asked in turn |
| `username` |  |  | Required. With the `monitoring` tag |
| `password_file` |  |  | A file in the [secrets directory](#secrets) |
| `ignore_tls` | `false` |  | Do not check the certificate |

RabbitMQ 3.8.10 or later.

### Kafka {#kafka}

`kafka` · Target: `host[:9092]` · Up when a broker answers, and the topic has a leader for every partition.

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `brokers` |  | Up to 20 | More brokers, asked in turn |
| `topic` |  |  | Never created by the check |
| `tls` | `false` |  | Connect over TLS |
| `ignore_tls` | `false` |  | Do not check the certificate |
| `username` |  |  | SASL |
| `password_file` |  |  | A file in the [secrets directory](#secrets) |
| `mechanism` | `plain` | `plain`, `scram-sha-256`, `scram-sha-512` |  |
| `produce` | `false` |  | Also write a record to partition 0 |
| `message` | `beacon-probe` |  |  |

### SMTP {#smtp}

`smtp` · Target: `host[:25]`, `465` with TLS · Up when the server greets and answers `EHLO`.

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `starttls` | `false` |  | Upgrade with STARTTLS. Not with `tls` |
| `tls` | `false` |  | Connect over TLS |
| `ignore_tls` | `false` |  | Do not check the certificate |

### gRPC health {#grpc}

`grpc` · Target: `host:port` · Up when `grpc.health.v1.Health/Check` answers `SERVING`.

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `service` | The whole server |  |  |
| `plaintext` | `false` |  | HTTP/2 without TLS |
| `ignore_tls` | `false` |  | Do not check the certificate |
| `metadata` |  | Up to 30 | Lower-case keys, not `grpc-…` |

### Docker container {#docker}

`docker` · Target: a container's name or ID · Up when the container runs, and its health check is healthy.

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `host` |  | A [Docker host](#docker-hosts) | Empty: the Docker of each location's own machine |

Without `host`, name the locations. The probe reads `/var/run/docker.sock`, or the address in `-docker-host` (`BEACON_PROBE_DOCKER_HOST`).

Access to that socket is root on the machine. Give the probe a proxy that allows only this one request, and start it with `-docker-host tcp://127.0.0.1:2375`:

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

#### Docker hosts {#docker-hosts}

**Monitoring › Docker hosts** keeps Docker Engines that listen on TCP.

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `name` |  | Up to 63 of `a-z0-9-` |  |
| `address` |  | `tcp://host:port` | Never a Unix socket |
| `tls` | `false` |  | Connect over TLS |
| `ca_file` | The system's |  | A file in the [secrets directory](#secrets) |
| `cert_file` |  |  | With `key_file` |
| `key_file` |  |  |  |
| `server_name` | The address's host |  |  |
| `ignore_tls` | `false` |  | Do not check the certificate |

### SNMP {#snmp}

`snmp` · Target: `host[:161]`, UDP · Up when the agent gives the OID's value, and it meets the condition.

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `version` | `2c` | `1`, `2c`, `3` |  |
| `community_file` | `public` |  | A file in the [secrets directory](#secrets). For 1 and 2c |
| `oid` |  |  | Required |
| `operator` | `==` | `==`, `!=`, `<`, `<=`, `>`, `>=`, `contains` |  |
| `expected` |  |  |  |
| `username` |  | Up to 32 characters | Version 3, as all below |
| `auth_protocol` |  | `MD5`, `SHA`, `SHA224`, `SHA256`, `SHA384`, `SHA512` |  |
| `auth_password_file` |  | Up to 8 characters or more |  |
| `priv_protocol` |  | `DES`, `AES` | AES is AES-128. Needs `auth_protocol` |
| `priv_password_file` |  | Up to 8 characters or more |  |
| `context_name` |  | Up to 32 characters |  |

A wrong community, or a wrong privacy password, shows as `timeout`.

### RADIUS {#radius}

`radius` · Target: `host[:1812]`, UDP · Up when the server answers Access-Accept.

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `username` |  |  | Required |
| `password_file` |  |  | A file in the [secrets directory](#secrets) |
| `secret_file` |  |  | The shared secret. Required |
| `nas_identifier` | `beacon-probe` |  |  |
| `called_station_id` |  |  |  |
| `calling_station_id` |  |  |  |

Add each location's address to the server's clients. A wrong shared secret shows as `auth` or `timeout`.

### Game server {#game}

`game` · Target: `host[:port]` · Up when the server answers its status query.

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `protocol` |  | `minecraft`, `bedrock`, `source`, `quake3`, `fivem` | Required. Ports: 25565 or the SRV record, 19132, 27015, 27960, 30120 |

### Container registry {#registry}

`registry` · Target: the registry's `https` URL · Up when the registry serves the image's manifest.

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `repository` |  |  | Required, such as `library/busybox` |
| `reference` | `latest` |  | A tag or a digest |
| `username` |  |  |  |
| `password_file` |  |  | A file in the [secrets directory](#secrets) |

### Git repository {#git}

`git` · Target: the repository's `https` URL · Up when the repository answers with its refs.

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `username` |  |  |  |
| `password_file` |  |  | A file in the [secrets directory](#secrets) |

### Domain expiry {#rdap}

`rdap` · Target: a domain · Up when the domain is registered; its expiry is read.

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `server` | `https://rdap.org` |  |  |

### Group {#group}

`group` · Target: none · Up when every monitor in it is up.

## Secrets {#secrets}

A monitor never holds a password. Fields that end in `_file` take the name of a file, such as `db-password`, that you put on every probe that checks the monitor, in `/etc/beacon-probe/secrets` (`-secrets-dir`). A path is refused with `config.invalid`. The file is read at each check.

## Reasons of failure {#reasons}

| Reason | In the console | What it means |
| --- | --- | --- |
| `dns` | DNS lookup failed | The name does not resolve |
| `dns_answer` | Unexpected DNS answer | It resolves, but not to `expected` |
| `connect` | Connection failed | Refused or reset, or no Docker at the address |
| `timeout` | Timed out | No answer in time |
| `tls` | TLS handshake failed | The handshake or the certificate |
| `not_ssl` | Not served over TLS | Plain HTTP with `require_tls` |
| `proxy` | Proxy failed | The proxy cannot be reached, or refuses the probe |
| `redirects` | Too many redirects | More than `max_redirects` |
| `http_status` | Unexpected HTTP status | Not in `accepted_status` |
| `body` | Keyword not found | HTTP, browser: the keyword is missing |
| `keyword` | Keyword check failed | HTTP, browser: the keyword is there with `keyword_absent`. MQTT: it is missing from the message |
| `json_query` | JSON query did not match |  |
| `auth` | Authentication failed | The credentials are refused, or the server has no NTLM |
| `oauth2` | No OAuth 2 token | The token endpoint gave none |
| `banner` | Unexpected reply | An error, or a value other than `expected` |
| `protocol` | Protocol error | Another protocol than the type's |
| `no_reply` | No echo reply | Ping, Tailscale |
| `manifest` | Manifest not found | The registry has no such image |
| `alarm` | Resource alarm in effect | RabbitMQ: memory or disk |
| `topic` | Topic unavailable | Kafka: missing, without a leader, or not writable |
| `no_such_object` | No such OID | SNMP |
| `value` | Value did not match | SNMP |
| `not_serving` | Not serving | gRPC |
| `grpc_unavailable` | gRPC status UNAVAILABLE | And the other gRPC statuses. `grpc_unimplemented`: no health service |
| `not_found` | Container not found |  |
| `not_running` | Container not running |  |
| `unhealthy` | Container unhealthy |  |
| `browser` | No browser at the probe | No `-browser`, or it cannot be reached |
| `tailscale` | No Tailscale at the probe | No `tailscaled`, or it is not running |
| `config` | Check misconfigured | A secret file is missing, or the probe lacks the permission |
| `no_push` | No push received |  |
| `push_down` | The job reported a failure | `status=down` |
| `upside_down` | Upside down: the check passed |  |
