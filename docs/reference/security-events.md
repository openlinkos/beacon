# Security events

A machine's collector reports its logins, the processes that start, the listening ports that open or close and the changes to watched files. Beacon keeps them in one list, `GET /api/v1/security-events`, and raises an alert for the five cases below. It records and notifies; it changes nothing on the machine.

Everything in an event is text from the machine. Beacon names the machine by the collector's token, removes control characters, cuts names to 64 characters and command lines and paths to 512, and shows the text as data (`untrusted` in the API and in the calls to agents).

## Events {#events}

| Kind | Fields |
| --- | --- |
| `login` | `result` (`accepted`, `failed`), `user`, `source`, `method`, `service` (`sshd`, `su`, `sudo`), `cert_ca` |
| `process` | `pid`, `ppid`, `user`, `exe`, `comm`, `cmdline`, `parent`, `deleted_exe` |
| `port` | `change` (`opened`, `closed`), `initial`, `protocol`, `address`, `port`, `process` |
| `file` | `change` (`created`, `modified`, `deleted`), `path`, `sha256`, `mode`, `owner` |

Every event may carry an `id`. An event with an id is stored and judged once for its machine, however often the collector sends it. A repeat is counted under `duplicates` in the list and in `beacon_security_events_duplicates_total`.

A login through `su` or `sudo` has no `source`, and its `user` is who ran it. Such events are listed and raise no alert.

When a collector starts it reports every listening port once, as `opened` with `initial`.

The list is filtered by machine, kind, alert, time and text. A person or an agent sees the events of the machines they may use, as with command records. Events are kept for 30 days (`storage.security_event_retention`).

## Secrets {#secrets}

Secrets are removed from command lines and paths before an event is stored.

| What | Shown as |
| --- | --- |
| A vault secret Beacon gave to a command on the machine within the last hour | The item's label, as in the command's output |
| The value of an option or a variable whose name has `password`, `passwd`, `passphrase`, `pwd`, `secret`, `token`, `credential`, `authorization`, `api key`, `access key`, `private key` or `secret key` | `[secret]` |
| The password in a URL, in `-u USER:PASSWORD` and in `-pPASSWORD` of `mysql` and `mariadb` | `[secret]` |
| What follows `Authorization:` or `Bearer`, a private key, a JWT, and the tokens of AWS, GitHub, GitLab, Slack, OpenAI-style `sk-` keys and Beacon | `[secret]` |

A secret in another form stays in the event. The user of a failed login is stored as typed, which may be a password, so alerts never name it.

## Budget {#budget}

Each machine may store 2000 events at once and one more every two seconds. Events that joined an alert have a reserve of 200 and one more every twenty seconds. Initial ports have their own budget of 1024 and one more every minute. The rest is counted: `dropped` in the list, by machine and by `why` (the kind, `invalid`, or `old` for an event from before the retention), and `beacon_security_events_dropped_total`. The detections see every event, stored or not.

## Alerts {#alerts}

Each alert has the label `machine`. A machine has one alert of each kind at a time, and further events join it. The limits are fixed. Turn an alert off with `own_alerts_off`.

