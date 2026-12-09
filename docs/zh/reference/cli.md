---
sourceHash: sha256-a4656521
---

# 命令行

Beacon 三个二进制的每个命令和参数：

- `beacon` 是服务本身，以及运行和治理它的命令。
- `beacon-probe` 是跑在每个检测点上的探针 Agent。
- `beacon-oncall` 是参考执行器，Beacon 唤醒 Agent 时由它运行 Agent。

三个都认 `version`（版本、提交和构建）和 `help`（完整用法）。

## beacon

`serve` 运行服务。其余命令都通过数据目录里的管理套接字，与运行中的服务通信。数据目录默认是 `/var/lib/beacon`，设了 `BEACON_DATA_DIR` 时用它。因此要在容器里执行：

```bash
docker exec beacon beacon token list
```

| 命令 | 作用 |
| --- | --- |
| `serve` | 运行服务：控制台、API 与 MCP、路由器与桥、网关和 SSH 通道。接受 `-data-dir`（默认 `/var/lib/beacon`）、`-listen`（`:17001`）、`-gateway-listen`（`:17006` 或 `off`）、`-ssh-listen`（`:17002` 或 `off`）、`-storage`（`sqlite` 或 `postgres`）、`-postgres-dsn-file`、`-ha`、`-ha-name` 和 `-ha-id`。所有运行参数均保存在数据库中（见[系统设置](config.md)） |
| `config` | 数据库里的监控配置与规则令牌：[import、export、history、revert、rules-token](#beacon-config) |
| `setup` | 打印建立第一个成员（所有者）的一次性链接，30 分钟内有效 |
| `user` | 成员：[list、invite、disable、enable、role、reset](#beacon-setup-user-agent) |
| `agent` | 某个成员名下的 Agent：[add、list、machines、remove](#beacon-setup-user-agent) |
| `token` | 凭据：[create、list、revoke、ssh-key、machines、claim](#beacon-token) |
| `machine` | 机器：[add、set、login、who、group、connector、list、remove、ca](#beacon-machine-ssh) |
| `access` | 访问规则：[list、add、remove、enable、disable、reach](#beacon-machine-ssh) |
| `ssh` | SSH 通道：[pause、resume、status、terminate](#beacon-machine-ssh) |
| `kube` | 由 Beacon 保管凭据的 Kubernetes 集群：[add、list、remove、check、config](#beacon-kube) |
| `database` | 由 Beacon 保管登录凭据的数据库：[add、set、login、list、remove](#beacon-database) |
| `enroll` | 机器的网关令牌：[probe、host 或 heartbeat](#beacon-enroll-silence-drill) |
| `silence` | 静默：[create、list、expire](#beacon-enroll-silence-drill) |
| `vault` | 主机上的密码库集合：[import、export、purge](#beacon-vault) |
| `drill` | 演练一次故障：[fail、off、status](#beacon-enroll-silence-drill) |
| `audit` | 审计日志的链：[verify](#beacon-audit-storage) |
| `storage` | 数据库的健康检查：[check](#beacon-audit-storage)；搬去 PostgreSQL：[migrate](#beacon-audit-storage) |
| `healthcheck` | 服务应答则退出码为 0；镜像的健康检查。取 `-url`（默认 `http://127.0.0.1:17001/livez`，健康的备机也是 200；`/healthz` 是负载均衡用的，备机上是 503） |
| `version` | 版本、提交和构建 |
| `help` | 完整用法，含角色、预设和 scope |

### beacon config

目录和监控放在数据库里（[检测一个服务](../guide/monitoring.md)）。这些命令把它们作为一个带版本的变更修改。`import` 读 `DIR/catalog` 和 `DIR/monitors`，也就是 `export` 写出的布局；也读有监控之前的布局（`DIR/targets` 和 `DIR/targets/modules.yml`），并转换成监控。

| 子命令 | 参数 | 作用 |
| --- | --- | --- |
| `import` DIR | `-dry-run`、`-note` | 把 DIR 下的文件作为一次变更设为目录和监控。`-dry-run` 只说会改什么，不改动；`-note` 写明原因，随变更保存并显示在告警群 |
| `export` DIR | | 把配置按同样布局写到该目录，并删除配置里已不存在的文件 |
| `history` | `-limit` | 变更列表：版本、时间、谁、途径、动作、备注。`-limit`（默认 20）定条数 |
| `revert` VERSION | `-note` | 回到 `history` 里的某个版本 |
| `rules-token` | `-rotate` | 在标准输出打印规则引擎的 bearer 令牌，或用 `-rotate` 生成并保存新令牌 |

### beacon setup, user, agent

成员自己的账号和他们的 Agent（[邀请你的团队](../guide/people.md)）。一次性链接和令牌明文只在标准输出打印一次。其余内容都走标准错误输出。

`setup` 打印建立第一个成员（所有者）的一次性链接。链接只可用一次，30 分钟内有效。

**`beacon user`** —— 成员：

| 子命令 | 参数 | 作用 |
| --- | --- | --- |
| `list` | | 成员、角色、能到的机器和 Agent，以及尚未使用的邀请 |
| `invite` | `-role`、`-note` | 一个加入某个角色的一次性链接。`-role` 取 `viewer`、`oncall`、`operator`、`owner` 之一；`-note` 写明给谁 |
| `disable` NAME、`enable` NAME | | 停用或恢复某人的登录 |
| `role` NAME ROLE | | 改角色；其会话和 Agent 随即跟上 |
| `reset` NAME | | 选择新密码的一次性链接；届时其在控制台的登录和其 Agent 的 OAuth 登录都会结束，其 Agent 的令牌除非吊销仍然有效 |
| `two-factor-reset` NAME | | 为丢失了身份验证器和恢复码的人关闭两步验证；其控制台会话随之结束，所有者要求两步验证时，他下次登录会重新设置 |

**`beacon agent`** —— 成员名下的 Agent：

| 子命令 | 参数 | 作用 |
| --- | --- | --- |
| `add` NAME | `-owner`、`-preset`、`-scopes`、`-machines`、`-expires`、`-ssh-key` | 建一个成员的 Agent 和它的第一枚令牌，并打印使用它的命令片段。`-owner` 指名所有者；`-preset` 取 `readonly`、`oncall` 或 `operator`，即所有者角色所允许的最强预设；`-scopes` 用自定义 scope 代替预设；`-machines` 它能到达的机器，写成机器列表（见下），缺省为一台也没有；`-expires`（默认 `365d`）；`-ssh-key` 加一把通道用的公钥，可直接给钥匙或 `@FILE` |
| `list` | | 每个 Agent：所有者、预设、可做什么、机器访问、令牌、OAuth 登录、密钥 |
| `machines` NAME LIST | | 设置 Agent 能到达的机器，写成机器列表（见下） |
| `remove` NAME | | 删除一个 Agent，连同它的令牌、OAuth 登录和密钥 |

**机器列表**是 `all`、`none`，或逗号分隔的机器名。`all` 是全部机器，包括核心机器和以后接入的。每个名字可以带 `@END`，表示对它的访问何时到期：一段时长（`72h`、`30d`）、一个日期（`2026-12-31`）、RFC 3339 时间，或 `never`。已经点名的机器保留原来的期限，除非另给一个（[机器访问](permissions.md#machine-access)）。

### beacon token

按名字给 scope 的凭据，给机器和专家用。Agent 的令牌来自 [beacon agent](#beacon-setup-user-agent) 或控制台。新令牌的明文只在标准输出打印一次。

| 子命令 | 参数 | 作用 |
| --- | --- | --- |
| `create` NAME | `-scopes`、`-expires`、`-ssh-key`、`-machines` | 建一枚令牌。`-scopes`（默认 `status:read`），逗号分隔；`-expires`（默认 `365d`）；`-ssh-key` 一把通道用的公钥，可直接给钥匙或 `@FILE`；`-machines` 它能到达的机器，写成[机器列表](#beacon-setup-user-agent)，缺省为一台也没有 |
| `list` | | 每枚令牌：scope、机器访问、到期、寿命、续期时间、谁建的 |
| `revoke` NAME | | 立即删除一枚令牌 |
| `ssh-key` NAME `add` KEY | | 给令牌加一把公钥（`@FILE` 从文件读） |
| `ssh-key` NAME `remove` FINGERPRINT | | 删除令牌的一把密钥 |
| `machines` NAME LIST | | 令牌经通道能到达的机器，写成[机器列表](#beacon-setup-user-agent)：`all` 为全部机器，含以后接入的，或点名机器，每台都可以带期限 |
| `claim` NAME | `-owner`、`-agent`、`-preset` | 把一枚旧式令牌归为某个成员的 Agent。`-owner` 指名所有者；`-agent` 指名 Agent（默认用令牌自己的名字）；`-preset` 取 `readonly`、`oncall`、`operator` 或 `custom`（保留原 scope），不能取要求令牌没有的 scope 的预设 |

### beacon machine, ssh

机器、机器分组、访问规则，以及 SSH 通道（[给 Agent 一台机器](../guide/machines.md)），以主机上的 `beacon` 身份执行：它什么都能做，包括核心机器。`add` 会打印机器一侧需要做的配置。

**`beacon machine`**：

| 子命令 | 参数 | 作用 |
| --- | --- | --- |
| `add` NAME HOST[:PORT] | `-protocol`、`-gateway`、`-user`、`-accounts`、`-labels`、`-groups`、`-databases`、`-platform`、`-critical`、`-note`、`-replace`、`-key`、`-host-key` | 固定机器的 host key 并按地址到达它。`-gateway` 指定另一台机器，Beacon 像 `ssh -J` 一样经它到达这台机器，用于 Beacon 到不了的网络中的机器：这时 HOST[:PORT] 是它在网关网络中的地址（[经网关的机器](../guide/machines.md#machines-behind-a-gateway)）。`-user` 是机器上的默认账号（默认 `beacon`）；`-accounts` 是更多账号，`name` 或 `name:note`，逗号分隔（它打印的配置只为这些账号信任 Beacon 的证书）；`-labels` 是 `key=value` 标签；`-groups` 是它所在的机器分组；`-databases` 是它后面属于数据库的端口，`port=postgres` 或 `port=mysql`，逗号分隔，转发到这些端口时会记录 SQL 语句（不填时 5432 和 3306 按各自的数据库读取；[连数据库](../guide/machines.md#databases)）；`-platform` 为 `linux` 或 `other`；`-critical` 标记为核心机器：只有 owner 能修改它，或修改这个标记；`-note` 写明它是什么；`-replace` 重新固定已添加机器的 host key。`-protocol telnet` 添加一台 Telnet 设备，它有 shell 和命令，没有文件：默认端口 23，通过地址或 `-gateway` 访问，没有 host key，也不需要设置；协议和地址一样，只有用 `-replace` 才会改变，重新添加会删除 Beacon 保存的登录信息（[Telnet 设备](../guide/machines.md#telnet-devices)） |
| `add` NAME connector | 同上 | NAT 后的机器，用 `ssh -R` 向外连到 Beacon；`-key` 是它外连用的公钥，`-host-key` 它的 host key（缺省在首次连接时学习） |
| `import` FILE | `-commit` | 逐行检查一个 CSV 机器文件（`name`、`address`、`accounts`、`groups`、`labels`、`note`）；加 `-commit` 时添加没有问题的行，并打印它们还剩什么要做（[从文件导入机器](../guide/machines.md#import-machines)） |
| `set` NAME | `-accounts`、`-labels`、`-groups`、`-databases`、`-platform`、`-note`、`-critical`、`-gateway` | 修改机器的设置：给出的每个参数替换对应设置（`-labels -`、`-groups -` 和 `-databases -` 清空；`-critical true` 或 `false`；`-gateway MACHINE` 修改它的线路，`-gateway -` 让 Beacon 自己连接它的地址） |
| `login` NAME | `-account`、`-username`、`-password-file`、`-login-prompt`、`-password-prompt`、`-shell-prompt`、`-clear` | 保存 Beacon 登录 Telnet 设备时某个账号（`-account`；不填则是默认账号）所用的登录信息：`-username` 是设备用户名，`-password-file FILE` 是密码，从文件读取，或用 `-` 从标准输入读取，从不写在命令行里；提示符是正则表达式（`""` 表示默认值）。没给的参数保持已保存的内容。`-clear` 删除它。Beacon 之后不再显示它（[Telnet 设备](../guide/machines.md#telnet-devices)） |
| `who` NAME | | 谁能到达这台机器：每个人、Agent 和令牌，以哪些账号、经由哪些规则 |
| `group` | `-parent` | 机器树：`group list`、`group add NAME [-parent ID]`、`group remove ID`、`group put ID MACHINE…` 和 `group take ID MACHINE…` |
| `connector` NAME | `-key` | 设置或更换连接器机器外连用的密钥 |
| `list` | | 每台机器：地址（经网关的机器带 `via GATEWAY`，Telnet 设备带 `(telnet)`）、账号、分组、host key、连接器是否在线 |
| `remove` NAME | | 删除一台机器 |
| `ca` | | 机器信任的 CA 公钥（`TrustedUserCAKeys`） |

**`beacon access`** —— 谁能以哪些账号使用哪些机器，以及哪些 Kubernetes 集群和数据库（[访问规则](permissions.md#access-rules)）：

| 子命令 | 参数 | 作用 |
| --- | --- | --- |
| `list` | | 所有访问规则：主体、机器、账号、集群、数据库及其账号、状态 |
| `add` | `-name`、`-subjects`、`-machines`、`-clusters`、`-databases`、`-database-accounts`、`-accounts`、`-from`、`-until`、`-actions` | 一条规则，让它的主体以 Beacon 提供的各种用法使用它选中的机器、集群和数据库。`-subjects` 为 `everyone`、`user:NAME`、`group:NAME`、`agent:NAME`、`token:NAME`，逗号分隔；`-machines` 为 `all`、机器名、`group:ID`、`label:KEY=VALUE`，核心机器与其他机器一样；`-clusters` 用同样的方式选中 Kubernetes 集群，规则里的主体用 kubectl 使用它们（[Kubernetes 集群](../guide/kubernetes.md#access)）；`-databases` 用同样的方式选中由 Beacon 保管登录凭据的数据库，`-database-accounts` 是允许的数据库账号（不填为全部；[数据库](../guide/databases.md#access)）；`-accounts` 允许的机器账号（不填为全部）；`-from` 和 `-until` 为 RFC 3339 时间。`-actions` 照收但不起作用，以兼容旧脚本 |
| `remove` ID、`enable` ID、`disable` ID | | 删除规则，或启用、停用 |
| `reach` SUBJECT | | 一个主体（`user:NAME`、`agent:NAME`、`token:NAME`）现在能到达什么，逐台机器列出 |

**`beacon ssh`** —— 掣动机器访问的刹车：

| 子命令 | 作用 |
| --- | --- |
| `pause` | 立即停止 Agent 对所有机器的访问；访问规则和结束会话之外的刹车 |
| `resume` | 恢复访问 |
| `status` | 通道是否开启、自何时暂停、它的 host key |
| `terminate` SESSION `-reason` TEXT | 立即结束一个进行中的会话；会话记录、审计日志和聊天会写明原因 |

### beacon kube {#beacon-kube}

由 Beacon 保管凭据的 Kubernetes 集群（[Kubernetes 集群](../guide/kubernetes.md)），以主机上的 `beacon` 身份操作：它可以在本机自身地址上添加集群，也能修改核心集群。写成 `@FILE` 的值从文件读取。

| 子命令 | 参数 | 做什么 |
| --- | --- | --- |
| `add` NAME | `-server`、`-ca`、`-insecure`、`-tls-server-name`、`-token`、`-client-cert`、`-client-key`、`-kubeconfig`、`-context`、`-impersonate`、`-labels`、`-groups`、`-critical`、`-note`、`-replace` | 添加集群：它的 API 服务器（`-server`，https），它所链到的 CA 证书（`-ca`，PEM；不填则用系统根证书），或用 `-insecure` 不校验证书，校验时使用的名称（`-tls-server-name`），以及 Beacon 保管的凭据：`-token`，或者 `-client-cert` 和 `-client-key`。也可以只给 `-kubeconfig FILE`，取其中 `-context` 的集群和用户（不填则用它的当前上下文；通过插件取凭据的用户会被拒绝）。`-impersonate` 让 Beacon 以操作者的身份访问集群；`-labels` 为 `key=value` 对，`-groups` 为机器分组 ID，供规则选中它；`-critical` 标记为核心集群：只有 owner 能修改它，或修改这个标记；`-replace` 替换同名集群 |
| `list` | | 所有集群：服务器、凭据类型、是否模拟身份、是否核心、经 Beacon 访问的地址 |
| `remove` NAME | | 移除集群及其凭据；其上打开的连接随之关闭 |
| `check` NAME | | 向集群询问它的版本，以及它是否接受 Beacon 保管的凭据 |
| `config` NAME | `-namespace`、`-token-file`、`-run`、`-ca` | 打印一个经 Beacon 访问集群的 kubeconfig：服务器地址是 Beacon 的公开地址加 `/k8s/NAME`，用户里是 Beacon 令牌的占位符，或者用 `-token-file` 指定 kubectl 从哪个文件读取令牌；`-run` 用 `ALERT/DELIVERY` 在服务器地址里写明 Agent 的运行；`-ca` 是 Beacon 自己的 CA 证书，在它的证书不是公共证书时使用 |

### beacon database {#beacon-database}

由 Beacon 保管登录凭据的 PostgreSQL、MySQL、SQL Server、MongoDB 和 Redis 数据库（[数据库](../guide/databases.md)），以主机上的 `beacon` 身份操作：它可以在本机自身地址上添加数据库（就像只有主机上的 `beacon machine add` 能在那里添加机器），也能修改核心数据库、保管账号的登录凭据。写成 `@FILE` 的值从文件读取。

| 子命令 | 参数 | 做什么 |
| --- | --- | --- |
| `add` NAME | `-engine`、`-address`、`-accounts`、`-via`、`-tls`、`-ca`、`-tls-server-name`、`-default-database`、`-auth-source`、`-labels`、`-groups`、`-critical`、`-note`、`-replace` | 添加数据库：`-engine` 为 `postgres`、`mysql`（MariaDB 也用它）、`sqlserver`、`mongodb` 或 `redis`，`-address` 为 `HOST` 或 `HOST:PORT`（默认 5432、3306、1433、27017 或 6379），`-accounts` 是它的账号，`name` 或 `name:note`，逗号分隔，即客户端和访问规则使用的名字。`-via` 指定 Beacon 经哪台机器到达它（不填则从 Beacon 自己的主机）；`-tls` 为 `off`（默认）、`require` 或 `verify`，`-ca` 是它的证书所链到的 PEM 证书（不填则用系统根证书），`-tls-server-name` 是校验时使用的名称；`-default-database` 是客户端没有指定时登录的数据库（Redis 为一个数字）；`-auth-source` 是 MongoDB 定义它的用户的那个数据库（不填则为 `admin`）；`-labels` 为 `key=value` 对，`-groups` 为机器分组 ID，供规则选中它；`-critical` 标记为核心数据库；`-replace` 以同名重新添加，不带原有的登录凭据。它会打印保管登录凭据和授予访问的命令 |
| `set` NAME | `-address`、`-via`、`-tls`、`-ca`、`-tls-server-name`、`-default-database`、`-auth-source`、`-accounts`、`-labels`、`-groups`、`-critical`、`-note` | 修改参数给出的内容，其余不变；`-` 清除一个值（`-via -`：从 Beacon 自己的主机）。新的地址、路径或 TLS 会忘掉为它保管的全部登录凭据，`-accounts` 里不再列出的账号也会失去自己的登录凭据 |
| `login` NAME | `-account`、`-user`、`-password-file`、`-clear` | 保管 Beacon 登录某个账号时使用的登录凭据（`-account`；数据库只有一个账号时可以不写）：`-user` 是服务器上的用户名，`-password-file FILE` 是它的密码，从文件读取，或用 `-` 从标准输入读取，从不来自命令行参数。不写的参数保留已保管的值。`-clear` 忘掉它。Beacon 之后再也不会显示它 |
| `list` | | 所有数据库：引擎、地址、经过的机器、TLS、它的账号以及每个账号是否保管了登录凭据、分组、备注 |
| `remove` NAME | | 移除数据库以及为它保管的登录凭据；其上打开的连接随之关闭，它的会话仍留在记录里 |

### beacon enroll, silence, drill

**`beacon enroll`** —— 机器的网关令牌，单独且只打印一次到标准输出，部署脚本可以直接传给机器：

| 子命令 | 参数 | 作用 |
| --- | --- | --- |
| `probe` NAME | `-rotate` | 检测点的令牌，带推送结果和拉取检测任务的 scope |
| `host` NAME | `-rotate` | 主机的令牌，推送它自己的指标 |
| `heartbeat` NAME | `-rotate` | 任务的令牌，推送心跳 |
| `rules` NAME | `-rotate` | 带 `alerts:send` 的规则发送方令牌 |

`-rotate` 替换已注册机器的令牌。新令牌、旧令牌的作废和审计条目一起写入：审计日志写不进去时什么都不变，旧令牌继续有效。

**`beacon silence`**：

| 子命令 | 参数 | 作用 |
| --- | --- | --- |
| `create` | `-matchers`、`-alert`、`-duration`、`-comment` | 不再通知带指定标签的告警：`-matchers` 写成 `alertname=X,service=Y`，或 `-alert` 给告警组的 id。`-duration`（至多 24h）和 `-comment` 必填 |
| `list` | | 生效和待生效的静默，先结束的在前 |
| `expire` ID | | 立即结束一条静默，它盖住的告警恢复通知 |

### beacon vault {#beacon-vault}

**`beacon vault`** —— 运维者不用控制台、在主机上对[密码库](../guide/vault.md)要做的事。它只操作集合，以命令行用户的身份记录，从不触及个人密码库：

| 子命令 | 参数 | 作用 |
| --- | --- | --- |
| `import` FILE | `-collection`、`-format`、`-password-file` | 把文件导入指定名称（或 id）的集合：`-format` 为 `bitwarden_json`、`bitwarden_csv`、`1password_csv`、`1password_1pux`、`1password_1pif`、`chrome_csv`、`firefox_csv`、`keepass_xml`、`keepassxc_csv`、`lastpass_csv`、`apple_csv`、`dashlane_csv`、`protonpass_csv`、`protonpass_json`、`nordpass_csv`、`keeper_csv`、`enpass_json`、`roboform_csv`、`zohovault_csv`、`keepass1_xml`、`safeincloud_xml`、`stickypassword_xml`、`passworddepot_xml`、`pwsafe_xml`、`passbolt_csv`、`msecure_csv`、`avira_csv`、`truekey_csv`、`myki_csv`、`buttercup_csv`、`padlock_csv`、`codebook_csv`、`logmeonce_csv`、`delinea_csv`、`netwrix_csv`、`psono_json`、`passwordboss_json`、`passman_json` 或 `kaspersky_txt`（`bitwarden_json`、`1password_1pux`、`protonpass_json` 和 `dashlane_csv` 可以直接用 zip 文件；Bitwarden 的 zip 带上附件，每个 1Password 保险库进入嵌套在指定集合下的一个集合）；`-password-file` 存放受密码保护的 Bitwarden 导出文件的密码。读不了的记录会列出并跳过 |
| `export` | `-collection`、`-password-file`、`-out` | 把集合以 Bitwarden 受密码保护的 JSON 写到 `-out`，用 `-password-file` 中的密码加密 |
| `purge` | | 立即删除每小时清理本会删除的内容：在回收站里满 30 天的条目、结束满 30 天的授权，以及超过删除日期的 Send |

### beacon audit、storage {#beacon-audit-storage}

**`beacon audit`** 与 **`beacon storage`** 直接读数据库，不需要服务，也不加锁，服务运行时也能用。均接受 `-data-dir`、`-storage` 和 `-postgres-dsn-file`：

| 子命令 | 参数 | 作用 |
| --- | --- | --- |
| `audit verify` | `-from-seq` | 校验审计日志的哈希链——从覆盖 `-from-seq` 的检查点起，或校验现存的全部——链在哪里断就报哪里（退出码 1），否则报告校验了多少条 |
| `storage check` | | 数据库的健康：所用后端自己的检查（SQLite 的一致性检查，或 PostgreSQL 上读全部表）、每个桶各存了多少、审计链的校验 |
| `storage migrate` | `-to`、`-postgres-dsn-file` | 把 SQLite 数据库搬进 `-postgres-dsn-file` 指定的 PostgreSQL，一个事务搬完，提交前核对数量。一条创世记录记下导入。SQLite 文件保留，直到 `beacon serve` 以 `-storage postgres` 启动。回滚就是把 `-storage` 留在 `sqlite`（搬完后写进 PostgreSQL 的数据不在 SQLite 文件里）。目前 `-to postgres` 是唯一目的地。先停服务，步骤见[跑在 PostgreSQL 上](../self-hosting/postgres.md) |

**`beacon drill`** —— 演练一次故障（[演练一次故障](../guide/drills.md)）：

| 子命令 | 作用 |
| --- | --- |
| `fail` 15m | 让 `/drill/healthz` 在这段时间内应答 503，看告警是否如实触发 |
| `off` | 结束演练 |
| `status` | 是否在演练、到何时 |

## beacon-probe

探针 Agent（[检测点位置](../self-hosting/probes.md)）。模块在 `password_file` 和其他 `*_file` 字段里指名的文件只从 `-secrets-dir`（默认 `/etc/beacon-probe/secrets`）按文件名读取。模块写了路径会被拒绝。`docker` 模块问检测点自己主机上的 Docker Engine 时，问的是 `-docker-host`（默认 `unix:///var/run/docker.sock`；在 TCP 上监听且不带 TLS 的，比如套接字代理，写 `tcp://host:port`）；中心最多给出一台 Docker 主机，即在 TCP 上监听的 Engine，从不给套接字（[Docker 容器](../guide/monitoring.md#docker)）。`browser` 模块只在 `-browser` 指定的 Chromium 里加载页面（默认取 `BEACON_PROBE_BROWSER`，留空表示没有）：用 `--remote-debugging-port` 启动的写 `http://host:port`，或者写它的 DevTools WebSocket 的 `ws://` 或 `wss://` 地址，例如浏览器服务提供的；没有浏览器时以 `browser` 失败（[真实浏览器里的页面](../guide/monitoring.md#browser)）。`tailscale` 模块通过检测点所在主机上的 Tailscale 发 ping：`-tailscale-socket` 指定的 `tailscaled` 本地 API（默认取 `BEACON_PROBE_TAILSCALE_SOCKET`；留空时用 `/var/run/tailscale/tailscaled.sock`、`/run/tailscale/tailscaled.sock` 或 `/var/run/tailscaled.socket`），没有时用 `tailscale` 命令；两者都没有时以 `tailscale` 失败（[Tailscale ping](../guide/monitoring.md#tailscale)）。

| 子命令 | 参数 | 作用 |
| --- | --- | --- |
| `agent` | `-gateway`、`-token-file`、`-state`、`-interval`、`-textfile`、`-proc`、`-listen`、`-secrets-dir`、`-docker-host`、`-browser`、`-tailscale-socket` | 推送模式：从网关（`-gateway`）拉取目标和模块，每 `-interval`（默认 `1m`）检测一轮并推送结果。网关够不着时，结果在 `-state`（默认 `/var/lib/beacon-probe`）里的磁盘队列中排队。`-token-file`（默认 `/etc/beacon-probe/token`）存 `beacon enroll probe` 发的令牌。`-textfile`（默认 `/var/lib/beacon-probe/textfile`）读 `*.prom` 文件，即心跳。`-proc`（默认 `/proc`）采集主机自身指标。`-listen`（默认 `127.0.0.1:17009`，留空关闭）上提供 `/healthz` 和 `/metrics` 供手工查看 |
| `serve` | `-listen`、`-modules`、`-textfile`、`-proc`、`-secrets-dir`、`-docker-host`、`-browser`、`-tailscale-socket` | 拉取模式，像 Blackbox Exporter：给抓取方应答 `/probe` 和 `/metrics`。`-modules`（默认 `/etc/beacon-probe/modules.yml`）在 SIGHUP 时重载 |
| `check` | `-modules` | 校验模块文件，按中心导入时的同样规则 |
| `run` MODULE TARGET | `-modules`、`-secrets-dir`、`-docker-host`、`-browser`、`-tailscale-socket`、`-screenshot` | 检测一次并打印结果；`-screenshot FILE` 把 `browser` 模块的浏览器所见写成 JPEG，无论检测通过与否 |
| `version` | | 版本、提交和构建 |

## beacon-oncall

跑在 Agent 机器上的参考执行器（[被 webhook 唤醒的 Agent](../integrations/webhooks.md)）。它接下 Beacon 签名的 webhook，立刻应答。然后通过 `/bin/sh -c` 启动 `-run` 指名的程序，把负载放在标准输入、告警放进 `BEACON_*` 环境变量。执行器不做任何决定，由程序自己决定。

| 参数 | 默认值 | 作用 |
| --- | --- | --- |
| `-listen` | `:17007` | 接收 Beacon webhook 的地址 |
| `-secret-file` | 必填 | 存 hook 签名密钥的文件，内容与 Beacon 设置里这个 hook 的 `agent_secrets.<name>.secret` 相同 |
| `-run` | 必填 | 处理 firing 事件的程序 |
| `-run-resolved` | 无 | 处理 resolved 事件的程序；不设则只确认、不运行 |
| `-report-url` | 无 | 接收程序执行回报的固定 HTTPS 基地址。两个回报参数需同时设置 |
| `-report-token-file` | 无 | 保存该钩子指定的独立 `alerts:report` 凭据的文件 |
| `-concurrency` | `2` | 同时运行的程序数；其余排队。至多 32 |
| `-timeout` | `30m` | 超时后杀死程序的整个进程组 |
| `-log-dir` | `/var/lib/beacon-oncall/logs` | 每次运行的输出，文件名 `<time>-<delivery>.log` |
| `-keep` | `720h` | 超过此时长的日志被清除；`0` 全部保留 |

### 检查首次演练 {#check-a-first-drill}

在[首次演练](../self-hosting/install.md#prepare-a-first-wake-on-the-centre)前运行 `beacon-oncall check`，读取中心的当前凭据和 SSH 登记状态。以接收钩子的 Linux 用户执行。以下参数均为必填。

| 参数 | 需要的值 |
| --- | --- |
| `-url` | 中心的公开基地址 |
| `-owner`、`-agent` | 预期的 Beacon 账号和 Agent 名称 |
| `-machine` | 本次演练选定的一台已登记机器 |
| `-agent-token-file` | Agent 已有的凭据文件 |
| `-reporter` | 钩子配置中 `token:` 后面的令牌名 |
| `-report-token-file` | 接收程序独立的 `alerts:report` 令牌文件 |
| `-hook` | 可选，派发前检查中心上已加载的钩子名称 |
| `-chat` | 可选，指定 `-hook` 时核对预期的严重告警群聊渠道 |

凭据或机器检查未通过时，命令退出码为 1。接着用签名演练验收钩子投递和实际执行。

`beacon-oncall version` 打印版本、提交和构建。Claude Code 与 Codex 的包装脚本和运行它的 unit 在仓库的 `contrib/oncall` 里。
