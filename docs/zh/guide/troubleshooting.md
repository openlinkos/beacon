---
sourceHash: sha256-00000000
---

# 常见问题

命令在 `compose.yaml` 所在的目录运行。

## 打开和登录 {#sign-in}

### 打不开页面 {#cannot-open}

运行 `docker compose ps`，两个服务都应在运行。没有运行的，看 `docker compose logs beacon`。
用 `http://服务器IP:17001` 打不开是正常的，要[用域名访问](https.md)。

### 证书无效 {#certificate}

检查域名是否解析到这台服务器，80 和 443 端口是否放行。申请失败的原因在 `docker compose logs caddy` 里。

### 提示端口被占用 {#port-in-use}

80 或 443 被占用，说明已有反向代理。从 `.env` 里删掉 `COMPOSE_PROFILES=https`，[配置这个代理](https.md#own-proxy)。

### 登录后又回到登录页 {#sign-in-again}

浏览器只在 `https://` 或本机的 `http://localhost:17001` 上保持登录。换成域名打开。

### 创建账号的链接失效 {#setup-link}

再运行一次 `docker compose exec beacon beacon setup`。

### 忘记所有者的密码 {#owner-password}

运行下面的命令，打开显示的链接，设置新密码。之后要重新添加 SSH 公钥。

```bash
docker compose exec beacon beacon user reset 用户名
```

忘记用户名时，运行 `docker compose exec beacon beacon user list`。

### 丢失两步验证的手机 {#lost-two-step}

用恢复码登录。没有恢复码，请所有者[重置](people.md#recover)。所有者自己丢失时，运行：

```bash
docker compose exec beacon beacon user two-factor-reset 用户名
```

## 机器 {#machines}

### 机器没有就绪 {#machine-not-ready}

打开机器的页面，点**检测 SSH**，按结果处理：

| 结果 | 怎么做 |
| --- | --- |
| **不可达** | 检查地址和端口，在机器的防火墙里放行 Beacon 的地址。机器在内网时，[让它主动连接](../reference/ssh.md#behind-nat) |
| **登录失败** | 在**接入**里复制脚本，以 root 重新运行。账号不是 `beacon` 时，机器上要有这个账号 |
| **主机密钥已变** | 重装过系统的，在 **⋯** 菜单里点**移除**，再添加一次。没有重装过，先查清原因 |
| **握手失败** | 在机器上运行 `sshd -t`，再看 sshd 的日志 |
| **已超时** | 稍后再检测一次。仍然超时，检查网络 |
| **未使用证书** | 机器上的 sshd 不验证身份就放行。检查 `PermitEmptyPasswords` 等认证设置 |
| **机器离线** | 在机器上运行 `systemctl restart beacon-connector` |
| **网关不可达** | 先让作为网关的那台机器就绪 |

### 本机的 ssh 连不上 {#ssh-port}

连接超时：放行服务器的 17002 端口。域名经过 CDN 时，[单独设置 SSH 地址](https.md#ports)。
提示 `Permission denied`：在**我的账号**里[添加 SSH 公钥](login.md#own-client)。

## 监控 {#monitoring}

### 监控项一直是“未知” {#monitor-unknown}

打开**监控 › 拨测节点**，至少要有一个**上报正常**。**未上报**的，在它的机器上看 `docker logs beacon-probe`。
推送类型的，要等任务第一次访问推送地址。

### 监控服务器本机的服务，显示“故障” {#localhost}

容器里的 `localhost` 是容器自己。把地址换成服务器的内网地址。

### 没有收到通知 {#no-notification}

打开告警，看**通知记录**，里面有每个渠道的结果和失败原因。
没有渠道时，在监控项里勾选一个渠道，再在**通知渠道**里点**发送测试**。

## 接下来 {#next}

- [提交问题](https://github.com/openlinkos/beacon/issues)
