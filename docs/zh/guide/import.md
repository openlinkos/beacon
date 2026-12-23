---
sourceHash: sha256-00000000
---

# 导入

## 导入密码 {#from-file}

1. 从浏览器或原来的密码管理器[导出一个文件](#export-from)。
2. 打开**密码库 › 条目**，点**新建条目**旁边的导入按钮。
3. 在**从**里选择来源，在**导入到**里选择**我的密码库**或一个集合，再选择文件。
4. 点**预览**，核对数量。无法导入的条目会列出原因。

   ![导入页面，预览显示将导入的条目数量](/media/guide/import-zh.webp)

5. 点**导入 … 个条目**。
6. 删除导出的文件，里面的密码没有加密。

## 从哪里导出 {#export-from}

| 来源 | 导出的位置 | 在 Beacon 里选择 |
| --- | --- | --- |
| Chrome | `chrome://password-manager/settings`，导出密码 | **Chromium 浏览器（CSV）** |
| Firefox | `about:logins`，右上角菜单，导出密码 | **Firefox（CSV）** |
| Apple 密码 | 菜单栏的文件，将所有密码导出到文件 | **Apple 密码（CSV）** |
| 1Password 8 | 菜单栏的文件，导出，选 1PUX | **1Password 8（1PUX）** |
| Bitwarden | 导出，文件格式选 `.json` | **Bitwarden（JSON）** |

Edge、Brave 等浏览器也选 **Chromium 浏览器（CSV）**。其他三十多种格式见[密码库参考](../reference/vault.md#import-formats)。

## 导出 {#export}

1. 点右上角的头像，打开**个人设置 › 导出**。
2. 选择内容和格式。**设密码的 JSON** 是加密的，另外两种谁拿到都能读。
3. 输入你的密码，点**导出**。

附件不在文件里，需要从条目里下载。

## 接下来 {#next}

- [在浏览器里自动填写](extension.md)
- [和同事共享](sharing.md)
