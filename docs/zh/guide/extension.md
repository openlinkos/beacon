---
sourceHash: sha256-42b3f1d5
---

# 浏览器扩展

安装浏览器扩展后，在网站的登录页可以直接填写密码库里保存的用户名和密码。

## 安装并连接 {#install}

扩展目前需要手动安装。在 Chrome 和 Edge 里：

1. 在[发布页](https://github.com/openlinkos/beacon/releases)下载文件名以 `_chrome.zip` 结尾的那个文件，解压。
2. 打开 `chrome://extensions`（Edge 是 `edge://extensions`），打开**开发者模式**，点**加载未打包的扩展程序**，选刚才解压出来的文件夹。
3. 点工具栏上的 Beacon 图标，再点**打开设置**。在 **Beacon 地址**里填你平时打开 Beacon 的网址，比如 `https://beacon.example.com`，点**连接**。地址必须以 `https://` 开头，只有本机的 Beacon 可以用 `http://`。浏览器询问是否允许扩展访问这个地址时，选允许。
4. 浏览器会打开一个 Beacon 页面。确认上面的账号是你自己的，点**连接**。

回到扩展的设置，**已连接到**后面显示你的 Beacon 地址，说明扩展已经可以使用。

## 在登录页自动填写 {#fill}

在网站的登录页点工具栏上的 Beacon 图标，在要用的那一项右边点**填写**。如果提示输入 Beacon 的密码，输入一次后，15 分钟内不会再次询问。

![扩展列出此网站的登录信息，右侧是填写按钮](/media/guide/extension-fill-zh.webp)

也可以直接按 Ctrl+Shift+L，Mac 上是 ⌘⇧L。扩展只填写表单，提交仍由你确认。

如果列表里没有需要的那一项，通常是因为条目里没有填写这个网站。在条目里加上网站的地址，这一项就会出现。

## 保存新密码 {#save}

在扩展的设置里打开**提示保存新的登录、更新已更改的密码**。以后在网站上登录时，页面顶部会出现一条提示，新账号点**保存**，修改过密码的账号点**更新**。

## 在 Firefox 里安装 {#firefox}

下载文件名以 `_firefox.zip` 结尾的那个文件，打开 `about:debugging#/runtime/this-firefox`，点**临时载入附加组件**，选这个文件。这样安装的扩展会在 Firefox 关闭时被移除，下次打开需要重新载入。

## 接下来 {#next}

- [导入已有的密码](import.md)
- [了解网站地址的匹配规则](../reference/vault.md#matching)
- [用扩展保存通行密钥](../reference/vault.md#passkeys)
