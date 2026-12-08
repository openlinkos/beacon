---
sourceHash: sha256-e4f162ba
---

# 给 Agent 一台机器

读完这一页，Agent 就能通过 Beacon 的 SSH 通道登上一台服务器，手里始终没有这台机器的密钥或密码。一次连接是这样的：

- Agent 用自己的密钥登录 Beacon；
- Beacon 检查它能不能连这台机器；
- Beacon 用一张只为这一次连接签发、五分钟有效的证书连上去；
- 每次会话都会记录连接人、目标和时间。

收回 Agent 的权限时，它打开着的连接立即关闭。

你需要：

- Beacon 已经运行。
- 一个预设为**值班**或**运维**的 Agent（它们给 `machines:ssh`），且其所有者的角色也允许（[邀请你的团队](people.md)）。

命令都在中心上执行。参考部署里是 `docker exec beacon beacon …`。

## 打开通道 {#turn-it-on}

Beacon 首次启动时生成通道的主机密钥和签发证书用的证书颁发机构（CA），两者都加密存在数据库里。`beacon serve` 在 `-ssh-listen` 上打开通道（参考部署是 `:17002`）；`-ssh-listen off` 则不开。

1. **说清从哪里连。** 在**设置 › SSH 通道**（或 `PATCH /api/v1/settings/ssh`）里填人和 Agent 连接的公开地址（`ssh.example.com:17002`）和会话保留多久（默认 180 天）。Beacon 的出口地址固定时，再填证书限定的来源地址（[系统设置](../reference/config.md#the-ssh-channel)）。
2. **开放端口并检查。** 通道是独立端口上的普通 SSH：直接开放，不要经过 HTTP 代理。然后 `beacon ssh status` 会显示：

   ```
   agents reach machines; the channel's host key is ssh-ed25519 AAAA…
   ```

**保管好 CA。** 持有它私钥的人能进入每一台信任它的机器。私钥从不离开数据库，由 `<data-dir>/master.key` 加密，所以同时拿到两者就拿到了 CA。备份它们，并像保管机器自己的密钥那样保管（[备份与恢复](../self-hosting/backup.md)）。通道保证什么，见[安全模型](../self-hosting/security.md)。

## 添加机器 {#add-a-machine}

1. **在中心上**写出机器名和地址。Beacon 按主机密钥的每种类型（Ed25519、ECDSA、RSA）各连一次 22 端口（或 `HOST:PORT`），有 Ed25519 密钥时固定它，其余的也记下，并打印机器上要做的配置：

   ```bash
   docker exec beacon beacon machine add edge-1 edge-1.example.net -note "Los Angeles edge node"
   ```

   你会看到：

   ```
   added edge-1 at edge-1.example.net:22 as beacon; its host key is SHA256:…
   On the machine, as root, if not done yet (Beacon's certificates are trusted for beacon alone):
     echo 'ssh-ed25519 AAAA… beacon-ca' > /etc/ssh/beacon_ca.pub
     ...
   ```

2. **在机器上以 root** 执行它打印的那些行：

   ```bash
   echo 'ssh-ed25519 AAAA… beacon-ca' > /etc/ssh/beacon_ca.pub   # machine add 打印的那一行；beacon machine ca 可以再打印一次
   printf 'Match User beacon\n  TrustedUserCAKeys /etc/ssh/beacon_ca.pub\nMatch all\n' > /etc/ssh/sshd_config.d/beacon.conf
   id beacon >/dev/null 2>&1 || useradd -m -s /bin/bash -p '*' beacon   # Beacon 证书里指定的账号
   systemctl reload ssh
   ```

   `Match User` 这一段只为这一个账号信任 Beacon 的 CA：其他账号（包括 `root`）的证书，机器自己就会拒绝。用 `-user` 添加的机器，这里写那个账号；在 Beacon 里改了账号后，用新账号重新执行这一行。确认 `sshd_config` 包含 `/etc/ssh/sshd_config.d/*.conf`，重新加载前先运行 `sshd -t`。Debian 和 Ubuntu 的服务名是 `ssh`，RHEL 等发行版是 `sshd`。

   **也可以让 Beacon 来做**：机器抽屉里**机器需要的设置**下的**替我设置**，供能修改这台机器的人使用（必须是人；核心机器要所有者）。

   - 提供一次能以 root 身份操作的登录信息：`root`，或能用 sudo 的账号，配上密码或私钥（sudo 另要密码时再填 sudo 密码）。
   - Beacon 登录，核对固定的主机密钥（不符就什么也不发送），以 root 执行这些行，重新加载 `ssh` 或 `sshd`，再检查机器 SSH。
   - 登录信息不保存。审计只记录谁设置了机器、用的是哪个账号。
   - REST：`POST /api/v1/machines/{name}/setup`；`machine.setup_failed` 会带上机器的回答。

3. **只给账号干活需要的权限。** 账号能做什么，才是真正的边界。比如在 `/etc/sudoers.d/beacon` 里写：

   ```
   beacon ALL=(root) NOPASSWD: /usr/bin/systemctl restart relay, /usr/bin/journalctl
   ```

**在 Mac 上**，到**系统设置 › 通用 › 共享**打开**远程登录**，前两行照写。用**用户与群组**（或 `sysadminctl -addUser`）建账号，用 `launchctl kickstart -k system/com.openssh.sshd` 重启 sshd。

**OpenSSH 9.8 及以上**：在 `beacon.conf` 开头、`Match` 那一行之前加上 `PerSourcePenaltyExemptList 203.0.113.7`，地址换成中心的来源地址。Beacon 的所有连接都从这个地址来。改完验证配置并重新加载 sshd。

其他选项和命令：

- `-user` 指定 `beacon` 以外的账号。只有人或主机上的 `beacon` 能设置或修改它，只有主机上的 `beacon` 能指定 `root`。
- `-critical` 把机器标为核心机器（控制台里显示为*核心*）。只有所有者或主机上的 `beacon` 能标记、修改或移除核心机器。规则和凭据到达它，和到达其他机器一样（[机器访问](../reference/permissions.md#machine-access)）。
- `machine list` 列出所有机器；`machine add … -replace` 在重装系统后重新固定主机密钥。
- `machine remove NAME` 移除一台机器，会话记录仍然保留。在机器上也删掉 `/etc/ssh/beacon_ca.pub` 和 `Match User` 那一段，免得有人重新添加它再访问。

**一台机器，一条记录。** 不论谁来添加，Beacon 都拒绝在另一台机器的地址上、或用另一台机器名下的主机密钥添加机器（`machine.alias`）。

- 一台机器名下有它添加时出示的每一把主机密钥。Beacon 开始全部询问之前添加的机器，在用 `-replace` 重新添加之前，名下只有固定的那一把。
- 从别的机器镜像克隆出来的机器，在生成自己的主机密钥之前和原机共用：`rm /etc/ssh/ssh_host_*; ssh-keygen -A`，再重新加载 sshd。
- Beacon 自己主机上的机器（回环、链路本地地址、`localhost`）只能在主机上用 `beacon machine add` 添加。
- 启动时，Beacon 在日志里列出这项检查之前就被记录了两次的机器；把不该有的那条移除。

**在控制台里**，持有 `machines:write` 并能访问全部机器的人在**机器**页做同样的事；点名机器的凭据一台也改不了（[修改机器](../reference/permissions.md#changing-machines)）。

- **添加机器**填名字；Beacon 怎么连它：**通过地址**（`host` 或 `host:port`，需要时选**网关**）或 **NAT 之后：由它向外连接**（填它的密钥）；账号（默认第一个是 `beacon`）、**机器分组**、标签、操作系统和备注；所有者还可以标为核心机器。
- 有 `machines:write` 时，抽屉里的**机器需要的设置**显示命令打印的那些行。
- **编辑**可以改备注、网关、账号、分组、标签和操作系统，所有者还能改核心标记。更换主机密钥或连接器密钥，在主机上用 `beacon machine add … -replace` 或 `beacon machine connector`。
- **移除**会先确认：机器被忘掉，它上面打开的连接关闭，会话记录保留。

Beacon 连不进去的机器，要么由它向外连接（[NAT 后面的机器](#machines-behind-nat)），要么经一台连得上的机器访问（[经网关的机器](#machines-behind-a-gateway)）。

### 从文件导入机器 {#import-machines}

机器多时，放进一个 CSV 文件，一行一台，第一行是列名：`name` 和 `address`，需要时加 `accounts`、`groups`、`labels` 和 `note`。一个单元格里的多个值用分号隔开；账号后面可以加冒号写备注。分组写 ID、路径或不重名的名字。NAT 后面的机器，地址写 `connector`。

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

- **先检查每一行**，规则和添加机器时一样，不连接任何机器：名字、地址、账号、分组、标签，是否和别的机器或别的行冲突，以及你是否有权添加。
- **`-commit` 添加没有问题的行**，一次二十台，每台都和 `machine add` 一样（15 秒内固定主机密钥，记入审计）。有问题的行不导入；连不上的机器只影响它自己。
- **每台添加的机器都说明还剩什么要做**：以 root 运行的配置（相同的只打印一次），或者连接器密钥和配置。聊天里整个文件只发一条消息。

控制台里是**机器 › … › 从 CSV 文件导入机器**，先列出有问题的行。REST：`POST /api/v1/machines/import`（`?commit=true` 才添加）。

## 检查机器 SSH {#check-machine-ssh}

重新加载 sshd 后，在机器抽屉底部点**检测 SSH**（`POST /api/v1/machines/{name}/check`）。需要 `machines:ssh`（值班或更高角色），并且能访问这台机器。Beacon 检查连接路径、固定的主机密钥和它的证书，不打开 shell。抽屉会说明停在哪一步、该查什么，并附上结果代码（`connector_disconnected`、`host_key_mismatch`、`authentication_incomplete` 等）。审计日志以 `machine_ssh_check` 记录，带上账号。

- **检测 SSH** 检查默认账号（或你能用的第一个）；**账号**里账号旁边的**检查**检查那一个（`?account=deploy`）；**以每个账号检测 SSH** 逐个检查你能用的账号（`?all=true`）。
- 多台机器时，在**机器**页勾选，再点栏里的**检测 SSH**：每次 5 台。

**Beacon 也会自己检查每台机器**，频率由**设置 › SSH 通道**里的 `ssh.connectivity_check` 决定：`5m`（默认）、`15m`、`1h` 或 `off`。它检查默认账号；`ssh.connectivity_accounts` 设为 `all` 时检查每个账号。每次 8 台，访问暂停期间不做，不打开会话，也不进审计日志。每次检查都在机器的 sshd 日志里留下一次登录（key ID 为 `for beacon via schedule`），所以可以调低频率或关掉。

结果显示在**机器**页的**连通性**列（**就绪**、停在哪一步的代码，或**未检查**），可以据此筛选，包括**有账号失败**。抽屉里每个账号显示自己的结果和一条历史（最多 50 段，30 天内）。`GET /api/v1/machines` 和 `list_machines` 以 `connectivity` 给出它，也可以按它筛选（[REST API](../reference/api.md#machines-and-sessions)）。你自己的**检测 SSH** 也会更新它；重新添加的机器从未检查开始。

**机器 SSH 已就绪**表示 Beacon 到机器的握手通过；接着[以自己的身份连接](#connect-as-yourself)，检查你自己的密钥。没有就绪时：

- **证书登录未完成**：检查机器账号、`TrustedUserCAKeys` 和 sshd 日志。
- **主机密钥不匹配**：先核对机器指纹，再更新固定的密钥。
- **NAT 之后**：确认连接器转发到了正确的 sshd 端口。
- **经网关**：检查会说明失败在哪一跳（[经网关的机器](#machines-behind-a-gateway)）。
- **Telnet 设备**改用**检测连接**（[Telnet 设备](#telnet-devices)）。

以其他账号使用时，`machine.auth_refused` 表示机器拒绝了 Beacon 为该账号签发的证书：机器上没有这个账号，或者 sshd 没有为它信任 Beacon 的 CA（[添加机器](#add-a-machine)）。`machine.unreachable` 表示 Beacon 连不上；经网关时，消息会说明是哪一跳失败。

## 以自己的身份连接 {#connect-as-yourself}

**在浏览器里**，点机器抽屉底部的**打开终端**，就以你能用的第一个账号在**终端**页打开这台机器，不需要你自己的密钥。没有密钥时，[用令牌连接](#connect-with-a-token)。有密钥时，用你自己的 `ssh`、`scp` 和 `rsync`：

1. **登记密钥**（值班或更高角色）：**我的账号 › SSH 密钥 › 添加 SSH 公钥**。生成一把：

   ```bash
   mkdir -p -m 700 ~/.ssh
   ssh-keygen -t ed25519 -f ~/.ssh/beacon-personal
   ```

   只登记 `~/.ssh/beacon-personal.pub`。一把密钥只属于一个身份，所以即使在同一台工作站上，Agent 也要另用一把。

2. **复制 `Host` 配置。** 在**机器**页打开 `edge-1`。设置了通道的公开地址（`ssh.public_address`）时，抽屉里显示**你自己的 ssh**：

   ```
   Host edge-1
     HostName ssh.example.com
     Port 17002
     User edge-1
     HostKeyAlias beacon
     SendEnv BEACON_RUN BEACON_REASON
   ```

   把它放进 `~/.ssh/beacon-personal.conf`，再加上选用你密钥的两行：

   ```
     IdentityFile ~/.ssh/beacon-personal
     IdentitiesOnly yes
   ```

3. **信任通道的主机密钥。** 在 `~/.ssh/known_hosts` 里加一行：`beacon` 加上中心上 `beacon ssh status` 打印的密钥（`beacon ssh-ed25519 AAAA…`）。`GET /api/v1/machines/edge-1` 返回的 `known_hosts` 就是这一行。
4. **连接**：`ssh -F ~/.ssh/beacon-personal.conf edge-1 hostname`。
5. **在记录里找到它。** 在**会话**里打开这条命令即可回放。操作人是你的用户名；Agent 的会话显示为 `人 / Agent`。

在**我的账号 › SSH 密钥**移除一把密钥，会关闭它的连接，并让它不能再登录。

## 用令牌连接 {#connect-with-a-token}

没有自己的密钥，或者客户端不带密钥（FileZilla、WinSCP、数据库工具的 SSH 隧道）时，生成一个**连接令牌**：一台机器、一个账号的密码，任何 SSH 客户端都能用。

1. **生成。** 机器抽屉底部（或**终端**页工具栏的 **…** 菜单）的**用自己的客户端连接**需要值班或更高角色，以及允许你使用这台机器的规则。选择账号、有效期（15 分钟、1 小时、8 小时或 24 小时）和可登录次数（一次、最多 10 次或最多 100 次），点**生成连接令牌**。你最近没登录过时，Beacon 会要求再输一次密码。
2. **复制。** 控制台只显示一次用户名（`deploy@edge-1`）、密码（`lbc_…`）和可复制的命令：

   ```bash
   ssh -p 17002 -o PubkeyAuthentication=no deploy@edge-1@ssh.example.com
   sftp -P 17002 -o PubkeyAuthentication=no deploy@edge-1@ssh.example.com
   scp -P 17002 -o PubkeyAuthentication=no FILE deploy@edge-1@ssh.example.com:/tmp/
   ssh -p 17002 -o PubkeyAuthentication=no -N -L 5433:127.0.0.1:5432 deploy@edge-1@ssh.example.com
   ```

   `-o PubkeyAuthentication=no` 让客户端不先去试你的密钥。这些命令需要通道的公开地址；没有时只给出用户名和密码。带表单的客户端填主机、端口、用户名和密码即可。
3. **登录。** 客户端要密码时粘贴进去（OpenSSH 的提示是 `Connection token:`）。第一次连接要信任通道时，核对控制台显示的主机密钥指纹，或者加入它给出的 `known_hosts` 行。

它是这样运作的：

- **只对应一个用户名。** 令牌只能以 `ACCOUNT@MACHINE` 登录：不能只用机器名，不能换账号，也不能打开菜单。
- **会话是你自己的。** 登录时和连接期间都按规则检查；规则改了、不再给你这台机器，连接就关闭。会话以你的名字记录，并写明令牌（`connect:ID`）。
- **寿命短。** 首次登录必须在 5 分钟内。之后按你选的次数登录（客户端会开多个连接），直到过期（默认 1 小时）；过期时它打开的连接随之关闭。
- **可以吊销。** **我的账号 › 会话**在**连接令牌**下列出你的令牌；**吊销**结束一个，并关闭它打开的连接。在其他地方全部退出、改了密码或账号被禁用，也会结束它们。
- **只存哈希。** Beacon 只保存它的 SHA-256。
- **猜不出来。** 错的令牌得到的回答和错的密钥一样，并算作一次失败的登录：10 分钟内 20 次，这个地址就被拒之门外，对的令牌也不例外。登录日志记录每一次尝试，方式为**连接令牌**；密码是某人的令牌时，拒绝记在令牌主人名下。
- **全部留痕。** 审计记为 `connection_token_create`、`connection_token_use` 和 `connection_token_revoke`，出现在机器的[时间线](reconstruct.md)上；生成和吊销时通知聊天。
- **只给人用。** Agent 和令牌申请时得到 `auth.person_required`。

REST：`/api/v1/connection-tokens` 上的 `POST`、`GET` 和 `DELETE`（[REST API](../reference/api.md#machines-and-sessions)）。

## 给 Agent 权限 {#give-an-agent-access}

用 OAuth 登录的交互式 Agent 不需要 SSH 密钥就能用 `run_command`。要用它自己的 OpenSSH 客户端，就登记一把它自己的密钥：[用自己的 ssh、scp 和 rsync 连接](../integrations/claude-code.md#connect-with-your-own-ssh-scp-and-rsync)。

无界面的 Agent 在创建时带上公钥：

```bash
docker exec beacon beacon agent add claude-oncall -owner alice -preset oncall \
  -machines edge-1,edge-2 -ssh-key "ssh-ed25519 AAAA… agent@workstation"
```

`-machines` 给它一条自己的规则：点名的机器，每台可带期限（`edge-1@72h`、`edge-1@2026-12-31`），或者 `all`，含以后添加的机器。不给就一台也连不了。之后用 `beacon agent machines NAME …` 修改。同一份凭据也用于 MCP 和 REST。独立令牌的公钥和机器记在令牌上（`token ssh-key`、`token machines`）。规则见[机器访问](../reference/permissions.md#machine-access)；按分组、标签或账号给更多，见[访问规则](#access-rules)。

## 让 Agent 连上来 {#let-the-agent-connect}

两种方式，凭据相同：

- **用它自己的 ssh。** `list_machines` 给出一段 `ssh_config` 和一行 `known_hosts`，供它的 `ssh`、`scp`、`sftp`、`rsync` 和 `ssh -L` 使用（[接入 Claude Code](../integrations/claude-code.md#connect-with-your-own-ssh-scp-and-rsync)）。
- **用 Beacon 的工具。** `run_command`、`read_file`、`write_file` 和 `edit_file` 用法和 Agent 自己的工具一样；`list_machines` 列出它能用的机器和账号（[MCP 工具](../reference/mcp.md)）。每次工具调用都是一个单独的会话。

每条命令、每个 shell、每次传输、端口转发和工具调用都是一个会话，保留 `ssh.keep`（180 天）：

- **录像**：终端的输入和输出按原样记录，是 `data_dir/recordings/` 下的 asciicast v3 文件，可在会话页回放。
- **文字记录**：命令或工具的输入和输出，或 shell 里的每条命令及退出状态。
- **SFTP 和端口转发**：连接信息。采集不完整或失败时，控制台会显示。
- **告警群**：每个 Agent 在每台机器上一条消息，附 **Replay** 链接，登录后查看。

**没有会话不被记录。** 录像最多记 16 MiB 的输入和输出（二进制数据要转义，最多占六倍空间）。下一段放不下时，Beacon 关闭会话，并在 stderr 上说明原因；工具调用返回 `ssh.recording_limit`。

- 这个上限适用于以命令方式运行的一切，包括 `rsync`、`scp -O`、经 `ssh` 的 `tar` 和 `git push`。
- 大文件用 `scp` 或 `sftp` 复制：SFTP 只保留元数据，不保留字节。长输出用 `head` 或 `grep` 截短。
- 录像无法写入时，会话同样关闭（`recording_failed`；工具调用返回 `ssh.evidence_unavailable`）。

shell 的命令按输出里的 shell 集成标记切分。任何程序都能打印这种标记，所以这份列表只作参考（`commands_advisory`）；录像保留原始输出。没有终端的会话，行以单独的 `\n` 结尾，回放时显示为 `\r\n`；文件保留原样。

## 账号、分组和访问规则 {#access-rules}

一台机器有：

- **账号**：Beacon 的证书以它们登录，每个带一句备注（`deploy`：部署网站）。第一个是默认账号。用 `beacon machine add` 或 `set` 的 `-accounts deploy:deploys` 设置；打印的配置只为这些账号信任 Beacon 的 CA。
- **标签**，如 `env=prod`。
- **机器分组**，是一棵树（`Production / Databases`）；一台机器可以在多个分组里。

**一次修改多台机器**：在**机器**页勾选，再用上方的栏：

- **机器分组**、**标签**和**备注**：添加、去掉或设置。
- **账号**：添加一个带备注的账号，或去掉一个。已有这个账号的机器保持原样，每台至少保留一个账号。添加的账号必须在每台机器上存在，并信任 Beacon 的 CA（**机器需要的设置**）。
- **移除**，先确认；**在终端中打开**，每台开一个标签页。

这只调用一次（`POST /api/v1/machines/bulk`；MCP 里是带 `machines` 的 `save_machine`、带 `names` 的 `remove_machine`），但每台机器都单独检查、单独生成版本、单独审计。核心机器只有所有者能改，账号只有人能改，期间被别人改过的机器留给你再看。提示会说明改了什么、哪些没改以及原因；聊天只收到一条消息。

**访问规则**决定谁能以哪些账号使用哪些机器。规则写明人、人的分组、所有人、Agent 或令牌；按名字、分组、标签或全部选择机器（包括核心机器）；可以写明账号、限定有效期（`-from`、`-until`）或停用。

规则给出的是所有入口：shell、命令（`ssh 主机 命令`、`run_command`、作业）、文件（SFTP、`scp`、`rsync`、文件工具和文件管理器）、端口转发，以及在它选中的 [Kubernetes 集群](kubernetes.md)上用 `kubectl`。一个主体能到达的，是它所有规则的总和（[访问规则](../reference/permissions.md#access-rules)）。

```bash
docker exec beacon beacon machine group add Production
docker exec beacon beacon machine group put production edge-1 edge-2
docker exec beacon beacon access add -name "Ops deploy" -subjects group:ops,agent:claude-oncall \
  -machines group:production -accounts deploy
docker exec beacon beacon access reach agent:claude-oncall
```

- **Agent** 只能到达它自己的规则和所有者的规则都允许的地方。
- **谁能到达一台机器**：`beacon machine who edge-1`，或机器抽屉里的**谁能访问它**。
- **某人能到达什么**：`beacon access reach`，或**授权规则**页的**查看某人能访问什么**（`GET /api/v1/access?subject=user:bob`），按机器、账号和规则列出。没有 `machines:write` 时，**我能访问什么**显示你自己的。
- **经网关的机器**只需要对它自己的访问，不需要网关的。

经通道登录：

- `ssh -p 17002 deploy@edge-1@beacon.example.com`（或 `-l deploy@edge-1`）以 `deploy` 登录；只写机器名时，以规则允许的默认账号登录。
- `ssh -p 17002 alice@beacon.example.com`，用你自己的名字，会打开一个列出你的机器的**菜单**：输入文字搜索，用方向键或编号选择，按 Enter，有多个账号时再选账号。shell 结束后回到菜单；`q`（什么都没输入时）或 Ctrl-D 退出。不带终端、加 `list` 时，它打印机器列表和每台的连接方式。

### 账号模板 {#account-templates}

**账号模板**把一个机器账号描述一次：名字（`deploy`）和备注。它不保存任何秘密：机器信任的是 Beacon 的 CA。

- **账号模板**页的**添加到机器**把这个账号添加到你勾选的机器、某个分组的机器（含下级分组）或带某个标签的机器，每台都和批量修改一样单独检查、单独记录（`POST /api/v1/account-templates/{name}/apply`；MCP 里是带 `machines` 和 `template` 的 `save_machine`）。已有这个账号的机器保持原样。
- 这个账号必须在每台机器上存在，并信任 Beacon 的 CA（**机器需要的设置**）。
- 模板列出有这个账号的机器。修改或移除模板不改动任何机器；要去掉账号，在**机器**页用**账号**。

### 发现账号 {#discover-accounts}

机器页面**账号**里的**发现账号**列出机器上已有的用户，不改动机器上的任何东西。

- **怎么读**：以你能用的默认账号运行 `getent passwd || dscacheutil -q user || cat /etc/passwd`（Linux 上先从 `/etc/login.defs` 读出 `UID_MIN`）。这和任何命令一样，是一个留有记录的会话。
- **显示什么**：每个用户的 UID、shell 和主目录。系统用户默认隐藏，勾选**显示系统用户**才列出：UID 小于 `UID_MIN`（没有时为 1000，macOS 上为 500），root 除外；`nobody`；`nologin` 这类 shell。已经是机器账号的用户会标出来。
- **添加**：能修改这台机器的人勾选用户，点**添加所选账号**：一次记入审计（`machine_update`）的修改，并回显到聊天。`root` 不能勾选；只有主机上的 `beacon machine` 能添加它。不需要密码，但机器的配置必须为每个新账号信任 Beacon 的 CA。

API：`GET /api/v1/machines/{name}/users`（`machines:ssh`，并能访问这台机器）；MCP 里是带 `users` 和机器名的 `list_machines`。之后用 `POST /api/v1/machines/bulk` 和 `add_accounts` 添加账号。Telnet 设备没有可读的用户（`machine.telnet`）。

## 会话、命令和传输 {#sessions}

**观看和结束。** 每个会话进行中都可以实时观看（在控制台，或 `GET /api/v1/sessions/{id}/live`）。有 `machines:write` 且能看到它的人可以带着原因结束它（`beacon ssh terminate SESSION -reason TEXT`），记录里写明是谁、为什么。shell 的命令链接到它们在回放中的起点。

**共享**带终端的会话，和 JumpServer 一样：别人从浏览器加入，观看，或者观看并输入。

1. **共享**：会话自己的使用者在终端工具栏点**共享**；有 `machines:write` 且能看到它的人在实时观看页共享。
2. **选择**某一个人，或一个任何已登录 Beacon 的人都能打开的链接（只显示一次，只保存 SHA-256）；**观看**或**观看并输入**；有效期 10 分钟到 24 小时，不会超过会话本身。
3. **加入**：在**会话**页的**共享给我的**里点进去，从终端的当前画面开始。只有人能加入，Agent 和令牌永远不能。

REST：`POST /api/v1/sessions/{id}/shares`，带 `person` 或 `link`、`mode`（`watch` 或 `type`）和 `minutes`。

共享永远不会超出对方自己的权限。要加入，对方必须自己能看到这个会话；要输入，对方的规则还必须允许他以会话的账号使用这台机器，否则只能观看。权限一结束，对方的位置就关闭。有人加入或离开时，每个人都会看到一行提示。工具栏列出谁在会话里，带**移除**（任何共享都不能让对方回来）和**结束共享**（通过它加入的人离开）；结束会话会结束所有人的位置。

记录方面，录像标出每次加入和离开，以及每次换人输入（`beacon: input from NAME`），命令写明是谁输入的（`by`）。会话记录列出谁加入过、以什么方式、什么时候。审计日志有 `ssh_share`、`ssh_share_join`、`ssh_share_leave`、`ssh_share_remove` 和 `ssh_share_end`，聊天也会收到。

**命令记录。** 每条命令都是一条记录（时间、谁、机器、账号、命令、退出码），可以跨会话搜索；经端口转发以明文发往数据库的每条 SQL 语句也是（[连数据库](#databases)）。

在 bash 4.4 及以上版本里，Beacon 的 shell 集成报告每条命令。在其他 shell（更旧的 bash，如 RHEL 7 的 4.2，或以别的方式启动的 shell）和 Telnet 设备上，输入的每一行是一条记录，按按键记下，所以 Tab 补全、历史和别名都按按键显示。

**文件传输。** 每次移动文件（SFTP 操作、`scp`、`rsync`、文件工具）都是一条记录，带方向、路径、大小和结果（被 Beacon 拒绝时为 `denied`）。命令记录和文件传输保留的时间与会话相同。

通过工具写入、或经 SFTP、`scp` 上传的文件，保留修改前后的 SHA-256；不超过 256 KiB 的文本文件还保留一份差异，封存在录像旁边。文件名像密钥的文件（`.env`、`id_rsa`、`*.key`、`*.pem` 等）只保留哈希（[文件变成了什么](reconstruct.md#files)）。每条命令的输出都可以单独读取（[一条命令的输出](reconstruct.md#output)）。

**会话**、**命令记录**和**文件传输**页的**导出 CSV** 下载当前筛选选中的行，最新的在前，最多 10,000 行（更多时请缩小筛选）。脚本在列表的端点上加 `format=csv`。以 `=`、`+`、`-` 或 `@` 开头的单元格前面会加一个单引号。

**作业**在多台机器或一个分组的机器上执行同一条命令，每次 10 台，每台都是一次记录在案的会话：控制台的批量命令，或带 `machines` 的 `run_command`。带 `background` 时立即返回；`get_job` 返回每台机器的输出，或停止它。已结束作业的**再次运行**会重新填好**执行命令**。

### 向多台机器发送文件 {#send-a-file}

**作业 › 向机器发送文件**只需上传一次文件（最大 64 MiB）。Beacon 通过 SFTP 把它写到所选每台机器（或某个分组的机器）的同一路径，每次 10 台。

- 以 `/` 结尾的路径是目录，文件保留原名；缺少的目录会被创建。
- 每台机器都按规则、以所选账号（或它的默认账号）检查；发送者不能使用的机器只影响它自己。
- 每次写入都是一次 SFTP 会话，带文件传输记录。整体是一个作业，带每台的结果、文件大小和 SHA-256，以及路径。

REST：`POST /api/v1/jobs/files?path=/etc/app/&machines=web-1,web-2`，请求体是文件本身。

### 定时作业 {#scheduled-jobs}

人可以让作业每隔若干分钟运行，或按某个时区的五字段 cron 表达式运行（`30 3 * * *` 加 `Asia/Shanghai` 是当地每天 03:30）。**作业 › 定时作业**可以添加、开关、立即运行和查看；每次运行都是一个普通作业。

- 它以创建者的身份运行，只在创建者仍能访问的机器上运行：保存时检查一次，每次运行再查一次。创建者已经不能运行作业时，这次运行被拒绝，记录在案并通知聊天。
- 上一次还没结束时到点的运行会跳过；Beacon 停止期间错过的运行不补跑。
- 只有创建者能修改它运行的内容；有 `machines:write` 的人能看到全部，可以停用或删除任何一个。

Agent 自己安排工作，用 `run_command`。REST：`/api/v1/job-schedules`。

### 指明 Agent 运行 {#run}

Agent 自己的 `ssh`、`scp`、`sftp` 或 `rsync` 可以说明这次工作属于哪次 Agent 运行、原因是什么，记录就会把它的会话、命令和传输与这次运行联系起来：

```bash
ssh -o SetEnv=BEACON_RUN=0cdfbada62dd/9f3c -o SetEnv="BEACON_REASON=restart the stuck relay" web-1 'systemctl restart relay'
```

- **`BEACON_RUN`** 是唤醒 Agent 的钩子给出的 `ALERT/DELIVERY`（`beacon-oncall` 会设置），或者 Agent 自己的 ID：字母、数字、`-`、`_` 和 `.`。格式不对的不会被记录，`ssh` 会说明原因。
- **`BEACON_REASON`** 是一行文字，经过清理，超过 500 个字符截断。
- Beacon 给出的 `ssh_config` 配置段里的 `SendEnv` 会从环境里发送这两个变量；用别的配置时，加上 `-o SendEnv="BEACON_RUN BEACON_REASON"`。端口转发沿用它所在连接上的会话最后给出的值。机器看不到它们。

[还原发生了什么](reconstruct.md)按运行读回。

## 通过 Beacon 运行 Ansible {#ansible}

人和 Agent 用自己的密钥，经通道运行自己的 `ansible-playbook`。Beacon 不运行 playbook：它给出清单、连上机器，并记录每个任务。

1. **拿到清单。** `GET /api/v1/machines?format=ansible` 把你能打开会话的机器列成 YAML：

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

   - 每台机器都经通道的公开地址连接（没有时返回 `ssh.no_public_address`）。`ansible_user` 是机器名，即你的规则允许的默认账号；`account=deploy` 时以 `deploy@web-1` 登录。
   - 分组是机器分组（用 ID，`-` 写成 `_`）和标签（`label_KEY_VALUE`）；`beacon_accounts` 和 `beacon_critical` 描述每台机器。
   - 列表的筛选同样适用：`?format=ansible&group=production` 只给一个分组。
   - `ansible_remote_tmp` 让临时文件留在账号自己的主目录里；不设时，Ansible 会在那里留下一个 `~web-1` 目录。
   - Telnet 设备不在清单里。通过 MCP，带 `ansible: true` 的 `list_machines` 给出 `ansible_inventory`。

2. **信任通道的主机密钥**，只需一次：把清单注释里的那一行 `beacon ssh-ed25519 AAAA…` 加到 `~/.ssh/known_hosts`。

3. **写好 `ansible.cfg`**，指定你的密钥并打开 pipelining：

   ```ini
   [defaults]
   inventory = beacon.yml
   private_key_file = ~/.ssh/beacon-agent

   [ssh_connection]
   pipelining = True
   ```

   打开 pipelining 后，一个任务通常是一个会话，而不是四五个；模块和参数作为 `stdin` 留在文字记录里。`ControlMaster` 和 `ControlPersist` 保持原样：每台机器一条连接，承载它的所有会话。

4. **运行**，并指明这次运行：

   ```bash
   BEACON_RUN=deploy-20261206 BEACON_REASON="roll out the new motd" ansible-playbook site.yml
   ```

记录里能看到：

- **每条命令**是一个 `exec` 会话和一条带退出码的命令记录：运行模块的 `python3`，以及不用 pipelining 时临时目录的 `mkdir`、`chmod` 和 `rm`。
- **每个拷贝的文件**是一个带文件传输记录的 SFTP 会话：不用 pipelining 时的模块本身（`AnsiballZ_copy.py`），以及 `copy` 和 `template` 发送的文件，带哈希，文本文件还有差异（[文件变成了什么](reconstruct.md#files)）。
- **这次运行**：清单里的 `SendEnv` 随每个会话发送 `BEACON_RUN` 和 `BEACON_REASON`（[指明 Agent 运行](#run)），在 `ansible_ssh_extra_args` 里加 `-o SetEnv=BEACON_RUN=…` 效果相同。在时间线上，`run=deploy-20261206` 按顺序列出这次 play（[还原发生了什么](reconstruct.md#run)）。
- **制动和任何 `ssh` 一样起作用**：规则不再给出的机器、暂停的通道或被结束的会话，会让任务以不可达失败。

`become` 和其他命令一样运行 `sudo`：账号能做什么，由机器的 `sudoers` 决定。

## 连数据库 {#databases}

想不持有密码就使用数据库，并且即使走 TLS 也记录每条语句，就让 Beacon 保管它的登录信息：见[数据库](databases.md)。本节是另一种适用于任何数据库的方式：经一台机器转发到数据库端口，由客户端持有登录信息。

```bash
ssh -p 17002 -N -L 5433:127.0.0.1:5432 db-1@beacon.example.com
psql "host=127.0.0.1 port=5433 user=app dbname=appdb sslmode=disable"   # 也可以让 DBeaver、DataGrip 或任何客户端连 127.0.0.1:5433
```

转发需要能访问那台机器，它本身就是一个会话（谁、经哪台机器、连到哪里、何时、多久、多少字节）。暂停、结束会话或规则变化都会关闭它。

**SQL 语句。** Beacon 在经过的数据的副本上读取 PostgreSQL 或 MySQL（以及 MariaDB）协议，从不拖住连接，也不改动任何字节。客户端发出的每条语句都是一条类型为 `sql` 的命令记录，带客户端给出的数据库和用户。

它们显示在会话页上（最近 1,000 条），也在**命令记录** › **SQL 语句**里（`GET /api/v1/commands?kind=sql`），和其他命令一样可以搜索、导出。转发自己的记录写明按哪种协议读取、登录的用户和数据库，以及记录了多少条语句。

- **读取哪些端口**：机器声明的端口，转发到哪台主机都算（**编辑**里的**数据库端口**、`PATCH /api/v1/machines/{name}` 和 `save_machine` 的 `databases`，或 `beacon machine set db-1 -databases 5432=postgres,6432=postgres`）。一个都没声明时，5432 按 PostgreSQL 读，3306 按 MySQL 读。其他端口只中转，不读取。
- **记录什么**：简单查询和预备语句，按发出时的原样（预备语句只记一次，并标明）。在 MySQL 里，`USE` 会改变之后记录的数据库，不管服务器是否接受。超过 16 KiB 的语句会截断，并带标记。
- **从不记录**：登录过程、绑定到参数上的值、MySQL 的查询属性、`COPY` 和 `LOAD DATA LOCAL INFILE` 的数据。设置密码的字面量（`PASSWORD '…'`、`IDENTIFIED BY '…'`）尽可能记成 `'***'`；写在语句其他位置的秘密按原样记录。

连接加密（TLS 或 GSSAPI）、压缩（MySQL）、不是预期的协议、消息超过 1 MiB，或者 Beacon 跟不上时，Beacon 停止读取，继续中转。会话页会说明原因。

服务器提供 TLS 时，大多数客户端都会用上，MySQL 8 默认就提供：经 Beacon 连接时，PostgreSQL 用 `sslmode=disable`，MySQL 用 `--ssl-mode=DISABLED`。SSH 通道只加密到机器为止，所以只在机器之外的网络可信时这样做，或者让数据库就在这台机器上。

语句只会被记录，从不被拒绝。如果每条语句都必须留下记录，请开启数据库自己的审计日志（`log_statement`、MySQL 的审计插件），并只给 Agent 所需权限的账号。网页版数据库客户端和 RDP 不在 Beacon 的范围内（[目标](../about/goals.md#not-doing)）。

## 暂停，或停下某一个 Agent {#pause-or-stop-one-agent}

`beacon ssh pause` 立即关闭所有会话，并拒绝新的会话，直到 `beacon ssh resume`；`ssh status` 显示当前状态。有 `machines:write` 的都能暂停；只有人，或主机上的 `beacon ssh resume`，才能恢复。

只停下某一个 Agent，就在它的页面上吊销凭据或删除它，或者执行 `beacon token revoke NAME`；它打开着的一切立即关闭（[停下 Agent，暂停一切](stop.md)）。

连接始终绑定在它打开时的那台机器上。删除或重新添加机器、去掉它登录用的账号，或规则改了、不再给这台机器，都会关闭在它上面打开着的一切；多路复用的连接也不会在改动后的机器上打开新会话。

## NAT 后面的机器 {#machines-behind-nat}

Beacon 连不进去的机器（在 NAT 后面、在只许出的防火墙后面、放在家里）用自带的 OpenSSH 客户端主动连到通道上，Beacon 再通过这条连接访问它的 sshd。机器上不用装任何东西。

1. **在机器上以 root** 生成它连出去用的密钥：

   ```bash
   ssh-keygen -t ed25519 -N '' -C 'beacon connector edge-9' -f /etc/ssh/beacon_connect_key
   ```

2. **在中心上**登记 `/etc/ssh/beacon_connect_key.pub` 里的这把密钥：

   ```bash
   docker exec beacon beacon machine add edge-9 connector -key "ssh-ed25519 AAAA… beacon connector edge-9" -note "office NAS"
   ```

   你会看到 `added edge-9 as a connector machine (user beacon): it connects out to Beacon with ssh -R; …`，以及一段脚本：配置 CA 和 `beacon` 账号，创建 `beacon-connector` 用户和一个带 `Restart=always` 的 systemd 单元。

   主机密钥照样要固定：用 `-host-key` 给出，或者让 Beacon 在第一次连接时学到它的 Ed25519 密钥（记入审计并通知聊天）。没有 Ed25519 密钥的机器，要由人或主机上的 `beacon machine` 给出主机密钥。第一个会话之前，Beacon 记下机器的其余主机密钥（`machine_host_key`）；其中一把属于别的机器，或给出的密钥不在其中时，拒绝这台机器（`machine_host_key_refused`）。

   每台机器要用自己的密钥：克隆出来的机器要新生成一把。重新添加机器、换密钥或改成由 Beacon 直连，都会关闭这条连接；systemd 单元会重新连上来。

此后它和其他机器一样。`machine list` 显示 `connector: true` 和 `connected`；连接器断开时，使用会以 `machine.disconnected` 失败；Beacon 重启后，各单元几秒内重连。连接器密钥只能以它那台机器的身份登录，不能开会话（[安全模型](../self-hosting/security.md)）。

## 经网关的机器 {#machines-behind-a-gateway}

一个网络里只有一台机器 Beacon 连得上、其余的连不上时，像 JumpServer 那样把这一台指定为其他机器的**网关**。Beacon 像 `ssh -J` 一样经它访问那些机器：请网关的 sshd 开一条到目标机器的 TCP 转发，再在上面和目标机器自己握手，用的是它固定的主机密钥和证书。网关上不用装任何东西。

1. **添加网关**，和其他机器一样，按地址或在 NAT 后面添加。只有一跳：网关自己不再经过网关。

2. **让网关的账号可以转发。** Beacon 以网关的默认账号登录，sshd 必须允许它做 TCP 转发（`AllowTcpForwarding yes`，即默认值，或 `local`）。要加以限制，就在网关 `beacon.conf` 的 `Match User` 段里加上 `PermitOpen`，然后 `sshd -t` 并重新加载：

   ```
   Match User beacon
     TrustedUserCAKeys /etc/ssh/beacon_ca.pub
     AllowTcpForwarding local
     PermitOpen 10.0.0.12:22 10.0.0.13:22
   Match all
   ```

   `PermitOpen` 也限制人在网关上用 `ssh -L` 打开的转发。网关的抽屉在**作为网关的机器**下列出这些机器，**机器需要的设置**会给出它们的地址。

3. **添加网关后面的每台机器**，写它在网关网络中的地址（内网地址，或网关能解析的名字）：

   ```bash
   docker exec beacon beacon machine add db-1 10.0.0.12 -gateway edge-gw -note "orders database"
   ```

   你会看到 `added db-1 at 10.0.0.12:22 through the gateway edge-gw as beacon; its host key is …` 和它的配置。像其他机器一样配置它，手工或用**替我设置**（[添加机器](#add-a-machine)）。控制台里，**网关**在**通过地址**下面；REST 和 MCP 用 `gateway`。

此后它和其他机器一样使用，**机器**页、终端和 `machine list` 都显示它 `via edge-gw`。

- **访问看的是机器本身。** 到达 db-1 只需要对 db-1 的访问。网关这一跳用 Beacon 自己的、五分钟有效的证书，签给网关的默认账号，从不用人或 Agent 的证书，只能做端口转发。它的 key ID 记在网关的 sshd 日志里，写明目标机器和为谁连接（`beacon 20261203-101500-3fa2c1 to db-1 (10.0.0.12:22) for alice via console`）。
- **记录属于机器本身。** db-1 上的会话写明网关（`gateway`），网关上什么也不记录：经过的是 db-1 的 SSH，从 Beacon 到 db-1 全程加密。
- **线路是一项设置**：`beacon machine set db-1 -gateway edge-gw2`（`-` 表示不经网关）、**编辑**里的**网关**，或 API 里的 `gateway`。它需要修改这台机器所需的一切（核心网关要所有者），会生成版本（可以用早期版本恢复）并记入审计，旧线路上打开的连接会关闭。固定的主机密钥不变，所以线路错了会在握手时失败。
- **仍然一台机器一条记录。** 同一网关后面的机器不能共用地址，任何地方的机器都不能共用主机密钥，所以网关后面 `127.0.0.1:22` 上网关自己的 sshd 会被拒绝。Beacon 自己主机上的网关只能在主机上用 `beacon machine` 指定。
- **在用的网关不能移除。** 其他机器还经过它时，移除会被拒绝（`machine.gateway_in_use`）。
- **每条连接各有一条。** 到 db-1 的每条连接都有自己的一条网关连接，随它一起关闭；Agent 的一条 `ssh` 连接承载它所有的会话和转发。
- **来源地址**（`ssh.source_addresses`）写在网关的证书上，不写在 db-1 的证书上（[SSH 通道](../reference/config.md#the-ssh-channel)）。

出问题时，错误和**检测 SSH** 会说明是哪一跳：

| 检测 SSH | 错误里写的 | 查什么 |
| --- | --- | --- |
| `gateway_unreachable` | `the gateway edge-gw is unreachable` | 网关的地址、防火墙和 sshd，或者它的连接器 |
| `gateway_host_key_mismatch` | `the gateway edge-gw did not show the host key pinned for it` | 重新固定之前，先核对网关的指纹 |
| `gateway_refused` | `the gateway edge-gw did not accept Beacon's certificate for beacon` | 网关的账号和它的 `TrustedUserCAKeys` |
| `gateway_forward_failed` | `the gateway edge-gw could not reach 10.0.0.12:22` | 网关上的 `AllowTcpForwarding` 和 `PermitOpen`，以及这个地址在它网络中是否正确 |
| `host_key_mismatch`、`authentication_incomplete` | `db-1 (through the gateway edge-gw) …` | db-1 本身，和其他机器一样 |

## Telnet 设备 {#telnet-devices}

交换机、路由器和较老的设备常常只支持 Telnet。把它添加为协议 `telnet` 的机器，再把登录信息交给 Beacon。之后人和 Agent 就能在控制台终端里、经通道用 `ssh`、或用 `run_command` 和作业使用它的 shell。Beacon 替他们登录，所以谁都不持有密码，每个会话都有记录。

**Telnet 不加密**，设备也没有主机密钥。沿途任何人都能读到经过的内容，包括密码；Beacon 也无法把设备和这个地址上的其他东西区分开。只在可信的网络里使用，或者经设备所在网络里的网关连接。

1. **添加设备**，最好放在它所在网络的网关后面（[经网关的机器](#machines-behind-a-gateway)）：

   ```bash
   docker exec beacon beacon machine add core-sw1 10.0.0.2 -protocol telnet -gateway edge-gw -note "core switch"
   ```

   你会看到 `added the Telnet device core-sw1 at 10.0.0.2:23 through the gateway edge-gw; …`。默认端口是 23。Beacon 不连接设备，不固定密钥，也不打印配置；网关的 sshd 必须允许它的默认账号转发到 `10.0.0.2:23`。控制台里，在**添加机器**中选择**协议：Telnet，用于网络设备**；REST 和 MCP 用 `protocol: telnet`。只有带 `-replace` 重新添加才能改协议，并会删除保存的登录信息。

2. **把登录信息交给 Beacon。** 在设备的抽屉里，**设备登录信息** › **设置登录信息**为它在 Beacon 中的某个账号（默认 `beacon`）填写用户名和密码。在命令行里，密码从标准输入或文件读取，不要写在参数里：

   ```bash
   printf '%s\n' 'the-device-password' | docker exec -i beacon beacon machine login core-sw1 -username admin -password-file -
   ```

   - **谁来设置**：只有能修改这台设备的人（能访问全部机器；核心设备要所有者）。Agent 使用登录信息，但从不持有它。REST：`PUT /api/v1/machines/{name}/accounts/{account}/login`。
   - **加密保存**在主密钥之下，之后不再显示（API 只显示 `login_set`）。没填的字段保持已保存的内容；只要密码的设备不需要用户名。
   - **删除登录信息**（`beacon machine login NAME -clear`，或 `DELETE`）会删除它。两者都记入审计（`machine_login_set`、`machine_login_clear`）并通知聊天，但从不包含登录信息本身。

3. **检测一下。** **检测连接**（`POST /api/v1/machines/{name}/check`）连上设备，读取最初几个字节后关闭，不发送任何内容：`ready`、`telnet_silent`（5 秒内什么都没发）、`telnet_closed`、`unreachable`，或者网关的结果。它不能验证应答的是哪台设备。

4. **使用它。** 在**终端**里打开；Agent 运行 `ssh core-sw1`，或用 `run_command` 并指定 `machine: core-sw1`。Beacon 先登录，再把提示符交给你。

**Beacon 怎样登录。** 它等设备停顿下来，再拿最后一行和三个正则表达式比对；这三个表达式可以随登录信息一起修改（**设备提示符**；`-login-prompt`、`-password-prompt`、`-shell-prompt`；`login_prompt`、`password_prompt`、`shell_prompt`）：

- 登录提示符（`(?i)(login|username|user name)\s*:\s*$`）：输入用户名；
- 密码提示符（`(?i)password\s*:\s*$`）：输入密码；
- shell 提示符（`[>#$%]\s*$`）：登录完成。

这期间你输入的内容会先等着。Beacon 无法登录时，`machine.telnet_sign_in` 说明原因：设备没有要求登录、拒绝了登录信息，或 20 秒内没有显示 shell 提示符；或者设备要求登录而 Beacon 没有保存。没有保存登录信息时，人自己输入，Agent 只能访问不要求登录的设备。

它是这样成立的：

- **访问和其他机器一样。** 给了这台设备的规则，就给了它的 shell、`run_command` 和作业。它的账号保存的是登录信息，不对应设备上的用户，并让写了账号的规则能选中它。
- **有 shell，没有文件。** 经 `ssh` 带命令、`scp`、`sftp`、转发、文件工具、文件管理器、发送文件以及**替我设置**都会以 `machine.telnet` 拒绝。
- **在提示符处运行命令。** `run_command`（以及 `POST /api/v1/machines/{name}/run`）逐行输入，等待提示符，返回去掉回显和提示符的输出，遇到分页提示（`--More--`）用空格应答。能关掉分页时请关掉（第一行写 `terminal length 0`）。没有退出码：`exit_code` 是 null，作业的结果是 `done`。某一行在超时前没等到提示符，运行就结束（`timed_out`）。`cwd` 和 `stdin` 会被拒绝。
- **和 SSH 会话一样记录**：asciicast v3、实时观看、共享、结束、暂停开关。录像显示 `signed in by Beacon as admin`，并标出 Beacon 在哪里输入了密码，但不录密码。记录写着 `protocol: telnet` 和 `signed_in_as`，审计日志是 `telnet_shell` 或 `telnet_exec`。输入的每一行都是一条命令记录，带输出，没有退出码。
- **保存的密码从不显示。** 它只发给设备。设备把它打印回来时，Beacon 在任何人看到或记录之前换成 `********`。
- **人输入的密码不被记录。** 没有保存登录信息时，录像里只有 `beacon: NAME typed at a password prompt; not recorded`。Beacon 在这些情况下把一行当作密码：在密码提示之后（`Password:`、`PIN:`、`Enable secret:`，以及中文的“密码”“口令”等）、紧跟在登录提示之后（用户名和密码一起粘贴），或者设备隐藏了回显。
- **终端**是 `xterm-256color`，带窗口大小；`run_command` 用 500×200，让设备少换行、少分页。设备不回显时，Beacon 替它回显，密码除外。

**限制。** Beacon 读的是提示，读不到心思：

- 提示出现之前输入的密码（紧跟用户名之后的除外），或者在不提“密码”、设备也不隐藏回显的提示处输入的密码，会被记录。
- 伪装的密码提示（以 `Password:` 结尾）会让在它后面输入的行不被记录，但设备打印回来的内容照样记录。隐藏的一行在回车时结束，超过 1 KiB 后不再隐藏。
- 短于四个字符的保存密码不会被遮掉；结尾像提示符的输出可能让命令的输出提前结束。

请使用网关，并更换可能被记录过、或经过不可信网络的设备密码。

设备通过地址或网关访问（网关可以在 NAT 后面）；它不运行连接器，也不能做网关。名字解析到 Beacon 自己主机的设备会被拒绝，除非在主机上用 `beacon machine` 添加。它的登录信息和设备保存在一起，不在密码库里，由访问规则决定谁能使用，没有人能读回来。

## 检查一下 {#check-it}

1. **让 Agent 执行一条命令：**

   ```
   ssh -F ~/.ssh/beacon-claude-code.conf edge-1 hostname
   ```

2. **查看会话。** 打开控制台的**会话**（`/workspace/sessions`），或调用 `list_sessions`。会话带有录像，操作人显示为 `人 / Agent`。配置了告警群时，群里也会收到回放链接。

通道拒绝时会说明原因：[Agent 连不上机器](../self-hosting/troubleshooting.md#the-agent-cannot-reach-a-machine)列出了每条消息。审计日志把拒绝记为 `ssh_refused`，同一身份、机器和原因每分钟记一次。

## 下一步 {#next}

- [让 Agent 值班](on-call.md)：把 Agent 送上机器的证据，以及围绕它的整个循环。
- [复查 Agent 做了什么](console.md)：会话、文字记录和回放。
- [停下 Agent，暂停一切](stop.md)：各个刹车，以及每一个会关掉什么。
