---
sourceHash: sha256-0283b670
---

# 配置 HTTPS

装在服务器上的 Beacon 要用域名和 HTTPS 访问。先把域名（比如 `beacon.example.com`）解析到服务器，再看服务器上有没有反向代理，选对应的一节。

## 没有反向代理 {#built-in}

这是最省事的做法，证书由 Beacon 自带的 Caddy 申请。

1. 放行服务器的 80 和 443 端口。

2. 在 `compose.yaml` 旁边的 `.env` 里写上这两行，域名换成你的：

   ```bash
   BEACON_PUBLIC_URL=https://beacon.example.com
   COMPOSE_PROFILES=https
   ```

3. 运行 `docker compose up -d`，等一会儿，打开 `https://beacon.example.com`。

证书会自动申请，到期自动续，不用管。

## 已有反向代理 {#own-proxy}

服务器上已经跑着 Caddy 或 Nginx 的话，证书还是由它管，只要把这个域名转给 Beacon。

1. 在 `.env` 里只写 `BEACON_PUBLIC_URL=https://beacon.example.com` 这一行，运行 `docker compose up -d`。

2. 在代理里加上这个域名，转发到 Beacon：

   ::: code-group

   ```text [Caddy]
   beacon.example.com {
       reverse_proxy 127.0.0.1:17001
   }
   ```

   ```nginx [Nginx]
   server {
       listen 443 ssl;
       server_name beacon.example.com;
       ssl_certificate     /etc/ssl/beacon.example.com.pem;
       ssl_certificate_key /etc/ssl/beacon.example.com.key;
       client_max_body_size 0;

       location / {
           proxy_pass http://127.0.0.1:17001;
           proxy_http_version 1.1;
           proxy_set_header Host $host;
           proxy_set_header X-Forwarded-For $remote_addr;
           proxy_set_header Upgrade $http_upgrade;
           proxy_set_header Connection "upgrade";
           proxy_buffering off;
           proxy_read_timeout 1h;
       }
   }
   ```

   :::

3. 重新加载代理的配置，打开 `https://beacon.example.com`。能登录，还能打开一台机器的终端，就说明配好了。用 Nginx 时终端打不开，先看 `Upgrade` 和 `Connection` 那两行有没有加上。

## 代理在容器里 {#proxy-in-container}

代理自己也跑在容器里的话，它够不着 `127.0.0.1:17001`，要让 Beacon 加入它的网络。在 `compose.yaml` 旁边新建 `compose.override.yaml`，网络名用 `docker network ls` 查。

::: code-group

```yaml [Traefik]
services:
  beacon:
    networks: [default, traefik]
    labels:
      traefik.enable: "true"
      traefik.docker.network: traefik
      traefik.http.routers.beacon.rule: Host(`beacon.example.com`)
      traefik.http.routers.beacon.entrypoints: websecure
      traefik.http.routers.beacon.tls.certresolver: letsencrypt
      traefik.http.services.beacon.loadbalancer.server.port: 17001
networks:
  traefik:
    external: true
```

```yaml [Nginx Proxy Manager]
services:
  beacon:
    networks: [default, proxy]
networks:
  proxy:
    external: true
    name: npm_default
```

:::

写好以后运行 `docker compose up -d`，再按你用的代理补上这几处：

- **Traefik**：`websecure` 和 `letsencrypt` 是例子，换成你自己的入口和证书解析器的名称。
- **Nginx Proxy Manager**：添加一个代理服务，转发到 `http`、`beacon`、`17001`，打开 **Websockets 支持**。再申请证书，打开**强制 SSL**，并在自定义 Nginx 配置里填 `proxy_buffering off;`。
- **容器里的 Caddy 或 Nginx**：用上面第二份文件，再把上一节配置里的 `127.0.0.1:17001` 换成 `beacon:17001`。

## 开放端口 {#ports}

防火墙和云厂商的安全组里，只用放行这几个端口：

| 端口 | 用途 |
| --- | --- |
| 80、443 | 浏览器、拨测节点和 kubectl |
| 17002 | 用自己电脑上的 ssh 登录机器，不经过反向代理 |

17001 不用放行，它只给这台服务器上的反向代理用。

如果域名套了 CDN，17002 端口的连接到不了服务器。这时再准备一个直接解析到服务器的域名，写进 `.env`：

```bash
BEACON_SSH_PUBLIC_ADDRESS=ssh.example.com:17002
```

## 接下来 {#next}

- [给状态页配一个单独的域名](status-pages.md#domain)
- [开启两步验证](people.md#two-step)
- [查看全部部署选项](../reference/deployment.md)
