---
sourceHash: sha256-38e9ecc5
---

# 浏览器扩展

装上扩展以后，登录网站时不用再去密码库里复制，点一下就填好了。

## 安装并连接 {#install}

扩展目前要手动安装。先说 Chrome 和 Edge：

1. 在[发布页](https://github.com/openlinkos/beacon/releases)下载文件名以 `_chrome.zip` 结尾的那个文件，解压。
2. 打开 `chrome://extensions`（Edge 是 `edge://extensions`），打开**开发者模式**，点**加载未打包的扩展程序**，选刚才解压出来的文件夹。
3. 点工具栏上的 Beacon 图标，再点**打开设置**。在 **Beacon 地址**里填你平时打开 Beacon 的网址，比如 `https://beacon.example.com`，点**连接**。浏览器问要不要让扩展访问这个地址，选允许。
4. 浏览器会打开一个 Beacon 页面。确认上面的账号是你自己的，点**连接**。

回到扩展的设置，看到**已连接到**后面是你的 Beacon，就可以用了。地址必须以 `https://` 开头，只有本机的 Beacon 可以用 `http://`。

## 在登录页自动填写 {#fill}

在网站的登录页点工具栏上的 Beacon 图标，在要用的那一项右边点**填写**。如果让你输入 Beacon 的密码，输一次就行，之后 15 分钟内不会再问。

![扩展列出此网站的登录信息，右侧是填写按钮](/media/guide/extension-fill-zh.webp)

也可以直接按 Ctrl+Shift+L，Mac 上是 ⌘⇧L。扩展只帮你填，不会替你点登录。

列表里没有你要的那一项，多半是条目里没写这个网站。到条目里把网站的地址加上就有了。

## 保存新密码 {#save}

在扩展的设置里打开**提示保存新的登录、更新已更改的密码**。以后你在网站上登录，页面顶部会弹出一条提示：新的账号点**保存**，改过密码的点**更新**。

## 在 Firefox 里安装 {#firefox}

下载文件名以 `_firefox.zip` 结尾的那个文件，打开 `about:debugging#/runtime/this-firefox`，点**临时载入附加组件**，选这个文件。这样装的扩展，Firefox 一关就没了，下次打开要重新载入。

## 接下来 {#next}

- [导入已有的密码](import.md)
- [网站地址怎么匹配](../reference/vault.md#matching)
- [用扩展保存通行密钥](../reference/vault.md#passkeys)
