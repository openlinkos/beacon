---
sourceHash: sha256-a9f269fe
---

# 常见问题

先找到和你遇到的情况最像的标题。下面的命令都在 `compose.yaml` 所在的目录运行。

## 打开和登录 {#sign-in}

### 打不开页面 {#cannot-open}

先运行 `docker compose ps`，`beacon` 和 `victoriametrics` 都应该在运行，用了自带 HTTPS 的还有 `caddy`。哪个没起来，看 `docker compose logs beacon` 里的报错。

服务都正常，但用 `http://服务器IP:17001` 打不开，这是正常的：这个端口只对服务器自己开放。装在服务器上要[用域名访问](https.md)。

### 证书无效 {#certificate}

证书申请不下来，一般是域名没有解析到这台服务器，或者 80、443 端口没有放行。两样都查一下，具体原因看 `docker compose logs caddy`。

### 提示端口被占用 {#port-in-use}

被占用的是 80 或 443，说明服务器上已经有一个反向代理了。把 `.env` 里的 `COMPOSE_PROFILES=https` 删掉，改为[让这个代理转发到 Beacon](https.md#own-proxy)。

### 登录后又回到登录页 {#sign-in-again}

你多半是用 `http://` 加 IP 或域名打开的。浏览器只在 `https://` 的地址上保持登录，唯一的例外是在装 Beacon 的那台电脑上打开 `http://localhost:17001`。换成 `https://` 的域名再登录。

### 创建账号的链接失效 {#setup-link}

链接 30 分钟后失效，用过一次也会失效。再运行一次 `docker compose exec beacon beacon setup`，会得到一个新的。

### 忘记所有者的密码 {#owner-password}

在服务器上运行下面的命令，打开它输出的链接，设一个新密码。

::: warning
这样重设密码，会同时移除这个账号的 SSH 公钥和通行密钥，之后要重新添加。
:::

```bash
docker compose exec beacon beacon user reset 用户名
```

连用户名也忘了的话，运行 `docker compose exec beacon beacon user list` 查。

### 丢失两步验证的手机 {#lost-two-step}

先试试用恢复码登录。恢复码也没有，就请所有者帮你[重置两步验证](people.md#recover)。丢手机的正好是唯一的所有者，就在服务器上运行：

```bash
docker compose exec beacon beacon user two-factor-reset 用户名
```

## 机器 {#machines}

### 机器没有就绪 {#machine-not-ready}

打开这台机器的页面，点**检测 SSH**，看它报的是哪一种结果：

| 结果 | 怎么做 |
| --- | --- |
| **不可达** | 检查地址和端口，在机器的防火墙里放行 Beacon 的地址。机器在内网时，[让它主动连接](../reference/ssh.md#behind-nat) |
| **登录失败** | 在**接入**里复制脚本，到机器上以 root 重新运行一次。用的账号不是 `beacon` 的话，先确认机器上有这个账号 |
| **主机密钥已变** | 这台机器重装过系统，就在 **⋯** 菜单里点**移除**，再添加一次。没重装过却变了，先别连，查清原因 |
| **握手失败** | 在机器上运行 `sshd -t`，再看 sshd 的日志 |
| **已超时** | 过一会儿再检测一次。还是超时，就查 Beacon 到这台机器的网络 |
| **未使用证书** | 这台机器的 sshd 不验证身份就让人登录了。检查 `PermitEmptyPasswords` 这类认证设置 |
| **机器离线** | 在机器上运行 `systemctl restart beacon-connector` |
| **网关不可达** | 先让作为网关的那台机器就绪 |

### 自己电脑上的 ssh 连不上 {#ssh-port}

- 连接超时：服务器的 17002 端口没有放行。域名套了 CDN 的话，还要[单独设置 SSH 地址](https.md#ports)。
- 提示 `Permission denied`：你的公钥还没加到 Beacon 里，到**我的账号**里[添加 SSH 公钥](login.md#own-client)。

## 监控 {#monitoring}

### 监控项一直是“未知” {#monitor-unknown}

监控项要有拨测节点去检测才有状态。打开**监控 › 拨测节点**，看有没有至少一个节点是**上报正常**。显示**未上报**的节点，到它所在的机器上看 `docker logs beacon-probe`。

推送类型的监控项不一样，它要等你的任务第一次访问推送地址。

### 监控本机服务时显示“故障” {#localhost}

Beacon 跑在容器里，容器里的 `localhost` 是容器自己，不是这台服务器。把监控项里的地址换成服务器的内网地址。

### 没有收到通知 {#no-notification}

打开这条告警，看**通知记录**。每个渠道发没发出去、为什么失败，都写在里面。

记录里一个渠道都没有，说明这个监控项没有选通知渠道。在监控项里勾上一个，再到**通知渠道**里点**发送测试**确认它能收到。

## 接下来 {#next}

- [这里没有你的问题，到 GitHub 上提](https://github.com/openlinkos/beacon/issues)
