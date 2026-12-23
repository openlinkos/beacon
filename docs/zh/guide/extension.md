---
sourceHash: sha256-00000000
---

# 浏览器扩展

## 安装并连接 {#install}

以 Chrome 和 Edge 为例：

1. 在[发布页](https://github.com/openlinkos/beacon/releases)下载文件名以 `_chrome.zip` 结尾的扩展，解压。
2. 打开 `chrome://extensions`（Edge 是 `edge://extensions`），打开**开发者模式**，点**加载未打包的扩展程序**，选择解压出的文件夹。
3. 打开扩展的设置，填写 **Beacon 地址**，例如 `https://beacon.example.com`，点**连接**。浏览器询问时，允许扩展访问这个地址。
4. 在打开的 Beacon 页面核对账号，点**连接**。

扩展的设置里显示**已连接到**你的 Beacon，就可以使用了。

## 填写登录信息 {#fill}

在网站的登录页点工具栏上的 Beacon 图标，再点**填写**。

![扩展列出此网站的登录信息，右侧是填写按钮](/media/guide/extension-fill-zh.webp)

也可以按 Ctrl+Shift+L，Mac 上是 ⌘⇧L。扩展只填写，不提交。

没有列出要用的登录信息时，在条目里加上这个网站的地址。

## 保存新密码 {#save}

在扩展的设置里打开**提示保存新的登录、更新已更改的密码**。以后登录网站时，页面顶部会询问，点**保存**或**更新**。

## Firefox {#firefox}

下载文件名以 `_firefox.zip` 结尾的扩展，打开 `about:debugging#/runtime/this-firefox`，点**临时载入附加组件**，选择这个文件。Firefox 关闭后需要重新载入。

## 接下来 {#next}

- [导入已有的密码](import.md)
- [地址怎样匹配](../reference/vault.md#matching)
- [用扩展保存通行密钥](../reference/vault.md#passkeys)
