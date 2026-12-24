---
sourceHash: sha256-741af2a9
---

# 登录机器

机器[添加好](machines.md)以后，可以直接在浏览器里登录，也可以用自己电脑上的 ssh。不管哪种方式，做过的事都会录下来。

## 在浏览器里登录 {#in-the-browser}

什么都不用装，适合临时上去看一眼。

1. 打开**堡垒机 › 机器**，点这台机器右边的**连接**，终端就开在浏览器里了。

   ![浏览器里的终端，左边是机器列表](/media/guide/terminal-zh.webp)

2. 登录用的是这台机器的默认账号。想换一个，在终端左上角的下拉框里选。想同时连另一台，在左边的列表里点它，上面会多出一个标签。

3. 要传文件就点**文件**，可以上传、下载，也可以直接编辑机器上的文件。

   ![文件窗口，列出一个目录里的文件](/media/guide/files-zh.webp)

之后想看当时做了什么，可以[回放](sessions.md)。

## 用自己电脑上的 ssh {#own-client}

习惯用自己的终端，或者要用 scp、rsync、VS Code 的话，先把你的公钥交给 Beacon。

1. 点右上角的头像，打开**个人设置 › 我的账号**，点**添加 SSH 公钥**，把 `~/.ssh/id_ed25519.pub` 的内容粘贴进去。

2. 打开机器页面的**接入**，点 **SSH 配置**右边的**复制**，把它加到自己电脑的 `~/.ssh/config` 里。

   ![机器页面的 SSH 配置](/media/guide/own-client-zh.webp)

3. 之后就和平时一样登录、传文件：

   ```bash
   ssh web-1
   scp app.tar.gz web-1:/tmp/
   ```

VS Code 也能用：装好 Remote - SSH 扩展，在主机列表里选 `web-1` 就行。

## 换一个账号登录 {#another-account}

上面的配置登录的是默认账号。要用别的账号，比如 `deploy`，把它写在机器名前面：

```bash
ssh -p 17002 deploy@web-1@beacon.example.com
```

有些客户端不支持密钥登录，比如 FileZilla 和 WinSCP，就给它生成一个[连接令牌](../reference/ssh.md#connection-tokens)。

## 接下来 {#next}

- [让同事也能登录](access.md)
- [查看操作回放](sessions.md)
- [登录数据库](databases.md)
