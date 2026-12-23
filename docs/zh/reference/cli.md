---
sourceHash: sha256-dcdc6ca7
---

# 命令行

Beacon 有三个程序：

- `beacon`：服务本身，以及管理它的命令。
- `beacon-probe`：运行在每个拨测节点上的拨测程序。
- `beacon-oncall`：运行在 Agent 所在机器上的接收程序，收到 Beacon 的通知后启动 Agent。

三个程序都支持 `version`（版本、提交和构建）和 `help`（完整用法）。

## beacon

`serve` 运行服务。其余命令通过数据目录里的管理套接字与运行中的服务通信，所以要在容器里执行。数据目录默认是 `/var/lib/beacon`，设置了 `BEACON_DATA_DIR` 时以它为准：

```bash
docker exec beacon beacon token list
```

| 命令 | 作用 |
| --- | --- |
| `serve` | 运行服务：控制台、API、MCP、告警路由、告警通知、网关和 SSH 服务。参数：`-data-dir`（默认 `/var/lib/beacon`）、`-listen`（`:17001`）、`-gateway-listen`（`:17006` 或 `off`）、`-ssh-listen`（`:17002` 或 `off`）、`-storage`（`sqlite` 或 `postgres`）、`-postgres-dsn-file`、`-ha`、`-ha-name` 和 `-ha-id`。其他设置保存在数据库中（见[系统设置](config.md)） |
| `config` | 数据库里的监控配置和规则引擎的令牌：[import、export、history、revert、rules-token](#beacon-config) |
| `setup` | 打印一次性链接，用来创建第一个成员（所有者），30 分钟内有效 |
| `user` | 成员：[list、invite、disable、enable、role、reset、two-factor-reset](#beacon-setup-user-agent) |
| `agent` | 成员的 Agent：[add、list、machines、remove](#beacon-setup-user-agent) |
| `token` | 令牌：[create、list、revoke、ssh-key、machines、claim](#beacon-token) |
| `machine` | 机器：[add、import、set、login、who、group、connector、list、remove、ca](#beacon-machine-ssh) |
| `access` | 授权规则：[list、add、remove、enable、disable、reach](#beacon-machine-ssh) |
| `ssh` | SSH 服务：[pause、resume、status、terminate](#beacon-machine-ssh) |
| `kube` | 由 Beacon 保管凭据的 Kubernetes 集群：[add、list、remove、check、config](#beacon-kube) |
| `database` | 由 Beacon 保管登录信息的数据库：[add、set、login、list、remove](#beacon-database) |
| `enroll` | 机器或规则引擎的网关令牌：[probe、host、heartbeat、rules](#beacon-enroll-silence-drill) |
| `silence` | 静默：[create、list、expire](#beacon-enroll-silence-drill) |
| `vault` | 在主机上管理密码库的集合：[import、export、purge](#beacon-vault) |
| `drill` | 演练一次故障：[fail、off、status](#beacon-enroll-silence-drill) |
| `audit` | 校验操作日志的哈希链：[verify](#beacon-audit-storage) |
| `storage` | 检查数据库：[check](#beacon-audit-storage)；迁移到 PostgreSQL：[migrate](#beacon-audit-storage) |
| `healthcheck` | 服务正常时退出码为 0，用作镜像的健康检查。`-url` 默认 `http://127.0.0.1:17001/livez`，健康的备机也返回 200；`/healthz` 供负载均衡使用，备机返回 503 |
| `version` | 版本、提交和构建 |
| `help` | 完整用法，含角色和作用域 |

### beacon config

目录和监控项保存在数据库里（[监控服务](../guide/monitoring.md)），每次修改保存为一个版本。`import` 读取 `DIR/catalog` 和 `DIR/monitors`，与 `export` 写出的布局相同；也能读取旧布局（`DIR/targets` 和 `DIR/targets/modules.yml`），并转换成监控项。

| 子命令 | 参数 | 作用 |
| --- | --- | --- |
| `import` DIR | `-dry-run`、`-note` | 用 DIR 下的文件替换目录和监控项。`-dry-run` 只显示会改什么，不做修改；`-note` 写明原因，随版本保存并显示在告警群 |
| `export` DIR | | 把配置按同样的布局写到 DIR，并删除其中配置里已不存在的文件 |
| `history` | `-limit` | 列出版本：版本号、时间、操作者、途径、动作、备注。`-limit` 指定条数（默认 20） |
| `revert` VERSION | `-note` | 恢复到 `history` 里的某个版本 |
| `rules-token` | `-rotate` | 在标准输出打印规则引擎的 bearer 令牌；加 `-rotate` 时生成并保存新令牌 |

### beacon setup, user, agent

管理成员和他们的 Agent（[邀请成员](../guide/people.md)）。一次性链接和令牌明文只打印一次，写到标准输出，其余内容写到标准错误输出。

**`beacon user`** 管理成员：

| 子命令 | 参数 | 作用 |
| --- | --- | --- |
| `list` | | 列出成员、角色、能访问的机器和 Agent，以及尚未使用的邀请 |
| `invite` | `-role`、`-note` | 生成一次性邀请链接。`-role` 取 `viewer`、`oncall`、`operator`、`owner` 之一；`-note` 写明给谁 |
| `disable` NAME、`enable` NAME | | 停用或恢复成员的登录 |
| `role` NAME ROLE | | 修改角色，对成员的会话和 Agent 立即生效 |
| `reset` NAME | | 生成重设密码的一次性链接。重设后，该成员在控制台的登录和其 Agent 的 OAuth 登录都会结束；其 Agent 的令牌仍然有效，需要时单独吊销 |
| `two-factor-reset` NAME | | 成员丢失身份验证器和恢复码时，关闭其两步验证，并结束其控制台会话。所有者要求两步验证时，成员下次登录要重新设置 |

**`beacon agent`** 管理成员的 Agent：

| 子命令 | 参数 | 作用 |
| --- | --- | --- |
| `add` NAME | `-owner`、`-preset`、`-scopes`、`-machines`、`-expires`、`-ssh-key` | 创建 Agent 和它的第一个令牌，并打印使用令牌的命令片段。`-owner` 指定所有者；`-preset` 指定角色：`readonly`、`oncall` 或 `operator`，默认是所有者的角色允许的最高一种；`-scopes` 直接指定作用域，代替角色；`-machines` 指定能访问的机器，写成机器列表（见下），不写表示没有；`-expires` 默认 `365d`；`-ssh-key` 添加一个登录堡垒机用的公钥，直接写公钥或 `@FILE` |
| `list` | | 列出每个 Agent：所有者、角色、权限、机器访问、令牌、OAuth 登录、SSH 密钥 |
| `machines` NAME LIST | | 设置 Agent 能访问的机器，写成机器列表（见下） |
| `remove` NAME | | 删除 Agent，以及它的令牌、OAuth 登录和 SSH 密钥 |

**机器列表**写成 `all`、`none`，或逗号分隔的机器名。`all` 是全部机器，包括核心机器和以后添加的。每个名字可以带 `@END`，表示访问何时到期：时长（`72h`、`30d`）、日期（`2026-12-31`）、RFC 3339 时间，或 `never`。已经列出的机器保留原来的期限，除非另外指定（[机器访问](permissions.md#machine-access)）。

### beacon token

直接指定作用域的令牌，供机器和脚本使用。Agent 的令牌用 [beacon agent](#beacon-setup-user-agent) 或控制台创建。新令牌的明文只打印一次，写到标准输出。

| 子命令 | 参数 | 作用 |
| --- | --- | --- |
| `create` NAME | `-scopes`、`-expires`、`-ssh-key`、`-machines` | 创建令牌。`-scopes` 是逗号分隔的作用域（默认 `status:read`）；`-expires` 默认 `365d`；`-ssh-key` 是登录堡垒机用的公钥，直接写公钥或 `@FILE`；`-machines` 是能访问的机器，写成[机器列表](#beacon-setup-user-agent)，不写表示没有 |
| `list` | | 列出每个令牌：作用域、机器访问、到期时间、有效期长度、续期时间、创建者 |
| `revoke` NAME | | 立即删除令牌 |
| `ssh-key` NAME `add` KEY | | 给令牌添加公钥（`@FILE` 从文件读取） |
| `ssh-key` NAME `remove` FINGERPRINT | | 删除令牌的一个公钥 |
| `machines` NAME LIST | | 设置令牌能访问的机器，写成[机器列表](#beacon-setup-user-agent)：`all` 或机器名，每台可以带期限 |
| `claim` NAME | `-owner`、`-agent`、`-preset` | 把旧式令牌转为某个成员的 Agent。`-owner` 指定所有者；`-agent` 指定 Agent 的名字（默认用令牌的名字）；`-preset` 取 `readonly`、`oncall`、`operator` 或 `custom`（保留原作用域），所选角色不能要求令牌没有的作用域 |

### beacon machine, ssh

机器、机器分组、授权规则和堡垒机的命令（[管理机器](../guide/machines.md)），以主机上的 `beacon` 身份执行，可以操作核心机器。`add` 会打印机器一侧需要做的配置。

**`beacon machine`**：

| 子命令 | 参数 | 作用 |
| --- | --- | --- |
| `add` NAME HOST[:PORT] | `-protocol`、`-gateway`、`-user`、`-accounts`、`-labels`、`-groups`、`-databases`、`-platform`、`-critical`、`-note`、`-replace`、`-key`、`-host-key` | 添加机器并固定它的主机密钥。`-gateway` 指定网关机器，Beacon 像 `ssh -J` 一样经它连接，用于 Beacon 不能直接连接的网络；这时 HOST[:PORT] 是机器在网关网络中的地址（[经网关的机器](../guide/machines.md#machines-behind-a-gateway)）。`-user` 是默认账号（默认 `beacon`）；`-accounts` 是更多账号，写成 `name` 或 `name:note`，逗号分隔（打印的配置只为这些账号信任 Beacon 的证书）；`-labels` 是 `key=value` 标签；`-groups` 是机器分组；`-databases` 是机器后面的数据库端口，写成 `port=postgres` 或 `port=mysql`，逗号分隔，转发到这些端口时记录 SQL 语句（不填时按 5432 和 3306 识别；[连数据库](../guide/machines.md#databases)）；`-platform` 为 `linux` 或 `other`；`-critical` 标为核心机器，只有所有者能修改它或这个标记；`-note` 是备注；`-replace` 为已添加的机器重新固定主机密钥。`-protocol telnet` 添加 Telnet 设备，只有 shell 和命令，没有文件：默认端口 23，没有主机密钥，也不需要配置；协议和地址只能用 `-replace` 修改，重新添加会删除 Beacon 保存的登录信息（[Telnet 设备](../guide/machines.md#telnet-devices)） |
| `add` NAME connector | 同上 | 添加 NAT 后的机器，它用 `ssh -R` 主动连接 Beacon。`-key` 是它连接时用的公钥，`-host-key` 是它的主机密钥（不填时在首次连接时记录） |
| `import` FILE | `-commit` | 逐行检查 CSV 机器文件（`name`、`address`、`accounts`、`groups`、`labels`、`note`）。加 `-commit` 时添加没有问题的行，并打印这些机器上还要做的配置（[从文件导入机器](../guide/machines.md#import-machines)） |
| `set` NAME | `-accounts`、`-labels`、`-groups`、`-databases`、`-platform`、`-note`、`-critical`、`-gateway` | 修改机器的设置，只改给出的参数（`-labels -`、`-groups -` 和 `-databases -` 清空；`-critical true` 或 `false`；`-gateway MACHINE` 更换网关，`-gateway -` 改为直接连接） |
| `login` NAME | `-account`、`-username`、`-password-file`、`-login-prompt`、`-password-prompt`、`-shell-prompt`、`-clear` | 保存 Telnet 设备某个账号的登录信息（`-account`；不填则是默认账号）。`-username` 是设备用户名；`-password-file FILE` 从文件读取密码，`-` 表示从标准输入读取，不能写在命令行里；提示符是正则表达式（`""` 表示默认值）。没有给出的参数保持不变。`-clear` 删除登录信息；重新登记设备、更换它的网关，或者网关以另一个主机密钥重新登记时，登录信息也会被清除。保存后不会再显示（[Telnet 设备](../guide/machines.md#telnet-devices)） |
| `who` NAME | | 列出能访问这台机器的成员、Agent 和令牌，以及各自能用的账号和依据的规则 |
| `group` | `-parent` | 管理机器分组：`group list`、`group add NAME [-parent ID]`、`group remove ID`、`group put ID MACHINE…` 和 `group take ID MACHINE…` |
| `connector` NAME | `-key` | 设置或更换 NAT 后的机器连接 Beacon 用的密钥 |
| `list` | | 列出每台机器：地址（经网关的机器带 `via GATEWAY`，Telnet 设备带 `(telnet)`）、账号、分组、主机密钥、NAT 后的机器是否在线 |
| `remove` NAME | | 删除一台机器 |
| `ca` | | 机器信任的 CA 公钥（`TrustedUserCAKeys`） |

**`beacon access`** 管理[授权规则](permissions.md#access-rules)：谁能以哪些账号使用哪些机器、Kubernetes 集群和数据库。

| 子命令 | 参数 | 作用 |
| --- | --- | --- |
| `list` | | 列出所有授权规则：主体、机器、账号、集群、数据库及其账号、状态 |
| `add` | `-name`、`-subjects`、`-machines`、`-clusters`、`-databases`、`-database-accounts`、`-accounts`、`-from`、`-until`、`-actions` | 添加规则。`-subjects` 是 `everyone`、`user:NAME`、`group:NAME`、`agent:NAME`、`token:NAME`，逗号分隔；`-machines` 是 `all`、机器名、`group:ID`、`label:KEY=VALUE`；`-clusters` 用同样的写法选择 Kubernetes 集群（[Kubernetes 集群](../guide/kubernetes.md#access)）；`-databases` 用同样的写法选择由 Beacon 保管登录信息的数据库，`-database-accounts` 是允许的数据库账号（不填为全部；[数据库](../guide/databases.md#access)）；`-accounts` 是允许的机器账号（不填为全部）；`-from` 和 `-until` 是 RFC 3339 时间。`-actions` 不起作用，只为兼容旧脚本保留 |
| `remove` ID、`enable` ID、`disable` ID | | 删除、启用或停用规则 |
| `reach` SUBJECT | | 逐台列出一个主体（`user:NAME`、`agent:NAME`、`token:NAME`）现在能访问的机器 |

**`beacon ssh`** 暂停访问，或结束会话（[暂停访问](../guide/stop.md)）：

| 子命令 | 作用 |
| --- | --- |
| `pause` | 立即停止人和 Agent 对机器、Kubernetes 集群和数据库的访问 |
| `resume` | 恢复访问 |
| `status` | SSH 服务是否开启、从何时起暂停、SSH 服务的主机密钥 |
| `terminate` SESSION `-reason` TEXT | 立即结束一个进行中的会话，原因写入会话记录和操作日志，并同步到告警群 |

### beacon kube {#beacon-kube}

由 Beacon 保管凭据的 Kubernetes 集群（[Kubernetes 集群](../guide/kubernetes.md)），以主机上的 `beacon` 身份操作，可以添加位于本机地址上的集群，也能修改核心集群。写成 `@FILE` 的值从文件读取。

| 子命令 | 参数 | 做什么 |
| --- | --- | --- |
| `add` NAME | `-server`、`-ca`、`-insecure`、`-tls-server-name`、`-token`、`-client-cert`、`-client-key`、`-kubeconfig`、`-context`、`-impersonate`、`-labels`、`-groups`、`-critical`、`-note`、`-replace` | 添加集群。`-server` 是 API 服务器的 https 地址；`-ca` 是签发其证书的 CA（PEM；不填则用系统根证书），`-insecure` 表示不校验证书，`-tls-server-name` 是校验证书时使用的名称。Beacon 保管的凭据用 `-token`，或者 `-client-cert` 和 `-client-key`。也可以只给 `-kubeconfig FILE`，取其中 `-context` 的集群和用户（不填则用当前上下文；通过插件取凭据的用户会被拒绝）。`-impersonate` 让 Beacon 以操作者的身份访问集群；`-labels` 是 `key=value` 标签，`-groups` 是机器分组 ID，供授权规则选择；`-critical` 标为核心集群，只有所有者能修改它或这个标记；`-replace` 替换同名集群 |
| `list` | | 列出所有集群：API 服务器、凭据类型、是否模拟身份、是否核心、经 Beacon 访问的地址 |
| `remove` NAME | | 移除集群及其凭据，并关闭已打开的连接 |
| `check` NAME | | 查询集群的版本，并检查它是否接受 Beacon 保管的凭据 |
| `config` NAME | `-namespace`、`-token-file`、`-run`、`-ca` | 打印经 Beacon 访问集群的 kubeconfig，服务器地址是 Beacon 的公开地址加 `/k8s/NAME`。令牌处是占位符，`-token-file` 可以指定 kubectl 从哪个文件读取令牌；`-run` 用 `ALERT/DELIVERY` 在服务器地址里写明 Agent 的运行；`-ca` 是 Beacon 自己的 CA 证书，在它的证书不是公共证书时使用 |

### beacon database {#beacon-database}

由 Beacon 保管登录信息的 PostgreSQL、MySQL、SQL Server、MongoDB 和 Redis 数据库（[数据库](../guide/databases.md)），以主机上的 `beacon` 身份操作，可以添加位于本机地址上的数据库（与 `beacon machine add` 相同），也能修改核心数据库、保管登录信息。写成 `@FILE` 的值从文件读取。

| 子命令 | 参数 | 做什么 |
| --- | --- | --- |
| `add` NAME | `-engine`、`-address`、`-accounts`、`-via`、`-tls`、`-ca`、`-tls-server-name`、`-default-database`、`-auth-source`、`-labels`、`-groups`、`-critical`、`-note`、`-replace` | 添加数据库，并打印保管登录信息和授予访问的命令。`-engine` 是 `postgres`、`mysql`（MariaDB 也用它）、`sqlserver`、`mongodb` 或 `redis`；`-address` 是 `HOST` 或 `HOST:PORT`（默认端口 5432、3306、1433、27017 或 6379）；`-accounts` 是数据库账号，写成 `name` 或 `name:note`，逗号分隔，客户端和授权规则使用这些名字。`-via` 指定经哪台机器连接（不填则从 Beacon 的主机连接）；`-tls` 是 `off`（默认）、`require` 或 `verify`，`-ca` 是签发其证书的 CA（PEM；不填则用系统根证书），`-tls-server-name` 是校验证书时使用的名称；`-default-database` 是客户端没有指定时登录的数据库（Redis 为数字）；`-auth-source` 是 MongoDB 定义用户的数据库（不填则为 `admin`）；`-labels` 是 `key=value` 标签，`-groups` 是机器分组 ID，供授权规则选择；`-critical` 标为核心数据库；`-replace` 以同名重新添加，不保留原有的登录信息 |
| `set` NAME | `-address`、`-via`、`-tls`、`-ca`、`-tls-server-name`、`-default-database`、`-auth-source`、`-accounts`、`-labels`、`-groups`、`-critical`、`-note` | 修改数据库，只改给出的参数；`-` 清除一个值（`-via -` 表示从 Beacon 的主机连接）。更换地址、经过的机器或 TLS 会删除为它保管的全部登录信息，从 `-accounts` 里去掉的账号也会失去登录信息 |
| `login` NAME | `-account`、`-user`、`-password-file`、`-clear` | 保管某个账号的登录信息（`-account`；数据库只有一个账号时可以不写）。`-user` 是服务器上的用户名；`-password-file FILE` 从文件读取密码，`-` 表示从标准输入读取，不能写在命令行里。没有给出的参数保持不变。`-clear` 删除登录信息；连接数据库所经过的机器以另一个主机密钥重新登记时，登录信息也会被清除。保存后不会再显示 |
| `list` | | 列出所有数据库：引擎、地址、经过的机器、TLS、账号和是否保管了登录信息、分组、备注 |
| `remove` NAME | | 移除数据库及其登录信息，并关闭已打开的连接。会话记录保留 |

### beacon enroll, silence, drill

**`beacon enroll`** 生成机器的网关令牌，只打印一次，标准输出里只有令牌，部署脚本可以直接读取：

| 子命令 | 参数 | 作用 |
| --- | --- | --- |
| `probe` NAME | `-rotate` | 拨测节点的令牌，用于推送结果和拉取检测任务 |
| `host` NAME | `-rotate` | 主机的令牌，用于推送它自己的指标 |
| `heartbeat` NAME | `-rotate` | 定时任务的令牌，用于推送心跳 |
| `rules` NAME | `-rotate` | 规则引擎的令牌，用于发送告警，带 `alerts:send` |

`-rotate` 替换已登记机器的令牌。操作日志写入失败时不做任何修改，旧令牌继续有效。

**`beacon silence`**：

| 子命令 | 参数 | 作用 |
| --- | --- | --- |
| `create` | `-matchers`、`-alert`、`-duration`、`-comment` | 静默带指定标签的告警。`-matchers` 写成 `alertname=X,service=Y`，或用 `-alert` 给出告警组的 id。`-duration`（最多 24h）和 `-comment` 必填 |
| `list` | | 列出生效和待生效的静默，先结束的在前 |
| `expire` ID | | 立即结束一条静默，它覆盖的告警恢复通知 |

**`beacon drill`** 模拟一次故障（[故障演练](../guide/drills.md)）：

| 子命令 | 作用 |
| --- | --- |
| `fail` 15m | 让 `/drill/healthz` 在这段时间内返回 503，触发告警 |
| `off` | 结束演练 |
| `status` | 是否正在演练、到何时结束 |

### beacon vault {#beacon-vault}

**`beacon vault`** 在主机上管理[密码库](../guide/vault.md)的集合，操作记在命令行用户名下，不能访问个人密码库：

| 子命令 | 参数 | 作用 |
| --- | --- | --- |
| `import` FILE | `-collection`、`-format`、`-password-file` | 把文件导入指定名称（或 id）的集合。`-format` 为 `bitwarden_json`、`bitwarden_csv`、`1password_csv`、`1password_1pux`、`1password_1pif`、`chrome_csv`、`firefox_csv`、`keepass_xml`、`keepassxc_csv`、`lastpass_csv`、`apple_csv`、`dashlane_csv`、`protonpass_csv`、`protonpass_json`、`nordpass_csv`、`keeper_csv`、`enpass_json`、`roboform_csv`、`zohovault_csv`、`keepass1_xml`、`safeincloud_xml`、`stickypassword_xml`、`passworddepot_xml`、`pwsafe_xml`、`passbolt_csv`、`msecure_csv`、`avira_csv`、`truekey_csv`、`myki_csv`、`buttercup_csv`、`padlock_csv`、`codebook_csv`、`logmeonce_csv`、`delinea_csv`、`netwrix_csv`、`psono_json`、`passwordboss_json`、`passman_json` 或 `kaspersky_txt`。`bitwarden_json`、`1password_1pux`、`protonpass_json` 和 `dashlane_csv` 可以直接用 zip 文件；Bitwarden 的 zip 会带上附件，1Password 的每个密码库导入为指定集合下的一个集合。`-password-file` 是受密码保护的 Bitwarden 导出文件的密码所在文件。不能读取的记录会列出并跳过 |
| `export` | `-collection`、`-password-file`、`-out` | 把集合导出为 Bitwarden 受密码保护的 JSON，写到 `-out`，用 `-password-file` 中的密码加密 |
| `purge` | | 立即执行每小时一次的清理：在回收站里满 30 天的条目、结束满 30 天的授权，以及超过删除日期的 Send |

### beacon audit, storage {#beacon-audit-storage}

**`beacon audit`** 和 **`beacon storage`** 直接读取数据库，服务是否运行都能用。都接受 `-data-dir`、`-storage` 和 `-postgres-dsn-file`：

| 子命令 | 参数 | 作用 |
| --- | --- | --- |
| `audit verify` | `-from-seq` | 校验操作日志的哈希链，默认校验全部，`-from-seq` 指定从哪个序号的检查点开始。通过时报告校验了多少条；不通过时报告断开的位置，退出码为 1 |
| `storage check` | | 检查数据库：后端自己的检查（SQLite 的一致性检查，或在 PostgreSQL 上读取全部表）、每个桶的数据量、操作日志哈希链的校验 |
| `storage migrate` | `-to`、`-postgres-dsn-file` | 把 SQLite 数据库迁移到 `-postgres-dsn-file` 指定的 PostgreSQL，在一个事务内完成，提交前核对数量。`-to postgres` 是目前唯一的目标。先停止服务，步骤见[跑在 PostgreSQL 上](../self-hosting/postgres.md)。SQLite 文件会保留；把 `-storage` 留在 `sqlite` 就能回滚，但迁移后写进 PostgreSQL 的数据不在 SQLite 文件里。迁移完成后，用 `-storage postgres` 启动 `beacon serve` |

## beacon-probe

拨测程序（[拨测节点](../self-hosting/probes.md)）。

- **密钥文件**：模块的 `password_file` 和其他 `*_file` 字段只写文件名，从 `-secrets-dir`（默认 `/etc/beacon-probe/secrets`）读取。写了路径的模块会被拒绝。
- **`docker` 模块**：`-docker-host` 指定拨测节点主机上的 Docker Engine（默认取 `BEACON_PROBE_DOCKER_HOST`，没有设置时是 `unix:///var/run/docker.sock`；通过 TCP 监听且不带 TLS 的，例如套接字代理，写 `tcp://host:port`）。中心只能指定通过 TCP 监听的 Docker 主机，不能指定套接字（[Docker 容器](monitors.md#docker)）。
- **`browser` 模块**：`-browser` 指定加载页面的 Chromium（默认取 `BEACON_PROBE_BROWSER`，留空表示没有）。用 `--remote-debugging-port` 启动的写 `http://host:port`，浏览器服务写 DevTools WebSocket 的 `ws://` 或 `wss://` 地址。没有浏览器时，检测失败，原因为 `browser`（[真实浏览器里的页面](monitors.md#browser)）。
- **`tailscale` 模块**：`-tailscale-socket` 指定 `tailscaled` 的本地 API（默认取 `BEACON_PROBE_TAILSCALE_SOCKET`；留空时用 `/var/run/tailscale/tailscaled.sock`、`/run/tailscale/tailscaled.sock` 或 `/var/run/tailscaled.socket`），没有时用 `tailscale` 命令。两者都没有时，检测失败，原因为 `tailscale`（[Tailscale ping](monitors.md#tailscale)）。

| 子命令 | 参数 | 作用 |
| --- | --- | --- |
| `agent` | `-gateway`、`-token-file`、`-state`、`-interval`、`-textfile`、`-proc`、`-listen`、`-secrets-dir`、`-docker-host`、`-browser`、`-tailscale-socket` | 推送模式：从网关（`-gateway`）拉取目标和模块，每隔 `-interval`（默认 `1m`）检测一轮并推送结果。连不上网关时，结果保存在 `-state`（默认 `/var/lib/beacon-probe`）的磁盘队列里。`-token-file`（默认 `/etc/beacon-probe/token`）是 `beacon enroll probe` 生成的令牌。`-textfile`（默认 `/var/lib/beacon-probe/textfile`）是心跳 `*.prom` 文件的目录。`-proc`（默认 `/proc`）用于采集主机指标。`-listen`（默认 `127.0.0.1:17009`，留空关闭）提供 `/healthz` 和 `/metrics` 供手工查看 |
| `serve` | `-listen`、`-modules`、`-textfile`、`-proc`、`-secrets-dir`、`-docker-host`、`-browser`、`-tailscale-socket` | 拉取模式，与 Blackbox Exporter 相同，提供 `/probe` 和 `/metrics` 供抓取。`-modules`（默认 `/etc/beacon-probe/modules.yml`）在收到 SIGHUP 时重新加载 |
| `check` | `-modules` | 校验模块文件，规则与中心导入时相同 |
| `run` MODULE TARGET | `-modules`、`-secrets-dir`、`-docker-host`、`-browser`、`-tailscale-socket`、`-screenshot` | 检测一次并打印结果；`-screenshot FILE` 把 `browser` 模块的页面截图保存为 JPEG，检测成功或失败都会保存 |
| `version` | | 版本、提交和构建 |

## beacon-oncall

运行在 Agent 所在机器上的接收程序（[通过 Webhook 通知 Agent](../integrations/webhooks.md)）。它收到 Beacon 签名的 Webhook 后立即返回，再通过 `/bin/sh -c` 启动 `-run` 指定的程序，把载荷写到标准输入，把告警放进 `BEACON_*` 环境变量。

| 参数 | 默认值 | 作用 |
| --- | --- | --- |
| `-listen` | `:17007` | 接收 Beacon Webhook 的地址 |
| `-secret-file` | 必填 | 保存签名密钥的文件，内容与自愈规则的 `agent_secrets.<name>.secret` 相同 |
| `-run` | 必填 | 收到 firing 事件时运行的程序 |
| `-run-resolved` | 无 | 收到 resolved 事件时运行的程序；不设则只确认收到，不运行程序 |
| `-report-url` | 无 | 上报程序执行情况的 HTTPS 基地址。与 `-report-token-file` 一起设置 |
| `-report-token-file` | 无 | 保存上报用的独立 `alerts:report` 令牌的文件，令牌要与自愈规则里指定的一致 |
| `-concurrency` | `2` | 同时运行的程序数，超出的排队。最多 32 |
| `-timeout` | `30m` | 程序最长运行时间，超时后结束它的整个进程组 |
| `-log-dir` | `/var/lib/beacon-oncall/logs` | 每次运行的输出，文件名是 `<time>-<delivery>.log` |
| `-keep` | `720h` | 日志保留多久；`0` 表示全部保留 |

### 检查首次演练 {#check-a-first-drill}

[首次演练](../self-hosting/install.md#prepare-a-first-wake-on-the-centre)前，用接收 Webhook 的 Linux 用户运行 `beacon-oncall check`，核对中心上的凭据和 SSH 登记。除注明可选的以外，下面的参数都必填。

| 参数 | 需要的值 |
| --- | --- |
| `-url` | 中心的公开基地址 |
| `-owner`、`-agent` | Beacon 账号和 Agent 的名称 |
| `-machine` | 演练使用的一台已登记机器 |
| `-agent-token-file` | Agent 的令牌文件 |
| `-reporter` | 自愈规则的 `reporter` 里 `token:` 后面的令牌名 |
| `-report-token-file` | 接收程序的独立 `alerts:report` 令牌文件 |
| `-hook` | 可选。演练前要检查的自愈规则的名称 |
| `-chat` | 可选，与 `-hook` 一起使用。预期的严重告警群聊渠道 |

凭据或机器检查未通过时，命令的退出码为 1。

`beacon-oncall version` 打印版本、提交和构建。Claude Code 与 Codex 的包装脚本和 systemd unit 在仓库的 `contrib/oncall` 里。
