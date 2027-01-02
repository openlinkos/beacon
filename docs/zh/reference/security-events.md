---
sourceHash: sha256-0cb8278a
---

# 安全事件

机器上的采集器上报登录、进程启动、监听端口的开启与关闭，以及受监控文件的变更。Beacon 把它们记在同一个列表里，即 `GET /api/v1/security-events`，并在下面五种情况下告警。Beacon 只记录和通知，不改动机器。

事件里的内容都是机器上报的文本。机器名取自采集器的令牌；控制字符会被去掉，名称最长 64 个字符，命令行和路径最长 512 个字符；这些文本一律按数据展示，在 API 和发给 Agent 的回调里列在 `untrusted` 下。

## 事件 {#events}

| 类型 | 字段 |
| --- | --- |
| `login` | `result`（`accepted`、`failed`）、`user`、`source`、`method`、`service`（`sshd`、`su`、`sudo`）、`cert_ca` |
| `process` | `pid`、`ppid`、`user`、`exe`、`comm`、`cmdline`、`parent`、`deleted_exe` |
| `port` | `change`（`opened`、`closed`）、`initial`、`protocol`、`address`、`port`、`process` |
| `file` | `change`（`created`、`modified`、`deleted`）、`path`、`sha256`、`mode`、`owner` |

每条事件可以带 `id`。带 id 的事件，无论采集器发送多少次，在同一台机器上只存入和检测一次。重复的事件计入列表中的 `duplicates` 和指标 `beacon_security_events_duplicates_total`。

通过 `su` 或 `sudo` 的登录没有 `source`，`user` 是执行命令的用户。这类事件会列出，不触发告警。

采集器启动时把所有监听端口上报一次，类型为 `opened` 并带 `initial`。

列表可按机器、类型、告警、时间和文本筛选。成员和 Agent 只能看到自己有权访问的机器的事件，与命令记录相同。事件保留 30 天（`storage.security_event_retention`）。

## 密钥 {#secrets}

事件入库前，命令行和路径里的密钥会被去掉。

| 内容 | 显示为 |
| --- | --- |
| 最近一小时内 Beacon 交给这台机器上命令的密码库密钥 | 条目的标签，与命令输出中相同 |
| 名称含 `password`、`passwd`、`passphrase`、`pwd`、`secret`、`token`、`credential`、`authorization`、`api key`、`access key`、`private key` 或 `secret key` 的选项和变量的值 | `[secret]` |
| URL 中的密码，`-u USER:PASSWORD` 中的密码，`mysql` 和 `mariadb` 的 `-pPASSWORD` | `[secret]` |
| `Authorization:` 和 `Bearer` 后面的内容、私钥、JWT，以及 AWS、GitHub、GitLab、Slack、`sk-` 开头的密钥和 Beacon 的令牌 | `[secret]` |

其他形式的密钥会留在事件里。登录失败时的用户名按输入保存，其中可能有误输的密码，所以告警不显示它。

## 限额 {#budget}

每台机器可一次存入 2000 条事件，之后每两秒增加一条。触发告警的事件另有 200 条限额，每二十秒增加一条。启动时上报的端口单独有 1024 条限额，每分钟增加一条。超出的事件只计数：列表中的 `dropped` 按机器和 `why` 给出数量（`why` 是事件类型，或 `invalid`，或表示早于保留期的 `old`），指标是 `beacon_security_events_dropped_total`。无论是否存入，每条事件都参与检测。

## 告警 {#alerts}

每条告警都带 `machine` 标签。同一台机器上同一种告警只有一条，后续事件并入其中。阈值是固定的。用 `own_alerts_off` 关闭某一种告警。

