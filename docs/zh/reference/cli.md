---
sourceHash: sha256-5e13b5b5
description: "beacon 和 beacon-probe 的所有命令、示例和参数。"
pageClass: rf-page
---

<script setup>
import CliHelp from '../../.vitepress/reference/CliHelp.vue'
</script>

# 命令行

在 Beacon 所在主机的容器里运行 `beacon`。这样运行的命令拥有所有者的权限，无需登录。

```bash
docker compose exec beacon beacon machine list
```

命令后加 `-h` 显示参数。参数的值写成 `@FILE`，就从这个文件读取，`-password-file -` 读取标准输入。通过管道输入时，在 `exec` 后加 `-T`。不用 Docker 时，把 `BEACON_DATA_DIR` 设为服务的数据目录。

## 机器 {#machine}

| 命令 | 作用 |
| --- | --- |
| `beacon machine add web-1 203.0.113.10` | 添加机器并固定它的主机密钥，会显示要在机器上执行的命令 |
| `beacon machine add web-2 10.0.0.12 -gateway web-1` | 添加要经另一台机器才能连上的机器 |
| `beacon machine add home connector -key @home.pub` | 添加 NAT 后面的机器，由机器自己连到 Beacon |
| `beacon machine import machines.csv -commit` | 从 CSV 文件添加机器（`name`、`address`、`accounts`、`groups`、`labels`、`note`）。不加 `-commit` 只检查 |
| `beacon machine list` | 列出机器 |
| `beacon machine set web-1 -labels env=prod` | 修改机器。每个参数整体替换原来的值，`-` 表示清空 |
| `beacon machine login switch-1 -username admin -password-file -` | 保存 Telnet 设备的用户名和密码 |
| `beacon machine connector home -key @home.pub` | 更换机器连到 Beacon 用的密钥 |
| `beacon machine who web-1` | 查看谁能使用这台机器，依据哪条规则 |
| `beacon machine remove web-1` | 移除机器，会话记录保留 |
| `beacon machine ca` | 输出机器要信任的公钥（`TrustedUserCAKeys`） |
| `beacon machine group list` | 列出机器组和它们的 ID |
| `beacon machine group add web -parent ID` | 添加机器组，`-parent` 指定上级 |
| `beacon machine group put ID web-1 web-2` | 把机器加入机器组 |
| `beacon machine group take ID web-2` | 把机器移出机器组 |
| `beacon machine group remove ID` | 移除机器组，机器保留 |

<CliHelp of="machine" />

## 授权规则 {#access}

| 命令 | 作用 |
| --- | --- |
| `beacon access add -name dba -subjects group:dba -machines label:role=db -accounts postgres` | 添加授权规则 |
| `beacon access list` | 列出授权规则和它们的 ID |
| `beacon access reach user:alice` | 查看某人现在能使用什么 |
| `beacon access disable ID` | 停用规则 |
| `beacon access enable ID` | 启用规则 |
| `beacon access remove ID` | 移除规则 |

<CliHelp of="access" />

## SSH 访问 {#ssh}

| 命令 | 作用 |
| --- | --- |
| `beacon ssh status` | 查看访问是否开启，以及主机密钥 |
| `beacon ssh pause` | 暂停所有人对机器、集群和数据库的访问 |
| `beacon ssh resume` | 恢复访问。在控制台和 API 里只有所有者可以恢复 |
| `beacon ssh terminate SESSION -reason "wrong machine"` | 结束正在进行的会话 |

<CliHelp of="ssh" />

## Kubernetes 集群 {#kube}

| 命令 | 作用 |
| --- | --- |
| `beacon kube add prod -server https://203.0.113.20:6443 -ca @ca.crt -token @token` | 用令牌添加集群，也可以用 `-client-cert` 和 `-client-key` |
| `beacon kube add prod -kubeconfig config -context prod` | 从 kubeconfig 添加，不支持 `exec` 和 `auth-provider` |
| `beacon kube list` | 列出集群 |
| `beacon kube check prod` | 检查集群能否访问、凭据是否有效 |
| `beacon kube config prod > prod.yaml` | 输出经 Beacon 访问的 kubeconfig |
| `beacon kube remove prod` | 移除集群和它的凭据 |

