---
sourceHash: sha256-e282fe5c
---

# 让 Agent 处理告警

[连接 Claude Code](agents.md) 之后，告警时直接对它说：

```
处理 Beacon 上正在触发的告警，把原因和结果写成备注。
```

## 告警时自动启动 {#start}

准备一台一直开着的 macOS 或 Linux 电脑：已登录 Claude Code，能访问 Beacon，Beacon 也能访问它的 17007 端口。

1. 在**用户管理 › Agent** 点**新建 Agent**，**连接方式**选**令牌**，选择它能用的机器。

2. 从[发布页](https://github.com/openlinkos/beacon/releases)复制适合这台电脑的 `beacon-oncall` 链接，下载到一个新文件夹，把刚才的令牌存为文件 `token`：

   ```bash
   mkdir ~/beacon-agent && cd ~/beacon-agent
   curl -fsSL 下载链接 | tar -xz
   echo '令牌' > token
   ```

3. 在**监控 › 故障自愈**点**添加规则**，**类型**选 **HTTP 回调**，**URL** 填 `http://这台电脑的地址:17007`。点**生成**，把**签名密钥**存为文件 `secret`，再点**保存**。

4. 启动接收程序：

   ```bash
   BEACON_TOKEN_FILE=$PWD/token ./beacon-oncall -secret-file secret -log-dir logs \
     -run contrib/oncall/claude-code.sh
   ```

5. 在这条规则的 **⋯** 菜单里点**编辑**，再点**发送测试**。显示返回 HTTP 200 就设置好了。

下次有严重告警时，Claude Code 自动启动。它先读取各拨测节点的结果，再登录你授权的机器检查，把发现和结论写进告警的备注：

![告警的时间线，有 Agent 写下的发现和结论](/media/guide/alert-agent-zh.webp)

告警仍会照常通知人，要不要认领由人决定。它执行的命令都可以[回放](sessions.md)。

## 调整 {#adjust}

- **用中文写备注**：在 `contrib/oncall/prompt.md` 末尾加一行“用中文写备注”。它的做法也在这个文件里改。
- **使用 Codex**：把命令里的 `claude-code.sh` 换成 `codex.sh`。
- **只处理部分告警**：在规则里选择**严重级别**和**服务**。

Beacon 访问不到你的电脑时，可以改用 [GitHub 工作流](../reference/webhooks.md#github)启动。

## 接下来 {#next}

- [故障时自动执行作业](healing.md)
- [查看或暂停 Agent](agents.md#review)
- [接收程序的参数](../reference/webhooks.md#beacon-oncall)