| 告警 | 级别 | 触发 | 不计入 | 例外 | 结束 |
| --- | --- | --- | --- | --- | --- |
| `UnexpectedLogin`（异常登录） | `critical` | sshd 接受了一次登录，来源不是 [Beacon 自己的地址](#own-logins)。另外，`LoginBruteForce` 统计到某个地址失败 10 次后，1 小时内来自该地址的登录成功也会触发 | `su`、`sudo` 和控制台登录，它们没有来源 | `security.trusted_sources`。失败后登录成功的情况没有例外 | 最后一次这类登录的 1 小时后 |
| `LoginBruteForce`（暴力破解） | `info` | 按机器的时钟，同一个地址 5 分钟内登录失败 10 次 | 没有来源的失败。Beacon 自己的地址和可信来源不告警，但失败次数照常统计 | `security.trusted_sources` | 最后一次达到这个次数的 30 分钟后 |
| `SuspiciousProcess`（进程异常行为） | `critical` | 进程从 `/tmp`、`/var/tmp` 或 `/dev/shm` 启动；可执行文件已被删除；或者是 Shell（`sh`、`bash`、`dash`、`ash`、`zsh`、`ksh`、`csh`、`tcsh`、`fish`），父进程为 `nginx`、`apache2`、`httpd`、`lighttpd`、`caddy`、`php-fpm`、`php-cgi`、`tomcat`、`uwsgi`、`mysqld`、`mariadbd`、`postgres`、`mongod`、`redis-server` 或 `memcached` | `runc` 启动容器时从内存运行的进程。Java 和 Node 下的 Shell | `security.ignore_processes` | 最后一个这类进程的 1 小时后 |
| `ListeningPortOpened`（监听端口变化） | `warning` | 一个端口开始监听，而机器装上采集器的头 24 小时里它没有监听过。采集器启动时上报的端口如果不在已知端口之列，也会触发：它是在采集器停止期间开启的 | 只在本机回环地址上监听的端口。没有见到开启就关闭的端口 | `security.allowed_ports` | 最后一个这类端口的 1 小时后 |
| `WatchedFileChanged`（文件完整性监控） | `warning`；`authorized_keys`、`/etc/passwd`、`/etc/shadow`、`/etc/sudoers` 和 `/etc/sudoers.d` 为 `critical` | 受监控的文件被创建、修改或删除 | | 从采集配置里去掉这个路径 | 最后一次变更的 1 小时后 |

告警显示的内容全部成为设置里的例外时，告警也会结束。所有者可以用**结束告警**，或者用 `raise_alert` 加 `resolved` 和机器名结束它。下一条事件会触发新的告警。

`LoginBruteForce` 按地址分别统计，IPv6 地址按 /64 计算。对不存在的账号尝试密码时，sshd 会上报两次失败，所以同一地址、同一用户在同一秒内的两次失败只计一次。对互联网开放的 sshd 会不断被尝试，因此这种告警的级别是 `info`，新的地址并入这台机器的同一条告警。

值得关注的是失败之后的登录成功，所以即使来自可信来源或 Beacon 自己的地址，它也会触发 `UnexpectedLogin`，告警里写明此前失败的次数。只有由 Beacon 自己的 CA 签发的证书（`cert_ca`）可以排除这次登录。请向账号的使用者核实，然后结束告警。

## 局限 {#limits}

安全事件记录的是采集器能从机器上读到的内容，不能代替主机入侵检测产品。

| 局限 | 说明 |
| --- | --- |
| 没有内核模块 | 采集器读取 journal、`/proc`、proc connector 和 inotify，看不到系统调用、网络流量和内存 |
| 存活很短的进程 | 进程信息在进程启动后从 `/proc` 读取。立即退出的进程只能上报当时还能读到的部分，也可能完全没有上报 |
| 无法使用 proc connector 时 | 进程启动每个采集周期读取一次。在一个周期内启动并结束的进程会漏掉，替换了运行中进程的程序也会漏掉。[采集器会说明](metrics.md#security-collection)当前的采集方式 |
| 已被攻破的机器 | 在机器上取得 root 的人可以停掉采集器、改动它读取的内容，或在 `/proc` 里隐藏进程。安全事件无法阻止 rootkit |
| 不做处置 | Beacon 只通知和记录。在机器上采取措施，由收到告警的成员或 Agent 决定 |

## Beacon 自己的登录 {#own-logins}

`UnexpectedLogin` 不计入 Beacon 通过堡垒机发起的登录。Beacon 按机器上报的来源地址识别它们。

| 机器 | 看到的 Beacon 地址 | Beacon 认作自己的地址 | 不符时填写 |
| --- | --- | --- | --- |
| 可直接连接 | Beacon 所在主机的出口地址 | `ssh.source_addresses`。未填写时，取 `ssh.public_address` 解析出的地址；不在容器里运行时，还包括 Beacon 连接这台机器所用的本地地址 | `ssh.source_addresses` |
| 在 NAT 后面，主动连接 Beacon | `127.0.0.1` 或 `::1` | 这台机器上所有来自回环地址的登录 | |
| 在网关后面 | 网关 | Beacon 连接网关所用的地址 | `security.trusted_sources`：网关在内网的地址 |

Beacon 无法判断时，这台机器会触发一条告警。告警内容写明用户、来源地址和需要修改的设置，地址填入后告警结束。

## 设置 {#settings}

`security.*` 在 `security` 部分，由所有者修改。`own_alerts_off` 在 `alerting` 部分，`storage.*` 在 `storage` 部分。每次修改都会生成设置的新版本，并记入操作日志。

| 设置 | 取值 | 示例 |
| --- | --- | --- |
| `security.trusted_sources` | 地址和 CIDR 网段，最多 200 项 | `["198.51.100.0/24", "2001:db8::/32"]` |
| `security.ignore_processes` | 最多 200 项。名称匹配进程名；对 Shell 还匹配父进程名。带斜杠时是可执行文件路径的模式，以斜杠结尾表示目录 | `["cc1", "/tmp/go-build*/b001/exe/*", "/var/tmp/portage/"]` |
| `security.allowed_ports` | 按机器填写，`*` 表示所有机器。`tcp/8080`、`udp/53`、`tcp/8000-8100`，或表示两种协议的 `8080` | `{"*": ["tcp/9100"], "web-1": ["udp/53"]}` |
| `ssh.source_addresses` | CIDR 网段：机器看到的 Beacon 地址 | `["203.0.113.7/32"]` |
| `storage.security_event_retention` | `24h`–`8760h`，默认 `720h` | `"2160h"` |
| `own_alerts_off` | 告警名称 | `["LoginBruteForce"]` |

```bash
curl -X PATCH https://beacon.example.com/api/v1/settings/security \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
  -d '{"settings": {"security": {"trusted_sources": ["198.51.100.0/24"]}}}'
```
