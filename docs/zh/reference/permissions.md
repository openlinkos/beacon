---
sourceHash: sha256-4a26cad7
---

# 角色、预设与权限 {#roles-presets-and-scopes}

人、他们的 Agent 和机器的令牌在 Beacon 里各能做什么。行动的一方，是以下三者之一：

- **人**，用账号登录，带一个**角色**。
- **Agent**，属于某个人，带一个**预设**。
- **独立的令牌**，按名字带 scope。它是机器的（检测点、主机、心跳、规则引擎、变更发送方、指标读取方），或是账号出现之前的旧式令牌。

谁能做什么，每个请求都重新解析，所以降级或停用一个人，立刻就限制住他的 Agent。人不逐个挑选 scope。Agent 的来自预设，或来自所有者设定的自定义清单。只有机器的令牌和专家的令牌才按名字授予 scope。

流程见[邀请你的团队](../guide/people.md)。每条路径需要什么 scope，见 [REST API](api.md) 和 [MCP 工具](mcp.md) 参考。

## 角色 {#roles}

人的角色，从弱到强。后一个能做前一个能做的一切，再多一些：

| 角色 | Scope | 用来做什么 |
| --- | --- | --- |
| `viewer` | `status:read`、`sessions:read` | 看发生了什么：告警、证据、会话、控制台 |
| `oncall` | + `alerts:write`、`machines:ssh`、`kubernetes:access` | 处理告警：认领、静默、备注，以及经 SSH 通道上机器、经 Beacon 的代理使用 Kubernetes 集群 |
| `operator` | + `maintenance:write`、`incidents:write`、`machines:write` | 改运行的东西：维护窗口、机器和它们的密钥 |
| `owner` | + `config:write`、`accounts:write`、`secrets:use`、`alerts:report` | 管理部署配置、成员、所有密码库集合和执行回报的委托 |

## 预设 {#presets}

Agent 能做的永远不超过其所有者的角色。一个 scope，要**预设**或自定义清单给了它、*且*其所有者的角色也给了，Agent 才能用。调用者绝不会给 Agent 一个自己并不持有的 scope 或机器。

只有所有者账号、独立管理令牌和本机命令行可以管理成员账号。即使旧的自定义权限包含 `accounts:write`，Agent 身份也不能用它管理成员账号或 Agent 身份。

独立令牌受限于其自身 scope 覆盖的角色。只有持有某个成员角色的全部 scope，它才能邀请、为此人生成重设密码链接或修改此人（角色、停用、显示名、联系方式）；只有持有某个角色的全部 scope，它才能授予这个角色。它还必须能到这个角色能到的机器。值班和运维角色能到全部非核心机器，所以令牌只有能访问全部机器（`all`）时，才能授予这些角色或管理有这些角色的人。所有者角色能到每一台机器，含核心机器；账号上点名了核心机器的人能到那些机器：只有所有者或命令行能授予所有者角色、管理所有者或这样的人，任何令牌都不能。只有 `accounts:write` 的令牌谁都不能邀请、重设或修改；带值班成员 scope、`accounts:write` 且能访问全部机器的令牌能管到查看者和值班成员。本机命令行不受此限，所有者账号本就持有全部 scope、能到每一台机器。撤回待用的链接只会收回访问，所以任何能管理成员账号的凭据都可以撤回。

邀请链接和重设链接在打开时和使用时都会重新检查：只有生成它的人按上述规则仍然能生成它时，链接才有效。

给 Agent 新的令牌或添加 SSH 密钥，只能由这个 Agent 自己（它自己的密钥）、它的所有者、owner、命令行，或者持有该 Agent 预设所请求的全部 scope、且机器访问覆盖该 Agent（含它点名的核心机器）的独立令牌来做。新凭据永远不会超出给出它的人所持有的。

| 预设 | 它要的 scope | 谁的 Agent 拿到它 |
| --- | --- | --- |
| `readonly` | `status:read`、`sessions:read` | viewer 的 Agent 至多拿到它 |
| `oncall` | + `alerts:write`、`machines:ssh`、`kubernetes:access` | 值班的人的 Agent 至多拿到它 |
| `operator` | + `maintenance:write`、`incidents:write`、`machines:write` | operator 或 owner 的 Agent 至多拿到它 |
| `custom` | 从人和 Agent 的作用域中选至少一个 | 有意选择的：以本人身份登录的所有者在控制台里，持有 `accounts:write` 的人或旧式令牌经 API 和 MCP（绝不是 Agent），`beacon agent add -scopes`，或认领一个 scope 恰好不匹配任何预设的旧式令牌。不超过所有者的角色，也不超过调用者自己能做的。认领绝不会放大令牌的权限 |

