---
sourceHash: sha256-ee13a37e
---

# 前十分钟

[安装](install.md)并登录后，依次做这四件事。

## 1. 监控一个网站 {#monitor}

打开**监控 › 监控项**，点**添加监控项**，在 **URL** 里填写网址，再点**添加监控项**。一分钟内显示**正常**。

![监控项页面，显示正常、可用率和响应时间](/media/guide/monitor-page-zh.webp)

数据库、定时任务和证书到期也能监控，见[监控项](monitors.md)。

## 2. 把告警发到手机 {#channel}

打开**监控 › 通知渠道**，点**添加渠道**，选择手机上有的应用，例如飞书、企业微信、Telegram 或 Bark。勾选**新监控项默认使用**和**添加到所有监控项**，点**发送测试**。手机收到后，点**添加渠道**。

![添加渠道的窗口，测试已发送](/media/guide/channel-add-zh.webp)

各种渠道怎么填，见[通知渠道类型](../reference/channels.md)。

## 3. 添加一台机器 {#machine}

打开**堡垒机 › 机器**，点**添加机器**，填写名称和地址，保存。在打开的页面点**运行安装脚本**，填写一次 root 的登录信息，点**设置**。

![机器页面的接入，标出运行安装脚本](/media/guide/machine-setup-zh.webp)

机器显示**就绪**就可以用了。没有就绪时，见[常见问题](troubleshooting.md#machine-not-ready)。

## 4. 执行一条命令，再回放 {#replay}

点**连接**，输入 `uptime`，按回车，再输入 `exit` 退出。打开**堡垒机 › 命令记录**，点这条命令右边的**回放**。

![会话回放，左边是终端画面，右边是命令列表](/media/guide/replay-zh.webp)

## 接下来 {#next}

- [授权 Agent](agents.md)
- [邀请成员](people.md)
- [保存密码](vault.md)
