---
sourceHash: sha256-4bf6bf83
---

# 机器

机器加进 Beacon 以后，才能在浏览器里登录、批量执行命令，谁在上面做了什么也才有记录。

## 添加机器 {#add-a-machine}

先确认 Beacon 能连上这台机器的 SSH 端口。

1. 打开**堡垒机 › 机器**，点**添加机器**。**名称**用小写字母、数字和连字符，比如 `web-1`。**地址**的端口不是 22 的话，写成 `主机:端口`。填好再点**添加机器**。

   ![添加机器的窗口，已填写名称和地址](/media/guide/machine-add-zh.webp)

2. 接着会打开这台机器的页面。点**运行安装脚本**，**用户名**填 root 或者能 sudo 的账号，再填它的密码或私钥，点**设置**。

   ![机器页面的接入，标出运行安装脚本](/media/guide/machine-setup-zh.webp)

   密码或私钥只用这一次，Beacon 不会保存。不想填的话，点**复制**，自己在机器上用 root 运行脚本，再回来点**检测 SSH**。

3. 状态变成**就绪**后，点**连接**就能登录了。

   ![机器页面，状态为就绪](/media/guide/machine-ready-zh.webp)

安装脚本在机器上建一个叫 `beacon` 的账号，并让它信任 Beacon 签发的证书。证书 5 分钟就作废，所以机器上不用放任何人的密钥。

## 限制账号能做什么 {#limit-the-account}

经 Beacon 登录以后能做什么，要看机器上这个账号自己有多大权限。比如只想让 `beacon` 账号重启 nginx，就在机器的 `/etc/sudoers.d/beacon` 里写一行：

```
beacon ALL=(root) NOPASSWD: /usr/bin/systemctl restart nginx
```

还需要别的账号，比如 `deploy`，就在机器页面的**账号**里点**添加账号**，然后再运行一次安装脚本，把新账号在机器上建好。

## 一次添加多台 {#import}

机器多的时候，写一个 CSV 文件一次导入。第一行是列名：

```csv
name,address,accounts
web-1,web-1.example.com,beacon
web-2,web-2.example.com:2222,beacon
```

点**添加机器**旁边的导入按钮，再点**选择 CSV 文件**。每一行都会先检查，有问题的行会写明原因，不会导入。没问题就点**导入 N 台机器**，一个文件最多 500 台。

导入以后，每台机器还要各运行一次安装脚本，脚本在导入结果里就能复制。要用 `groups` 列的话，先把机器分组建好。

## 机器在内网 {#behind-nat}

Beacon 连不上的机器也能加，有两个办法：让这台机器[主动连接 Beacon](../reference/ssh.md#behind-nat)，或者[经另一台机器连接](../reference/ssh.md#gateway)。

## 接下来 {#next}

- [登录机器](login.md)
- [让同事也能登录](access.md)
- [授权 Agent 接替你的工作](agents.md)
