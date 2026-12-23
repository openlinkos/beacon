---
sourceHash: sha256-242ff3da
---

# 管理机器

把机器加入堡垒机，授权给人和 Agent 使用。登录时不需要持有机器的密钥或密码。

你需要：

- Beacon 已经运行。
- 登录机器的人，角色是普通用户或更高；登录机器的 Agent，角色是**普通用户**或**操作员**（它们带有 `machines:ssh`），并且其所有者的角色也允许（[邀请成员](people.md)）。

命令都在中心上执行，参考部署里写作 `docker exec beacon beacon …`。

## 打开 SSH 服务 {#turn-it-on}

Beacon 首次启动时生成 SSH 服务的主机密钥和签发证书用的证书颁发机构（CA），加密保存在数据库里。`beacon serve` 在 `-ssh-listen` 指定的地址上打开 SSH 服务（参考部署是 `:17002`）；`-ssh-listen off` 表示不打开。

1. **填写公开地址。** 在**堡垒机 › SSH 访问**（或 `PATCH /api/v1/settings/ssh`）里填写**公开地址**，即人和 Agent 连接用的地址（`ssh.example.com:17002`），再设置**会话保留**的时间（默认 180 天）。Beacon 的出口地址固定时，再填写**来源地址**，证书只在这些地址上有效（[系统设置](../reference/config.md#the-ssh-channel)）。
2. **开放端口并检查。** 直接开放这个端口，不要经过 HTTP 代理。然后运行 `beacon ssh status`，会显示：

   ```
   agents reach machines; the channel's host key is ssh-ed25519 AAAA…
   ```

**保管好 CA。** 拿到 CA 私钥的人可以登录每一台信任它的机器。私钥保存在数据库里，用 `<data-dir>/master.key` 加密；请备份这两样，并像机器自己的密钥一样保管（[备份恢复](../self-hosting/backup.md)）。另见[安全模型](../self-hosting/security.md)。

## 添加机器 {#add-a-machine}

1. **在中心上**填写机器名和地址。Beacon 按主机密钥的每种类型（Ed25519、ECDSA、RSA）各连接一次 22 端口（或 `HOST:PORT`），有 Ed25519 密钥时固定这一把，其余的也记录下来，然后打印机器上要做的配置：

   ```bash
   docker exec beacon beacon machine add edge-1 edge-1.example.net -note "Los Angeles edge node"
   ```

   你会看到：

   ```
   added edge-1 at edge-1.example.net:22 as beacon; its host key is SHA256:…
   On the machine, as root, if not done yet (Beacon's certificates are trusted for beacon alone):
     (
     set -e
     ...
     )
   ```

2. **在机器上以 root 身份**运行打印出来的那些行：

   - `/etc/ssh/beacon_ca.pub` 写入 Beacon 的 CA 公钥（`beacon machine ca` 可以再打印一次）。
   - 没有 `beacon` 账号时创建它。
   - `/etc/ssh/sshd_config.d/beacon.conf` 写入：

     ```
     Match User beacon
       TrustedUserCAKeys /etc/ssh/beacon_ca.pub
     Match all
     ```

   - 用 `sshd -t` 检查配置，再重新加载 `ssh` 或 `sshd`。sshd 不接受配置时，脚本停止，把 `beacon.conf` 恢复原样，不重新加载。

   `Match User` 这一段让机器只对这一个账号信任 Beacon 的 CA，用证书登录其他账号（包括 `root`）会被机器拒绝。用 `-user` 添加的机器，这里写那个账号；在 Beacon 里换了账号后，重新运行这些行。确认 `sshd_config` 包含 `/etc/ssh/sshd_config.d/*.conf`。

   **也可以让 Beacon 来配置**：在机器详情的**接入**里点**运行安装脚本**。只有能修改这台机器的人可以使用（必须是人；核心机器要所有者）。

   - 填写一次能以 root 身份操作的登录信息：`root`，或能用 sudo 的账号，加上密码或私钥（sudo 要求另一个密码时，再填 sudo 密码）。
   - Beacon 登录机器，核对固定的主机密钥（不一致就不发送任何内容），以 root 身份运行这些行，再检查机器 SSH。
   - 登录信息不会保存。操作日志只记录谁配置了机器、用的是哪个账号。
   - REST：`POST /api/v1/machines/{name}/setup`；`machine.setup_failed` 会附上机器返回的内容。

3. **只给账号工作需要的权限。** 例如在 `/etc/sudoers.d/beacon` 里写：

   ```
   beacon ALL=(root) NOPASSWD: /usr/bin/systemctl restart relay, /usr/bin/journalctl
   ```

**在 Mac 上**，到**系统设置 › 通用 › 共享**打开**远程登录**，按上面的内容手动写 `/etc/ssh/beacon_ca.pub` 和 `/etc/ssh/sshd_config.d/beacon.conf`。用**用户与群组**（或 `sysadminctl -addUser`）创建账号，用 `launchctl kickstart -k system/com.openssh.sshd` 重启 sshd。

**OpenSSH 9.8 及以上**：在 `beacon.conf` 开头、`Match` 那一行之前加上 `PerSourcePenaltyExemptList 203.0.113.7`，地址换成中心的来源地址。然后检查配置并重新加载 sshd。

其他选项和命令：

- `-user` 指定 `beacon` 以外的账号。只有人或主机上的 `beacon` 命令能设置、修改它，只有主机上的 `beacon` 命令能指定 `root`。
- `-critical` 把机器标为核心机器（控制台里显示为*核心*）。只有所有者或主机上的 `beacon` 命令能标记、修改或移除核心机器。授权规则和凭据对核心机器同样有效（[机器访问](../reference/permissions.md#machine-access)）。
- `machine list` 列出所有机器；`machine add … -replace` 在重装系统后重新固定主机密钥。
- `machine remove NAME` 移除一台机器，会话记录仍然保留。机器上的 `/etc/ssh/beacon_ca.pub` 和 `Match User` 那一段也要删掉，防止有人重新添加后再登录。

**一台机器只能有一条记录。** 地址和另一台机器相同，或者主机密钥属于另一台机器时，Beacon 会拒绝添加（`machine.alias`）。

- 早期添加的机器只记录了固定的那一把主机密钥，用 `-replace` 重新添加后会补全其余的。
- 用别的机器的镜像克隆出来的机器，要先生成自己的主机密钥：`rm /etc/ssh/ssh_host_*; ssh-keygen -A`，再重新加载 sshd。
- Beacon 自己主机上的机器（回环、链路本地地址、`localhost`）只能在主机上用 `beacon machine add` 添加。

**在控制台里**，有 `machines:write` 并能访问全部机器的人可以在**机器**页完成同样的操作；只限定了部分机器的凭据不能修改任何机器（[修改机器](../reference/permissions.md#changing-machines)）。

- **添加机器**：填写名称；**连接方式**选**按地址连接**（`host` 或 `host:port`，需要时选**网关**）或 **NAT 后**（填写它的密钥）；再填账号（默认第一个是 `beacon`）、**机器分组**、标签、操作系统和备注。所有者还可以标为核心机器。
- **编辑**：可以修改备注、网关、分组、标签、数据库端口和操作系统，所有者还能修改核心标记。账号在机器详情的**账号**里添加、修改和移除。更换主机密钥或连接程序的密钥，要在主机上运行 `beacon machine add … -replace` 或 `beacon machine connector`。
- **移除**：确认后，这台机器上打开着的连接会关闭，会话记录保留。

Beacon 连不上的机器，可以由机器主动连到 Beacon（[NAT 后面的机器](#machines-behind-nat)），也可以经一台连得上的机器访问（[经网关的机器](#machines-behind-a-gateway)）。

### 从文件导入机器 {#import-machines}

准备一个 CSV 文件，每行一台机器（最多 500 行、1 MiB），第一行是列名：`name` 和 `address` 必填，`accounts`、`groups`、`labels` 和 `note` 可选。一个单元格里有多个值时用分号隔开；账号后面可以加冒号写备注。分组填写 ID、路径或不重复的名称。NAT 后面的机器，地址写 `connector`。

```csv
name,address,accounts,groups,labels,note
web-1,192.0.2.10,beacon;deploy:Deploys the site,Production / Web,env=prod;role=web,Serves www.example.com
nat-1,connector,beacon,Staging,env=staging,Behind NAT
```

```bash
docker cp machines.csv beacon:/tmp/machines.csv
docker exec beacon beacon machine import /tmp/machines.csv            # 检查每一行
docker exec beacon beacon machine import /tmp/machines.csv -commit    # 添加没有问题的行
```

- **先检查每一行**，不连接任何机器：名称、地址、账号、分组、标签，是否和其他机器或其他行冲突，以及你是否有权添加。
- **`-commit` 添加没有问题的行**，每批二十台，处理和 `machine add` 一样（15 秒内固定主机密钥，记入操作日志）。有问题的行不会导入；某台机器连不上，不影响其他机器。
- **每台添加的机器都会列出还要做什么**：以 root 身份运行的配置，或者连接程序的密钥和配置。

在控制台里，点**机器**页**添加机器**旁边的**从 CSV 导入**。REST：`POST /api/v1/machines/import`（`?commit=true` 才添加）。

## 检查机器 SSH {#check-machine-ssh}

重新加载 sshd 后，在机器详情里点**检测 SSH**（`POST /api/v1/machines/{name}/check`）。这需要 `machines:ssh`（普通用户或更高角色），并且能访问这台机器。Beacon 检查连接路径、固定的主机密钥和自己的证书，不会打开 shell，结果带有代码（`connector_disconnected`、`host_key_mismatch`、`authentication_incomplete` 等）。检测以 `machine_ssh_check` 记入操作日志。

- **检测 SSH** 检查默认账号（或你能用的第一个账号）；**账号**里每个账号的 **…** 菜单中的**检测 SSH** 只检查这一个账号（`?account=deploy`）；**检测全部账号**逐个检查你能用的账号（`?all=true`）。
- 要检查多台机器，在**机器**页勾选后点上方栏里的**检测 SSH**，每次 5 台。这还需要 `machines:write`。

**Beacon 也会定期检查每台机器**，频率由**堡垒机 › SSH 访问**里**连通性检测**的**间隔**决定（`ssh.connectivity_check`：`5m`，即默认值，`15m`、`1h` 或 `off`）。默认只检查默认账号；**检测的账号**（`ssh.connectivity_accounts`）设为 `all` 时检查每个账号。每次检查 8 台，访问暂停期间不检查，也不记入操作日志。每次检查都会在机器的 sshd 日志里留下一次登录（key ID 为 `for beacon via schedule`）。通过 Beacon 成功登录某个账号，也算这个账号的一次检查通过。

有 `machines:write` 的人可以在**机器**页的**最近检测**列看到结果（**就绪**、停在哪一步，或**未检测**），并按结果筛选，包括**有账号失败**。机器详情里有每个账号的结果和历史：连续相同的结果合为一格，显示最近 30 格。`GET /api/v1/machines` 和 `list_machines` 在 `connectivity` 里返回结果，也可以按它筛选（[REST API](../reference/api.md#machines-and-sessions)）。

显示**机器 SSH 已就绪**后，接着[以自己的身份连接](#connect-as-yourself)，检查你自己的密钥。没有就绪时：

- **登录失败**（`authentication_incomplete`）：检查机器账号、`TrustedUserCAKeys` 和 sshd 日志。
- **主机密钥已变**（`host_key_mismatch`）：先核对机器的指纹，再更新固定的密钥。
- **NAT 后**：确认连接程序转发到了正确的 sshd 端口。
- **经网关**：结果会说明哪一跳失败（[经网关的机器](#machines-behind-a-gateway)）。
- **Telnet 设备**：改用**检测连接**（[Telnet 设备](#telnet-devices)）。

使用其他账号时，`machine.auth_refused` 表示机器拒绝了 Beacon 为这个账号签发的证书：机器上没有这个账号，或者 sshd 没有为它信任 Beacon 的 CA（[添加机器](#add-a-machine)）。`machine.unreachable` 表示 Beacon 连不上机器；经网关时，消息会说明哪一跳失败。

## 以自己的身份连接 {#connect-as-yourself}

**在浏览器里**，点机器详情里的**连接**，会以你能用的第一个账号打开这台机器，不需要你自己的密钥。使用本地客户端时，没有密钥就[用令牌连接](#connect-with-a-token)；有密钥就按下面的步骤使用自己的 `ssh`、`scp` 和 `rsync`：

1. **登记密钥**（普通用户或更高角色）：打开**我的账号 › SSH 密钥 › 添加 SSH 公钥**。还没有密钥时，先生成一把：

   ```bash
   mkdir -p -m 700 ~/.ssh
   ssh-keygen -t ed25519 -f ~/.ssh/beacon-personal
   ```

   只登记 `~/.ssh/beacon-personal.pub`。一把密钥只属于一个身份，Agent 要另用一把。

2. **复制 `Host` 配置。** 在**机器**页打开 `edge-1`。填写了 SSH 服务的公开地址（`ssh.public_address`）时，详情的**接入**里会显示 **SSH 配置**：

   ```
   Host edge-1
     HostName ssh.example.com
     Port 17002
     User edge-1
     HostKeyAlias beacon
     SendEnv BEACON_RUN BEACON_REASON
   ```

   把它放进 `~/.ssh/beacon-personal.conf`，再加上指定密钥的两行：

   ```
     IdentityFile ~/.ssh/beacon-personal
     IdentitiesOnly yes
   ```

3. **信任 SSH 服务的主机密钥。** 在 `~/.ssh/known_hosts` 里加一行：`beacon` 加上中心上 `beacon ssh status` 打印的密钥（`beacon ssh-ed25519 AAAA…`）。`GET /api/v1/machines/edge-1` 返回的 `known_hosts` 就是这一行。
4. **连接**：`ssh -F ~/.ssh/beacon-personal.conf edge-1 hostname`。

在**我的账号 › SSH 密钥**里移除一把密钥，会关闭用它打开的连接，它也不能再登录。

## 用令牌连接 {#connect-with-a-token}

没有自己的密钥，或者客户端不带密钥（FileZilla、WinSCP、数据库工具的 SSH 隧道）时，生成一个**连接令牌**：它是一台机器上一个账号的密码，任何 SSH 客户端都能用。

1. **生成令牌。** 点机器详情里的**获取连接令牌**，或在已打开的终端里从工具栏的 **…** 菜单选择它。这需要普通用户或更高角色，以及允许你使用这台机器的授权规则。选择账号、有效期（15 分钟、1 小时、8 小时或 24 小时）和可登录次数（一次、最多 10 次或最多 100 次），再点**生成连接令牌**。最近没有登录过时，Beacon 会要求再输入一次密码。
2. **复制。** 用户名（`deploy@edge-1`）、密码（`lbc_…`）和可以复制的命令只显示一次：

   ```bash
   ssh -p 17002 -o PubkeyAuthentication=no deploy@edge-1@ssh.example.com
   sftp -P 17002 -o PubkeyAuthentication=no deploy@edge-1@ssh.example.com
   scp -P 17002 -o PubkeyAuthentication=no FILE deploy@edge-1@ssh.example.com:/tmp/
   ssh -p 17002 -o PubkeyAuthentication=no -N -L 5433:127.0.0.1:5432 deploy@edge-1@ssh.example.com
   ```

   `-o PubkeyAuthentication=no` 让客户端不先尝试你的密钥。没有设置 SSH 服务的公开地址时，只显示用户名和密码。
3. **登录。** 客户端要求输入密码时粘贴进去（OpenSSH 的提示是 `Connection token:`）。第一次连接时，核对控制台显示的主机密钥指纹，或者加入它给出的 `known_hosts` 行。

连接令牌的限制：

- **只对应一个用户名。** 令牌只能以 `ACCOUNT@MACHINE` 登录：不能只写机器名，不能换账号，也不能打开机器菜单。
- **会话记在你名下**，并写明令牌（`connect:ID`）。授权规则不再允许你使用这台机器时，连接会关闭。
- **有效期短。** 第一次登录必须在 5 分钟内。之后可以按你选的次数登录（客户端会打开多个连接），直到过期（默认 1 小时）；过期时，用它打开的连接也会关闭。
- **可以吊销。** 在**我的账号**的**连接令牌**下点**吊销**，会结束一个令牌，并关闭用它打开的连接。退出其他设备、修改密码或停用账号，也会结束令牌。
- **限制失败次数。** 10 分钟内登录失败 20 次，这个来源地址会被拒绝，正确的令牌也不能登录。登录日志记录每一次尝试，方式为**连接令牌**。
- **留有记录。** 操作日志记为 `connection_token_create`、`connection_token_use` 和 `connection_token_revoke`；生成和吊销时会通知告警群。
- **只给人使用。** Agent 和令牌申请时会得到 `auth.person_required`。

REST：`/api/v1/connection-tokens` 上的 `POST`、`GET` 和 `DELETE`（[REST API](../reference/api.md#machines-and-sessions)）。

## 授权 Agent {#give-an-agent-access}

用 OAuth 登录的交互式 Agent 不需要 SSH 密钥就能使用 `run_command`。要使用自己的 OpenSSH 客户端，Agent 需要登记一把自己的密钥：[用自己的 ssh、scp 和 rsync 连接](../integrations/claude-code.md#connect-with-your-own-ssh-scp-and-rsync)。

后台运行的 Agent 在创建时登记公钥：

```bash
docker exec beacon beacon agent add claude-oncall -owner alice -preset oncall \
  -machines edge-1,edge-2 -ssh-key "ssh-ed25519 AAAA… agent@workstation"
```

`-machines` 为它单独建一条授权规则：写明机器，每台可带期限（`edge-1@72h`、`edge-1@2026-12-31`），或者写 `all`，包括以后添加的机器。不写时，它不能使用任何机器。之后用 `beacon agent machines NAME …` 修改。独立令牌的公钥和机器记在令牌上（`token ssh-key`、`token machines`）。规则见[机器访问](../reference/permissions.md#machine-access)；要按分组、标签或账号授权，见[授权规则](#access-rules)。

## 让 Agent 连上来 {#let-the-agent-connect}

有两种方式，使用相同的凭据：

- **使用它自己的 ssh。** `list_machines` 返回一段 `ssh_config` 和一行 `known_hosts`，供它的 `ssh`、`scp`、`sftp`、`rsync` 和 `ssh -L` 使用（[接入 Claude Code](../integrations/claude-code.md#connect-with-your-own-ssh-scp-and-rsync)）。
- **使用 Beacon 的工具。** `list_machines` 列出它能用的机器和账号，再用 `run_command`、`read_file`、`write_file` 和 `edit_file` 操作（[MCP 工具](../reference/mcp.md)）。每次工具调用都是一个单独的会话。

每条命令、每个 shell、每次传输、端口转发和工具调用都会记录成一个会话，保留时间由 `ssh.keep` 决定（默认 180 天）：

- **录像**：终端屏幕上显示的内容或命令的输出，是 `data_dir/recordings/` 下的 asciicast v3 文件，可以回放。
- **文字记录**：命令或工具的输入和输出；shell 则是每条命令和退出状态。
- **SFTP 和端口转发**：连接信息。
- **告警群**：同一个人或 Agent 在一台机器上的会话合并成一条消息，每个会话一行，附**回放**链接，登录后可以查看。

一份录像最多保存 16 MiB 的输出和命令的 `stdin`（二进制数据要转义，最多占六倍空间）。超过时，Beacon 会关闭会话，并在 stderr 上说明原因；工具调用返回 `ssh.recording_limit`。

- 这个上限适用于所有以命令方式运行的程序，包括 `rsync`、`scp -O`、通过 `ssh` 传输的 `tar`，以及 `git push`。
- 大文件请用 `scp` 或 `sftp` 复制：SFTP 只记录元数据，不保存文件内容。输出很长时，用 `head` 或 `grep` 截取。
- 录像无法写入时，会话也会关闭（`recording_failed`；工具调用返回 `ssh.evidence_unavailable`）。此前录下的内容会保留，标为 `truncated`。
- Beacon 停止时仍打开的会话会被关闭，记录照常保存，标为**已中断**（`stopped` 为 `interrupted`）。Beacon 崩溃或被强制结束时，下次启动会补上会话的结束时间：已录下的部分保留，标为 `truncated`，没有文字记录。

shell 的命令列表取自屏幕内容，bash 4.4 及以上还依据输出里的标记，而任何程序都能打印这种标记，所以只供参考（`commands_advisory`），以录像为准。在 `dash` 等没有行编辑功能的 shell 里，编辑器或分页程序正在退出时输入的命令可能不在列表里，输入到该程序里的一行也可能被列为命令。

## 授权规则 {#access-rules}

一台机器有以下信息：

- **账号**：Beacon 用证书登录的账号，每个带一句备注（`deploy`：部署网站）。第一个是默认账号。用 `beacon machine add` 或 `set` 的 `-accounts deploy:deploys` 设置；打印出来的配置只为这些账号信任 Beacon 的 CA。
- **标签**，例如 `env=prod`。
- **机器分组**：树状结构（`Production / Databases`），一台机器可以属于多个分组。

**批量修改机器**：在**机器**页勾选机器，用上方操作栏的**在终端中打开**（每台一个标签页）或**修改机器**：

- **机器分组**（也可以新建）、**标签**和**备注**：添加、移除或设置。
- **账号**：添加一个带备注的账号，或移除一个账号。已有这个账号的机器保持不变，每台机器至少保留一个账号。添加的账号必须在每台机器上存在，并且机器为它信任 Beacon 的 CA（**安装脚本**）。
- **移除**：需要确认。

API 是 `POST /api/v1/machines/bulk`，MCP 里是带 `machines` 的 `save_machine`、带 `names` 的 `remove_machine`。每台机器都单独检查、单独生成版本、单独记入操作日志。核心机器只有所有者能改，账号只有人能改；期间被别人改过的机器不会修改。

**授权规则**决定谁能以哪些账号使用哪些机器。规则可以给人、用户组、所有人、Agent 或令牌；按名称、分组、标签选择机器，或选择全部机器（包括核心机器）；还可以限定账号和有效期（`-from`、`-until`），或停用。

规则允许的使用方式包括：shell、命令（`ssh HOST COMMAND`、`run_command`、作业）、文件（SFTP、`scp`、`rsync`、文件工具和文件管理）、端口转发，以及在规则选中的 [Kubernetes 集群](kubernetes.md)上使用 `kubectl`。有多条规则时，权限是这些规则的总和（[授权规则](../reference/permissions.md#access-rules)）。列表和表单会指出：哪条规则已经给了其中的人更多权限，以及谁的角色不能连接。

```bash
docker exec beacon beacon machine group add Production
docker exec beacon beacon machine group put production edge-1 edge-2
docker exec beacon beacon access add -name "Ops deploy" -subjects group:ops,agent:claude-oncall \
  -machines group:production -accounts deploy
docker exec beacon beacon access reach agent:claude-oncall
```

- **Agent** 只能使用它自己的规则和所有者的规则都允许的机器。
- **查看谁能使用一台机器**：`beacon machine who edge-1`，或机器详情里的**授权用户**。
- **查看某人能使用什么**：`beacon access reach`，或在**授权规则**页的**授权对象**里选择他（`GET /api/v1/access?subject=user:bob`）。再在**可使用**里选择一台机器，可以看到是哪些规则允许他使用。
- **经网关的机器**：只需要这台机器的权限，不需要网关的权限。

用 SSH 客户端登录堡垒机：

- `ssh -p 17002 deploy@edge-1@beacon.example.com`（或 `-l deploy@edge-1`）以 `deploy` 登录；只写机器名时，以规则允许的默认账号登录。
- `ssh -p 17002 alice@beacon.example.com`（用你自己的名字）打开机器**菜单**：输入文字搜索，用方向键或编号选择，按 Enter；有多个账号时再选账号。`q`（没有输入内容时）或 Ctrl-D 退出。不带终端并加上 `list` 时，打印机器列表和每台的连接方式。

### 发现账号 {#discover-accounts}

在机器详情的**账号**里点**发现账号**，会列出机器上已有的用户，不会改动机器。

- **读取方式**：以你能用的默认账号运行 `getent passwd || dscacheutil -q user || cat /etc/passwd`（在 Linux 上先从 `/etc/login.defs` 读取 `UID_MIN`），并记录成一个会话。
- **系统用户**默认隐藏，勾选**显示系统用户**才会列出：UID 小于 `UID_MIN` 的用户（没有这个值时为 1000，macOS 上为 500），root 除外；`nobody`；使用 `nologin` 这类 shell 的用户。
- **添加**：能修改这台机器的人勾选用户，再点**添加账号**。修改会记入操作日志（`machine_update`）并同步到告警群。`root` 不能勾选，只能用主机上的 `beacon machine` 添加。机器的配置必须为每个新账号信任 Beacon 的 CA。

API：`GET /api/v1/machines/{name}/users`（需要 `machines:ssh`，并能访问这台机器）；MCP 里是带 `users` 和机器名的 `list_machines`。之后用 `POST /api/v1/machines/bulk` 和 `add_accounts` 添加账号。Telnet 设备不支持（`machine.telnet`）。

## 会话 {#sessions}

**实时观看和结束会话。** 会话进行中可以实时观看（在控制台，或 `GET /api/v1/sessions/{id}/live`）。有 `machines:write` 且能看到这个会话的人可以结束它，并填写原因（会话详情里的**结束会话**，或 `beacon ssh terminate SESSION -reason TEXT`）。打开会话的一方可以用 `POST /api/v1/sessions/{id}/terminate` 结束它。记录里会写明是谁结束的、原因是什么。

**共享**带终端的会话：别人从浏览器加入，可以只观看，也可以观看并输入。

1. **共享**：会话的使用者在终端工具栏点**共享**；有 `machines:write` 且能看到这个会话的人，在实时观看页共享。
2. **选择**某一个人，或一个任何已登录 Beacon 的人都能打开的链接（只显示一次，只保存 SHA-256）；**观看**或**观看并输入**；有效期 10 分钟到 24 小时，不会超过会话本身。
3. **加入**：在**会话**页的**共享给我的**里打开。只有人能加入，Agent 和令牌不能。

REST：`POST /api/v1/sessions/{id}/shares`，带 `person` 或 `link`、`mode`（`watch` 或 `type`）和 `minutes`。

共享不会超出对方自己的权限：要加入，对方必须能看到这个会话；要输入，对方的授权规则还必须允许他以会话的账号使用这台机器，否则只能观看。权限收回后，对方会被移出会话。**移除**会让一个人离开，并且不能再通过任何共享加入；**结束共享**会让通过这次共享加入的人离开。

录像会标出每次加入、离开和换人输入（`beacon: input from NAME`），命令的 `by` 写明是谁输入的。操作日志记为 `ssh_share`、`ssh_share_join`、`ssh_share_leave`、`ssh_share_remove` 和 `ssh_share_end`，并通知告警群。

**命令记录。** 每条命令都有一条记录（时间、操作人、机器、账号、命令、退出码；没有运行的，写明原因），可以跨会话搜索；经端口转发以明文发往数据库的每条 SQL 语句也有记录（[连数据库](#databases)）。

- 按开始时间排列，新的在前。正在运行的命令排在最上面。
- 可按时间（默认最近 7 天）、用户、机器、账号和类型筛选，**仅失败**列出退出码不是 0 或有错误的命令。
- 行内的**回放**从这条命令处打开会话的录像；会话还在进行时是**观看**。点击一行展开命令的输出。
- 作业的命令用**类型** › **作业**列出；Beacon 为自己的页面执行的命令（读取机器的用户、Pod 的文件）用接口参数 `kind=beacon` 列出。概览上的命令数也不含这两类。
- 会话已删除的记录仍然保留，没有输出和录像。

在终端里输入的每一行是一条记录，内容以屏幕上显示的为准，包括 Tab 补全和从历史中调出的文字。

- **在其他程序里**（如 `sudo -i`、再次 `ssh`、`mysql`、`python3`）输入的每一行也是一条记录，`within` 是所在的命令。在 shell 里再启动一个提示符相同的 shell 时无法区分两者，里面的行没有 `within`；外层是机器自己的 bash 4.4 及以上时不受影响。
- **跨多行的命令**（heredoc、未闭合的引号、循环）是一条记录。
- **退出码**需要机器自己的 bash 4.4 及以上。其他 shell（包括 RHEL 7 的 bash 4.2）、其他程序里和 Telnet 设备上没有退出码。
- **不生成记录**的有：输入时不回显的内容（如密码）、`vi` 和 `less` 里的按键、用 <kbd>Ctrl</kbd>+<kbd>C</kbd> 放弃的行、空行。
- **录像**只有屏幕上显示的内容，不记录按键，所以不含在 `sudo` 提示处输入的密码。在提示出现之前就输入的密码可能显示在屏幕上，这时录像里会有。不分配终端的命令，`stdin` 保存在文字记录里，包括经管道传入的密码（如 `ssh web sudo -S id`）。
- **不分配终端的 shell**（`ssh -T web-01` 或 `ssh web-01 <<EOF`）收到的全部内容保存在文字记录里，包括密码。其中每一行都有命令记录，没有退出码，直到第一条可能读取后续输入的命令为止，例如 `sudo -S`、`mysql` 或脚本。这条命令之后的各行只在文字记录里。
- **超过 4,000 个字符的命令**，记录里保留开头和结尾，并注明中间省略了多少个字符。

**文件传输。** 每次传输文件（SFTP 操作、`scp`、`rsync`、文件工具）都有一条记录，写明方向、路径、大小和结果（被 Beacon 拒绝时为 `denied`）。命令记录和文件传输的保留时间与会话相同。

通过 SFTP 做的这些操作也有记录：

- 新建、重命名和删除文件或目录；
- 设置文件的权限、所有者、大小和修改时间。客户端上传文件时一并设置的（`put -p`、`scp -p`、WinSCP、FileZilla）写在这次上传的记录里，按路径设置的大小除外；
- 创建软链接和硬链接；
- 由机器自己完成的复制（`sftp` 里的 `cp`）。

列目录和读取属性没有记录。OpenSSH 的 `sftp` 和 `scp` 用不到的 SFTP 请求和扩展会被拒绝，提示 *not supported*。

通过工具写入，或经 SFTP、`scp` 上传的文件，会记录修改前后的 SHA-256 和差异（[文件变更](reconstruct.md#files)）。每条命令的输出可以单独读取（[一条命令的输出](reconstruct.md#output)）。

**会话**、**命令记录**和**文件传输**页的**导出 CSV** 下载当前筛选出的行，最新的在前，最多 10,000 行（更多时请缩小筛选范围）。脚本在列表接口上加 `format=csv`。以 `=`、`+`、`-` 或 `@` 开头的单元格前面会加一个单引号。

**作业**在多台机器或一个分组的机器上执行同一条命令，最多 100 台，每次 10 台，每台都有会话记录。用**堡垒机 › 快捷命令**，或带 `machines` 的 `run_command` 启动。`run_command` 带 `background` 时立即返回；`get_job` 返回每台机器的输出，也可以停止作业。

### 向多台机器发送文件 {#send-a-file}

**堡垒机 › 发送文件**上传一次文件（最大 64 MiB），由 Beacon 通过 SFTP 写到所选每台机器（或某个分组的机器）的同一路径，每次 10 台。

- 以 `/` 结尾的路径是目录，文件保留原名；目录不存在时会创建。
- 每台机器都按授权规则检查，使用所选账号（或机器的默认账号）。发送者没有权限的机器会失败，不影响其他机器。
- 整体是一个作业，列出每台机器的结果、文件大小、SHA-256 和路径。

REST：`POST /api/v1/jobs/files?path=/etc/app/&machines=web-1,web-2`，请求体是文件本身。

### 作业管理 {#scheduled-jobs}

在**快捷命令**里点**保存为作业**，或在**堡垒机 › 作业管理**里点**添加作业**，保存一条命令和执行它的机器，之后手动执行或按计划执行。作业可以每隔若干分钟运行一次，或按某个时区的五字段 cron 表达式运行（`30 3 * * *` 加 `Asia/Shanghai` 是当地每天 03:30）。作业的 **…** 菜单里有**立即执行**、**启用**和**停用**，每次执行都在**执行历史**里，**触发方式**写明是手动执行、计划还是告警。只有人能设置。

- 作业以创建者的身份运行，只在创建者仍能使用的机器上运行：保存时检查一次，每次运行时再检查一次。创建者已经不能运行作业时，这次运行会被拒绝，留下记录并通知告警群。
- 同一个作业同时只有一次执行，不论由什么触发；到了时间而上一次还没结束时，跳过这一次。
- 迟到不超过 2 分钟的执行仍会开始，例如重启之后；错过更久的不会补跑。
- 只有创建者能修改运行的内容；有 `machines:write` 的人能看到所有人的作业，可以启用、停用或移除其中任何一个。

REST：`/api/v1/job-schedules`。

### 指明 Agent 运行 {#run}

Agent 用自己的 `ssh`、`scp`、`sftp` 或 `rsync` 时，可以写明这次操作属于哪次 Agent 运行、原因是什么：

```bash
ssh -o SetEnv=BEACON_RUN=0cdfbada62dd/9f3c -o SetEnv="BEACON_REASON=restart the stuck relay" web-1 'systemctl restart relay'
```

- **`BEACON_RUN`** 是通知 Agent 时给出的 `ALERT/DELIVERY`（`beacon-oncall` 会设置），或者 Agent 自己的 ID：字母、数字、`-`、`_` 和 `.`。格式不对时不会记录，`ssh` 会说明原因。
- **`BEACON_REASON`** 是一行文字，会经过清理，超过 500 个字符时截断。
- Beacon 给出的 `ssh_config` 配置段里有 `SendEnv`，会从环境里发送这两个变量；使用其他配置时，加上 `-o SendEnv="BEACON_RUN BEACON_REASON"`。端口转发使用同一连接上的会话最后给出的值。机器看不到这两个变量。

查看某次运行的记录：[还原事件经过](reconstruct.md)。

## 通过 Beacon 运行 Ansible {#ansible}

用自己的密钥，通过堡垒机运行自己的 `ansible-playbook`。Beacon 提供清单，不运行 playbook。

1. **获取清单。** `GET /api/v1/machines?format=ansible` 以 YAML 列出你能打开会话的机器：

   ```bash
   curl -fsS -H "Authorization: Bearer $BEACON_TOKEN" -o beacon.yml "https://beacon.example.com/api/v1/machines?format=ansible"
   ```

   ```yaml
   all:
     vars:
       ansible_host: ssh.example.com
       ansible_port: 17002
       ansible_remote_tmp: $HOME/.ansible/tmp
       ansible_ssh_common_args: -o HostKeyAlias=beacon -o SendEnv="BEACON_RUN BEACON_REASON"
     hosts:
       db-1:
         ansible_user: db-1
         beacon_accounts: [beacon]
         beacon_critical: true
       web-1:
         ansible_user: web-1
         beacon_accounts: [beacon, deploy]
     children:
       label_env_prod:
         hosts:
           db-1: {}
           web-1: {}
       production:
         hosts:
           web-1: {}
         children:
           databases:
             hosts:
               db-1: {}
   ```

   - 每台机器都通过 SSH 服务的公开地址连接（没有公开地址时返回 `ssh.no_public_address`）。`ansible_user` 是机器名，使用规则允许的默认账号；`account=deploy` 时以 `deploy@web-1` 登录。
   - 分组来自机器分组（用 ID，`-` 写成 `_`）和标签（`label_KEY_VALUE`）；`beacon_accounts` 和 `beacon_critical` 描述每台机器。
   - 机器列表的筛选条件同样可用：`?format=ansible&group=production` 只返回一个分组。
   - `ansible_remote_tmp` 把临时文件放在账号自己的主目录里；不设置时，Ansible 会在主目录里留下一个 `~web-1` 目录。
   - Telnet 设备不在清单里。MCP 里用带 `ansible: true` 的 `list_machines`，返回 `ansible_inventory`。

2. **信任 SSH 服务的主机密钥**，只需要做一次：把清单注释里的那一行 `beacon ssh-ed25519 AAAA…` 加到 `~/.ssh/known_hosts`。

3. **编写 `ansible.cfg`**，指定你的密钥并打开 pipelining：

   ```ini
   [defaults]
   inventory = beacon.yml
   private_key_file = ~/.ssh/beacon-agent

   [ssh_connection]
   pipelining = True
   ```

   打开 pipelining 后，一个任务通常只有一个会话，模块和参数会作为 `stdin` 保存在文字记录里。`ControlMaster` 和 `ControlPersist` 不要改。

4. **运行**，并写明这次运行：

   ```bash
   BEACON_RUN=deploy-20261206 BEACON_REASON="roll out the new motd" ansible-playbook site.yml
   ```

清单里的 `SendEnv` 会随每个会话发送 `BEACON_RUN` 和 `BEACON_REASON`（[指明 Agent 运行](#run)）。在时间线上用 `run=deploy-20261206` 筛选，会按顺序列出这次运行的操作（[还原事件经过](reconstruct.md#run)）。

授权规则不再允许使用某台机器、访问暂停或会话被结束时，对应的任务会以不可达失败。

`become` 通过 `sudo` 运行，账号能做什么由机器的 `sudoers` 决定。

## 连数据库 {#databases}

要让 Beacon 保存数据库的登录信息，并在使用 TLS 时也记录每条语句，见[数据库](databases.md)。这一节的方式适用于任何数据库：经一台机器把端口转发到数据库，登录信息由客户端持有。

```bash
ssh -p 17002 -N -L 5433:127.0.0.1:5432 db-1@beacon.example.com
psql "host=127.0.0.1 port=5433 user=app dbname=appdb sslmode=disable"   # 也可以让 DBeaver、DataGrip 或任何客户端连 127.0.0.1:5433
```

转发需要你能访问那台机器，并记录成一个会话。暂停访问、结束会话或授权规则变化，都会关闭转发。

**SQL 语句。** Beacon 读取经过的 PostgreSQL 或 MySQL（以及 MariaDB）协议，不改动数据。客户端发出的每条语句都有一条类型为 `sql` 的命令记录，带有客户端给出的数据库和用户。在会话页（最近 1,000 条）或**命令记录**（**类型** › **SQL**，`GET /api/v1/commands?kind=sql`）里查看。

- **读取哪些端口**：机器上声明的端口，不论转发到哪台主机（**编辑**里的**数据库端口**、`PATCH /api/v1/machines/{name}` 和 `save_machine` 的 `databases`，或 `beacon machine set db-1 -databases 5432=postgres,6432=postgres`）。没有声明任何端口时，5432 按 PostgreSQL 读取，3306 按 MySQL 读取。其他端口只转发，不读取。
- **记录什么**：简单查询和预备语句，按发送时的原样记录（预备语句只记录一次，并标明）。在 MySQL 里，`USE` 会改变之后记录的数据库，不论服务器是否接受。超过 16 KiB 的语句会截断，并加上标记。
- **不记录什么**：登录过程、绑定到参数的值、MySQL 的查询属性、`COPY` 和 `LOAD DATA LOCAL INFILE` 的数据。设置密码的字面量（`PASSWORD '…'`、`IDENTIFIED BY '…'`）能识别时记成 `'***'`；写在语句其他位置的机密会按原样记录。

遇到以下情况，Beacon 会停止读取，但继续转发：连接加密（TLS 或 GSSAPI）、连接压缩（MySQL）、协议不符、必须完整读取的消息超过 1 MiB（更长的语句会截断后记录），或者 Beacon 处理不过来。会话页会说明原因。

语句无法写入 Beacon 的数据库时（例如磁盘已满），会再试一次。仍然失败时，转发继续，会话页会注明部分语句未能保存（`database.unrecorded` 为 `write_failed`）。

服务器提供 TLS 时，大多数客户端都会使用。要让 Beacon 读到语句，PostgreSQL 用 `sslmode=disable`，MySQL 用 `--ssl-mode=DISABLED`。SSH 只加密到这台机器为止，所以只有在机器到数据库之间的网络可信，或者数据库就在这台机器上时，才这样做。

Beacon 只记录语句，不会拒绝语句。如果每条语句都必须留下记录，请开启数据库自己的日志（`log_statement`、MySQL 的审计插件）。只给 Agent 使用权限够用的账号。

## 暂停访问 {#pause-or-stop-one-agent}

`beacon ssh pause`，或**堡垒机 › SSH 访问**里的**暂停全部 SSH 访问**，会立即关闭所有会话，并拒绝新的会话，直到运行 `beacon ssh resume` 或点**恢复 SSH 访问**。停用某一个 Agent，见[暂停访问](stop.md)。

移除或重新添加机器、移除登录用的账号，或授权规则不再允许使用这台机器时，这台机器上打开着的连接会关闭。

## NAT 后面的机器 {#machines-behind-nat}

Beacon 连不上的机器（在 NAT 后面、在只允许出站的防火墙后面），可以用自带的 OpenSSH 客户端主动连接 Beacon 的 SSH 服务（这个 ssh 进程称为连接程序），Beacon 再通过这条连接访问它的 sshd。

1. **在机器上以 root 身份**生成连接用的密钥：

   ```bash
   ssh-keygen -t ed25519 -N '' -C 'beacon connector edge-9' -f /etc/ssh/beacon_connect_key
   ```

2. **在中心上**登记 `/etc/ssh/beacon_connect_key.pub` 里的公钥：

   ```bash
   docker exec beacon beacon machine add edge-9 connector -key "ssh-ed25519 AAAA… beacon connector edge-9" -note "office NAS"
   ```

   你会看到 `added edge-9 as a connector machine (user beacon): it connects out to Beacon with ssh -R; …`，以及一段脚本，在机器上以 root 身份运行。脚本会配置 CA 和 `beacon` 账号，创建 `beacon-connector` 用户和一个带 `Restart=always` 的 systemd 单元。只有机器的 sshd 认识 `PerSourcePenaltyExemptList 127.0.0.1,::1` 时（OpenSSH 9.8 及以上）才写入这一行。sshd 不接受配置时，脚本停止，把 `beacon.conf` 恢复原样，不重新加载。

   主机密钥同样要固定：用 `-host-key` 给出，或者由 Beacon 在第一次连接时记下它的 Ed25519 密钥（记入操作日志并通知告警群）。机器没有 Ed25519 密钥时，必须由人或主机上的 `beacon machine` 给出主机密钥。第一个会话之前，Beacon 会记录机器的其余主机密钥（`machine_host_key`）；如果其中一把属于别的机器，或者给出的密钥不在其中，Beacon 会拒绝这台机器（`machine_host_key_refused`）。

   每台机器都要有自己的密钥，克隆出来的机器要重新生成一把。重新添加机器、更换密钥或改成由 Beacon 直接连接，都会关闭现有连接。

`machine list` 显示 `connector: true` 和 `connected`。连接程序断开时机器离线，使用会以 `machine.disconnected` 失败；Beacon 重启后，机器会在几秒内重新连接。连接程序的密钥只能以对应机器的身份登录，不能打开会话（[安全模型](../self-hosting/security.md)）。

## 经网关的机器 {#machines-behind-a-gateway}

一个网络里，Beacon 只能连接其中一台机器时，把这一台指定为其他机器的**网关**。Beacon 像 `ssh -J` 一样经网关访问其他机器，网关上不需要安装任何东西。

1. **添加网关**，和其他机器一样，按地址添加或在 NAT 后面添加。只支持一层：网关自己不能再经过网关。

2. **允许网关的账号转发。** Beacon 以网关的默认账号登录，网关的 sshd 必须允许这个账号做 TCP 转发（`AllowTcpForwarding yes`，即默认值，或 `local`）。要限制转发范围，在网关 `beacon.conf` 的 `Match User` 段里加上 `PermitOpen`，然后运行 `sshd -t` 并重新加载：

   ```
   Match User beacon
     TrustedUserCAKeys /etc/ssh/beacon_ca.pub
     AllowTcpForwarding local
     PermitOpen 10.0.0.12:22 10.0.0.13:22
   Match all
   ```

   `PermitOpen` 也会限制人在网关上用 `ssh -L` 打开的转发。网关的详情在**作为网关的机器**下列出经过它的机器，**接入**里的**安装脚本**会给出这些机器的地址。

3. **添加网关后面的每台机器**，填写它在网关所在网络里的地址（内网地址，或网关能解析的名称）：

   ```bash
   docker exec beacon beacon machine add db-1 10.0.0.12 -gateway edge-gw -note "orders database"
   ```

   你会看到 `added db-1 at 10.0.0.12:22 through the gateway edge-gw as beacon; its host key is …` 和这台机器的配置。手动运行配置，或点**运行安装脚本**（[添加机器](#add-a-machine)）。在控制台里，**网关**在**按地址连接**下面；REST 和 MCP 使用 `gateway`。

- **只看目标机器的权限。** 使用 db-1 只需要 db-1 的权限。连接网关时，Beacon 使用自己的证书，五分钟内有效，签给网关的默认账号，只能做端口转发。网关的 sshd 日志里有证书的 key ID，写明目标机器和为谁连接（`beacon 20261203-101500-3fa2c1 to db-1 (10.0.0.12:22) for alice via console`）。
- **会话只记在 db-1 上**，并写明网关（`gateway`）。
- **更换网关**：用 `beacon machine set db-1 -gateway edge-gw2`（`-` 表示不经网关）、**编辑**里的**网关**，或 API 里的 `gateway`。所需权限和修改这台机器相同（网关是核心机器时要所有者）。修改会生成版本并记入操作日志，经原网关打开的连接会关闭。固定的主机密钥不变，网关填错时会在握手时失败。
- **一台机器仍然只能有一条记录。** 同一网关后面的两台机器不能使用相同的地址，任何两台机器都不能使用相同的主机密钥，所以不能把网关自己的 sshd（`127.0.0.1:22`）再添加成一台机器。网关在 Beacon 自己的主机上时，只能在主机上用 `beacon machine` 指定。
- **使用中的网关不能移除**（`machine.gateway_in_use`）。
- **来源地址**（`ssh.source_addresses`）写在网关的证书上，不写在 db-1 的证书上（[系统设置](../reference/config.md#the-ssh-channel)）。

出问题时，错误信息和**检测 SSH** 会说明哪一跳失败：

| 检测 SSH | 错误里写的 | 查什么 |
| --- | --- | --- |
| `gateway_unreachable` | `the gateway edge-gw is unreachable` | 网关的地址、防火墙和 sshd，或者网关上的连接程序 |
| `gateway_host_key_mismatch` | `the gateway edge-gw did not show the host key pinned for it` | 重新固定之前，先核对网关的指纹 |
| `gateway_refused` | `the gateway edge-gw did not accept Beacon's certificate for beacon` | 网关的账号和它的 `TrustedUserCAKeys` |
| `gateway_forward_failed` | `the gateway edge-gw could not reach 10.0.0.12:22` | 网关上的 `AllowTcpForwarding` 和 `PermitOpen`，以及这个地址在它网络中是否正确 |
| `host_key_mismatch`、`authentication_incomplete` | `db-1 (through the gateway edge-gw) …` | db-1 本身，和其他机器一样 |

## Telnet 设备 {#telnet-devices}

交换机、路由器和较老的设备常常只支持 Telnet。把它添加为协议是 `telnet` 的机器，再把登录信息交给 Beacon。之后，人和 Agent 可以在控制台的终端里、通过堡垒机用 `ssh`，或用 `run_command` 和作业使用它的 shell，由 Beacon 代为登录。

**Telnet 不加密**，设备也没有主机密钥。网络路径上的任何人都能读到传输的内容，包括密码；Beacon 也无法确认这个地址上应答的就是这台设备。只在可信的网络里使用，或者经设备所在网络里的网关连接。

1. **添加设备**，最好经它所在网络里的网关连接（[经网关的机器](#machines-behind-a-gateway)）：

   ```bash
   docker exec beacon beacon machine add core-sw1 10.0.0.2 -protocol telnet -gateway edge-gw -note "core switch"
   ```

   你会看到 `added the Telnet device core-sw1 at 10.0.0.2:23 through the gateway edge-gw; …`。默认端口是 23。这一步不连接设备；网关的 sshd 必须允许默认账号转发到 `10.0.0.2:23`。在控制台的**添加机器**里选择**协议：Telnet，用于网络设备**；REST 和 MCP 使用 `protocol: telnet`。要修改协议，只能用 `-replace` 重新添加，保存的登录信息会被删除。

2. **填写登录信息。** 在设备的详情里，打开**账号**，点**设置登录信息**，为设备在 Beacon 里的某个账号（默认 `beacon`）填写用户名和密码。用命令行时，密码从标准输入或文件读取，不要写在参数里：

   ```bash
   printf '%s\n' 'the-device-password' | docker exec -i beacon beacon machine login core-sw1 -username admin -password-file -
   ```

   - **谁能设置**：只有能修改这台设备的人（能访问全部机器；核心设备要所有者）。REST：`PUT /api/v1/machines/{name}/accounts/{account}/login`。
   - **加密保存**：用主密钥加密，之后不再显示（API 只返回 `login_set`）。没有填写的字段保留已保存的内容；只要求密码的设备不需要用户名。
   - **更换网关后要重新填写**：更换设备的网关，或用另一个主机密钥重新添加网关，会删除登录信息。网关只换地址、主机密钥不变时会保留。
   - **删除登录信息**（`beacon machine login NAME -clear`，或 `DELETE`）会删除保存的内容。设置和删除都记入操作日志（`machine_login_set`、`machine_login_clear`）并通知告警群，不包含登录信息本身。

3. **检测设备。** 点**检测连接**（`POST /api/v1/machines/{name}/check`）。结果是 `ready`、`telnet_silent`（5 秒内没有收到内容）、`telnet_closed`、`unreachable`，或者网关的结果。它不能确认应答的是哪台设备。

4. **使用设备。** 在**机器**页的这一行或设备详情里点**连接**；Agent 运行 `ssh core-sw1`，或用 `run_command` 并指定 `machine: core-sw1`。

**Beacon 怎样登录。** Beacon 等设备停止输出后，用三个正则表达式匹配最后一行。这三个表达式可以和登录信息一起修改（**设备提示符**；`-login-prompt`、`-password-prompt`、`-shell-prompt`；`login_prompt`、`password_prompt`、`shell_prompt`）：

- 登录提示符（`(?i)(login|username|user name)\s*:\s*$`）：输入用户名；
- 密码提示符（`(?i)password\s*:\s*$`）：输入密码；
- shell 提示符（`[>#$%]\s*$`）：登录完成。

Beacon 无法登录时，`machine.telnet_sign_in` 说明原因：设备没有要求登录、拒绝了登录信息，或 20 秒内没有显示 shell 提示符；或者设备要求登录，而 Beacon 没有保存登录信息。没有保存登录信息时，人可以自己输入，Agent 只能使用不要求登录的设备。

使用规则：

- **授权和其他机器一样。** 设备的账号保存的是登录信息，不对应设备上的用户；授权规则可以按账号选中它。
- **只有 shell，没有文件操作。** 通过 `ssh` 运行命令、`scp`、`sftp`、转发、文件工具、文件管理、发送文件和**运行安装脚本**都会被拒绝，返回 `machine.telnet`。
- **在提示符处运行命令。** `run_command`（以及 `POST /api/v1/machines/{name}/run`）逐行输入并等待提示符，遇到分页提示（`--More--`）时输入空格。设备能关闭分页时请先关闭（第一行写 `terminal length 0`）。没有退出码：`exit_code` 是 null，作业的结果是 `done`。某一行在超时前没有等到提示符，运行就结束（`timed_out`）。`cwd` 和 `stdin` 会被拒绝。
- **记录方式和 SSH 会话一样。** 会话记录里有 `protocol: telnet` 和 `signed_in_as`，操作日志记为 `telnet_shell` 或 `telnet_exec`。输入的每一行都有一条命令记录，带输出，没有退出码。
- **不显示保存的密码。** 设备把密码打印回来时，Beacon 会先换成 `********`，再显示和记录。
- **不记录人输入的密码。** 以下情况，Beacon 把一行当作密码：在密码提示之后（`Password:`、`PIN:`、`Enable secret:`，以及中文的“密码”“口令”等）、紧跟在登录提示之后（用户名和密码一起粘贴），或者设备隐藏了回显。这样的一行不进入录像，也不生成命令记录。
- **终端**是 `xterm-256color`；`run_command` 使用 500×200。

**限制。** Beacon 只能根据提示判断一行是不是密码：

- 在提示出现之前输入的密码（紧跟在用户名之后的除外），或者提示里没有提到密码、设备也不隐藏回显时输入的密码，会被记录。
- 伪装的密码提示（以 `Password:` 结尾）会让之后输入的行不被记录，但设备打印回来的内容仍会记录。隐藏的一行到回车时结束，超过 1 KiB 后不再隐藏。
- 保存的密码短于四个字符时不会遮盖；输出的结尾像提示符时，命令的输出可能提前结束。

请使用网关。密码可能被记录过，或经过了不可信的网络时，请更换设备密码。

Telnet 设备按地址或经网关访问（网关可以在 NAT 后面），不运行连接程序，也不能作为网关。名称解析到 Beacon 自己主机的设备会被拒绝，除非在主机上用 `beacon machine` 添加。登录信息和设备保存在一起，不在密码库里。

## 检查一下 {#check-it}

1. **让 Agent 运行一条命令：**

   ```
   ssh -F ~/.ssh/beacon-claude-code.conf edge-1 hostname
   ```

2. **查看记录。** 打开控制台的**命令记录**（`/workspace/commands`），或调用 `list_sessions`。记录可以**回放**，并写明人和 Agent，例如 `alice / claude-code`。

登录被拒绝时，按[Agent 连不上机器](../self-hosting/troubleshooting.md#the-agent-cannot-reach-a-machine)里的消息处理。操作日志把拒绝记为 `ssh_refused`，同一身份、机器和原因每分钟记录一次。

## 下一步 {#next}

- [授权 Agent 处理告警](on-call.md)
- [控制台](console.md)
- [暂停访问](stop.md)
