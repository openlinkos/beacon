# Install

Beacon installs from a single `compose.yaml`. These steps run it on your own computer first. For a team, go on to [Install on a server](#server).

## Start Beacon {#start}

You need Docker, with Docker Compose 2.24 or later.

1. Download `compose.yaml` and start it:

   ```bash
   mkdir beacon && cd beacon
   curl -fsSLO https://beacon.openlinkos.com/compose.yaml
   docker compose up -d
   ```

2. Create a link for setting up your account:

   ```bash
   docker compose exec beacon beacon setup
   ```

3. Open the link the command prints in a browser, choose a username and a password, and click **Set Beacon up**.

   ![The page Set Beacon up, with username, password, language and time zone](/media/guide/first-account-en.webp)

   The link works once and expires after 30 minutes. If it has expired, run step 2 again.

Once you are signed in, "Getting started" on the **Overview** lists a few things to do first. To come back to Beacon later, open `http://localhost:17001` on this computer.

![Getting started on the overview: seven things to do, one of them done](/media/guide/first-steps-en.webp)

## Install on a server {#server}

On a server, Beacon has to be reached through a domain name over HTTPS. An IP address and a port will not open. Point your domain at the server and open ports 80, 443 and 17002.

Then, before you start Beacon, create a file called `.env` beside `compose.yaml` with your own domain in it:

```bash
BEACON_PUBLIC_URL=https://beacon.example.com
COMPOSE_PROFILES=https
```

Run `docker compose up -d`, then follow steps 2 and 3 above. The certificate is requested and renewed automatically.

If the server already has a reverse proxy, leave out the second line and [point the proxy at Beacon](https.md#own-proxy) instead.

## Stop or remove Beacon {#remove}

```bash
docker compose down      # stop, keep the data
docker compose down -v   # stop, and delete all data
```

::: warning
With `-v`, the accounts, monitors, vault and recordings are all deleted and cannot be recovered.
:::

By default the data is kept in SQLite. If you already run PostgreSQL, you can [use that instead](../reference/deployment.md#postgresql).

## Next {#next}

- [Get started in ten minutes](start.md)
- [Turn on two-factor sign-in](people.md#two-step)
- [Back up your data](backup.md)
