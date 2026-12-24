# Set up HTTPS

On a server, Beacon has to be reached at a domain name over HTTPS. Point a domain, such as `beacon.example.com`, at the server, then follow the section that matches your server: without a reverse proxy, or with one.

## Without a reverse proxy {#built-in}

When the server has no reverse proxy, the Caddy that comes with Beacon requests the certificate.

1. Open ports 80 and 443 on the server.

2. In `.env` beside `compose.yaml`, add these two lines with your own domain:

   ```bash
   BEACON_PUBLIC_URL=https://beacon.example.com
   COMPOSE_PROFILES=https
   ```

3. Run `docker compose up -d`, wait a moment, and open `https://beacon.example.com`.

The certificate is requested and renewed automatically.

## With your own reverse proxy {#own-proxy}

If the server already runs Caddy or Nginx, that proxy keeps the certificate and forwards the domain to Beacon.

1. In `.env`, add only the line `BEACON_PUBLIC_URL=https://beacon.example.com`, and run `docker compose up -d`.

2. Add the domain to the proxy and forward it to Beacon:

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

3. Reload the proxy and open `https://beacon.example.com`. The proxy is set up correctly if you can sign in and open a machine's terminal. If the terminal does not open with Nginx, check the `Upgrade` and `Connection` lines.

## A proxy in a container {#proxy-in-container}

A proxy that runs in a container cannot reach `127.0.0.1:17001`, so Beacon has to join its network. Create `compose.override.yaml` beside `compose.yaml`. `docker network ls` shows the network's name.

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

Run `docker compose up -d`, then finish the part for your proxy:

- **Traefik**: replace `websecure` and `letsencrypt` with the names of your own entry point and certificate resolver.
- **Nginx Proxy Manager**: add a proxy host that forwards to `http`, `beacon`, `17001`, and turn on **Websockets Support**. Request a certificate, turn on **Force SSL**, and add `proxy_buffering off;` to the custom Nginx configuration.
- **Caddy or Nginx in a container**: use the second file above, and replace `127.0.0.1:17001` with `beacon:17001` in the previous section's configuration.

## Ports to open {#ports}

Open only these ports in the firewall or your cloud provider's security group:

| Port | For |
| --- | --- |
| 80, 443 | Browsers, probe locations and kubectl |
| 17002 | The ssh on your own computer. It does not go through the reverse proxy |

Leave 17001 closed, because only the reverse proxy on this server uses it.

If the domain is behind a CDN, connections to port 17002 never reach the server. Point a second domain straight at the server and add it to `.env`:

```bash
BEACON_SSH_PUBLIC_ADDRESS=ssh.example.com:17002
```

## Next {#next}

- [Give a status page its own domain](status-pages.md#domain)
- [Turn on two-factor sign-in](people.md#two-step)
- [See every deployment option](../reference/deployment.md)
