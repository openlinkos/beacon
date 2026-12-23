---
sourceHash: sha256-cfd40e96
---

# 权限 {#roles-presets-and-scopes}

Beacon 按身份决定权限。身份有三种：

- **成员**：用账号登录，有一个**角色**。
- **Agent**：属于一个成员，也有一个**角色**（字段名 `preset`）。
- **独立令牌**：直接指定作用域，用于机器（拨测节点、主机、心跳、规则引擎、变更发送方、指标读取方），或是账号功能出现之前的旧式令牌。

权限在每次请求时重新计算。调低成员的角色或停用成员后，其 Agent 的权限立即随之变化。成员和 Agent 的作用域来自角色；所有者也可以为 Agent 自定义作用域。

管理成员的步骤见[邀请成员](../guide/people.md)。每个接口需要的作用域见 [REST API](api.md) 和 [MCP 工具](mcp.md)。

## 成员的角色 {#roles}

从低到高排列，后一个包含前一个的全部权限：

| 角色 | 作用域 | 用途 |
| --- | --- | --- |
| `viewer` | `status:read`、`sessions:read` | 查看告警、检测结果、会话和控制台 |
| `oncall` | + `alerts:write`、`machines:ssh`、`kubernetes:access` | 处理告警：认领、静默、备注；通过堡垒机登录机器，通过 Beacon 的代理使用 Kubernetes 集群 |
| `operator` | + `maintenance:write`、`incidents:write`、`machines:write` | 管理计划维护、机器和机器的密钥 |
| `owner` | + `config:write`、`accounts:write`、`secrets:use`、`alerts:report` | 管理部署配置、成员和所有密码库集合，指定由谁上报执行情况 |

## Agent 的角色 {#presets}

Agent 的权限不会超过其所有者的角色：一个作用域，要 Agent 的角色（或自定义作用域）和所有者的角色都包含，Agent 才能使用。给 Agent 设置权限时，只能给出自己拥有的作用域和机器。

只有所有者账号、独立管理令牌和主机上的命令行可以管理成员账号。Agent 不能用 `accounts:write` 管理成员或 Agent，旧的自定义作用域里包含它时也不行。

独立令牌只能管理自身作用域覆盖的角色。拥有某个角色的全部作用域，才能授予这个角色、邀请这个角色的成员、为其生成重设密码链接，或修改其信息（角色、停用、显示名、联系方式）。`oncall` 和 `operator` 角色能访问机器，所以令牌还必须能访问全部机器（`all`）。所有者角色只能由所有者或主机上的命令行授予和管理，令牌都不能。能管理成员账号的凭据都可以撤回待用的链接。

邀请链接和重设密码链接在打开和使用时都会重新检查：生成链接的人仍有相应权限，链接才有效。

可以给 Agent 创建令牌或添加 SSH 密钥的有：Agent 自己（只能添加自己的密钥）、它的所有者、有所有者角色的成员、主机上的命令行，以及作用域和机器访问都覆盖该 Agent 的独立令牌。新凭据的权限不会超过创建者。

| 角色 | 作用域 | 谁的 Agent 可以使用 |
| --- | --- | --- |
| `readonly` | `status:read`、`sessions:read` | `viewer` 的 Agent 最高为此 |
| `oncall` | + `alerts:write`、`machines:ssh`、`kubernetes:access` | `oncall` 的 Agent 最高为此 |
| `operator` | + `maintenance:write`、`incidents:write`、`machines:write` | `operator` 或 `owner` 的 Agent 最高为此 |
| `custom` | 从成员和 Agent 的作用域中自选，至少一个 | 由所有者或持有 `accounts:write` 的独立令牌通过 API 设置（Agent 不能），或用 `beacon agent add -scopes` 设置；把旧式令牌转为 Agent 时，作用域与上面三种都不完全一致的也用它。控制台会显示它，可以换成其他角色，但不能设置。不能超过所有者的角色和调用者自己的权限，转为 Agent 也不会扩大令牌的权限 |

Agent 默认使用所有者角色允许的最高一种，也可以选择更低的（`beacon agent add -preset`，或控制台）。

OAuth 登录（Claude Code、Codex）还受授权页面上选择的角色和机器限制。Agent 通过 OAuth 登录添加的 SSH 密钥，受同样的限制。

## 作用域 {#scopes}

成员和 Agent 的作用域用于 REST API、MCP 和 SSH 服务。机器的作用域用于网关（[数据来源](sources.md)）。

