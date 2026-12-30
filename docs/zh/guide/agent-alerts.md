---
sourceHash: sha256-761531c5
---

# 让 Agent 处理告警

[连接 Claude Code](agents.md) 后，收到告警时可以直接让它处理：

```
处理 Beacon 上正在触发的告警，把原因和结果写成备注。
```

## 告警时自动启动 {#start}

告警触发时启动 Agent 的是一条自愈规则：规则向一台电脑发出 HTTP 回调，这台电脑上的 `beacon-oncall` 收到后启动 Claude Code。所以需要一台保持开机的 macOS 或 Linux 电脑，上面已经登录 Claude Code，可以访问 Beacon 的**公开地址**（在**系统设置**里查看），Beacon 也可以连接它的 17007 端口。

1. 在**用户管理 › Agent** 点**连接 Agent**，告警启动的 Agent 用这个身份工作。**客户端**选**命令行**，填一个名称，**机器**选 Agent 可以登录的机器，点**连接 Agent**。**令牌**只显示这一次，请立即复制。

2. 到这台电脑上，从[发布页](https://github.com/openlinkos/beacon/releases)复制适合它的 `beacon-oncall` 链接，下载到一个新文件夹，再把刚才的令牌存成文件 `token`：

   ```bash
   mkdir ~/beacon-agent && cd ~/beacon-agent
   curl -fsSL 下载链接 | tar -xz
   echo '令牌' > token
   ```

3. 回到控制台，在**监控 › 故障自愈**点**添加规则**。填一个名称，**类型**选 **HTTP 回调**，**URL** 填 `http://这台电脑的地址:17007`。点**签名密钥**旁边的**生成**，这个密钥同样只显示一次，复制后在刚才的文件夹里存成文件 `secret`，然后点**保存**。

4. 仍在这个文件夹里，启动 `beacon-oncall`：

   ```bash
   BEACON_TOKEN_FILE=$PWD/token ./beacon-oncall -secret-file secret -log-dir logs \
     -run contrib/oncall/claude-code.sh
   ```

   这个终端需要保持打开，关闭后 `beacon-oncall` 会停止运行。

5. 在这条规则的 **⋯** 菜单里点**编辑**，再点**发送测试**。返回 HTTP 200 说明地址和密钥都正确。返回 401 说明 `secret` 文件与规则里的密钥不一致。

以后出现严重告警时，这条规则会启动 Claude Code。它先查看各拨测节点的检测结果，再登录授权给这个 Agent 的机器排查，最后把发现和结论写入告警的备注：

![告警的处理记录，有 Agent 写下的发现和结论](/media/guide/alert-agent-zh.webp)

告警仍会照常通知接收人，因为给 Agent 的说明要求它不认领告警。Agent 执行的每条命令都可以[回放](sessions.md)，每次运行的输出保存在 `logs` 文件夹里。

## 调整 Agent 的做法 {#adjust}

- **用中文写备注**：在 `contrib/oncall/prompt.md` 末尾加一行“用中文写备注”。调整排查方式也是修改这个文件。
- **让 Agent 认领告警**：Agent 认领后，通知会暂停 4 小时，与成员认领的效果相同。在同一个文件里删除以“Do not acknowledge”开头的一条即可。
- **改用 Codex**：把命令里的 `claude-code.sh` 换成 `codex.sh`。
- **只处理一部分告警**：编辑规则，选好**严重级别**和**服务**。

如果 Beacon 无法连接你的电脑，可以改用 [GitHub 工作流](../reference/webhooks.md#github)启动 Agent。

## 接下来 {#next}

- [故障时自动执行作业](healing.md)
- [查看或暂停 Agent](agents.md#review)
- [查看 beacon-oncall 的参数](../reference/webhooks.md#beacon-oncall)
