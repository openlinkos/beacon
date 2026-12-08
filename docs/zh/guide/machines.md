---
sourceHash: sha256-b17d07a3
---

# 给 Agent 一台机器

读完这一页，Agent 就能通过 Beacon 的 SSH 通道登上一台服务器。它手里始终没有这台机器的密钥或密码。一次连接是这样的：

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

Beacon 首次启动时会自己生成通道的主机密钥和签发证书用的 CA，和其他密钥一起加密存在数据库里。`beacon serve` 在 `-ssh-listen` 上打开通道（参考部署是 `:17002`）；`-ssh-listen off` 则不开。

1. **说清从哪里连。** 在**设置 › SSH 通道**（或 `PATCH /api/v1/settings/ssh`）里填人和 Agent 连接的公开地址，比如 `ssh.example.com:17002`；会话保留多久（默认 180 天）；Beacon 的出口地址固定时，再填证书限定的来源地址（[系统设置](../reference/config.md#the-ssh-channel)）。
2. **开放端口并检查。** 通道是独立端口上的普通 SSH，所以直接开放，不要经过 HTTP 代理。然后 `beacon ssh status` 会显示：

   ```
   agents reach machines; the channel's host key is ssh-ed25519 AAAA…
   ```

CA 的私钥能让持有者进入每一台信任它的机器。它从不离开数据库，由 `<data-dir>/master.key` 加密保存：同时拿到两者的人就拿到了 CA，所以备份它们，并像保管机器自己的密钥那样保管它们（[备份与恢复](../self-hosting/backup.md)）。Beacon 的出口地址固定时，请填上来源地址。通道保证什么、不保证什么，见[安全模型](../self-hosting/security.md)。

## 添加机器 {#add-a-machine}

1. **在中心上**写出机器名和地址。Beacon 按主机密钥的每一种类型（Ed25519、ECDSA、RSA）各连接 22 端口（或 `HOST:PORT`）一次，机器有 Ed25519 密钥时固定这把，其余的也记下，并打印机器上要做的配置：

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
   id beacon >/dev/null 2>&1 || useradd -m -s /bin/bash -p '*' beacon   # Beacon 证书里指定的账户
   systemctl reload ssh
   ```

   `Match User` 这一段只为这一个账户信任 Beacon 的证书颁发机构。其他账户（包括 `root`）的证书，无论 Beacon 签了什么，机器自己都会拒绝。用 `-user` 添加的机器，这里写那个账户；在 Beacon 里改了账户之后，用新账户重新执行这一行。

   **也可以让 Beacon 来做。** 在控制台里，能修改这台机器的人（必须是人；核心机器要所有者）可以在机器抽屉的**机器需要什么**下点**替我设置**。提供一次能以 root 身份操作的机器登录信息：`root`，或能使用 sudo 的账号，配上它的密码或私钥（sudo 要的密码和登录密码不同时，再填 sudo 密码）。Beacon 用它登录，核对机器出示的是 Beacon 固定的主机密钥（不对就什么也不发送），以 root 身份执行这些命令（`ssh` 或 `sshd`，机器有哪个就重载哪个），然后检查机器 SSH。登录信息不会被保存：不进任何日志、审计条目或聊天消息，审计只记录谁设置了机器、用的是哪个账号（`POST /api/v1/machines/{name}/setup`；`machine.setup_failed` 会说明机器的回答）。这和 JumpServer 推送账号类似，只不过用的是你临时提供的登录信息，而不是 Beacon 保存的。

3. **只给账户干活需要的权限。** 账户能做什么，才是真正的边界。比如在 `/etc/sudoers.d/beacon` 里写：

   ```
   beacon ALL=(root) NOPASSWD: /usr/bin/systemctl restart relay, /usr/bin/journalctl
   ```

确认 `sshd_config` 已包含 `/etc/ssh/sshd_config.d/*.conf`。重新加载前先运行 `sshd -t`。Debian 和 Ubuntu 的服务名是 `ssh`，RHEL 等发行版使用 `sshd`。

这几行是给 Linux 的。在 Mac 上，到**系统设置 › 通用 › 共享**打开**远程登录**，前两行照写，用**用户与群组**（或 `sysadminctl -addUser`）代替 `useradd` 建账号，用 `launchctl kickstart -k system/com.openssh.sshd` 代替 `systemctl` 重启 sshd。

如果机器上的 OpenSSH 支持 `PerSourcePenaltyExemptList`（9.8 引入），在 `beacon.conf` 开头、`Match` 那一行之前添加 `PerSourcePenaltyExemptList 203.0.113.7`，将示例地址换成中心的来源地址。Beacon 发起的所有连接都从这个地址到达。改完后验证配置并重新加载 sshd。

其他选项和命令：

- `-user` 指定 `beacon` 以外的账户。只有人或主机上的 `beacon` 能用别的账户添加机器，或之后改它，改成 `root` 只有主机上的 `beacon` 能做。
- `-critical` 把机器标记为核心机器。只有 owner 或主机上的 `beacon` 能标记核心机器，或修改、移除核心机器。规则和凭据到达它，和到达其他机器一样（[机器访问](../reference/permissions.md#machine-access)）。
- `machine list` 列出所有机器。
- `machine add … -replace` 在重装系统后重新固定主机密钥。
- `machine remove NAME` 移除一台机器，它的会话记录仍然保留。在机器上也删掉 `/etc/ssh/beacon_ca.pub` 和 `Match User` 那一段，这样谁也不能重新添加它再访问它。

一台机器只有一条记录：不论谁来添加，Beacon 都拒绝在另一台机器的地址上、或用另一台机器名下的任何一把主机密钥添加机器（`machine.alias`）。一台机器名下有它添加时出示的每一把主机密钥，不论固定的是哪一把；Beacon 开始全部询问之前添加的机器，在用 `-replace` 重新添加之前，名下只有固定的那一把。从另一台机器的镜像克隆出来的机器，在生成自己的主机密钥之前（`rm /etc/ssh/ssh_host_*; ssh-keygen -A`，再重新加载 sshd），和那台机器共用主机密钥。Beacon 自己主机上的机器，即回环或链路本地地址、`localhost` 上的机器，只能在主机上用 `beacon machine add` 添加。Beacon 启动时，会在日志里列出在开始拒绝之前就被记录了两次的机器；把不该有的那条记录移除。

持有 `machines:write` 并能访问全部机器的人，在控制台的**机器**页做同样的事：点名机器的凭据不能添加、修改或移除任何机器（[修改机器](../reference/permissions.md#changing-machines)）。**添加机器**填写名字、Beacon 如何连接它（**通过地址**，即 `host` 或 `host:port`，Beacon 经另一台机器连接时再选**网关**；或 **NAT 之后：由它向外连接**，并填它向外连接用的密钥）、账号（除非修改，第一个是 `beacon`）、**机器分组**、标签、操作系统、备注；所有者还可以标为核心机器。添加后抽屉显示机器上要做的配置，和命令打印的是同一段。有 `machines:write` 时，机器的抽屉在**机器需要的设置**里再次显示它。抽屉的**编辑**可以改备注、网关、账号、机器分组、标签和操作系统，所有者还可以改核心标记。重新固定主机密钥或更换连接器密钥，请在主机上用 `beacon machine add … -replace` 和 `beacon machine connector`。**移除**会先确认，并说明后果：机器被忘掉，它上面打开的连接会关掉，会话记录仍然保留。

Beacon 连不进去的机器，换个方向添加，见 [NAT 后面的机器](#machines-behind-nat)；或者经它所在网络中 Beacon 能连上的一台机器添加，见[经网关的机器](#machines-behind-a-gateway)。

### 从文件导入机器 {#import-machines}

机器多时，可以放在一个 CSV 文件里，一行一台，第一行是列名：`name` 和 `address`，需要时再加 `accounts`、`groups`、`labels` 和 `note`。一个单元格里的多个账号、分组或标签用分号隔开；账号后面可以加冒号写备注；分组写 ID、路径，或者没有重名的名字；NAT 后面的机器，地址写 `connector`。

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

先按添加机器时的规则检查每一行，不连接任何机器：名字和地址，账号、分组和标签，名字或地址是否已被别的机器占用、是否和别的行重复，以及你是否有权添加。然后添加没有问题的行，一次二十台，每台都和 `machine add` 一样：Beacon 固定它的主机密钥（最多等 15 秒），审计日志记下每台机器和这次导入。有问题的行不会导入；连不上的机器只影响它自己。每台添加成功的机器都会说明还剩什么要做：在机器上以 root 运行的配置（需要同样配置的机器只打印一次），或者 NAT 后面的机器要设置连接器密钥并运行它的安装脚本。聊天里整个文件只发一条消息。控制台里，**机器 › … › 从 CSV 文件导入机器**先列出有问题的行，再导入其余的；REST 在 `POST /api/v1/machines/import` 接收文件（`?commit=true` 才添加）。

## 检查机器 SSH {#check-machine-ssh}

配置并重新加载 sshd 后，在**机器**页打开这台机器，在抽屉底部选择**检测 SSH**（`POST /api/v1/machines/{name}/check`）。你需要 `machines:ssh`（值班或更高角色），并且能访问这台机器；两者都有时才会出现这个按钮。Beacon 检查登记的连接路径与固定主机密钥，并尝试用短期证书登录，期间不会打开 shell 或执行命令。抽屉里用一句话说明检查停在哪一步、该查什么，例如连接器已离线，或证书登录未完成，下面附上结果代码（`connector_disconnected`、`host_key_mismatch`、`authentication_incomplete` 等）和时间。审计日志以 `machine_ssh_check` 记录这次检查，以及它登录用的账号。**检测 SSH** 检查机器的默认账号（或你能用的第一个账号）；抽屉的**账号**里，账号旁边的**检查**检查那一个账号（`?account=deploy`），**以每个账号检测 SSH** 逐个检查你能用的每个账号（`?all=true`，回答的 `accounts` 里是每个账号的结果）。一次检测多台：在**机器**页的表格里勾选它们，再点表格上方栏里的**检测 SSH**，Beacon 逐台检测你能使用的机器，每次 5 台，和 JumpServer 对所选资产测试连通性一样。

Beacon 自己也会这样检查每台机器，大约每五分钟一次（**设置 › SSH 通道**里的 `ssh.connectivity_check`：每 5 或 15 分钟、每小时，或从不；由持有通道的实例来做，每次 8 台，访问暂停期间不做），以它的默认账号检查，除非旁边的 `ssh.connectivity_accounts` 设为它的每个账号（`all`：每次检查时每个账号都在 sshd 日志里登录一次，四个账号就是四倍的日志行；默认只有一次），并保存每个账号最近一次的结果和时间，就像 JumpServer 的连通性一列：**机器**页的**连通性**列显示它（**就绪**、停在哪一步的代码，或**未检查**），悬停可看说明和时间；标签旁边的筛选可以只看就绪、失败或未检查的机器，或者某个账号（默认账号或其他账号）最近一次检查失败的机器（**有账号失败**）；抽屉里也显示它，直到你再检测一次。你自己的**检测 SSH** 也会更新它。这一列是机器默认账号的结果（默认账号检查之前，是任一账号最近的结果）；抽屉的**账号**里，每个账号显示自己的结果，并有一条历史：相同结果的每一段连续检查是一格，悬停可看时间和次数，旁边写着从什么时候起是现在的状态（最多 50 段，30 天内）。`GET /api/v1/machines` 和 MCP 的 `list_machines` 以 `connectivity`（`status`、`checked_at`、`account`）给出它，以 `accounts[].connectivity` 给出每个账号的结果，也可以按它筛选（`connectivity=ok`、`failed` 或 `unchecked` 按机器自己的结果；`account_failed` 按它任何一个账号的结果）；`GET /api/v1/machines/{name}` 还以 `accounts[].connectivity_history`（`status`、`from`、`to`、`checks`）给出每个账号的历史。和**检测 SSH** 一样，Beacon 自己的检查不打开会话；它不进审计日志，机器的 sshd 日志里会有它，证书的 key ID 写着 `for beacon via schedule`：每次都是一次登录，所以可以调低频率或关掉。重新添加的机器从未检查开始。

**机器 SSH 已就绪**表示 Beacon 到机器的握手通过。接着用下文的个人连接验证工作站能否访问，以及个人密钥能否登录。证书登录未完成时，检查机器账号、`TrustedUserCAKeys` 和 sshd 日志。主机密钥不匹配时，先核对机器指纹再更新固定密钥。NAT 后的机器需要让连接器登记到正确 sshd 端口的转发。经网关的机器，检查先经过网关，并说明停在哪一跳：网关和它往下那一段是 `gateway_unreachable`、`gateway_host_key_mismatch`、`gateway_refused` 或 `gateway_forward_failed`，机器本身则是通常的结果（[经网关的机器](#machines-behind-a-gateway)）。Telnet 设备上这个按钮是**检测连接**，只看设备有没有应答（[Telnet 设备](#telnet-devices)）。

检查以机器的默认账号登录。以其他账号打开终端、执行命令或操作文件时，如果机器拒绝了 Beacon 为该账号签发的证书，Beacon 会报 `machine.auth_refused`：机器上没有这个账号，或者它的 sshd 不信任 Beacon 的证书颁发机构（[添加机器](#add-a-machine)）。`machine.unreachable` 则表示 Beacon 根本连不上这台机器；经网关的机器，它的消息会说明是网关失败，还是网关往下到机器的那一段失败。

## 以自己的身份连接 {#connect-as-yourself}

要在浏览器里操作，在机器抽屉底部选择**打开终端**：它以你能开 shell 的第一个账号，在**终端**页打开这台机器，不需要你自己的密钥。要用你自己的 `ssh`、`scp` 和 `rsync`，按本节其余步骤操作；没有密钥时，[用令牌连接](#connect-with-a-token)。

有值班或更高角色时，在**我的账号 › SSH 密钥**里用**添加 SSH 公钥**登记专供个人账号使用的公钥。需要新密钥时，在工作站上生成。

```bash
mkdir -p -m 700 ~/.ssh
ssh-keygen -t ed25519 -f ~/.ssh/beacon-personal
```

只登记 `~/.ssh/beacon-personal.pub` 的内容，配套私钥留在工作站。Beacon 只允许把同一个密钥指纹登记给一个身份，所以同一台工作站上的 Agent 也需要另用一把密钥。

在**机器**页打开 `edge-1`。设置了通道的公开地址时（`ssh.public_address`，参考部署已设置），抽屉里会显示**你自己的 ssh**：一段带**复制**按钮的 `Host` 配置：

```
Host edge-1
  HostName ssh.example.com
  Port 17002
  User edge-1
  HostKeyAlias beacon
  SendEnv BEACON_RUN BEACON_REASON
```

把它放进 `~/.ssh/beacon-personal.conf`，再加上选用你密钥的两行，路径换成你的私钥：

```
  IdentityFile ~/.ssh/beacon-personal
  IdentitiesOnly yes
```

这段配置把通道的主机密钥称为 `beacon`，所以 `~/.ssh/known_hosts` 要为它加一行：`beacon` 后面跟中心上 `beacon ssh status` 打印的密钥（`beacon ssh-ed25519 AAAA…`）。`GET /api/v1/machines/edge-1` 返回的 `known_hosts` 就是这一行。然后运行 `ssh -F ~/.ssh/beacon-personal.conf edge-1 hostname`。这份独立配置会选用你的密钥，因此连接属于你的个人账号。

打开**会话**，找到 `edge-1` 上刚执行的命令，打开它的页面回放。操作人应显示为你的用户名。Agent 的会话记为 `人 / Agent`。在**我的账号 › SSH 密钥**移除个人公钥，会关闭它已打开的连接，并阻止它再次登录。

## 用令牌连接 {#connect-with-a-token}

没有自己的密钥，或者用的客户端不带密钥（FileZilla、WinSCP 这类文件管理器，数据库工具的 SSH 隧道）时，生成一个**连接令牌**：它是一台机器的一个账号的密码，给你自己的 `ssh`、`sftp`、`scp`、`rsync` 或任何 SSH 客户端使用，和 JumpServer 的一样。

1. **生成。** 在**机器**页打开机器，在抽屉底部选择**用自己的客户端连接**；在**终端**页，工具栏 **…** 菜单里的同一项针对当前标签页的机器。需要值班或更高角色，并且有授权规则允许你使用这台机器。选择账号、令牌的有效期（15 分钟、1 小时、8 小时或 24 小时）和可登录次数（一次、最多 10 次或最多 100 次），然后点**生成连接令牌**。你最近没有登录过时，Beacon 会要求再次输入密码。
2. **复制。** 控制台只显示一次用户名（`deploy@edge-1`）、密码（`lbc_…`）和可复制的命令：

   ```bash
   ssh -p 17002 -o PubkeyAuthentication=no deploy@edge-1@ssh.example.com
   sftp -P 17002 -o PubkeyAuthentication=no deploy@edge-1@ssh.example.com
   scp -P 17002 -o PubkeyAuthentication=no FILE deploy@edge-1@ssh.example.com:/tmp/
   ssh -p 17002 -o PubkeyAuthentication=no -N -L 5433:127.0.0.1:5432 deploy@edge-1@ssh.example.com
   ```

   `-o PubkeyAuthentication=no` 让客户端不先去试你的密钥。这些命令需要通道的公开地址（**设置 › SSH 通道**）；没有设置时，控制台只给出用户名和密码。带表单的客户端填主机、端口、用户名和密码即可。
3. **登录。** 客户端要求输入密码时粘贴它（OpenSSH 的提示是 `Connection token:`）。第一次连接时，客户端会问是否信任通道：控制台显示了它主机密钥的指纹，也给出了可以直接加入的 `known_hosts` 行（`[ssh.example.com]:17002 ssh-ed25519 AAAA…`）。

它是这样运作的：

- **只对应一个用户名。** 令牌通过密码或 keyboard-interactive 登录，只能以生成它时的用户名 `ACCOUNT@MACHINE` 登录，别的都不行：不能只用机器名，不能换账号，也不能打开菜单。
- **会话是你自己的。** 和用你的密钥一样，连接属于你：登录时和连接期间都按授权规则检查，规则改了、不再允许你以这个账号使用这台机器，连接就会关闭。每个会话都以你的名字录制，会话记录里写明用的是哪个令牌（`connect:ID`）。
- **次数少，时间短。** 首次登录必须在 5 分钟内，否则令牌失效。之后可以按你选的次数登录：允许多次，是因为客户端会开不止一个连接（`ssh` 之外再开 `sftp`、文件管理器的并行传输、数据库工具重连隧道）。有效期按你选的，5 分钟到 24 小时（不指定时为 1 小时）；到期时，它打开的连接随之关闭。有效期和次数限定了一个被复制走的令牌能做的事。
- **可以列出和撤销。** **用自己的客户端连接**列出你在这台机器上的令牌，**我的账号 › 会话**在登录会话之外的**连接令牌**下列出全部：每个令牌登录的机器和账号、创建时间、已用次数和允许次数、最近一次使用，以及何时结束。**撤销**会结束一个令牌，并立即关闭它打开的连接。在其他地方全部退出、改了密码、账号被禁用，也都会结束它们。
- **只存哈希。** Beacon 只保存密码的 SHA-256，密码只显示一次。
- **错的令牌得不到任何信息。** 错的或已结束的令牌，以及对的令牌配上别的用户名，得到的回答和错的密钥一样。每一次都像一次失败的登录一样计入来源地址：10 分钟内 20 次，这个地址在这 10 分钟剩下的时间里被拒之门外，对的令牌也一样。登录日志记录每一次尝试，方式为**连接令牌**；密码是某人的令牌时，被拒绝的记录记在令牌所有者名下。
- **全部留痕。** 生成、使用和撤销令牌都记入审计日志（`connection_token_create`；`connection_token_use`，带来源地址和这是第几次登录；`connection_token_revoke`），也出现在机器的[时间线](reconstruct.md)上。生成和撤销时会通知告警群。
- **只给人用。** Agent 和令牌有密钥和证书：它们申请连接令牌时得到 `auth.person_required`。

REST：`POST /api/v1/connection-tokens`，参数 `machine`、`account`、`minutes` 和 `uses`；`GET` 列出你的令牌；`DELETE /api/v1/connection-tokens/{id}` 撤销一个（[REST API](../reference/api.md#machines-and-sessions)）。

## 给 Agent 权限 {#give-an-agent-access}

用 OAuth 登录的交互式 Agent 可以直接调用 `run_command`，无需登记 SSH 密钥。如果要用自己的 OpenSSH 客户端，按[用自己的 ssh、scp 和 rsync 连接](../integrations/claude-code.md#connect-with-your-own-ssh-scp-and-rsync)登记专用的 Agent 密钥。

无界面的 Agent 在创建时带上公钥：

```bash
docker exec beacon beacon agent add claude-oncall -owner alice -preset oncall \
  -machines edge-1,edge-2 -ssh-key "ssh-ed25519 AAAA… agent@workstation"
```

`-machines` 给 Agent 它自己的机器访问，即一条属于它自己的规则：点名的机器，或写 `all`：全部机器，含以后接入的。不给就一台也连不了。点名的机器可以带期限（`edge-1@72h`、`edge-1@2026-12-31`）。之后用 `beacon agent machines NAME …` 修改。同一份凭据也用于 MCP 工具和 REST API。独立令牌的公钥和机器记在令牌上（`token ssh-key`、`token machines`）。规则见[机器访问](../reference/permissions.md#machine-access)；[访问规则](#access-rules)可以按分组或标签、或以某些账号给它更多。

## 让 Agent 连上来 {#let-the-agent-connect}

两种方式，凭据相同：

- **用它自己的 ssh。** `list_machines` 会给出一段 `ssh_config` 和一行 `known_hosts`。它们供 Agent 自己的 `ssh`、`scp`、`sftp`、`rsync` 以及 `ssh -L` 端口转发使用。怎样放到位，见[接入 Claude Code](../integrations/claude-code.md#connect-with-your-own-ssh-scp-and-rsync)。
- **用 Beacon 的工具。** `run_command`、`read_file`、`write_file` 和 `edit_file` 的名字和用法都照着 Agent 自己的工具来。`list_machines` 列出机器，以及 Agent 在每台上能使用的账号。每个参数见 [MCP 工具](../reference/mcp.md)。每次工具调用都单独算一次会话，和其他会话一样录下来。

Beacon 为命令、shell、文件传输、端口转发和每次工具调用保留会话记录。采集内容取决于会话类型。

- **录像**在会话支持时采集终端活动，输入和输出都按原样记录。`data_dir/recordings/` 下可用的 asciicast v3 文件可在会话页面回放。
- **文字记录**保留命令或工具的输入和输出，或具备可用命令集成的 shell 中每条命令及其退出状态。
- **SFTP 和端口转发**保留连接信息。控制台分别显示录像和文字记录的采集状态，包括采集不完整和存储故障。
- **告警群**里每个 Agent 在每台机器上一条消息，附 **Replay** 链接，读者用自己的 Beacon 账号查看。

会话保留 `ssh.keep`（180 天），之后删除。

一个会话的录像最多记 16 MiB 的输入和输出，按实际经过的字节计。二进制数据在录像文件里要转义，占的地方更大，但最多是六倍。没有记录的内容一律不放行：下一段输入或输出放不进录像时，Beacon 关闭会话，并在 stderr 上告诉 Agent 原因。录像以一个标记结尾，会话记为在上限处停止。这样停下的工具调用返回 `ssh.recording_limit`。

这个上限适用于以命令方式进行的所有会话，包括 `rsync`、`scp -O`、经 `ssh` 的 `tar` 和 `git push`。更大的文件用 `scp` 或 `sftp` 复制：它们走 SFTP，SFTP 会话只保留元数据、不保留字节，所以不受这个上限限制。长输出用 `head`、`tail` 或 `grep` 截短。

录像无法写入时，Beacon 也会立即关闭会话，在 stderr 上告诉 Agent 原因，会话记为因录像失败而停止（`recording_failed`）。这样停下的工具调用返回 `ssh.evidence_unavailable`。会话绝不会在没有录像的情况下继续。

shell 的命令和退出状态按输出里的 shell 集成标记切分。shell 运行的任何程序都能打印这种标记，所以这份列表只作参考，并如此标明（`commands_advisory`）。录像保留键入的内容和机器原样送出的输出，标记也在其中。

没有终端的会话，例如工具调用或 `ssh 主机 命令`，送来的行以单独的 `\n` 结尾。回放时按终端的显示方式换成 `\r\n`。文件和文字记录保留原样。

## 账号、分组和访问规则 {#access-rules}

一台机器可以为多个**账号**接受 Beacon 的证书，每个账号带一句说明它在那里能做什么（`deploy`：部署网站；`beacon`：只读）。第一个是默认账号。`beacon machine add … -accounts deploy:deploys` 添加账号，`beacon machine set NAME -accounts …` 修改，Beacon 打印的配置只为这些账号信任它的 CA。机器还可以带**标签**（`env=prod`），并放在**机器分组**里，分组是一棵树（`Production / Databases`）；一台机器可以在多个分组里。

一次处理多台机器，就像 JumpServer 的资产列表那样：在**机器**页的表格里勾选它们，表格上方的栏可以把它们放入分组或移出分组（**机器分组**），给它们添加标签或去掉标签（**标签**），给它们添加一个带备注的账号或去掉一个账号（**账号**；已有这个账号的机器保持原样，每台机器至少保留一个账号），设置或清空它们的备注（**备注**），移除它们（**移除**，先确认，确认里会说是几台），或者在你能使用的每台机器上打开一个终端标签页（**在终端中打开**）。一次修改只调用一次（`POST /api/v1/machines/bulk`，MCP 里是带 `machines` 的 `save_machine` 和带 `names` 的 `remove_machine`），每台机器都单独检查、单独记录：它的设置多一个新版本和一条审计记录，核心机器只有所有者能改，账号只有人能改，期间被别人改过的机器留给你再看一次。这样添加的账号仍要在每台机器上存在，并让它的 sshd 为这个账号信任 Beacon 的证书颁发机构：机器页面上的**机器需要的设置**会说明怎么做。提示会说改了几台、哪些没改以及原因；告警群只收到一条消息。

**访问规则**决定谁能以哪些账号使用哪些机器。规则写明人、人组成的分组、所有人、Agent 或令牌，按名字、分组、标签选择机器或选择全部机器（包括核心机器），可以写明账号，还可以限定有效期（`-from`、`-until`）或停用。规则的主体以 Beacon 提供的每一种方式使用它选中的东西：shell、命令（`ssh 主机 命令`、`run_command`、作业）、文件（SFTP、`scp`、`rsync`、文件工具和文件管理器）、端口转发，以及在它选中的 [Kubernetes 集群](kubernetes.md)上用 `kubectl`。一个主体能到达的，是它所有规则的总和。详见[访问规则](../reference/permissions.md#access-rules)。

```bash
docker exec beacon beacon machine group add Production
docker exec beacon beacon machine group put production edge-1 edge-2
docker exec beacon beacon access add -name "Ops deploy" -subjects group:ops,agent:claude-oncall \
  -machines group:production -accounts deploy
docker exec beacon beacon access reach agent:claude-oncall
```

Agent 只能到达它自己的规则和它的所有者的规则都允许的。`beacon machine who edge-1` 列出谁能到达一台机器；控制台里机器抽屉的**谁能访问它**也显示同样的内容。反过来，`beacon access reach` 和**授权规则**页的**查看某人能访问什么**列出一个人、Agent 或令牌能访问什么：逐台机器，以哪些账号，经由它的哪些规则（`GET /api/v1/access?subject=user:bob`）；没有 `machines:write` 时，**我能访问什么**列出你自己的。经网关的机器只需要对它自己的访问：规则不必给任何人网关（[经网关的机器](#machines-behind-a-gateway)）。

用 `ssh -l deploy@edge-1 -p 17002 beacon.example.com` 或 `ssh -p 17002 deploy@edge-1@beacon.example.com` 以某个账号登录；只写机器名时，以规则允许的默认账号登录。用自己的名字代替机器名登录，`ssh -p 17002 alice@beacon.example.com`，会打开一个**菜单**，列出你能打开 shell 的机器：输入文字搜索，用方向键或输入编号选择，按 Enter，规则允许多个账号时再选账号。这个 shell 和其他会话一样；结束后回到菜单。什么都没输入时按 `q`，或按 Ctrl-D，退出菜单，菜单底部那一行也这样写着。不带终端时（`ssh -p 17002 alice@beacon.example.com list`）它打印机器列表和每台的连接方式。

### 账号模板 {#account-templates}

**账号模板**和 JumpServer 的一样，把一个机器账号描述一次：它的名称（`deploy`、`ops`）和它在机器上能做什么的备注。模板不保存密码或密钥，因为机器信任 Beacon 的证书颁发机构。在**账号模板**页，**添加到机器**把它的账号连同备注一次性添加到你勾选的机器、某个分组的机器（包括下级分组）或带某个标签的机器：每台机器都和上面一次修改多台机器时一样单独检查、单独记录（`POST /api/v1/account-templates/{name}/apply`，MCP 里是带 `machines` 和 `template` 的 `save_machine`），已有这个账号的机器保持原样。这个账号仍要在每台机器上存在，并让它的 sshd 为这个账号信任 Beacon 的证书颁发机构（**机器需要的设置**）。模板列出有它这个账号的机器。修改它的备注不会改动任何机器，移除它也不会去掉任何账号：它的机器保留各自的账号，要去掉账号，请在**机器**页勾选机器后用**账号**。

### 发现账号 {#discover-accounts}

机器页面**账号**一栏里的**发现账号**列出机器上已有的用户，和 JumpServer 的账号发现一样。Beacon 以你能使用的默认账号，通过自己的通道运行 `getent passwd || dscacheutil -q user || cat /etc/passwd` 读取它们（macOS 把人的账号放在目录服务里，而不是 `/etc/passwd`），Linux 机器有 `/etc/login.defs` 时，同一条命令先从中读出 `UID_MIN`：这是一个和任何命令一样留有记录的会话，有命令记录、回放，告警群里也有一行。它不改动机器上的任何东西。每个用户带着它的 UID、shell 和主目录；看起来属于系统自己的用户（UID 小于机器分给人的第一个 UID，即它的 `UID_MIN`，没有时为 1000，macOS 上小于 500，root 除外；`nobody`；`nologin` 或 `false` 这样的 shell）默认不显示，勾选**显示系统用户**后才列出；已经是这台机器账号的用户会标出来。`root` 不能勾选：只有主机上的 `beacon machine` 可以添加 root，列表里会这样说明。可以修改这台机器的人勾选要用的用户，点**添加所选账号**：这是对机器的一次修改，和任何账号修改一样记录、审计（`machine_update`，前后的账号），并回显到告警群。添加的账号不需要密码：Beacon 用自己的证书登录，由机器自己的 sshd 决定放谁进来，所以机器的设置必须为新账号信任 Beacon 的证书颁发机构（**机器需要的设置**）。

对应的 API 是 `GET /api/v1/machines/{name}/users`（`machines:ssh`，并能访问这台机器），MCP 里是带 `users` 和机器名的 `list_machines`；之后由人用 `POST /api/v1/machines/bulk` 和 `add_accounts` 添加账号。Telnet 设备没有可读的用户（`machine.telnet`）。

## 会话、命令和传输 {#sessions}

每个会话进行中都可以实时观看（控制台显示它的输出，或用 `GET /api/v1/sessions/{id}/live`），并可由有 `machines:write` 且能看到它的人带着原因结束（`beacon ssh terminate SESSION -reason TEXT`）：会话记录、审计日志和聊天会写明是谁、为什么。shell 的命令列出时带着各自在录像中的起点，回放可以跳到那里。

带终端的会话（控制台里或你自己的 `ssh` 里的 shell，或用 `ssh -t` 执行的命令）进行中还可以**共享**，就像 JumpServer 那样：别人从自己的浏览器加入，观看它，或者观看并在里面输入。会话自己的使用者在终端工具栏点**共享**；有 `machines:write` 且能看到它的人，在它的实时观看页共享。可以共享给某一个人（填对方的用户名），也可以生成一个任何已登录 Beacon 的人都能打开的链接；选择**观看**或**观看并输入**，以及有效期，从 10 分钟到 24 小时。共享不会比会话活得更久。链接只显示一次，Beacon 只保存它的 SHA-256。被共享的人在**会话**页的**共享给我的**里找到这些会话，点**加入**就从终端的当前画面开始看。只有登录控制台的人能加入；Agent 和令牌永远不能。REST：`POST /api/v1/sessions/{id}/shares`，带 `person` 或 `link`、`mode`（`watch` 或 `type`）和 `minutes`。

共享永远不会给任何人超出其自身权限的访问。要加入，对方自己必须能看到这个会话，就像观看它时一样。要输入，对方自己的访问规则还必须允许他以会话的账号使用这台机器；否则只能观看，页面上会说明原因。加入时检查对方的权限，权限一结束，对方的连接就会关闭。对方输入的内容会像会话自己的输入一样到达机器。有人加入或离开时，会话里的每个人都会看到一行提示：会话自己的使用者在自己的终端里，参与者和观看的人在各自的终端里。工具栏的列表显示谁在会话里、各自能做什么，带**移除**（对方不能再通过这个会话的任何共享回来）和**结束共享**（通过它加入的人会离开）。结束会话会结束其中所有人的连接。

记录会写明谁做了什么。录像里每次加入和离开都有标记，输入者变化时，输入前会有 `beacon: input from NAME`。别人输入的命令，在文字记录（`by`）和命令记录里写明是谁。会话记录列出谁加入过，带各自的方式以及加入和离开的时间。审计日志有 `ssh_share`、`ssh_share_join`、`ssh_share_leave`、`ssh_share_remove` 和 `ssh_share_end`，共享、加入、离开和移除也会通知聊天。

在机器上执行的每条命令都是一条**命令记录**：时间、谁（人，或人的 Agent）、机器、账号、命令和退出码，可以跨会话搜索。经端口转发以明文发往数据库的每条 SQL 语句也是，带着它的数据库（[连数据库](#databases)）。在 Beacon 启动 bash 4.4 及以上版本时带上的 shell 集成下，记录的是 shell 报告的命令。没有这个集成的 shell（更旧的 bash，例如 RHEL 7 的 4.2，或以别的方式启动的 shell）和 Telnet 设备上，输入的每一行都是一条记录，按键入的内容记下：通道看到的是按键，而不是 shell 将要执行的那一行，所以用 Tab 补全、历史或别名拼出来的行，按按键拼成的样子记录。每个移动的文件都是一条**文件传输**：SFTP 逐个操作、`scp` 和 `rsync` 的拷贝、文件工具，带方向、路径、大小和结果（被 Beacon 拒绝时为 `denied`）。两者保留的时间与会话相同。

通过工具（`write_file`、`edit_file`、控制台的文件管理器）写入，或经 SFTP、`scp` 上传的文件，在 Beacon 能知道时，其传输记录保留文件修改前后的 SHA-256；不超过 256 KiB 的文本文件还保留一份统一格式的差异，封存在会话录像旁边。文件名表明存放密钥的文件（`.env`、`id_rsa` 等 SSH 私钥、`*.key`、`*.pem` 之类）只保留哈希（[文件变成了什么](reconstruct.md#files)）。每条命令的输出都可以单独读取，来自文字记录或录像（[一条命令的输出](reconstruct.md#output)）。
**会话**、**命令记录**和**文件传输**页上的**导出 CSV** 会下载当前筛选选中的行，最新的在前，最多 10,000 行；符合条件的更多时，控制台会说明导出到此为止，缩小筛选范围再导出其余的行。脚本用列表自己的端点加 `format=csv` 拿到同样的文件。电子表格会当作公式执行的单元格（以 `=`、`+`、`-` 或 `@` 开头），开头会加一个单引号。

**作业**在多台机器、或一个分组的所有机器上执行同一条命令，每次 10 台，每台都是一次记录在案的会话：控制台的批量命令，或带 `machines` 的 `run_command`；带 `background` 时立即返回，`get_job` 返回每台机器目前为止的输出，或停止它。在控制台里，已结束作业的**再次运行**按它运行时的样子填好**执行命令**：同一条命令、同样的机器，可以修改，也可以直接运行。

### 向多台机器发送文件 {#send-a-file}

**作业 › 向机器发送文件**只需上传一次文件（最大 64 MiB），Beacon 通过 SFTP 把它写到所选每台机器（或某个分组的每台机器）的同一路径，每次 10 台：以 `/` 结尾的路径是目录，文件保留原名；缺少的目录会被创建。每台机器都按访问规则、以所选账号检查（不填时用规则允许的每台机器默认账号）；发送者不能使用的机器只影响它自己。每次写入都是一次 SFTP 会话并留下文件传输记录，整体是一个独立的作业：每台机器的结果、文件大小和 SHA-256，以及路径。REST：`POST /api/v1/jobs/files?path=/etc/app/&machines=web-1,web-2`，请求体是文件本身。

### 定时作业 {#scheduled-jobs}

人可以让作业按计划运行：每隔若干分钟，或按 cron 表达式（五个字段，按某个时区计：`30 3 * * *` 加 `Asia/Shanghai` 表示当地每天 03:30）。**作业 › 定时作业**可以添加、停用或启用、立即运行，并列出最近的运行；每次运行都是一个普通作业，可以从定时作业点进去。定时作业总是以创建它的人的身份运行，并且只在他仍能访问的机器上运行：保存时检查他现在能否在那些机器上运行这条命令，每次运行再逐台检查。创建者已经不能运行作业时（账号被停用、角色被降低），这次运行会被拒绝，拒绝记录在它的历史、审计日志和聊天里。上一次运行还没结束时到点的运行会跳过；Beacon 停止期间错过的运行不会补跑。只有创建者能修改定时作业运行的内容；有 `machines:write` 的人能看到所有定时作业，可以停用或删除任何一个。Agent 自己安排工作，用 `run_command`；REST 是 `/api/v1/job-schedules`。

### 指明 Agent 运行 {#run}

Agent 自己的 `ssh`、`scp`、`sftp` 或 `rsync` 可以说明它的工作为哪次 Agent 运行而做、原因是什么，让记录把它的会话、命令和文件传输与这次运行联系起来：

```bash
ssh -o SetEnv=BEACON_RUN=0cdfbada62dd/9f3c -o SetEnv="BEACON_REASON=restart the stuck relay" web-1 'systemctl restart relay'
```

`BEACON_RUN` 是 `ALERT/DELIVERY`，即唤醒 Agent 的钩子给出的两个 ID（`beacon-oncall` 会把它设在 Agent 程序的环境里）；也可以是 Agent 自己的一个 ID，由字母、数字、`-`、`_` 和 `.` 组成。`BEACON_REASON` 是一行文字，原样保留，按来自 Beacon 之外的文本清理，超过 500 个字符截断。变量已在 Agent 的环境里时，Beacon 给出的 `ssh_config` 配置段里的 `SendEnv` 一行会在每次连接时发送它们；用自己的配置时，加上 `-o SendEnv="BEACON_RUN BEACON_REASON"`。每个会话通道在 shell、命令或子系统开始前发送；端口转发沿用它所在连接上的会话最后给出的值。它们留在通道上：机器看不到。格式不对的运行 ID 不会被记录，`ssh` 会打印原因。[还原发生了什么](reconstruct.md)按运行 ID 读回。

## 通过 Beacon 运行 Ansible {#ansible}

Ansible 本来就走 SSH，所以人和 Agent 用自己的 `ansible` 和 `ansible-playbook` 经通道运行，用自己的密钥登录，和用 `ssh` 一样。Beacon 不保存、也不运行自己的 playbook。它给出清单、连上机器，并记录每个任务。

1. **拿到清单。**`GET /api/v1/machines?format=ansible` 把你能在上面打开会话的机器列成一份 Ansible 原样就能读的清单（YAML）：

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

   - 每台机器都经通道的公网地址连接（**设置 › SSH 通道**；没有设置时返回 `ssh.no_public_address`）。`ansible_user` 是机器名，以你的访问规则允许的默认账号登录。带上 `account=deploy` 时，清单只列出你能以 `deploy` 使用的机器，并以 `deploy@web-1` 登录。
   - 分组就是机器分组，按原有层级嵌套（用 ID，`-` 写成 `_`），以及标签（`label_KEY_VALUE`）。`beacon_accounts` 是你在每台机器上能用的账号；`beacon_critical` 标出核心机器。
   - 机器列表的筛选条件同样适用：`group`、`label`、`state` 和 `q`，所以 `?format=ansible&group=production` 只给一个分组。
   - `ansible_remote_tmp` 让 Ansible 的临时文件留在账号自己的主目录里。不设时，Ansible 会去找 `ansible_user` 的主目录，而它是机器名，不是机器上的账号，结果会在主目录里留下一个叫 `~web-1` 的目录。
   - Telnet 设备不在清单里：Ansible 的模块需要文件和 Python。
   - 通过 MCP，`list_machines` 带上 `ansible: true` 时，会为它列出的机器在 `ansible_inventory` 里给出同样的清单。

2. **信任通道的主机密钥**，只需一次，和你自己的 `ssh` 一样。把清单注释里给出的那一行 `beacon ssh-ed25519 AAAA…`（在中心上 `beacon ssh status` 会打印这个密钥）加到 `~/.ssh/known_hosts`。`HostKeyAlias=beacon` 让每台机器都用它。

3. **写好 `ansible.cfg`**，指定你自己的密钥，并打开 pipelining：

   ```ini
   [defaults]
   inventory = beacon.yml
   private_key_file = ~/.ssh/beacon-agent

   [ssh_connection]
   pipelining = True
   ```

   打开 pipelining 后，Ansible 把每个模块从命令的标准输入送过去。一个任务通常就是一个会话，而不打开时是四五个；模块连同参数作为会话的 `stdin` 留在文字记录里。Ansible 自己的 `ControlMaster` 和 `ControlPersist` 保持原样：这样每台机器只有一条到通道的连接，承载它的所有会话。

4. **运行**，并指明这次运行：

   ```bash
   BEACON_RUN=deploy-20261206 BEACON_REASON="roll out the new motd" ansible-playbook site.yml
   ```

记录里能看到：

- **Ansible 执行的每条命令都是一个会话**，类型为 `exec`，同时是一条带退出码的命令记录：运行模块的 `python3`，以及不用 pipelining 时临时目录的 `mkdir`、`chmod` 和 `rm`。
- **Ansible 拷贝的每个文件都是一个 SFTP 会话**，带一条文件传输记录：不用 pipelining 时是模块本身（`AnsiballZ_copy.py`），以及 `copy` 和 `template` 发送的文件，它们保留哈希，文本文件还保留差异（[文件变成了什么](reconstruct.md#files)）。
- **这次运行。**清单里的 `SendEnv` 会把 `ansible-playbook` 环境里的 `BEACON_RUN` 和 `BEACON_REASON` 随每个会话发出（[指明 Agent 运行](#run)）；在 `ansible_ssh_extra_args` 里加 `-o SetEnv=BEACON_RUN=…` 效果相同。在时间线上，`run=deploy-20261206` 按顺序列出这次 play 的会话、命令和文件（[还原发生了什么](reconstruct.md#run)）。
- **制动和任何 `ssh` 一样起作用。**规则不再给出的机器、暂停的通道或被结束的会话，会让任务以不可达失败。

Ansible 的 `become` 在机器上运行 `sudo`，和其他命令一样：账号能用它做什么，由机器的 `sudoers` 决定。

## 连数据库 {#databases}

想不持有密码就使用 PostgreSQL、MySQL、SQL Server、MongoDB 或 Redis 数据库，并且即使服务器要求 TLS，也让每条语句或命令连同它的结果都被记录下来，就让 Beacon 保管它的登录凭据、替你登录：见[数据库](databases.md)。本节讲的是另一种适用于任何数据库的方式：经机器转发到它的端口，由客户端持有登录凭据。

数据库要通过能访问它的那台机器、用端口转发连接，这个人或 Agent 需要能访问那台机器。以 `db-1` 上的 PostgreSQL 为例：

```bash
ssh -p 17002 -N -L 5433:127.0.0.1:5432 db-1@beacon.example.com
psql "host=127.0.0.1 port=5433 user=app dbname=appdb sslmode=disable"   # 也可以让 DBeaver、DataGrip 或任何客户端连 127.0.0.1:5433
```

这次转发就是一个会话：谁开的、经由哪台机器、连到哪个地址和端口、什么时候、持续多久、传了多少字节，都在会话页和审计日志里；暂停、结束会话或改了规则，转发会立即关闭。

**SQL 语句。** Beacon 中转到数据库端口的转发时，会顺路读取 PostgreSQL 或 MySQL 协议（MariaDB 的也一样），记录客户端发出的每条语句。每条都是一条类型为 `sql` 的命令记录：谁、哪台机器、转发所在的会话、客户端给出的数据库和数据库用户、时间以及语句文本。它们显示在这次转发的会话页上，也在**命令记录**里（**SQL 语句**，或 `GET /api/v1/commands?kind=sql`），和其他命令一样可以搜索、导出 CSV；会话页列出最近的 1,000 条。转发自己的记录写明按哪种协议读取、登录的用户和数据库，以及记录了多少条语句。Beacon 读的是经过的数据的副本：它从不拖住连接，也不改动其中任何一个字节。

哪些端口会被读取：

- 机器声明为数据库的端口，每个是一个端口加 `postgres` 或 `mysql`，转发到哪台主机都算：在机器的**编辑**里填**数据库端口**，或在 `PATCH /api/v1/machines/{name}` 和 `save_machine` 里用 `databases`，或 `beacon machine set db-1 -databases 5432=postgres,6432=postgres`。
- 机器一个都没声明时，转发到 5432 端口按 PostgreSQL 读取，转发到 3306 按 MySQL 读取。
- 转发到其他端口只中转，不读取。

记录什么，不记录什么：

- 简单查询，以及预备语句的语句文本（PostgreSQL 的扩展协议，大多数驱动用它；MySQL 的 `COM_STMT_PREPARE`），按发出时的原样。预备语句在预备时记录一次，并标明是预备语句；之后每次执行不再重复记录。
- 从不记录密码或登录过程的任何其他内容。从不记录绑定到预备语句参数上的值（其中可能有秘密），也不记录 MySQL 的查询属性，以及 `COPY` 和 `LOAD DATA LOCAL INFILE` 的数据。
- 语句里用来设置密码的字面量（`PASSWORD '…'`、`IDENTIFIED BY '…'`）尽可能记录成 `'***'`。写在语句文本其他位置的秘密会按原样记录。
- 超过 16 KiB 的语句会被截断，并带一个标记写明原本多长。
- 在 MySQL 里，`USE` 语句或切换数据库会改变之后的语句所记录的数据库；不检查服务器是否接受了这次切换。

Beacon 读不了某次转发时，会停止读取并继续中转；转发的会话页写明原因，从那之后的语句不会被记录：

- **已加密**：客户端和服务器商定使用 TLS（或 PostgreSQL 的 GSSAPI 加密），或客户端一开始就直接走 TLS。只有不使用 TLS 的客户端，其语句才会被记录。`psql`、MySQL 客户端和大多数驱动会先尝试 TLS，只要服务器提供就会用上，MySQL 8 默认就提供，所以经 Beacon 连接时要把它关掉：PostgreSQL 用 `sslmode=disable`，MySQL 用 `--ssl-mode=DISABLED`。SSH 通道只把转发加密到机器为止；从机器到另一台主机上的数据库，这时连接是明文的，所以只在可信的网络里这样做，或者让数据库就在这台机器上。
- **已压缩**：MySQL 客户端和服务器商定使用压缩协议。
- **不是预期的协议**：数据库端口上传输的字节不是 PostgreSQL 或 MySQL 的协议。
- **消息超过 1 MiB**：超过这个大小的语句会让读取停止。
- **Beacon 跟不上**：Beacon 宁可停止读取，也不拖慢连接。

语句只会被记录，从不被拒绝。如果不论客户端怎么做，每条语句都必须留下记录，请开启数据库自己的审计日志（PostgreSQL 的 `log_statement`、MySQL 的审计插件），并只给 Agent 所需权限的数据库账号。网页版数据库客户端和 RDP 会话不在 Beacon 的范围内（[目标](../about/goals.md#not-doing)）。

## 暂停，或停下某一个 Agent {#pause-or-stop-one-agent}

`beacon ssh pause` 立刻关闭所有正在进行的会话，并拒绝新的会话，直到 `beacon ssh resume`。`ssh status` 显示当前状态。有 `machines:write` 的都能暂停通道；只有人，或主机上的 `beacon ssh resume`，才能恢复。

只想停下某一个 Agent，就在它的页面上吊销凭据或删除它，或者执行 `beacon token revoke NAME`。它在机器上打开着的一切立即关闭。还有哪些开关有同样的效果，见[停下 Agent，暂停一切](stop.md)。

连接始终绑定在它打开时的那台机器上。删除机器、重新添加机器或去掉它登录用的账号，都会关闭在它上面打开着的一切，规则改了、不再给这台机器时也一样；多路复用的连接也不会在改动后的机器上打开新会话。

## NAT 后面的机器 {#machines-behind-nat}

有些机器 Beacon 连不进去：在 NAT 后面、在只许出不许进的防火墙后面，或者放在家里。这样的机器用它自带的 OpenSSH 客户端主动连到通道上。Beacon 再通过这条连接访问它的 sshd。机器上不用装任何东西。

1. **在机器上以 root** 生成它连出去用的密钥：

   ```bash
   ssh-keygen -t ed25519 -N '' -C 'beacon connector edge-9' -f /etc/ssh/beacon_connect_key
   ```

2. **在中心上**登记这把密钥（`-key` 填机器上 `/etc/ssh/beacon_connect_key.pub` 的内容）：

   ```bash
   docker exec beacon beacon machine add edge-9 connector -key "ssh-ed25519 AAAA… beacon connector edge-9" -note "office NAS"
   ```

   你会看到 `added edge-9 as a connector machine (user beacon): it connects out to Beacon with ssh -R; …`，以及一段给机器用的脚本。脚本先和普通机器一样配置 CA 和 `beacon` 账户，再创建 `beacon-connector` 用户和一个带 `Restart=always` 的 systemd 单元。

   机器的主机密钥和其他机器一样要固定。用 `-host-key` 给出，或者让 Beacon 在第一次连接时自己学（审计日志和告警群都会说明）。通过连接器，Beacon 只学 Ed25519 密钥；没有这种密钥的机器，由人或主机上的 `beacon machine` 给出主机密钥。第一个会话之前，Beacon 经连接器向机器的 SSH 服务询问它的其余主机密钥并记下（`machine_host_key`）；如果其中一把在另一台机器名下，或者给出的密钥不在其中，Beacon 拒绝这台机器（`machine_host_key_refused`）。

   每台机器用自己的密钥连出来：别的机器已经登记的密钥，Beacon 会拒绝。从镜像克隆的机器带着原机的密钥，要在克隆机上新生成一把。一条连接只在机器仍有它登录时的密钥和登记时才承载这台机器。重新添加机器、换密钥，或把它改成 Beacon 直连的机器，都会关闭这条连接，systemd 单元会重新连上来。

此后一切和普通机器相同：`ssh`、`scp`、`rsync`、工具、录像、暂停开关。

- `machine list` 显示 `connector: true` 和 `connected`。
- 连接器没连上的机器立刻失败（`machine.disconnected`）。
- Beacon 重启后，各个单元几秒内重新连上。
- 连接器密钥只能以它那台机器的身份登录，不能开会话。

通道在这里保证什么，见[安全模型](../self-hosting/security.md)。

## 经网关的机器 {#machines-behind-a-gateway}

一个内网里常常只有一台机器 Beacon 连得上，其余的都连不上。不必给每台都装连接器，可以像 JumpServer 的网关那样，把这一台指定为其他机器的**网关**。之后 Beacon 像 `ssh -J` 一样经它访问那些机器：先登录网关，请网关的 sshd 为它开一条到那台机器内网地址的 TCP 转发，再在这条转发上和那台机器自己的 SSH 握手，用的是那台机器固定的主机密钥和为它的账号签发的证书。网关上不用装任何东西。

1. **添加网关**，和其他机器一样：按地址添加，或者作为 NAT 后面的机器用它的连接器添加。只有一跳：网关要么按地址连接，要么经它自己的连接器连接，从不再经过别的网关；其他机器经过的机器，自己也不经网关。

2. **让网关的账号可以转发。** Beacon 以网关的默认账号（除非另选，是 `beacon`）登录网关，所以网关的 sshd 必须允许这个账号做 TCP 转发：`AllowTcpForwarding yes`（OpenSSH 的默认值）或 `local`。要把它限制在网关后面的机器，在网关的 `/etc/ssh/sshd_config.d/beacon.conf` 的 `Match User` 段里加上它们的地址作为 `PermitOpen`，然后运行 `sshd -t` 并重新加载 sshd：

   ```
   Match User beacon
     TrustedUserCAKeys /etc/ssh/beacon_ca.pub
     AllowTcpForwarding local
     PermitOpen 10.0.0.12:22 10.0.0.13:22
   Match all
   ```

   `PermitOpen` 限制这个账号的每一条转发，包括人和 Agent 在网关上用 `ssh -L` 打开的转发。有机器经过网关后，网关的抽屉在**作为网关的机器**下列出它们，**机器需要的设置**开头会说明它的 sshd 要为它们允许什么，并列出它们的地址。

3. **添加网关后面的每台机器**，带上网关，以及机器在网关网络中的地址：内网地址，或者网关能解析的名字。

   ```bash
   docker exec beacon beacon machine add db-1 10.0.0.12 -gateway edge-gw -note "orders database"
   ```

   你会看到 `added db-1 at 10.0.0.12:22 through the gateway edge-gw as beacon; its host key is …` 和这台机器的配置。Beacon 经网关询问每一种主机密钥，和对其他机器一样，并固定这台机器自己的密钥。然后像其他机器一样配置它（[添加机器](#add-a-machine)）：在机器上执行，或者用**替我设置**，它同样经网关连接。控制台里，**添加机器**在**通过地址**下有一个**网关**下拉框；REST 和 MCP 用 `gateway`（`POST /api/v1/machines`、`save_machine`）。

此后一切和普通机器相同：`ssh`、`scp`、`sftp`、`rsync`、`ssh -L`、工具、作业、终端和它的文件管理器、**检测 SSH**、录像和暂停开关。在**机器**页，它的**连接**显示 `经 edge-gw`，抽屉里写明网关；终端的机器树在它旁边显示 `经 edge-gw`；`machine list` 和机器菜单写作 `via edge-gw`。

它是怎样保证的：

- **访问看的是机器本身。** 到达 db-1 只需要对 db-1 的访问；没有人需要网关的规则。网关这一跳用的是 Beacon 自己的证书，从不是人或 Agent 的证书。它签给网关的默认账号，有效五分钟，只能做端口转发：用它打开的会话只会运行 `false`。它的密钥 ID 写明 Beacon 的连接、目标机器、它的地址和为谁连接（`beacon 20261203-101500-3fa2c1 to db-1 (10.0.0.12:22) for alice via console`），网关的 sshd 会把它写进日志。db-1 拿到的是这次连接的证书，和其他机器一样。
- **记录属于机器本身。** db-1 上的会话和其他机器一样录像。会话记录写明网关（`gateway`，会话页面上的**网关**），录像标题以 `via gateway edge-gw` 结尾。Beacon 不为这条转发在网关上记录会话：那里什么都没运行，经过的是 db-1 的 SSH，从 Beacon 到 db-1 全程加密。网关自己的 sshd 日志以 Beacon 的证书记下这条转发。
- **线路是一项设置。** 用 `beacon machine set db-1 -gateway edge-gw2` 修改（`-gateway -` 表示不经网关），或者在机器的**编辑**里改**网关**，或者在 `PATCH /api/v1/machines/{name}` 和 `save_machine` 里用 `gateway`。它需要修改这台机器所需的一切，新网关是核心机器时还需要 owner。它记入机器的设置历史，可以随早期版本恢复，写进审计日志并告诉聊天群，旧线路上打开的连接会关掉。机器固定的主机密钥不变，所以线路错了会在握手时失败，而不会连到别的机器。
- **仍然一台机器一条记录。** 同一个网关后面的两台机器不能用同一个地址，任何两台机器不论在哪里都不能共用主机密钥。所以网关后面 `127.0.0.1:22` 上网关自己的 sshd，会被当成网关的第二条记录拒绝。Beacon 自己主机上的网关只能在主机上用 `beacon machine` 指定：它后面的每个地址都是从这台主机拨出的。
- **在用的网关不能移除。** 其他机器还经过的机器，移除会被拒绝（`machine.gateway_in_use`），直到它们换一个网关或不用网关。
- **每条连接各有一条。** Beacon 到 db-1 的每条连接都有一条自己的网关连接，随它一起关闭；Agent 的一条 `ssh` 连接里的所有会话和转发共用一条。
- **来源地址。** 设置了 `ssh.source_addresses` 时，网关的证书带上这些地址；db-1 的证书不带，因为 db-1 看到连接来自网关（[SSH 通道](../reference/config.md#the-ssh-channel)）。

出问题时，错误和**检测 SSH** 会说明是哪一跳：

| 检测 SSH | 错误里写的 | 查什么 |
| --- | --- | --- |
| `gateway_unreachable` | `the gateway edge-gw is unreachable` | 网关的地址、防火墙和 sshd，或者它的连接器 |
| `gateway_host_key_mismatch` | `the gateway edge-gw did not show the host key pinned for it` | 重新固定之前，先核对网关的指纹 |
| `gateway_refused` | `the gateway edge-gw did not accept Beacon's certificate for beacon` | 网关的账号和它的 `TrustedUserCAKeys` |
| `gateway_forward_failed` | `the gateway edge-gw could not reach 10.0.0.12:22` | 网关上的 `AllowTcpForwarding` 和 `PermitOpen`，以及这个地址在它网络中是否正确 |
| `host_key_mismatch`、`authentication_incomplete` | `db-1 (through the gateway edge-gw) …` | db-1 本身，和其他机器一样 |

## Telnet 设备 {#telnet-devices}

交换机、路由器和较老的设备常常只支持 Telnet。把它添加为协议是 `telnet` 的机器，再把它的登录信息交给 Beacon，人和 Agent 就能像使用任何机器一样使用它的 shell：在控制台的终端里（和 JumpServer 的终端一样），经通道用 `ssh`，以及用 `run_command` 和作业在它的提示符处输入命令。Beacon 替连接的人和 Agent 登录，所以谁都不持有设备的密码，每个会话都有记录。

**Telnet 不加密。** 在 Beacon（或网关）和设备之间，经过的内容，包括设备的密码，沿途任何人都能读到；设备也没有主机密钥：Beacon 无法把它和这个地址上的其他东西区分开。只在你信任的网络中使用 Telnet，或者经设备所在网络中的网关连接，让明文不离开那个网络。

1. **添加设备**，最好放在它所在网络的网关后面：那个网络里任何一台 Beacon 通过 SSH 连接的机器都可以（[经网关的机器](#machines-behind-a-gateway)）。

   ```bash
   docker exec beacon beacon machine add core-sw1 10.0.0.2 -protocol telnet -gateway edge-gw -note "core switch"
   ```

   你会看到 `added the Telnet device core-sw1 at 10.0.0.2:23 through the gateway edge-gw; …`。不写端口时是 23。添加时 Beacon 不连接设备，不固定密钥，也不打印配置：设备上什么都不用装；网关的 sshd 要允许它的默认账号转发到 `10.0.0.2:23`，和网关后面的其他机器一样。控制台里，**添加机器**有**协议：Telnet，用于网络设备**，选中后隐藏 NAT 选项和操作系统，并显示这段提醒；REST 和 MCP 接收 `protocol: telnet`（`POST /api/v1/machines`、`save_machine`）。协议和地址一样，只有带 `-replace` 重新添加机器时才会改变，重新添加会删除 Beacon 保存的登录信息。

2. **把登录信息交给 Beacon。** 在设备的抽屉里，**设备登录信息** › **设置登录信息**为它在 Beacon 中的某个账号（默认是 `beacon`，除非你设了别的）填写设备的用户名和密码。在命令行里，密码从标准输入或文件读取，不要写在参数里：

   ```bash
   printf '%s\n' 'the-device-password' | docker exec -i beacon beacon machine login core-sw1 -username admin -password-file -
   ```

   REST：`PUT /api/v1/machines/{name}/accounts/{account}/login`，带 `username` 和 `password`。由能修改这台设备的人提供（能访问全部机器；核心设备要所有者），Agent 和令牌都不行：Agent 使用登录信息，但不持有它。Beacon 用从主密钥派生的密钥加密保存，之后不再显示：抽屉和 API 只显示 `login_set`。没填的字段保持已保存的内容；只要求密码的设备不需要用户名。**删除登录信息**（同一路径的 `DELETE`，或 `beacon machine login NAME -clear`）会删除它。审计日志（`machine_login_set`、`machine_login_clear`）和聊天会说明设置或删除了登录信息、是谁做的，但从不包含登录信息本身。

3. **检测一下。** 抽屉里的**检测连接**（`POST /api/v1/machines/{name}/check`）沿登记的路径打开连接，读取设备发来的最初几个字节后关闭，不发送任何内容：设备有应答是 `ready`，接受连接但 5 秒内什么都没发是 `telnet_silent`，立刻关闭连接是 `telnet_closed`，没有任何应答是 `unreachable`；经网关时还有网关的那些结果。它不能验证应答的是哪台设备。

4. **使用它。** 在**终端**里打开，或点抽屉里的**打开终端**；Agent 经通道运行 `ssh core-sw1`，或用 `run_command` 并指定 `machine: core-sw1`。Beacon 先登录，再把设备的 shell 提示符交给你。

Beacon 这样登录：它读取设备正在打印的那一行，和三个提示符比对；这三个提示符是正则表达式，可以随登录信息一起修改（**设备提示符**；`-login-prompt`、`-password-prompt`、`-shell-prompt`；`login_prompt`、`password_prompt`、`shell_prompt`）。在登录提示符处（默认 `(?i)(login|username|user name)\s*:\s*$`）输入用户名，在密码提示符处（默认 `(?i)password\s*:\s*$`）输入密码，看到 shell 提示符（默认 `[>#$%]\s*$`）就算登录完成。设备停下片刻不再打印时，提示符才算数。这期间输入的内容会先等着，Beacon 登录后再发给设备。无法登录时，它会说明原因，错误码是 `machine.telnet_sign_in`：设备没有要求登录、设备拒绝了登录信息，或者 20 秒内设备没有显示 shell 提示符；或者设备要求登录，而 Beacon 没有为这个账号保存登录信息。没有保存登录信息时，人照旧在设备提示符处自己输入，Agent 只能访问不要求登录的设备。

它是这样成立的：

- **访问和其他机器一样。** 给了这台设备的规则，就给了它的 shell、`run_command` 和作业；主体，按名字、分组或标签选择机器，账号，有效期，都照常生效。设备的账号不对应设备上的任何人：它们保存 Beacon 用来登录的登录信息，并让写了账号的规则能选中它。
- **有 shell，没有文件。** 控制台的终端、机器菜单和经通道的 `ssh` 都能打开它的 shell；`ssh_config` 配置段会列出它。`ssh core-sw1 'show version'`（带命令）、`scp`、`sftp`、转发、文件工具（`read_file`、`write_file`、`edit_file`、`search_files`）、文件管理器、分发文件以及**帮我配置**都会以 `machine.telnet` 拒绝它，并说明那里只能用 shell 和 `run_command`。
- **在提示符处运行命令。** `run_command`（以及 `POST /api/v1/machines/{name}/run`）先登录，再在设备提示符处逐行输入命令，每行之后等待 shell 提示符，返回这些行打印的内容，去掉设备对命令的回显和提示符。分页提示（`--More--` 之类）会用空格应答。设备不报告退出码：`exit_code` 是 null，并有一条 `note` 说明；作业在设备上的结果是 `done`，而不是 `ok` 或 `failed`。某一行在超时前没有等到提示符，运行就此结束（`timed_out`），带着设备已打印的内容。`cwd` 和 `stdin` 会被拒绝。能关掉设备分页时请关掉（把 `terminal length 0` 写成命令的第一行）。
- **和 SSH 会话一样记录。** 每个会话以 asciicast v3 录制，可以回放、实时观看、共享和结束；暂停开关和访问权限结束都会关闭它。录像显示设备的提示符，写着 `signed in by Beacon as admin`，并标出 Beacon 在哪里输入了密码，但不录密码。它的记录写着 `protocol: telnet` 和 `signed_in_as`，审计日志是 `telnet_shell` 或 `telnet_exec`，聊天里是 `used Telnet for …, N lines entered`。
- **会话文字记录就是输入的每一行。** 设备不会打印 shell 集成的标记，所以在它的 shell 里输入的每一行都算一条命令，带着设备之后打印的内容，没有退出码，并且每行都是一条命令记录。用 `run_command` 运行的命令同样逐行列出，带着各自的输出和在录像中的起点。
- **密码从不显示。** Beacon 在设备的密码提示符处输入保存的密码，密码只发给设备：录像、会话文字记录、命令记录、审计日志、聊天和任何应答里都没有。设备在任何地方把它打印回来（回显密码的设备，或包含密码的配置），Beacon 都会在有人看到或记录之前把它换成 `********`。
- **人输入的密码不被记录。** 没有保存登录信息时，设备读取密码时人输入的内容只发给设备：录像里只有 `beacon: NAME typed at a password prompt; not recorded`，会话文字记录和命令记录都看不到它。Beacon 在这些情况下把一行当作密码：设备最后一行是密码提示（`Password:`、`Enter password for …:`、`PIN:`、`Enable secret:`，以及中文的“密码”“口令”）；这一行紧跟在登录提示之后、设备还没打印别的内容（用户名和密码一起粘贴）；或者行模式的设备接管回显来隐藏输入。
- **终端。** Beacon 请设备回显并抑制继续信号（go-ahead），告诉它终端类型（`xterm-256color`）和窗口大小（NAWS，每次调整大小时再发），其余选项一律拒绝。对不回显的设备，Beacon 在设备收到之前自己回显输入的内容，密码除外。`run_command` 的命令使用 500 列宽、200 行高的终端，让设备少换行、少分页。

Beacon 读的是设备的提示，读不到设备的心思，限制如下。人在提示出现之前输入的密码（紧跟用户名之后的除外），或者在不提“密码”、设备也不靠回显隐藏的提示处输入的密码，会照常被记录。伪装成密码提示的提示（设备或 shell 的提示以 `Password:` 结尾）会让在它后面输入的行不进录像、不进命令记录，但设备打印回来的内容照样记录。隐藏的一行在回车时结束，超过 1 KiB 后不再隐藏。保存的密码短于四个字符时，不会从设备打印的内容中替换掉。输出的结尾如果像 shell 提示符，命令的输出可能提前结束。请使用网关，并更换可能被记录过、或经过不可信网络的设备密码。

Telnet 设备通过地址或网关访问，网关本身可以是 NAT 后面的机器；设备不运行连接器。按名字拨号、结果连到 Beacon 自己的主机或其链路地址的设备会被拒绝，只有主机上的 `beacon machine` 能在这样的地址上添加设备。Telnet 设备不能做别的机器的网关。它的登录信息和设备保存在一起，不在密码库里：谁能使用它由访问规则对这台设备的规定决定，没有人能把它读回来。

## 检查一下 {#check-it}

1. **让 Agent 执行一条命令：**

   ```
   ssh -F ~/.ssh/beacon-claude-code.conf edge-1 hostname
   ```

2. **查看会话。** 打开控制台的**会话**（`/workspace/sessions`），或调用 `list_sessions`。会话带有回放记录，操作人应显示为 `人 / Agent`。配置了告警群时，群里也会收到回放链接，读者登录后按权限查看。

通道拒绝时会说明原因。[Agent 连不上机器](../self-hosting/troubleshooting.md#the-agent-cannot-reach-a-machine)列出了每条消息和对应的处理办法。审计日志把拒绝记为 `ssh_refused`，带上机器和原因；同一身份、机器和原因每分钟记一次。

## 下一步 {#next}

- [让 Agent 值班](on-call.md)：把 Agent 送上机器的证据，以及围绕它的整个循环。
- [复查 Agent 做了什么](console.md)：会话、文字记录和回放。
- [停下 Agent，暂停一切](stop.md)：各个刹车，以及每一个会关掉什么。
