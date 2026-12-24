---
sourceHash: sha256-4c1cce6f
---

# 让 Agent 处理告警

[连接 Claude Code](agents.md) 之后，收到告警可以直接对它说：

```
处理 Beacon 上正在触发的告警，把原因和结果写成备注。
```

## 告警时自动启动 {#start}

想让 Claude Code 在告警一出现就自己开始查，要准备一台一直开着的 macOS 或 Linux 电脑。这台电脑上已经登录了 Claude Code，能打开 Beacon 的**公开地址**（在**系统设置**里），Beacon 也能连到它的 17007 端口。

1. 在**用户管理 › Agent** 点**新建 Agent**。填一个名称，**连接方式**选**令牌**，**机器**选它可以登录的机器，点**创建 Agent**。接着显示的令牌只出现这一次，先复制下来。

2. 到这台电脑上，从[发布页](https://github.com/openlinkos/beacon/releases)复制适合它的 `beacon-oncall` 链接，下载到一个新文件夹，再把刚才的令牌存成文件 `token`：

   ```bash
   mkdir ~/beacon-agent && cd ~/beacon-agent
   curl -fsSL 下载链接 | tar -xz
   echo '令牌' > token
   ```

3. 回到控制台，在**监控 › 故障自愈**点**添加规则**。填一个名称，**类型**选 **HTTP 回调**，**URL** 填 `http://这台电脑的地址:17007`。点**签名密钥**旁边的**生成**，这个密钥也只显示一次：复制下来，用同样的办法在那个文件夹里存成文件 `secret`，然后点**保存**。

4. 还在那个文件夹里，启动 `beacon-oncall`：

   ```bash
   BEACON_TOKEN_FILE=$PWD/token ./beacon-oncall -secret-file secret -log-dir logs \
     -run contrib/oncall/claude-code.sh
   ```

   这个终端要一直开着，关掉它 `beacon-oncall` 就停了。

5. 在这条规则的 **⋯** 菜单里点**编辑**，再点**发送测试**。提示返回 HTTP 200，就说明地址和密钥都对了。返回 401 的话，是 `secret` 文件和规则里的密钥不一样。

下次有严重告警，Claude Code 会自动启动。它先看各拨测节点的检测结果，再登录你授权的机器检查，最后把发现和结论写进告警的备注：

![告警的时间线，有 Agent 写下的发现和结论](/media/guide/alert-agent-zh.webp)

告警还是会照常通知到人，要不要认领也由人决定。Agent 执行过的命令都可以[回放](sessions.md)，每次运行的输出在 `logs` 文件夹里。

## 调整 Agent 的做法 {#adjust}

- **用中文写备注**：在 `contrib/oncall/prompt.md` 末尾加一行“用中文写备注”。想让它换一种查法，也是改这个文件。
- **改用 Codex**：把命令里的 `claude-code.sh` 换成 `codex.sh`。
- **只处理一部分告警**：编辑规则，选好**严重级别**和**服务**。

如果 Beacon 连不到你的电脑，可以改用 [GitHub 工作流](../reference/webhooks.md#github)来启动。

## 接下来 {#next}

- [故障时自动执行作业](healing.md)
- [查看或暂停 Agent](agents.md#review)
- [beacon-oncall 的参数](../reference/webhooks.md#beacon-oncall)
