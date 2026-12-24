---
sourceHash: sha256-c2fea79b
---

# 机器

把服务器的密钥发给每个需要登录的人，之后很难收回。机器添加到 Beacon 以后，同事和 Agent 都通过 Beacon 登录，机器上不保存任何人的密钥，登录后的操作都有记录。

## 添加机器 {#add-a-machine}

先确认 Beacon 可以连接这台机器的 SSH 端口。

1. 打开**堡垒机 › 机器**，点**添加机器**。**名称**用小写字母、数字和连字符，例如 `web-1`。SSH 端口不是 22 时，**地址**写成 `主机:端口`。填好后点**添加机器**。

   ![添加机器的窗口，已填写名称和地址](/media/guide/machine-add-zh.webp)

2. 这台机器的页面会接着打开。点**运行安装脚本**，**用户名**填 root 或者可以 sudo 的账号，再填这个账号的密码或私钥，点**设置**。

   ![机器页面的接入，标出运行安装脚本](/media/guide/machine-setup-zh.webp)

   密码或私钥只用这一次，Beacon 不会保存。如果不想填写，点**复制**，自行在机器上以 root 运行脚本，再回来点**检测 SSH**。

3. 状态变成**就绪**后，点**连接**即可登录。

   ![机器页面，状态为就绪](/media/guide/machine-ready-zh.webp)

安装脚本会在机器上创建 `beacon` 账号，并让机器信任 Beacon 签发的证书。每张证书 5 分钟后失效，所以机器上不需要保存任何人的密钥。

## 限制账号能做什么 {#limit-the-account}

通过 Beacon 登录后可以执行哪些操作，取决于机器上这个账号本身的权限。例如只允许 `beacon` 账号重启 nginx，在机器的 `/etc/sudoers.d/beacon` 里写一行：

```
beacon ALL=(root) NOPASSWD: /usr/bin/systemctl restart nginx
```

如果还需要其他账号，例如 `deploy`，在机器页面的**账号**里点**添加账号**，再运行一次安装脚本，在机器上创建这个账号。

## 一次添加多台 {#import}

机器较多时，可以用一个 CSV 文件一次导入。第一行是列名：

```csv
name,address,accounts
web-1,web-1.example.com,beacon
web-2,web-2.example.com:2222,beacon
```

点**添加机器**旁边的导入按钮，再点**选择 CSV 文件**。每一行都会先经过检查，有问题的行会注明原因，不会导入。确认无误后点**导入 N 台机器**，一个文件最多 500 台。

导入后，每台机器仍需各运行一次安装脚本，脚本可以在导入结果里复制。使用 `groups` 列之前，先创建好对应的机器分组。

## 机器在内网 {#behind-nat}

Beacon 无法直接连接的机器也可以添加，有两种方式：让这台机器[主动连接 Beacon](../reference/ssh.md#behind-nat)，或者[经另一台机器连接](../reference/ssh.md#gateway)。

## 接下来 {#next}

- [登录机器](login.md)
- [授权同事登录](access.md)
- [授权 Agent 接替你的工作](agents.md)
