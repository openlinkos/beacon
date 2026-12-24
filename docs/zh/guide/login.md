---
sourceHash: sha256-e685b00e
---

# 登录机器

机器[添加](machines.md)到 Beacon 以后，你可以在浏览器里登录，也可以继续使用自己电脑上的 ssh。两种方式都不需要机器的密钥，登录后的操作都会被记录。

## 在浏览器里登录 {#in-the-browser}

浏览器里的终端不需要安装任何软件，适合临时登录查看。

1. 打开**堡垒机 › 机器**，点这台机器右边的**连接**，终端会在浏览器里打开。

   ![浏览器里的终端，左边是机器列表](/media/guide/terminal-zh.webp)

2. 登录使用的是这台机器的默认账号，要换账号，在终端左上角的下拉框里选择。要同时连接另一台机器，在左边的列表里点这台机器，终端上方会增加一个标签。

3. 需要传输文件时点**文件**，可以上传、下载，也可以直接编辑机器上的文件。

   ![文件窗口，列出一个目录里的文件](/media/guide/files-zh.webp)

这次登录的全部操作，之后都可以[回放](sessions.md)。

## 用自己电脑上的 ssh {#own-client}

如果习惯使用自己的终端，或者需要 scp、rsync 和 VS Code，先把你的 SSH 公钥添加到 Beacon。

1. 点右上角的头像，打开**个人设置 › 我的账号**，点**添加 SSH 公钥**，把 `~/.ssh/id_ed25519.pub` 的内容粘贴进去。

2. 打开机器页面的**接入**，点 **SSH 配置**右边的**复制**，把复制的内容加到自己电脑的 `~/.ssh/config` 里。

   ![机器页面的 SSH 配置](/media/guide/own-client-zh.webp)

3. 之后可以像平时一样登录和传输文件：

   ```bash
   ssh web-1
   scp app.tar.gz web-1:/tmp/
   ```

VS Code 同样可用：安装 Remote - SSH 扩展后，在主机列表里选 `web-1`。

FileZilla、WinSCP 这类软件如果不方便配置密钥，可以生成一个[连接令牌](../reference/ssh.md#connection-tokens)，作为密码填写。

## 换一个账号登录 {#another-account}

上面的 SSH 配置使用默认账号登录。要使用其他账号，例如 `deploy`，把账号写在机器名前面：

```bash
ssh -p 17002 deploy@web-1@beacon.example.com
```

## 接下来 {#next}

- [授权同事登录](access.md)
- [查看操作回放](sessions.md)
- [登录数据库](databases.md)
