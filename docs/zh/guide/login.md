---
sourceHash: sha256-00000000
---

# 登录

## 在浏览器里登录 {#in-the-browser}

1. 打开**堡垒机 › 机器**，点机器右边的**连接**。

   ![浏览器里的终端，左边是机器列表](/media/guide/terminal-zh.webp)

2. 要换账号，在终端上方选择。要再开一台，点左边的机器。

3. 点**文件**，上传、下载或编辑这台机器上的文件。

   ![文件窗口，列出一个目录里的文件](/media/guide/files-zh.webp)

在机器上做的事都会录下来，之后可以[回放](sessions.md)。

## 用本机的 ssh {#own-client}

第一次使用前，由所有者在**堡垒机 › SSH 访问**填写**公开地址**，例如 `beacon.example.com:17002`。

1. 点右上角的头像，打开**个人设置 › 我的账号**，点**添加 SSH 公钥**，粘贴 `~/.ssh/id_ed25519.pub` 的内容。

2. 打开机器页面的**接入**，复制 **SSH 配置**，加到本机的 `~/.ssh/config`。

   ![机器页面的 SSH 配置](/media/guide/own-client-zh.webp)

3. 像平常一样登录和传文件：

   ```bash
   ssh web-1
   scp app.tar.gz web-1:/tmp/
   ```

在 VS Code 里装好 Remote - SSH 扩展后，选择 `web-1` 即可打开。

## 换一个账号登录 {#another-account}

把账号写在机器前面：

```bash
ssh -p 17002 deploy@web-1@beacon.example.com
```

客户端不支持密钥时，用[连接令牌](../reference/ssh.md#connection-tokens)。

## 接下来 {#next}

- [让同事也能登录](access.md)
- [回放做过的事](sessions.md)
- [登录数据库](databases.md)
