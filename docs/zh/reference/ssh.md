---
sourceHash: sha256-72be864c
---

# SSH

日常步骤见指南：[机器](../guide/machines.md)、[登录机器](../guide/login.md)和[授权规则](../guide/access.md)。

命令行在 `compose.yaml` 所在的目录运行。例子里 Beacon 的公开地址是 `beacon.example.com:17002`。

## 登录名 {#user-names}

| 命令 | 登录到 |
| --- | --- |
| `ssh -p 17002 web-1@beacon.example.com` | `web-1` 的默认账号 |
| `ssh -p 17002 deploy@web-1@beacon.example.com` | `web-1` 的账号 `deploy` |
| `ssh -p 17002 alice@beacon.example.com` | 机器菜单，输入编号或名称选择 |

`scp`、`sftp`、`rsync` 和端口转发使用同样的登录名。

## 设置 {#settings}

在**堡垒机 › SSH 访问**里修改，对应的键见[系统设置](config.md#the-ssh-channel)。

| 设置 | 含义 |
| --- | --- |
| **公开地址** | 大家用 `ssh` 连接时填的地址，例如 `beacon.example.com:17002`。这个端口要直接对外开放，不能经过 HTTP 反向代理 |
| **来源地址** | 机器看到的 Beacon 地址。填了以后，证书只有从这些地址连过来才有效 |
| **间隔** | 多久检测一次每台机器的 SSH，默认 5 分钟 |
| **检测的账号** | 只检测默认账号，或检测所有账号 |
| **会话保留** | 会话、录像、命令记录和文件传输保留多久，默认 180 天 |
| **录像存放位置** | 本机，或 S3 兼容存储 |

## NAT 后的机器 {#behind-nat}

用于 Beacon 无法直接连接的机器。这台机器要能访问 Beacon 的公开地址。

1. 在机器上以 root 生成密钥，复制输出的公钥：

   ```bash
   ssh-keygen -t ed25519 -N '' -f /etc/ssh/beacon_connect_key
   cat /etc/ssh/beacon_connect_key.pub
   ```

2. 在 Beacon 里点**添加机器**，**连接方式**选择 **NAT 后**，把公钥粘贴到**连接密钥**，保存。

3. 在机器页面的**接入**里复制安装脚本，在机器上以 root 运行。

::: warning OpenSSH 9.8 之前的版本
先用 `ssh -V` 查看版本。版本早于 9.8 时，运行前先删除脚本里含 `PerSourcePenaltyExemptList` 的那一行，否则 sshd 无法启动，这台机器将无法登录。
:::

脚本会安装服务 `beacon-connector`，连接断开后自动重连。连接状态显示在机器列表里。

添加时没填公钥，或者以后要换公钥，用命令行：

```bash
docker compose exec beacon beacon machine connector nas-1 -key "ssh-ed25519 AAAA…"
```

每台机器使用单独的密钥。

## 经网关连接 {#gateway}

用于只有一台机器可以从外部访问的网络。这台机器作为网关，无需安装任何程序。

1. 按平常的步骤[添加网关](../guide/machines.md#add-a-machine)，例如 `edge-1`。

2. 添加内网的机器：地址填写内网地址，例如 `10.0.0.12`，**网关**选择 `edge-1`。或者：

   ```bash
   docker compose exec beacon beacon machine add db-1 10.0.0.12 -gateway edge-1
   ```

3. 在机器页面点**运行安装脚本**。

网关的 sshd 要允许 TCP 转发，这是默认设置。要只允许转发到指定的机器，在网关上写入 `/etc/ssh/sshd_config.d/beacon-gateway.conf`：

```
Match User beacon
  AllowTcpForwarding local
  PermitOpen 10.0.0.12:22 10.0.0.13:22
Match all
```

再运行 `sshd -t && systemctl reload ssh`。

网关本身不能再经其他网关连接。仍有机器经它连接时，网关不能移除。

## 连接令牌 {#connection-tokens}

用于不便配置密钥的客户端，例如 FileZilla 和 WinSCP。连接令牌是一个临时密码，只能用一个账号登录一台机器。

1. 在机器页面点**获取连接令牌**，选择账号、有效期和登录次数，点**生成连接令牌**。

2. 复制用户名和密码。密码只显示这一次。

3. 在客户端里填写：

   ```bash
   ssh -p 17002 -o PubkeyAuthentication=no deploy@web-1@beacon.example.com
   sftp -P 17002 -o PubkeyAuthentication=no deploy@web-1@beacon.example.com
   ```

| 项目 | 限制 |
| --- | --- |
| 有效期 | 15 分钟、1 小时、8 小时或 24 小时 |
| 登录次数 | 1 次、最多 10 次或最多 100 次 |
| 首次登录 | 生成后 5 分钟内 |
| 使用者 | 只有成员能生成，Agent 不能 |

想提前作废，在**个人设置 › 我的账号**的**连接令牌**里点**吊销**。

## 端口转发 {#port-forwarding}

经一台机器访问它能连到的端口：

```bash
ssh -N -L 8080:127.0.0.1:80 -p 17002 web-1@beacon.example.com
```

这样访问数据库时，密码在客户端里填写。要让 Beacon 保管密码，见[数据库](../guide/databases.md)。

转发的是 PostgreSQL 或 MySQL 且连接未加密时，执行的语句也会被记录。端口不是 5432 或 3306 时，在机器的**编辑**里填写**数据库端口**。

## Telnet 设备 {#telnet}

用于只支持 Telnet 的交换机和路由器。Telnet 不加密，最好经设备所在网络里的[网关](#gateway)连接。

1. 点**添加机器**，**协议**选择 **Telnet，用于网络设备**，填写地址，选择**网关**。

2. 在设备页面的**账号**里点**设置登录信息**，填写设备的用户名和密码。

3. 点**检测连接**，再点**连接**。

也可以用命令行：

```bash
docker compose exec beacon beacon machine add core-sw1 10.0.0.2 -protocol telnet -gateway edge-1
printf '%s\n' 'PASSWORD' | docker compose exec -T beacon beacon machine login core-sw1 -username admin -password-file -
```

- 只有终端和命令。不能传文件、转发端口或运行安装脚本。
- 命令没有退出码。
- 更换网关后，要重新设置登录信息。
- 登录信息已经在密码库里时，点**使用密码库条目**选择，无需填写。以后修改条目的密码，Beacon 会[自动使用新密码](vault.md#links)。
- 设备的提示符与下表不同，或 Beacon 登录失败时，在登录信息的**设备提示符**里修改。写成正则表达式：

| 设备提示符 | 默认值 |
| --- | --- |
| **登录提示符** | `(?i)(login\|username\|user name)\s*:\s*$` |
| **密码提示符** | `(?i)password\s*:\s*$` |
| **Shell 提示符** | `[>#$%]\s*$` |

## Ansible {#ansible}

机器清单从 Beacon 下载，`ansible-playbook` 在你自己的电脑上运行，用的是一个 Agent 的令牌和这个 Agent 的 SSH 密钥。

1. 下载清单，其中只有这个 Agent 能使用的机器：

   ```bash
   curl -fsS -H "Authorization: Bearer $BEACON_TOKEN" -o beacon.yml \
     "https://beacon.example.com/api/v1/machines?format=ansible"
   ```

   加上 `&group=web` 只取一个机器分组，加上 `&account=deploy` 以这个账号登录。

2. 把清单开头注释里 `beacon ssh-ed25519 …` 这一行加到 `~/.ssh/known_hosts`。

3. 编写 `ansible.cfg`：

   ```ini
   [defaults]
   inventory = beacon.yml
   private_key_file = ~/.ssh/id_ed25519

   [ssh_connection]
   pipelining = True
   ```

4. 运行：

   ```bash
   ansible-playbook site.yml
   ```

清单里没有 Telnet 设备。`become` 使用机器上的 `sudo`，能做什么由 `sudoers` 决定。

## Agent 运行 {#run}

Agent 用 `ssh` 时，可以附上这次运行的标识和原因。之后在会话、命令记录、文件传输和操作日志里，可以按这次运行筛选，也可以按启动它的告警筛选：

```bash
ssh -o SetEnv=BEACON_RUN=0cdfbada62dd/9f3c -o SetEnv="BEACON_REASON=restart the stuck relay" \
  web-1 'systemctl restart relay'
```

`BEACON_RUN` 是 Beacon 通知 Agent 时给出的 `ALERT/DELIVERY`，也可以自己取一个编号。`BEACON_REASON` 只写一行。使用 Beacon 的 **SSH 配置**时，设置同名的环境变量即可。

## CSV 导入格式 {#import}

| 列 | 内容 |
| --- | --- |
| `name` | 名称，必填 |
| `address` | `host` 或 `host:port`，必填。NAT 后的机器填写 `connector` |
| `accounts` | 账号，第一个是默认账号，不填为 `beacon` |
| `groups` | 已有机器分组的名称、路径或编号 |
| `labels` | 标签，例如 `env=prod` |
| `note` | 备注 |

一格里有多个值时用分号分开。文件最多 500 行、1 MiB，UTF-8 编码。

## macOS 机器 {#macos}

1. 在**系统设置 › 通用 › 共享**里打开**远程登录**，并创建账号 `beacon`。

2. 用管理员账号写入下面两个文件。第一个文件的内容是机器页面**接入**里，安装脚本 `echo` 那一行的公钥：

   ```bash
   sudo tee /etc/ssh/beacon_ca.pub <<'EOF'
   ssh-ed25519 AAAA… beacon-ca
   EOF
   sudo tee /etc/ssh/sshd_config.d/beacon.conf <<'EOF'
   Match User beacon
     TrustedUserCAKeys /etc/ssh/beacon_ca.pub
   Match all
   EOF
   ```

3. 重启 sshd：

   ```bash
   sudo launchctl kickstart -k system/com.openssh.sshd
   ```

## sshd 暂时拒绝 Beacon {#penalties}

OpenSSH 9.8 起，一个地址多次登录失败后，sshd 会暂时拒绝它。把 Beacon 的地址写进 `/etc/ssh/sshd_config.d/beacon-address.conf`，再运行 `sshd -t && systemctl reload ssh`：

```
PerSourcePenaltyExemptList 203.0.113.7
```

更早的版本不支持这一行，不要添加。

## 用命令行暂停访问 {#pause}

下面的命令和**堡垒机 › SSH 访问**的**暂停全部 SSH 访问**、会话页面的**结束**效果一样：

```bash
docker compose exec beacon beacon ssh pause
docker compose exec beacon beacon ssh status
docker compose exec beacon beacon ssh resume
docker compose exec beacon beacon ssh terminate SESSION -reason "wrong machine"
```

## 移除机器 {#remove}

在机器页面的 **⋯** 菜单里点**移除**。这台机器的会话和录像会保留。再在机器上以 root 删除 Beacon 写入的文件：

```bash
rm -f /etc/ssh/beacon_ca.pub /etc/ssh/sshd_config.d/beacon*.conf
sshd -t && systemctl reload ssh
```

NAT 后的机器还要停用服务：

```bash
systemctl disable --now beacon-connector
rm -f /etc/systemd/system/beacon-connector.service /etc/ssh/beacon_connect_key* /etc/ssh/beacon_known_hosts
```
