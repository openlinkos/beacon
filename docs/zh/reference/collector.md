---
sourceHash: sha256-c307b613
description: "Beacon 安装到机器上的采集器：运行条件、安装内容、运行账号、采集配置和实测开销。"
pageClass: rf-page
---

# 采集器

采集器是运行在机器上的 beacon-probe，向 Beacon 上报机器的[指标](metrics.md#collector)和[安全事件](security-events.md)。Beacon 通过堡垒机的 SSH 安装它，并下发采集内容。装有采集器的机器，[内置告警规则](alert-rules.md#builtin)和 `MachineDown`（机器失联）随即可用。

接口在 REST API 的[采集器](api.md#collectors)下。

## 运行条件 {#requirements}

| 项目 | 要求 |
| --- | --- |
| 系统 | 带 systemd 的 Linux，x86_64 或 aarch64 |
| 账号 | 机器在 Beacon 里的账号是 root，或可以免密码执行 `sudo` |
| 机器上的工具 | `sha256sum`、`useradd`、`install`、`mktemp` |
| 网络 | 机器能访问 `gateway.public_url`；该项为空时访问 `public_url` |
| Beacon 里的权限 | `machines:write` 和 `machines:ssh`，并有这台机器的授权规则 |

::: warning
首次安装前先设置 `gateway.public_url` 或 `public_url`。两者都为空时，安装返回 `collector.no_address`。
:::

## 安装 {#install}

`POST /machines/{name}/collector` 为一台机器安装采集器，`POST /machines/collectors` 加 `action: install` 一次最多安装 100 台。每次调用是一个[作业](api.md#jobs)，立即返回 `202`，各台机器的结果用 `GET /jobs/{id}` 查看。

| 步骤 | Beacon 的操作 |
| --- | --- |
| 1 | 检查系统、架构、systemd 和 root 权限。不满足条件的机器不做任何改动 |
| 2 | 通过 SFTP 把程序传到 `/tmp` 下只有该账号能访问的目录 |
| 3 | 复制到只有 root 能写的 `/opt/beacon-probe`，在那里校验 SHA-256 |
| 4 | 创建账号 `beacon-probe`，并以该账号试运行一次 |
| 5 | 在机器上用采集器的令牌访问 Beacon 的地址 |
| 6 | 放置文件，启用并启动 `beacon-probe.service` |
| 7 | 等待 5 秒，确认服务保持运行 |

任何一步失败，机器恢复到安装前的状态。原先没有采集器的机器，不会留下服务、文件或账号。

安装的程序是与 Beacon 同一版本的 beacon-probe。机器与 Beacon 架构相同时，程序取自 Beacon 的镜像；架构不同时，Beacon 通过 HTTPS 下载发行包，并按发行包的 `SHA256SUMS` 校验。

再次安装会把采集器升级到 Beacon 的版本。机器上的令牌仍然有效时继续使用。

| 机器的结果 | 含义 |
| --- | --- |
| `collector.no_root` | 账号不是 root，也不能免密码执行 `sudo` |
| `collector.unsupported` | 不是 x86_64 或 aarch64 的 Linux，或没有 systemd |
| `collector.probe_location` | 这台机器已经是拨测节点 |
| `collector.busy` | 采集器正在安装或卸载 |
| `collector.binary` | Beacon 无法取得或校验程序 |
| `collector.failed` | 机器上有步骤失败，具体见作业的输出 |

### 机器上的内容 {#files}

| 路径 | 内容 |
| --- | --- |
| `/opt/beacon-probe/bin/beacon-probe` | 程序，属主为 root |
| `/etc/beacon-probe/token` | 采集器的令牌，权限 `0600`，属主为 `beacon-probe` |
| `/etc/beacon-probe/agent.env` | Beacon 的地址，写作 `GATEWAY=` |
| `/var/lib/beacon-probe` | 尚未发出的数据队列和 textfile 目录 |
| `/etc/systemd/system/beacon-probe.service` | systemd 单元 |
| 账号 `beacon-probe` | 系统账号，没有主目录，不能登录 |
| `127.0.0.1:17009/metrics` | 采集器自身的状态：最近一次上报、失败次数和队列 |

令牌是主机令牌，主体是机器的名称。它只能以这台机器的身份上报指标和安全事件，并读取自己的采集配置。令牌不会出现在命令行、输出或任何记录里。生成新令牌时，旧令牌随即吊销。

### 卸载 {#remove}

`DELETE /machines/{name}/collector` 停止服务，删除单元、文件和账号，然后吊销令牌，这台机器的 `MachineDown` 随之结束。加上 `forget=true` 时，Beacon 只吊销令牌并删除自己的记录，不改动机器。

### 手动安装 {#manual}

堡垒机连接不到的机器，用 `deploy/probe/install.sh` 安装，令牌来自 `beacon enroll host NAME`。两种方式的文件布局相同，可以互相升级。

```bash
docker compose exec beacon beacon enroll host web-1 > web-1.token
sudo sh install.sh -machine -gateway https://beacon.example.com -token-file web-1.token
```

`MachineDown` 只针对由 Beacon 安装的采集器。

## 账号和能力 {#capabilities}

采集器以账号 `beacon-probe` 运行，不使用 root。单元授予它三项能力，都只用于读取。

| 能力 | 用途 |
| --- | --- |
| `CAP_DAC_READ_SEARCH` | 读取只有 root 可读的内容：采集登录所需的 journal 或认证日志；计算哈希所需的 `/etc/shadow`、`/etc/sudoers`、root 的 `authorized_keys` 和 crontab；其他账号的进程打开的文件 |
| `CAP_SYS_PTRACE` | 从 `/proc` 读取其他账号的进程运行的程序和持有的套接字，用于进程启动事件和监听端口对应的进程。不附加、不跟踪任何进程 |
| `CAP_NET_ADMIN` | 监听内核的 proc connector，进程启动时即可得知。没有这项能力时，每个采集周期读取一次 `/proc` |

去掉某项能力后，采集器继续采集其余内容，并在 `beacon_probe_security_collecting` 和日志里说明哪些不再采集。

| 单元里的设置 | 效果 |
| --- | --- |
| `NoNewPrivileges=yes` | 采集器不能获得更多权限 |
| `ProtectSystem=strict` | 除状态目录外，文件系统对它只读 |
| `ProtectHome=read-only` | 主目录只读 |
| `RestrictAddressFamilies` | 只允许 IPv4、IPv6、Unix 套接字和 netlink |
| `OOMScoreAdjust=500` | 内存不足时，采集器先于机器上的业务进程被结束 |
| `Environment=GOGC=50` | 用少量 CPU 换取更小的堆。单元不设内存上限 |

## 状态 {#state}

`GET /machines` 和 `GET /machines/{name}` 里的 `collector` 取自采集器自己的上报，不查询 VictoriaMetrics。

| 字段 | 含义 |
| --- | --- |
| `state` | `none`、`installing`、`reporting` 或 `silent` |
| `version`、`last_seen`、`installed` | 采集器的版本、最近一次上报的时间和安装时间 |
| `cpu`、`memory`、`disk` | CPU 使用率、内存使用率和根文件系统使用率，单位为百分比 |
| `load1` | 1 分钟负载 |
| `interval_seconds` | 生效的采集频率 |
| `pending`、`job` | 正在进行的安装或卸载，以及对应的作业 |

采集器连续三个采集周期、且至少 60 秒没有上报，状态变为 `silent`。由 Beacon 安装的采集器此时触发 [`MachineDown`](metrics.md#alert-rules)：级别 `warning`，立即通知，机器恢复上报后结束。

## 采集配置 {#collection}

| 字段 | 默认值 | 取值 | 作用 |
| --- | --- | --- | --- |
| `interval_seconds` | `15` | `5`–`300` | 采集频率，单位为秒 |
| `plugins` | 除 `systemd` 外全部开启 | [采集插件](metrics.md#collector)名到 `true` 或 `false` | 运行哪些采集插件。没有写出的插件保持默认 |
| `processes` | `[]` | 最多 50 个 | 按名称跟踪的进程，每个对应一组 `namedprocess_namegroup_*` |
| `processes.name` | | 1–64 个字母、数字、点、短横线和下划线 | 这一组的 `groupname` |
| `processes.comm` | | 最长 64 字节 | 内核记录的程序名，完整匹配 |
| `processes.cmdline` | | 最长 256 字节 | 命令行的一部分。与 `comm` 同时填写时，两者都要匹配 |
| `security.logins` | `true` | | 成功和失败的登录 |
| `security.processes` | `true` | | 进程启动 |
| `security.ports` | `true` | | 监听端口的开启和关闭 |
| `security.files` | 九个路径 | 最多 64 个绝对路径 | 受监控的文件和目录。文件内容不会上报 |

默认监控的路径是 `/root/.ssh/authorized_keys`、`/etc/passwd`、`/etc/shadow`、`/etc/sudoers`、`/etc/sudoers.d`、`/etc/crontab`、`/etc/cron.d`、`/var/spool/cron` 和 `/etc/systemd/system`。

### 三个层级 {#levels}

范围最小的配置生效。每一层的配置都是完整的一份。

| 层级 | 接口 | 适用范围 |
| --- | --- | --- |
| 机器 | `/machines/{name}/collection` | 这台机器 |
| 机器组 | `/machine-groups/{id}/collection` | 组内和下级组的机器。有多层机器组时，取最近的一层 |
| 全部机器 | `/collection` | 没有以上两种配置的机器 |

对机器或机器组 `GET`，`override` 是它自己的配置，`in_force` 是实际生效的配置及其来源。`PUT` 设置，`DELETE` 删除。读取需要 `status:read` 或 `machines:ssh`，修改需要 `machines:write` 和全部机器的访问权限。

修改后一分钟内，采集器取得新配置。每一层的修改记录在 `…/collection/history` 下，把之前的配置重新设置一次即可恢复。

## 实测开销 {#cost}

以下是一次实测的结果，不是采集器的限额。测量环境是一台 x86_64 的 Linux 机器，采集频率 5 秒，开启全部采集插件和全部安全事件。

| 项目 | 结果 |
| --- | --- |
| 常驻内存，平均 | 12.8 MB |
| 常驻内存，峰值 | 13.3 MB |
| CPU | 单核的 1.2 % |
| 每次上报的序列数 | 308 |
| 每次上报的大小 | 约 3 KB |

数值随机器而变：磁盘、网卡和跟踪的进程越多，序列越多。在装有 Docker 的 Linux 机器上运行仓库里的 `sh scripts/collector-measure.sh`，可以重新测量。