| Alert | Severity | Fires | Leaves out | Exception | Ends |
| --- | --- | --- | --- | --- | --- |
| `UnexpectedLogin` | `critical` | sshd accepted a login from an address that is not [Beacon's own](#own-logins). Also a login accepted from any address within an hour after `LoginBruteForce` counted 10 failures from it | `su`, `sudo` and console logins, which have no source | `security.trusted_sources`. None for a login after failures | 1 hour after the last such login |
| `LoginBruteForce` | `info` | 10 logins from one address failed within 5 minutes, by the machine's clock | Failures without a source. Alerts for Beacon's own addresses and trusted sources, whose failures are still counted | `security.trusted_sources` | 30 minutes after there were last as many |
| `SuspiciousProcess` | `critical` | A process started from `/tmp`, `/var/tmp` or `/dev/shm`; its executable is deleted; or it is a shell (`sh`, `bash`, `dash`, `ash`, `zsh`, `ksh`, `csh`, `tcsh`, `fish`) whose parent is `nginx`, `apache2`, `httpd`, `lighttpd`, `caddy`, `php-fpm`, `php-cgi`, `tomcat`, `uwsgi`, `mysqld`, `mariadbd`, `postgres`, `mongod`, `redis-server` or `memcached` | What `runc` starts from memory for each container. Shells under Java and Node | `security.ignore_processes` | 1 hour after the last such process |
| `ListeningPortOpened` | `warning` | A port began to listen that did not listen in the machine's first 24 hours with a collector. Also an initial port that is not known: it was opened while no collector ran | Ports on the loopback interface. A port that closes without having been seen to open | `security.allowed_ports` | 1 hour after the last such port |
| `WatchedFileChanged` | `warning`; `critical` for `authorized_keys`, `/etc/passwd`, `/etc/shadow`, `/etc/sudoers` and `/etc/sudoers.d` | A watched file was created, modified or deleted | | Remove the path from the collection configuration | 1 hour after the last change |

An alert also ends when everything it shows has become an exception in the settings, and when an owner ends it with **End alert** or with `raise_alert`, `resolved` and the machine. The next event raises a new one.

`LoginBruteForce` counts each address by itself, an IPv6 address by its /64. sshd reports a password tried on an unknown account as two failures, and two failures for one user from one address in one second count once. The alert is `info` because an sshd open to the internet is tried constantly, and further addresses join the machine's one alert.

A login that succeeds after such failures is what matters, so it raises `UnexpectedLogin` even from a trusted source or from Beacon's own address, and the alert says how many failures came before. Only a certificate signed by Beacon's own authority (`cert_ca`) exempts the login. Check with the account's user, then end the alert.

## Limits {#limits}

Security events record what a collector can read from the machine. They are not a host intrusion detection product.

| Limit | What it means |
| --- | --- |
| No kernel module | The collector reads the journal, `/proc`, the proc connector and inotify. It sees no system calls, no network traffic and no memory |
| Short-lived processes | A process is described from `/proc` after it started. One that ends at once is reported with what was still readable, or not at all |
| Without the proc connector | Process starts are read once a collection cycle. A process that starts and ends within a cycle is missed, and so is a program that replaces a running one. [The collector says](metrics.md#security-collection) which way it collects |
| A compromised machine | Whoever is root on the machine can stop the collector, change what it reads or hide from `/proc`. Nothing here stops a rootkit |
| No response | Beacon notifies and records. Acting on the machine is for the person or agent who gets the alert |

## Beacon's own logins {#own-logins}

`UnexpectedLogin` leaves out the logins Beacon makes through the bastion. Beacon knows them by the address the machine reports.

| The machine | Sees Beacon as | Beacon takes as its own | Set when that is wrong |
| --- | --- | --- | --- |
| Is reached directly | The address Beacon's host leaves by | `ssh.source_addresses`. When empty, the addresses of `ssh.public_address`, and outside a container the local address of Beacon's connections to the machine | `ssh.source_addresses` |
| Is behind NAT and connects to Beacon itself | `127.0.0.1` or `::1` | Every loopback login on that machine | |
| Is behind a gateway | The gateway | The address Beacon reaches the gateway at | `security.trusted_sources`: the gateway's address inside |

When Beacon cannot tell, the alert fires once for the machine. Its text names the user, the address and the setting to change, and it ends when the address is added.

## Settings {#settings}

`security.*` is in the section `security`, which an owner changes. `own_alerts_off` is in `alerting`, `storage.*` in `storage`. Every change is a new version of the settings and an entry of the audit log.

| Setting | Values | Example |
| --- | --- | --- |
| `security.trusted_sources` | Addresses and CIDR ranges, at most 200 | `["198.51.100.0/24", "2001:db8::/32"]` |
| `security.ignore_processes` | At most 200. A name matches the process's name and, for a shell, its parent's. With a slash it is a pattern for the executable's path; ending in a slash, a directory | `["cc1", "/tmp/go-build*/b001/exe/*", "/var/tmp/portage/"]` |
| `security.allowed_ports` | By machine, `*` for all. `tcp/8080`, `udp/53`, `tcp/8000-8100`, or `8080` for both protocols | `{"*": ["tcp/9100"], "web-1": ["udp/53"]}` |
| `ssh.source_addresses` | CIDR ranges: Beacon's addresses as machines see them | `["203.0.113.7/32"]` |
| `storage.security_event_retention` | `24h`–`8760h`, default `720h` | `"2160h"` |
| `own_alerts_off` | Alert names | `["LoginBruteForce"]` |

```bash
curl -X PATCH https://beacon.example.com/api/v1/settings/security \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
  -d '{"settings": {"security": {"trusted_sources": ["198.51.100.0/24"]}}}'
```
