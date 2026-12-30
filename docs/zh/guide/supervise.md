---
sourceHash: sha256-81915610
---

# 监督 Agent

团队里的 Agent 越多，需要检查的操作也越多，逐条查看并不现实。可以让一个角色为**审计员**的 Agent 替你查看：操作一产生记录它就会检查，发现异常时发出告警。它不能登录机器，不能修改任何内容，也不能读取密码库里的密码。

## 设置负责监督的 Agent {#set-up}

需要**所有者**角色，还需要一台保持开机的电脑，要求与[处理告警的 Agent](agent-alerts.md#start) 相同，Beacon 可以连接它的 17007 端口。

1. 在**用户管理 › Agent** 点**连接 Agent**。**客户端**选**命令行**，**角色**选**审计员**，再填一个名称，例如 `supervisor`，点**连接 Agent**。令牌只显示这一次，请立即复制。

   ![连接 Agent 的窗口，选择了命令行和审计员](/media/guide/agent-auditor-zh.webp)

2. 到这台电脑上，在一个新文件夹里[下载 `beacon-oncall`](agent-alerts.md#start)，把令牌存成文件 `token`。

3. 在这个 Agent 的页面上点**设置回调**，**URL** 填 `http://这台电脑的地址:17007`。每次回调都会启动一次 Agent，所以只勾选需要检查的内容。点**保存**后会显示签名密钥，同样只显示这一次，在刚才的文件夹里存成文件 `secret`。

   ![操作回调的窗口，已填写地址和发送内容](/media/guide/agent-callback-zh.webp)

4. 在这个文件夹里启动 `beacon-oncall`：

   ```bash
   BEACON_TOKEN_FILE=$PWD/token ./beacon-oncall -secret-file secret -log-dir logs \
     -run-activity contrib/oncall/claude-code.sh
   ```

5. 回到 Agent 的页面，点**操作回调**旁边的**编辑**，再点**发送测试**。返回 HTTP 200 说明地址和密钥都正确。

此后成员和其他 Agent 的操作产生记录后，几秒内就会交给 Claude Code 检查。它发出的告警和其他告警一样通知接收人：

![名为 supervisor 的 Agent 针对另一个 Agent 发出的告警](/media/guide/alert-raised-zh.webp)

团队里哪些操作算异常，可以写进 `contrib/oncall/supervise.md`。

## 定时检查 {#poll}

如果 Beacon 无法连接 Agent 所在的电脑，可以让 Agent 定时查询，例如每小时执行一次：

```
用 Beacon 的 call_api 读取 /api/v1/commands、/api/v1/file-transfers、/api/v1/audit 和 /api/v1/sign-ins 的新记录。
after 用 resume.txt 里这个列表的值，没有时用一小时前的时间。返回的 more 为 true 时继续读取。
把每个列表返回的 resume 存进 resume.txt。发现异常就发出告警。
```

有了 `resume`，每次都[从上次结束的位置继续](../reference/webhooks.md#after)，不会遗漏。

## 停用 Agent {#disable}

告警涉及某个 Agent 时，在告警页面点开这个 Agent，再点**停用**。它的会话会立即断开，令牌和密钥不能再使用，它保存的作业和自愈规则也会停止。点**启用**即可恢复。

## Beacon 自带的安全告警 {#security-alerts}

有人被授予**所有者**角色、登录连续失败、某个 Agent 大量读取密码，或服务在响应中返回了使用的密钥时，Beacon 会直接发出告警，[触发条件](../reference/metrics.md#security-alerts)是固定的。在**监控 › 通知规则**的**安全告警**里可以分别开启或关闭。

## 接下来 {#next}

- [查看 Agent 的操作](agents.md#review)
- [选择通知谁](notifications.md)
- [查看回调发送的内容](../reference/webhooks.md#activity)