<CliHelp of="kube" />

### 凭据 {#kube-credentials}

| | |
| --- | --- |
| 令牌 | ServiceAccount 的令牌，或其他短期内不会过期的令牌 |
| 客户端证书 | 连同私钥，都是 PEM 格式 |
| 密码库条目 | 在控制台或 API 里可以[代替手动填写](vault.md#links)。令牌使用 API 凭据，客户端证书和私钥使用同一个条目的两个隐藏字段 |
| 修改条目后 | 集群随即换用新凭据，并检测一次。集群拒绝新凭据时，最近检测会显示原因 |
| 何时解除关联 | 改为手动填写凭据，或者修改了服务器地址、证书校验方式。集群继续使用现有的凭据 |
| 发往哪里 | 只发给添加时填写的服务器。更换服务器要重新填写凭据 |
| 地址为 Beacon 自身 `localhost` 的集群 | 只能用这个命令添加。填服务器的内网或公网地址时，控制台也可以添加 |
| 集群日志里显示的操作者 | 使用 `-impersonate`，并且凭据有 impersonate 权限时：用户 `beacon:alice`，属于 `beacon:people` 和 `beacon:group:用户组`；或 `beacon:agent:claude-code`，属于 `beacon:agents` 和 `beacon:agents-of:alice`。否则显示凭据自己的用户 |
| kubectl | `exec` 需要 1.30 或更新，`port-forward` 需要 1.31 或更新 |

## 数据库 {#database}

| 命令 | 作用 |
| --- | --- |
| `beacon database add orders -engine postgres -address 10.0.0.15 -accounts app,report` | 添加数据库。[数据库类型和字段](#database-engines)见下 |
| `beacon database login orders -account report -user report -password-file -` | 保存这个账号的用户名和密码。密码从标准输入或文件读取，不写在参数里 |
| `beacon database list` | 列出数据库，以及哪些账号已保存密码 |
| `beacon database set orders -tls verify -ca @ca.crt` | 修改数据库。改动地址、途经机器或 TLS 会清除已保存的密码 |
| `beacon database remove orders` | 移除数据库和已保存的密码 |

<CliHelp of="database" />

### 数据库类型 {#database-engines}

| 数据库 | `-engine` | 端口 | 登录方式 |
| --- | --- | --- | --- |
| PostgreSQL | `postgres` | 5432 | SCRAM-SHA-256、MD5；明文密码只在 TLS 下使用 |
| MySQL、MariaDB | `mysql` | 3306 | `caching_sha2_password`、`mysql_native_password`；`mysql_clear_password` 只在 TLS 下使用 |
| SQL Server | `sqlserver` | 1433 | SQL Server 身份验证 |
| MongoDB 3.6 或更新 | `mongodb` | 27017 | SCRAM-SHA-256、SCRAM-SHA-1 |
| Redis | `redis` | 6379 | ACL 用户；只设了 `requirepass` 时用 `default` |

不支持 Kerberos、LDAP、Windows 登录和客户端证书。

| 字段 | 默认 | 取值 |
| --- | --- | --- |
| `-via` | Beacon 所在主机 | 通过 SSH 访问的机器，不能是 Telnet 设备 |
| `-tls` | `off` | `require` 加密，`verify` 还会检查证书 |
| `-ca` | 系统根证书 | PEM，用于 `verify` |
| `-tls-server-name` | 地址里的主机名 | 检查证书时使用的名称 |
| `-default-database` | 无 | 客户端没有指定时使用的数据库。Redis 填数字 |
| `-auth-source` | `admin` | MongoDB：用户所在的数据库 |

一次执行最多返回 100 行（可以调到 1,000），最长 60 秒（可以调到 600）。改动地址、途经机器或 TLS，以及途经的机器更换主机密钥，都会清除已保存的密码，要重新保存。

## 成员 {#user}

| 命令 | 作用 |
| --- | --- |
| `beacon setup` | 输出创建第一个账号的链接 |
| `beacon user invite -role oncall` | 输出邀请链接 |
| `beacon user list` | 列出成员和未使用的邀请 |
| `beacon user withdraw ID` | 撤回邀请，ID 在上面的列表里 |
| `beacon user role alice operator` | 修改角色 |
| `beacon user disable alice` | 禁止登录 |
| `beacon user enable alice` | 恢复登录 |
| `beacon user reset alice` | 输出重设密码的链接 |
| `beacon user two-factor-reset alice` | 为丢失验证器的人关闭两步验证 |
| `beacon user sign-out alice` | 让成员退出控制台，之后可以重新登录 |
| `beacon user remove alice` | 永久删除账号，连同他的 Agent 和个人密码库。需要保留时用 `disable` |
| `beacon user group add dba -description "数据库"` | 添加用户组，用于授权规则和集合 |
| `beacon user group put dba alice bob` | 把成员加入用户组 |
| `beacon user group take dba bob` | 把成员移出用户组 |
| `beacon user group list` | 列出用户组和成员 |
| `beacon user group remove dba` | 移除用户组，成员保留 |

<CliHelp of="setup user" />

## Agent {#agent}

| 命令 | 作用 |
| --- | --- |
| `beacon agent add claude-code -owner alice -role oncall -machines all` | 创建 Agent，输出令牌和每种客户端要用的内容。`-machines all` 开放 alice 能用的全部机器、集群和数据库，不写 `-machines` 时不能访问任何机器 |
| `beacon agent list` | 列出 Agent |
| `beacon agent role claude-code owner` | 修改 Agent 的[角色](permissions.md#presets)，不能超过它的所有者。改为 `owner` 后，它可以代你管理 Beacon。用 `-scopes a,b` 代替角色，就只授予这些作用域 |
| `beacon agent machines claude-code web-1,web-2@72h` | 设置 Agent 能使用的机器，可以带截止时间 |
| `beacon agent until claude-code 90d` | 设置 Agent 的截止时间，到期后它的凭据全部失效。`never` 取消截止时间 |
| `beacon agent token claude-code -expires 90d` | 为 Agent 再输出一个令牌，原有的令牌仍然可用。`-expires never` 创建长期有效的令牌 |
| `beacon agent ssh-key claude-code add @key.pub` | 允许用这个公钥以 Agent 的身份登录 SSH，`remove FINGERPRINT` 取消 |
| `beacon agent disable claude-code` | 停用 Agent，它的凭据全部被拒绝，用 `beacon agent enable claude-code` 恢复 |
| `beacon agent directory claude-code on` | 让 Agent 看到[所有者可见的全部名称](vault.md#agents)，从中找到要申请的内容。`off` 关闭 |
| `beacon agent callback supervisor -url https://agent.example.com:17007` | 设置 Agent 的[操作回调](webhooks.md#activity)并输出签名密钥。`-test` 发送测试，`-remove` 移除 |
| `beacon agent remove claude-code` | 移除 Agent 和它的令牌、密钥 |

<CliHelp of="agent" />

## 令牌 {#token}

| 命令 | 作用 |
| --- | --- |
| `beacon token create report -scopes status:read -expires 90d` | 创建令牌并输出。`-expires never` 创建长期有效的令牌 |
| `beacon token list` | 列出令牌 |
| `beacon token expires claude-code 90d` | 修改 Agent 令牌的有效期，从现在起计算。`never` 改为长期有效，令牌本身不变 |
| `beacon token revoke report` | 删除令牌 |
| `beacon token machines report web-1` | 设置令牌能使用的机器 |
| `beacon token ssh-key report add @key.pub` | 允许用这个公钥以令牌的身份登录 SSH，`remove FINGERPRINT` 取消 |
| `beacon token claim report -owner alice` | 把令牌变成某个成员的 Agent |

<CliHelp of="token" />

## 登记 {#enroll}

| 命令 | 作用 |
| --- | --- |
| `beacon enroll probe tokyo` | 输出拨测节点的令牌 |
| `beacon enroll host db-1` | 输出上报指标的主机的令牌 |
| `beacon enroll heartbeat backup` | 输出推送监控项的令牌 |
| `beacon enroll rules vmalert-2 -rotate` | 输出规则引擎的令牌。`-rotate` 替换已有的令牌，其他类型也可以用 |

<CliHelp of="enroll" />

## 配置 {#config}

| 命令 | 作用 |
| --- | --- |
| `beacon config export backup` | 把监控配置导出到文件夹，格式是 [YAML](catalogue.md) |
| `beacon config import backup -dry-run` | 用文件夹里的内容替换。`-dry-run` 只显示会有哪些改动 |
| `beacon config history` | 列出每次改动和版本号 |
| `beacon config revert 41` | 恢复到某个版本 |
| `beacon config rules-token` | 输出规则引擎令牌。`-rotate` 换成新的 |
| `beacon config recipients set Alice -feishu ou_…` | 添加告警[接收人](config.md)，或修改他的 ID：`-feishu`、`-telegram`、`-slack`。`-` 表示清空 |
| `beacon config recipients list` | 列出接收人 |
| `beacon config recipients remove Alice` | 移除接收人 |

<CliHelp of="config" />

### 用脚本完成设置 {#config-script}

令牌不能指定接收人，所以先用上面的命令设置，这时还没有接好聊天工具也可以。之后用作用域为 `config:write` 和 `accounts:write` 的令牌，通过 [REST API](api.md) 修改其他[设置](config.md)、添加通知渠道。

## 静默 {#silence}

| 命令 | 作用 |
| --- | --- |
| `beacon silence create -matchers service=shop -duration 2h -comment "new release"` | 按给定时长静默匹配的告警。匹配条件由标签、`=`、`!=`、`=~` 或 `!~` 和取值组成 |
| `beacon silence create -alert ID -duration resolved -comment "new disk on its way"` | 静默一条告警，直到它恢复，最长 30 天。也可以写时长，例如 `2h`，最长 24 小时 |
| `beacon silence list` | 列出静默 |
| `beacon silence expire ID` | 结束静默 |

<CliHelp of="silence" />

## 密码库 {#vault}

| 命令 | 作用 |
| --- | --- |
| `beacon vault import -collection Ops -format bitwarden_json export.json` | 把文件导入集合 |
| `beacon vault export -collection Ops -password-file password -out ops.json` | 导出集合，用密码加密 |
| `beacon vault purge` | 立即删除回收站里满 30 天的条目和过期的 Send |
| `beacon vault run -env PGPASSWORD="Shop database" -- psql -h db.example.com` | [运行程序](vault.md#vault-run)，密钥放在环境变量里。可以在任何电脑上运行，先用 `beacon login` 登录，或者使用 Agent 的令牌 |
| `beacon vault run -file KEY="Deploy key" -- sh -c 'ssh -i "$KEY" web-1.example.com'` | 同上，密钥放在临时文件里 |

<CliHelp of="vault" />

格式：`bitwarden_json`、`bitwarden_csv`、`1password_1pux`、`1password_1pif`、`1password_csv`、`apple_csv`、`avira_csv`、`buttercup_csv`、`chrome_csv`、`codebook_csv`、`dashlane_csv`、`delinea_csv`、`enpass_json`、`firefox_csv`、`kaspersky_txt`、`keepass_xml`、`keepass1_xml`、`keepassxc_csv`、`keeper_csv`、`lastpass_csv`、`logmeonce_csv`、`msecure_csv`、`myki_csv`、`netwrix_csv`、`nordpass_csv`、`padlock_csv`、`passbolt_csv`、`passman_json`、`passwordboss_json`、`passworddepot_xml`、`protonpass_csv`、`protonpass_json`、`psono_json`、`pwsafe_xml`、`roboform_csv`、`safeincloud_xml`、`stickypassword_xml`、`truekey_csv`、`zohovault_csv`。

## 在其他电脑上登录 {#login}

`beacon vault run` 不需要在 Beacon 的主机上运行，以登录的 Agent 身份使用密码库。

| 命令 | 作用 |
| --- | --- |
| `beacon login https://beacon.example.com` | 让这台电脑的命令行以 Agent 身份登录。在浏览器里选择 Agent 和有效期 |
| `beacon login https://beacon.example.com -agent claude` | 同上，页面上已选好这个 Agent |
| `beacon login https://beacon.example.com -no-browser` | 只显示页面地址，不打开浏览器 |
| `beacon logout` | 结束登录。登录了多个 Beacon 时，后面写上地址 |

设置了 `BEACON_URL`，并把 Agent 的令牌放在 `BEACON_TOKEN` 里时，使用这个令牌。

<CliHelp of="login logout" />

## 存储 {#storage}

| 命令 | 作用 |
| --- | --- |
| `beacon storage check` | 检查数据库 |
| `beacon storage migrate -to postgres -postgres-dsn-file dsn` | 把 SQLite 数据库复制到 PostgreSQL，先停止服务 |
| `beacon audit verify` | 检查操作日志和登录日志是否被改动，任一被改动时退出码为 1 |

<CliHelp of="storage audit" />

## 故障演练 {#drill}

| 命令 | 作用 |
| --- | --- |
| `beacon drill fail 15m` | 让测试地址 `/drill/healthz` 失败，看告警能否送达 |
| `beacon drill status` | 查看演练是否在进行 |
| `beacon drill off` | 结束演练 |
| `beacon healthcheck` | 服务正常时退出码为 0 |
| `beacon version` | 输出版本 |

<CliHelp of="drill healthcheck version" />

## beacon serve {#serve}

容器启动时运行这个命令。其他设置都在[控制台](config.md)里。

| 参数 | 环境变量 | 默认 | 含义 |
| --- | --- | --- | --- |
| `-data-dir` | `BEACON_DATA_DIR` | `/var/lib/beacon` | 存放数据库、`master.key` 和录像的目录 |
| `-listen` | `BEACON_LISTEN` | `:17001` | 控制台、REST API 和 MCP |
| `-gateway-listen` | `BEACON_GATEWAY_LISTEN` | `:17006` | [机器上报地址](api.md#the-gateway)，或 `off` |
| `-ssh-listen` | `BEACON_SSH_LISTEN` | `:17002` | SSH，或 `off` |
| `-storage` | `BEACON_STORAGE_DRIVER` | `sqlite` | `sqlite` 或 `postgres` |
| `-postgres-dsn-file` | `BEACON_POSTGRES_DSN_FILE` | | 存放 PostgreSQL 连接串的文件 |
| `-ha` | `BEACON_HA` | `false` | 与备用实例共用 PostgreSQL 上的租约 |
| `-ha-name` | `BEACON_HA_NAME` | `beacon` | 租约名称，两个实例相同 |
| `-ha-id` | `BEACON_HA_ID` | 主机名、进程号和随机数 | 这个实例的名称 |

### 首次启动 {#first-start}

这些变量设置新 Beacon 的初始值，之后在[控制台](config.md)里修改。最后四个也可以在变量名后加 `_FILE`，从文件读取。

| 变量 | 设置什么 |
| --- | --- |
| `BEACON_PUBLIC_URL` | `public_url` |
| `BEACON_SSH_PUBLIC_ADDRESS` | `ssh.public_address` |
| `BEACON_TRUSTED_PROXIES` | `trusted_proxies`，用逗号分隔 |
| `BEACON_LANGUAGE` | `language` |
| `BEACON_TIMEZONE` | `timezone` |
| `BEACON_BUILTIN_PROBE` | `builtin_probe.enabled`，`on` 或 `off` |
| `BEACON_VM_URL` | `victoriametrics.url` |
| `BEACON_VM_USER` | `victoriametrics.username` |
| `BEACON_VM_PASSWORD` | `secrets.victoriametrics_password` |
| `BEACON_RULES_TOKEN` | 规则引擎令牌，至少 24 个字符 |
| `BEACON_SSH_HOST_KEY` | 原有部署的 SSH 主机密钥 |
| `BEACON_SSH_CA_KEY` | 机器信任的密钥 |

## beacon-probe {#beacon-probe}

在每个[拨测节点](../guide/probes.md)上运行。

| 命令 | 作用 |
| --- | --- |
| `beacon-probe agent -gateway https://metrics.example.com` | 按 Beacon 的要求检测并上报结果 |
| `beacon-probe run -modules modules.yml http_2xx https://shop.example.com` | 检测一次并显示结果 |
| `beacon-probe check -modules modules.yml` | 检查模块文件 |
| `beacon-probe serve -modules modules.yml` | 提供 `/probe` 和 `/metrics`，供自己的 Prometheus 使用 |
| `beacon-probe version` | 输出版本 |

| 参数 | 默认 | 含义 |
| --- | --- | --- |
| `-gateway` | | Beacon 的机器上报地址 |
| `-token-file` | `/etc/beacon-probe/token` | `beacon enroll probe` 输出的令牌 |
| `-interval` | `1m` | 检测间隔 |
| `-state` | `/var/lib/beacon-probe` | 连不上 Beacon 时暂存待上报的结果，最多 64 MB |
| `-textfile` | `/var/lib/beacon-probe/textfile` | 一并上报的 `*.prom` 文件所在目录 |
| `-secrets-dir` | `/etc/beacon-probe/secrets` | 模块中 `password_file` 等字段引用的文件 |
| `-docker-host` | `unix:///var/run/docker.sock` | [Docker](monitors.md#docker)。也可以用 `BEACON_PROBE_DOCKER_HOST` |
| `-browser` | | [Chromium](monitors.md#browser)。也可以用 `BEACON_PROBE_BROWSER` |
| `-tailscale-socket` | 常用位置 | [Tailscale](monitors.md#tailscale)。也可以用 `BEACON_PROBE_TAILSCALE_SOCKET` |
| `-listen` | `127.0.0.1:17009` | 拨测程序的 `/healthz` 和 `/metrics` |
| `-proc` | `/proc` | 读取主机指标的位置 |
| `-modules` | `/etc/beacon-probe/modules.yml` | `run`、`check` 和 `serve` 使用的模块文件 |
| `-screenshot` | | 用于 `run`：保存浏览器截图的文件，JPEG |

## beacon-oncall {#beacon-oncall}

在 Agent 所在的电脑上运行，告警触发时启动 Agent。`beacon-oncall` 的[参数](webhooks.md#beacon-oncall)在 Webhook 一页。`beacon-oncall check` 在第一次告警前检查凭据，有一项不可用就以退出码 1 结束。

| `check` 的参数 | 含义 |
| --- | --- |
| `-url` | Beacon 的地址 |
| `-owner` | Agent 的所有者 |
| `-agent` | Agent 的名称 |
| `-agent-token-file` | 存放 Agent 令牌的文件 |
| `-machine` | Agent 能使用的一台机器 |
| `-reporter` | 上报运行结果的令牌名称 |
| `-report-token-file` | 存放该令牌的文件 |
| `-hook` | 要一并检查的自愈规则 |
| `-chat` | 与 `-hook` 一起使用：告警应发送到哪里 |
