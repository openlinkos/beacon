---
sourceHash: sha256-df87b43a
---

# Cursor

把下面的内容写进 Cursor 的 MCP 配置，或在 Cursor 设置的 **MCP** 里添加。全局文件对所有项目生效，项目 `.cursor/` 目录下的文件只对这个项目生效。

::: code-group

```json [~/.cursor/mcp.json]
{
  "mcpServers": {
    "beacon": {
      "url": "https://status.example.com/mcp"
    }
  }
}
```

```json [.cursor/mcp.json]
{
  "mcpServers": {
    "beacon": {
      "url": "https://status.example.com/mcp"
    }
  }
}
```

:::

## 登录 {#sign-in}

第一次连接时，Cursor 会打开 Beacon 的授权页面，填写方法见[授权页面](claude-code.md#allow-it-on-beacons-consent-page)。Agent 名称默认是 `cursor`。

桌面版的回调地址是本机 `localhost` 的一个端口，网页版的是 `www.cursor.com` 上的一个 `https` 地址。

要吊销登录，在控制台打开这个 Agent 的详情，在**凭据 › OAuth 登录**下点**吊销**。

## 使用令牌 {#or-send-a-token}

不用 OAuth 登录时，在控制台的 **Agent** 页面或用 `beacon agent add` 创建令牌（[后台运行 Agent](headless.md#make-an-agent-and-its-token)），再写进配置：

```json
{
  "mcpServers": {
    "beacon": {
      "url": "https://status.example.com/mcp",
      "headers": { "Authorization": "Bearer ${env:BEACON_TOKEN}" }
    }
  }
}
```

Cursor 从环境变量读取 `${env:…}`，令牌不会写进文件。
