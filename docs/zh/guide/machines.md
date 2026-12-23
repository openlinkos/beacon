---
sourceHash: sha256-00000000
---

# 机器

## 添加机器 {#add-a-machine}

准备一台 Beacon 能连到 SSH 端口的机器。

1. 打开**堡垒机 › 机器**，点**添加机器**，填写名称和地址，保存。

   ![添加机器的窗口，已填写名称和地址](/media/guide/machine-add-zh.webp)

2. 在打开的机器页面点**运行安装脚本**，填写一次 root 的登录信息，点**设置**。

   ![机器页面的接入，标出运行安装脚本](/media/guide/machine-setup-zh.webp)

   登录信息只用这一次，不保存。也可以复制脚本，自己在机器上以 root 运行，再点**检测 SSH**。

3. 机器显示**就绪**后，点**连接**。

   ![机器页面，状态为就绪](/media/guide/machine-ready-zh.webp)

脚本在机器上创建账号 `beacon`，并让它信任 Beacon 签发的证书。证书几分钟后作废，机器上不留密钥。

## 限制账号能做什么 {#limit-the-account}

登录后能做什么，由机器上的账号决定。例如只允许重启一个服务，在 `/etc/sudoers.d/beacon` 里写：

```
beacon ALL=(root) NOPASSWD: /usr/bin/systemctl restart nginx
```

需要多个账号时，在机器页面的**账号**里添加。

## 一次添加多台 {#import}

点**添加机器**旁边的导入按钮，选择 CSV 文件。第一行是列名：

```csv
name,address,accounts
web-1,web-1.example.com,beacon
web-2,web-2.example.com:2222,beacon
```

导入后，每台机器还要运行一次安装脚本。需要 `groups` 列时，先建好机器分组。

## 机器在内网 {#behind-nat}

Beacon 连不到的机器，可以[由它主动连接 Beacon](../reference/ssh.md#behind-nat)，也可以[经另一台机器连接](../reference/ssh.md#gateway)。

## 接下来 {#next}

- [登录机器](login.md)
- [让同事也能登录](access.md)
- [授权 Agent](agents.md)