一个人的 Agent 默认拿其所有者角色允许的最强预设，除非特意选低的（`beacon agent add -preset`，或控制台）。所有者被降级后，他的 Agent 立刻按新角色约束，从下一个请求起生效。

OAuth 登录（Claude Code、Codex）还另外受限于这个人在授权页上允许的预设和机器。它可以比 Agent 本身要得更少。Agent 经 OAuth 登录添加的 SSH 密钥，也带着那次登录的上限。

## Scope {#scopes}

人和 Agent 的作用域用于 REST API、MCP 和 SSH 通道。机器的作用域用于指标网关（[数据来源](sources.md)）。

| Scope | 谁持有 | 允许什么 |
| --- | --- | --- |
| `status:read` | 每个角色、每个预设 | 读：告警、证据与时间线、变更、静默、审计、机器与会话、配置、状态页 |
| `sessions:read` | 每个角色、每个预设 | 凭据能看到的会话的命令、记录文本与录像。`machines:ssh` 也能看到同样的内容，所以对已有 `machines:ssh` 的凭据，`sessions:read` 没有额外作用。两者都只限于凭据能到的机器 |
| `alerts:write` | oncall 及以上 | 认领、静默、备注、按需检测 |
| `machines:ssh` | oncall 及以上 | SSH 通道和它的工具，限凭据可达的机器 |
| `kubernetes:access` | oncall 及以上 | 经 Beacon 的代理使用访问规则（动作 `kube`）给它的 Kubernetes 集群，用静态令牌或人自己的 kubectl 凭据，从不接受 OAuth 登录；以及这些集群 Pod 里的会话和命令记录（[Kubernetes 集群](../guide/kubernetes.md)） |
| `maintenance:write` | operator 及以上 | 安排和结束维护窗口 |
| `incidents:write` | operator 及以上 | 为手工写事件预留；还没有路径用它 |
| `machines:write` | operator 及以上 | 增删改机器和连接器密钥（需能访问全部机器）；删除不超出自己权限的令牌；暂停 Agent 的访问 |
| `config:write` | owner | 改 Beacon 监控什么：监控、标签、通知渠道、目录、状态页 |
| `accounts:write` | 所有者账号或独立管理令牌 | 在凭据自身 scope 覆盖的角色内管理成员账号，以及管理所有人的 Agent |
| `secrets:use` | 每个 Agent 的预设都带有它，无论主人是什么角色；自定义 Agent 选上时才有 | Agent 使用密码库：授权给它的条目和集合（[密码库](#vault)） |
| `alerts:report` | 独立令牌或 owner 的自定义 Agent | 为 `agents[].reporter` 指定给该身份的投递回报执行情况 |
| `probe:write` | 机器的令牌，来自 `beacon enroll probe <location>` | 推送结果、取目标与设置；需要主体，只以自己的检测点身份写入 |
| `host:write` | 机器的令牌，来自 `beacon enroll host <name>` | 推送主机指标；需要主体，只以自己的主机身份写入 |
| `heartbeat:write` | 机器的令牌，来自 `beacon enroll heartbeat <name>` | 每次成功推送一个样本；需要主体，只能写它自己的心跳 |
| `metrics:read` | 机器或专家的令牌 | 经网关查询指标 |
| `alerts:send` | 机器或专家的令牌 | 像规则引擎那样发它自己的告警，打上令牌的名字 |
| `changes:write` | 机器或专家的令牌 | 发送变更事件 |

独立的令牌按名字带 scope，创建时就定死。Agent 的凭据则跟着 Agent 走。无论它出示哪个令牌或 OAuth 登录，能做的都是 Agent 所要的（预设或自定义清单）与其所有者角色此刻都允许的。

`GET /api/v1/tokens` 和 `POST /api/v1/tokens/{name}/renew` 接受任何 scope：凭据列出自己能看到的令牌，并给自己续期。

## 机器 {#machines}

`probe:write`、`host:write` 和 `heartbeat:write` 需要**主体**：令牌以之写入的检测点、主机或心跳。网关给它写入的一切打上主体标签，并把 `job` 设成令牌的种类（`probe`、`host`、`heartbeat`），取代发送方对自己的任何描述。所以一个检测点冒充不了另一个，主机冒充不了检测点，心跳令牌只能写它自己的心跳。机器已到期（目录里的 `vps` 过了日期）的令牌不能再写入。

### 访问规则 {#access-rules}

谁能在 SSH 通道上以哪个账号到达哪台机器、做什么，由**访问规则**决定。一条规则包括：

- **主体**：人（`person`）、人组成的分组（`group`）、所有人（`everyone`）、Agent（`agent`）和独立令牌（`token`）；
- **机器**：全部（`all`：所有非核心机器，含以后接入的）、按名字的机器、机器分组（分组及其下所有分组）和标签（`key=value`，或任意值的键）；
- **集群**：Kubernetes 集群，选中方式和机器一样（全部非核心集群、按名称、按机器分组、按标签），动作 `kube` 让规则里的主体经 Beacon 的代理使用它们（[Kubernetes 集群](../guide/kubernetes.md#access)）；一条规则可以选中机器、集群，或两者都选；
- **账号**：它允许的机器账号，或全部账号；
- **动作**：`shell`（交互 shell：控制台终端、带终端的 `ssh`、菜单）、`exec`（命令：`ssh host command`、`run_command`、作业）、`upload`（经 SFTP 和 scp 上传、`write_file`）、`download`（经 SFTP 和 scp 下载、`read_file`、`search_files`；`edit_file` 两者都要）、`forward`（`ssh -L`）、`copy` 和 `paste`（控制台终端里的剪贴板：选中复制终端里的文字、往终端里粘贴；由控制台终端执行，你自己的 SSH 客户端不归 Beacon 管）；以及 `kube`：使用规则选中的集群，kubectl 发出的每个请求都算（集群里允许做什么由集群自己的 RBAC 决定）；
- 有效期（`valid_from`、`valid_until`）和开关（`enabled`）；
- 条件，两者都可选：**来源网段**（`sources`：CIDR，如 `192.0.2.0/24`，或单个地址）和**时段**（`windows`：星期几加时间，`09:00` 到 `18:00`，按 `time_zone` 计，未写时为 UTC；结束早于开始的时段跨过午夜）。

一个主体能到达的，是它匹配的所有生效规则的并集；每个 SFTP 操作、命令、shell、传输和转发端口在开始时检查，规则、机器或凭据一有变化，已打开的也会重新检查。标为**核心**的机器只能按名字选中：`all`、分组和标签永远选不中它。**owner** 能以任何账号到达所有机器。**Agent** 只能到达它自己的规则和它的所有者的规则都允许的，每次请求都重新读取；OAuth 登录不超过授权时选定的机器。人的规则（他自己的、他所在分组的和所有人的）不适用于他的 Agent，Agent 需要自己的规则。

带条件的规则在条件之外不给任何权限。地址在 SSH 通道上是 SSH 客户端的地址，在控制台终端、REST 和 MCP 上是 HTTP 客户端的地址（经过受信任的代理）。不知道地址的请求，比如 Beacon 自己启动的定时作业，从限定网段的规则得不到任何权限。条件在人或 Agent 登录 SSH 通道时检查（从这个地址、在这个时间规则什么都不给的密钥会被拒绝，和未知密钥一样），每次操作时检查，并且每分钟以及每次变更后对已打开的连接重新检查，所以在时段内打开的会话会在时段结束后一分钟内关闭。Agent 既受自己规则的条件约束，也受它的所有者规则的条件约束。owner 不受条件限制，能到达所有机器。没有条件的规则不限来源和时间，和引入条件之前一样。

```bash
docker exec beacon beacon access add -name "Ops from the office" -subjects group:ops -machines group:production \
  -sources 192.0.2.0/24,2001:db8::/32 -windows 'mon-fri 08:00-20:00' -time-zone Asia/Shanghai
```

此外，命令规则按正则表达式拒绝（`block`）或标记（`alert`）命令；见[给 Agent 一台机器](../guide/machines.md#command-rules)。

访问规则和命令规则由有 `machines:write` 且能访问全部机器的人，或主机上的 `beacon access` 修改；写明核心机器的规则需要 owner。每次修改都记入审计并回显到聊天。

### 机器访问 {#machine-access}

每个独立令牌、Agent 和人还有**自己的机器访问**：一条属于它自己的规则（`direct`，`origin` 写明主体），由 `beacon agent machines`、`beacon token machines`、`beacon user machines`、Agent 页面和授权页设置，只能通过这个主体修改。写法与以前相同：

| 机器访问 | 能到 |
| --- | --- |
| `all` | 全部非核心机器（含以后接入的），以及它点名的核心机器 |
| `named` | 只有它点名的机器 |

它在这些机器上给出全部账号和全部动作。没有给机器访问、空列表、Beacon 不认识的值，都表示没有自己的规则。`beacon token create` 和 `beacon agent add` 建出的凭据默认没有机器，除非用 `-machines` 点名机器或写 `all`。

给 Agent 的凭据（Agent、独立令牌或 OAuth 登录）点名的核心机器，默认 30 天后到期，点名的人可以另给期限。命令行写成 `name@72h`、`name@2026-12-31` 或 `name@never`。人自己点名的机器默认不过期。到期后下一个请求起即无权访问；一分钟内 Beacon 去掉这个名字，记入审计日志（`machine_access_end`），并关闭在它上面打开的一切。

一台机器成为核心机器时（被标记，或以核心机器的身份添加、重新添加），为 Agent 或令牌点名它的每条规则、以及点名它的每个 OAuth 登录，最迟从那时起 30 天后到期；原本更早的期限不变。每处改动都记入审计日志（`machine_access_critical`），告警群里会列出仍能访问它的。需要更久的，由 owner 重新点名并另给期限。只针对人的规则不变；用 `all` 的规则在它上面打开的一切会被关闭。

引入访问规则时，Beacon 把每个令牌、Agent 和人的机器访问移到它自己的规则上，期限不变，并给所有人一条规则 `everyone-machines`，覆盖全部非核心机器，与此前角色给他们的相同：没有人因此多到或少到任何机器。每次迁移都记入审计日志（`access_rule_migrate`）。要让人只能到达规则写明的机器，收窄或删除这条规则。

谁能给出机器访问：

- 只有人（不超过自己的角色）或主机上的 `beacon` 能给出 `all`，无论是在规则里还是作为主体自己的访问。令牌和 Agent 只能点名机器，而且只能点名自己能到的。
- 只有 owner 或主机上的 `beacon` 能点名核心机器，无论是给 Agent、令牌、OAuth 登录还是人。授权页上核心机器只对 owner 显示，单独列出、默认不勾，勾选要明确确认。
- 不增加任何东西的修改（机器更少，或更早到期）不受调用者限制。

### 修改机器 {#changing-machines}

使用一台机器需要 `machines:ssh` 和对它的访问。修改机器需要 `machines:write` 并能访问全部机器，所以点名机器的凭据一台机器也改不了，包括它自己点名的。这包括添加机器、用 `replace` 重新添加、修改、恢复早期设置、移除和设置连接器密钥。

标记或取消核心机器，以及对核心机器的任何修改，只能由 owner 或主机上的 `beacon machine` 来做。Beacon 登录机器所用的账号，只有人或主机上的 `beacon` 能改，改成 `root` 只有主机上的 `beacon` 能做。新添加的机器若用 `beacon` 以外的账号登录，同样需要人或主机上的 `beacon`，所以先移除再重新添加一台机器，做不到修改做不到的事。机器本身只为这一个账号信任 Beacon 的证书颁发机构（[添加机器](../guide/machines.md#add-a-machine)），所以在 Beacon 里改了账号，还要在机器上重新执行那一行。

一台机器只有一条记录。不论谁来做，都不能在另一台机器的地址上、或用另一台机器名下的任何一把主机密钥添加机器，用 `replace` 重新添加也一样（`machine.alias`）。Beacon 向机器询问它能固定的每一种主机密钥，机器名下是全部这些密钥，不只是固定的那一把。比较地址时，主机名按小写、IP 地址按通常写法。连接器机器的连接若转发的是另一台机器的 SSH 服务，不会固定任何主机密钥，这次拒绝记入审计日志（`machine_host_key_refused`）。通过连接器，Beacon 只固定 Ed25519 密钥；Agent 或令牌为连接器机器给出的主机密钥也必须是 Ed25519 密钥。回环、未指定或链路本地地址上的机器，以及 `localhost`，只能由主机上的 `beacon machine` 添加，不论地址是直接给出的还是经某个名字解析过去的：Beacon 自己的主机上有它的证书颁发机构。

机器的网关和它的地址一样，是它线路的一部分（[经网关的机器](../guide/machines.md#machines-behind-a-gateway)）。设置或修改网关需要修改这台机器所需的一切，会记入它的设置历史、写进审计日志、告诉聊天群，并关掉旧线路上打开的连接。把核心机器指定为网关需要 owner；它后面的机器并不因此成为核心机器。Beacon 自己主机上的网关只能由主机上的 `beacon machine` 指定：它后面的机器无论什么地址，都是从这台主机拨出的，可能就是它自己。在别处的网关之后，回环地址是网关自己的主机，已经有记录，一台机器一条记录的规则会按主机密钥拒绝它。地址按网关分别比较，主机密钥在全部机器之间比较。经网关到达一台机器只需要对这台机器的访问：网关这一跳用的是 Beacon 自己的证书，只给网关的默认账号、只能做端口转发，从不是人或 Agent 的证书，也不授予网关上的任何权限。

添加机器需要 `machines:write` 和对全部机器的访问，不需要 owner：负责开机器的 Agent 可以把机器接进来。机器要先信任 Beacon 的证书颁发机构才能被访问，而这需要它上面的 root。退役一台机器时，除了在 Beacon 里移除它的记录，也要在机器上去掉这份信任。

Kubernetes 集群的修改方式和机器一样：添加、修改和移除集群需要 `machines:write` 并能访问所有机器；核心集群及这个标记本身需要所有者；位于本机自身地址或链路上的集群，需要主机上的 `beacon kube`。使用集群需要 `kubernetes:access`，以及一条带 `kube` 动作的规则，Agent 自己的规则和它所有者的规则都要有。

监控指定的机器（它的 `machine`），无论经哪条路径设置、清除或移动（监控的 put 或 patch、删除监控、导入或回滚），都需要 `config:write`、`machines:write`，以及对改前和改后机器的访问。

### 删除令牌 {#deleting-tokens}

`DELETE /api/v1/tokens/{name}` 和控制台的**令牌**页删除能连机器的令牌，或 Agent 的令牌。它们需要 `machines:write` 并能访问全部机器。独立令牌只能由持有它全部 scope、能到它能到的全部机器的调用者删除。Agent 的令牌由这个 Agent 自己、它的所有者，或能管理该所有者 Agent 的管理员（owner，或带 `accounts:write` 的独立令牌）删除，与 Agent 页面相同；其他人、其他 Agent 和令牌都不行。删除立即结束这个令牌；Agent 保留它的其他凭据。Agent 的所有者在 Agent 页面删除它的令牌，不需要 `machines:write`。

机器访问改为明确之前的凭据保持原来能到的机器。升级后的 Beacon 第一次启动时，把没有点名机器的令牌、Agent 和 OAuth 登录改为 `all`，并点名当时所有的核心机器；已经点名机器的列表保持点名。每个不是 owner 的人，账号上点名当时的核心机器。每一项改动都记入审计日志（`machine_access_migrate`）。

令牌是 `lbt_` 加 52 个字符，Beacon 只存它们的 SHA-256。令牌在创建后 1 小时到 2 年之间过期。吊销的令牌立即失效。

持有者在过期前续期，至多一天一次。续期得到一个新的 secret，名字、scope、主体、机器访问和密钥都不变，旧 secret 还能再用十分钟。注册的机器令牌不续期，用 `beacon enroll -rotate` 换新。

## 密码库 {#vault}

每个人都有一个只有自己能看到的个人密码库，所有者也不例外。共享的条目放在集合里；所有者创建集合并管理全部集合，每个集合给它的成员（人和组）以下权限之一：

| 权限 | 可以 |
| --- | --- |
| `view_without_secrets` | 查看条目，但看不到密钥；发送 API 凭据的请求 |
| `view` | 还能查看和复制密钥，看到 TOTP 验证码 |
| `edit_except_secrets` | `view_without_secrets` 能做的，加上添加、修改、移入回收站和恢复条目，但始终不能查看、复制或修改其中的密钥（Bitwarden 的“可编辑，但不含密码”） |
| `edit` | `view` 和 `edit_except_secrets` 合起来能做的，加上把条目移入或移出集合 |
| `manage` | 还能永久删除条目、重命名集合、更改成员、删除集合，以及把集合或其中的条目授权给 Agent |

一个人对某个条目的权限，是它所在各集合给此人的权限合起来的结果：一个集合给 `view`、另一个给 `edit_except_secrets`，合起来就是 `edit`。在控制台中，查看密钥、TOTP 验证码、下载和导出需要那里的密码库已解锁，它会在此人选定的闲置时间后锁定（[锁定](../guide/vault.md#lock)）；在浏览器扩展中，以及授权时，需要在 15 分钟内登录过或再次输入密码。导出和设置了每次输入密码的条目则每次都要输入密码。

Agent 只能通过授权得到条目或集合：`use` 模式（发送 API 凭据的请求，看不到密钥）或 `read` 模式（读取密钥，需说明理由），有效期最长 365 天。Agent 需要 `secrets:use`（无论主人是什么角色，每个预设都带有它；自定义 Agent 需要选上它），得到的永远不会超过它的主人：主人能看到该条目时 `use` 才有效，主人能看到它的密钥时 `read` 才有效。命令行的 `beacon vault` 在主机上管理集合，从不触及个人密码库（[密码库](../guide/vault.md)）。