| 作用域 | 谁持有 | 允许什么 |
| --- | --- | --- |
| `status:read` | 成员和 Agent 的每个角色 | 读取告警、检测结果、时间线、变更、静默、操作日志、机器、会话、配置、状态页 |
| `sessions:read` | 成员和 Agent 的每个角色 | 读取会话的命令、文字记录和录像，限凭据能访问的机器。`machines:ssh` 已包含同样的权限 |
| `alerts:write` | `oncall` 及以上 | 认领、静默、备注、按需检测 |
| `machines:ssh` | `oncall` 及以上 | 使用堡垒机和它的工具，限凭据能访问的机器；使用授权规则允许的、由 Beacon 保管登录信息的数据库 |
| `kubernetes:access` | `oncall` 及以上 | 通过 Beacon 的代理使用授权规则允许的 Kubernetes 集群，凭据是静态令牌或成员自己的 kubectl 凭据，不接受 OAuth 登录；读取这些集群 Pod 里的会话和命令记录（[Kubernetes 集群](../guide/kubernetes.md)） |
| `maintenance:write` | `operator` 及以上 | 安排和结束计划维护 |
| `incidents:write` | `operator` 及以上 | 为手工填写事件预留，目前没有接口使用 |
| `machines:write` | `operator` 及以上 | 添加、修改、移除机器和连接程序的密钥（需要能访问全部机器）；删除不超出自己权限的令牌；暂停访问 |
| `config:write` | `owner` | 修改监控项、标签、通知渠道、目录、状态页 |
| `accounts:write` | 所有者账号或独立管理令牌 | 管理自身作用域覆盖的角色的成员账号，以及所有成员的 Agent |
| `secrets:use` | Agent 的只读、普通用户和操作员角色都有，与所有者的角色无关；自定义 Agent 要选上 | Agent 使用授权给它的密码库条目和集合（[密码库](#vault)） |
| `alerts:report` | 独立令牌，或所有者的自定义 Agent | 为 `agents[].reporter` 指定给该身份的投递上报执行情况 |
| `probe:write` | 机器的令牌，来自 `beacon enroll probe <location>` | 推送检测结果，拉取检测任务和设置；需要主体，只能写入自己的拨测节点 |
| `host:write` | 机器的令牌，来自 `beacon enroll host <name>` | 推送主机指标；需要主体，只能写入自己的主机 |
| `heartbeat:write` | 机器的令牌，来自 `beacon enroll heartbeat <name>` | 任务每次成功后推送一个样本；需要主体，只能写入自己的心跳 |
| `metrics:read` | 直接指定作用域的令牌 | 通过网关查询指标 |
| `alerts:send` | 直接指定作用域的令牌 | 像规则引擎一样发送告警，告警带上令牌的名字 |
| `changes:write` | 直接指定作用域的令牌 | 发送变更事件 |

独立令牌的作用域在创建时确定，不能修改。Agent 的权限跟随 Agent，与它使用哪个令牌或 OAuth 登录无关。

`GET /api/v1/tokens` 和 `POST /api/v1/tokens/{name}/renew` 接受任何作用域：凭据可以列出自己能看到的令牌，也可以给自己续期。

## 机器 {#machines}

`probe:write`、`host:write` 和 `heartbeat:write` 需要**主体**，即令牌代表的拨测节点、主机或心跳。网关给它写入的数据加上主体标签，并把 `job` 设为令牌的种类（`probe`、`host`、`heartbeat`），替换发送方自己写的值。所以令牌不能冒充其他拨测节点、主机或心跳。机器到期后（目录里的 `vps` 过了日期），它的令牌不能再写入。

### 授权规则 {#access-rules}

**授权规则**决定谁能以哪些账号使用哪些机器、Kubernetes 集群，以及由 Beacon 保管登录信息的数据库。一条规则包括：

- **主体**：成员（`person`）、用户组（`group`）、所有成员（`everyone`）、Agent（`agent`）和独立令牌（`token`）；
- **机器**：全部（`all`，包括以后添加的）、机器名、机器分组（包括其下的所有分组）和标签（`key=value`，或只写键，匹配任意值）；
- **集群**：Kubernetes 集群，选择方式和机器相同（[Kubernetes 集群](../guide/kubernetes.md#access)）；
- **数据库**：由 Beacon 保管登录信息的数据库，选择方式相同，可用**数据库账号**限定能使用的账号（不写为全部），通过客户端、`run_command` 和控制台使用（[数据库](../guide/databases.md#access)）；
- **账号**：允许使用的机器账号，或全部账号；
- 有效期（`valid_from`、`valid_until`）和开关（`enabled`）。

规则允许主体以所有方式**使用**它选中的对象：shell（控制台终端、带终端的 `ssh`、菜单）、命令（`ssh host command`、`run_command`、作业）、文件（SFTP、scp、rsync、文件工具、文件管理、批量发送文件）、端口转发（`ssh -L`、数据库转发）、集群上的 kubectl，以及数据库上的 SQL。集群里允许什么由集群的 RBAC 决定；数据库里允许什么由数据库给该账号的权限决定。规则在有效期内对所有来源地址和时间都有效。`actions` 不起作用，只为兼容旧脚本保留；带来源网段或时段的规则会被拒绝（`bad_input`）。

一个主体能访问的范围，是它匹配的所有生效规则的并集。每个 shell、命令、SFTP 操作、文件传输和转发端口在开始时检查；规则、机器或凭据变化时，已打开的也会重新检查。

- 标为**核心**的机器和集群，选择方式与其他的相同，但只有所有者能修改它或这个标记（[修改机器](#changing-machines)）。
- **所有者**能以任何账号访问所有机器。
- **Agent** 只能访问它自己的规则和所有者的规则都允许的对象，OAuth 登录还受授权时选定的机器限制。成员的规则（包括用户组的和所有成员的）不会自动给他的 Agent，Agent 需要自己的规则。

```bash
docker exec beacon beacon access add -name "Ops on production" -subjects group:ops -machines group:production -accounts deploy
```

授权规则由有 `machines:write` 且能访问全部机器的成员修改，或用主机上的 `beacon access` 修改。每次修改都记入操作日志，并同步到告警群。

### 机器访问 {#machine-access}

每个独立令牌和 Agent 还有**自己的机器访问**，它是一条专属规则（`direct`，`origin` 写明主体），用 `beacon agent machines`、`beacon token machines`、Agent 的详情或授权页面设置，不能在授权规则里修改：

| 机器访问 | 能访问 |
| --- | --- |
| `all` | 全部机器，包括以后添加的 |
| `named` | 只有列出的机器 |

它允许使用这些机器上的全部账号。没有设置、列表为空或值无法识别时，都等于没有这条规则。`beacon token create` 和 `beacon agent add` 创建的凭据默认不能访问机器，除非用 `-machines` 列出机器或写 `all`。

列出的机器可以带期限，命令行写成 `name@72h`、`name@2026-12-31` 或 `name@never`；之后修改时不另外指定，期限保持不变。到期后立即失去访问；Beacon 在一分钟内去掉这个名字，记入操作日志（`machine_access_end`），并关闭在这台机器上打开的连接。

升级到引入授权规则的版本时，每个令牌、Agent 和成员原有的机器访问转为各自的规则，期限不变，并新建一条规则 `everyone-machines`（**所有人：全部机器**），让所有成员在角色允许的范围内使用全部机器，包括核心机器。要限制成员能访问的机器，请收窄或删除这条规则。每次迁移都记入操作日志（`access_rule_migrate`）。

谁能给出机器访问：

- 只有成员（不超过自己的角色）或主机上的 `beacon` 能给出 `all`。令牌和 Agent 只能列出机器名，而且只能列出自己能访问的。
- 只减少权限的修改（机器更少，或更早到期）不受此限制。

### 修改机器 {#changing-machines}

使用机器需要 `machines:ssh` 和对它的访问。修改机器需要 `machines:write` 并能访问全部机器，只列出部分机器的凭据不能修改任何机器。修改包括：添加、用 `replace` 重新添加、编辑、恢复以前的设置、移除、设置连接程序的密钥，以及批量修改。

设置或取消核心标记，以及对核心机器的任何修改，需要所有者或主机上的 `beacon machine`。Beacon 登录机器所用的账号，只有成员或主机上的 `beacon` 能改；改成 `root` 只能由主机上的 `beacon` 操作。添加用 `beacon` 以外账号登录的机器，也需要成员或主机上的 `beacon`。机器只为指定的账号信任 Beacon 的证书颁发机构（[添加机器](../guide/machines.md#add-a-machine)），所以在 Beacon 里改了账号后，要在机器上重新执行那一行配置。

一台机器只有一条记录。地址或任何一个主机密钥与另一台机器相同时，不能添加，用 `replace` 也不行（`machine.alias`）。Beacon 会读取机器的每一种主机密钥用来比较。地址中的主机名按小写比较，IP 地址按标准写法比较。NAT 后的机器如果转发的是另一台机器的 SSH 服务，不会固定主机密钥，拒绝记入操作日志（`machine_host_key_refused`）。NAT 后的机器只能固定 Ed25519 密钥，Agent 或令牌给出的主机密钥也必须是 Ed25519。位于回环、未指定或链路本地地址以及 `localhost` 的机器，只能用主机上的 `beacon machine` 添加，域名解析到这些地址时也一样，因为 Beacon 的主机上有它的证书颁发机构。

设置或更换机器的网关（[经网关的机器](../guide/machines.md#machines-behind-a-gateway)）与修改机器需要同样的权限，会记入设置历史和操作日志，同步到告警群，并关闭原线路上打开的连接。把核心机器指定为网关需要所有者，它后面的机器不会因此成为核心机器。Beacon 主机上的网关只能用主机上的 `beacon machine` 指定。经网关访问的机器不能使用回环地址，那是网关自己的主机。地址只在同一网关内比较，主机密钥在全部机器之间比较。访问网关后面的机器只需要对这台机器的访问，不会得到网关上的任何权限；连接网关用的是 Beacon 自己的证书，只允许网关的默认账号做端口转发。

添加机器需要 `machines:write` 和对全部机器的访问，不需要所有者。机器要先信任 Beacon 的证书颁发机构才能访问，这一步需要机器上的 root。退役机器时，除了在 Beacon 里移除记录，还要在机器上去掉这份信任。

修改 Kubernetes 集群的规则与机器相同：需要 `machines:write` 并能访问全部机器；核心集群和核心标记需要所有者；位于本机地址或链路上的集群需要主机上的 `beacon kube`。使用集群需要 `kubernetes:access` 和选中它的授权规则；Agent 自己的规则和所有者的规则都要有。

修改数据库的规则与集群相同，经核心机器连接的数据库视为核心数据库；只有成员或主机上的 `beacon` 能把登录信息交给 Beacon。使用数据库需要 `machines:ssh` 和以该账号选中它的授权规则；Agent 自己的规则和所有者的规则都要有。只被允许使用数据库、没有机器的主体也保留 `machines:ssh`，用来登录 SSH 服务。OAuth 登录授权时只选了部分机器的，不能使用数据库。

设置、清除或更换监控项指定的机器（`machine`），需要 `config:write`、`machines:write`，以及对修改前后两台机器的访问。通过修改或删除监控项、导入、回退来改动时也一样。

### 删除令牌 {#deleting-tokens}

用 `DELETE /api/v1/tokens/{name}`，或在控制台的**令牌**页点**吊销**，可以删除能访问机器的令牌和 Agent 的令牌。删除独立令牌需要 `machines:write`，能访问全部机器，并且拥有这个令牌的全部作用域。Agent 的令牌由 Agent 自己、它的所有者，或能管理该所有者的 Agent 的管理员（有所有者角色的成员，或带 `accounts:write` 的独立令牌）删除，不需要 `machines:write`。令牌删除后立即失效，Agent 的其他凭据不受影响。

从机器访问需要明确设置之前的版本升级时，没有列出机器的令牌、Agent 和 OAuth 登录改为 `all`，已经列出机器的保持不变。每项改动都记入操作日志（`machine_access_migrate`）。

令牌是 `lbt_` 加 52 个字符，Beacon 只保存它的 SHA-256。有效期在 1 小时到 2 年之间。吊销后立即失效。

持有者要在令牌过期前续期，最多一天一次。续期会生成新的令牌明文，名字、作用域、主体、机器访问和密钥都不变，旧明文还能使用十分钟。已登记机器的令牌不能续期，用 `beacon enroll -rotate` 更换。

## 密码库 {#vault}

每个成员都有一个只有自己能看到的个人密码库，所有者也看不到别人的。共享的条目放在集合里。所有者和密码库管理员创建并管理全部集合，每个集合给其成员（成员和用户组）以下权限之一：

| 权限 | 可以 |
| --- | --- |
| `view_without_secrets` | 查看条目，但看不到密钥；可以发送 API 凭据的请求 |
| `view` | 还能查看和复制密钥，查看 TOTP 验证码 |
| `edit` | 还能添加、修改、移入回收站和恢复条目，并把条目移入或移出集合 |
| `manage` | 还能永久删除条目、重命名集合、更改成员、删除集合，以及把集合或其中的条目授权给 Agent |

一个条目在多个集合里时，取其中最高的权限。授权给 Agent、创建或使用网站的通行密钥、设置或申请紧急访问、从浏览器扩展查看密钥，需要在 15 分钟内登录过或再次输入过密码。导出、接管密码库、查看开启了每次都要求输入密码的条目，以及关闭这个选项，每次都要输入密码。

Agent 只能通过授权使用条目或集合，授权最长 365 天，有两种模式：`use`（发送 API 凭据的请求，看不到密钥）和 `read`（读取密钥，要说明理由）。Agent 需要 `secrets:use`，得到的权限不会超过它的所有者：所有者能看到该条目时 `use` 才有效，能看到它的密钥时 `read` 才有效。`beacon vault` 在主机上管理集合，不能访问个人密码库（[密码库](../guide/vault.md)）。
