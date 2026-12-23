# Install

## Start it {#start}

You need Docker with Docker Compose 2.24 or later.

1. Download `compose.yaml` and start it:

   ```bash
   mkdir beacon && cd beacon
   curl -fsSLO https://beacon.openlinkos.com/compose.yaml
   docker compose up -d
   ```

2. Make the link for your account:

   ```bash
   docker compose exec beacon beacon setup
   ```

3. Open the link it prints in a browser, choose a username and a password, and press **Set Beacon up**.

   ![The page Set Beacon up, with username, password, language and time zone](/media/guide/first-account-en.webp)

   The link works once, within 30 minutes. For a new one, run step 2 again.

Once you are signed in, **Overview** lists a few things to do first.

![Getting started on the overview: seven things to do, one of them done](/media/guide/first-steps-en.webp)

## On a server {#server}

A server needs a domain name. Point it at the server, and open ports 80, 443 and 17002.

Before you start Beacon, make a file called `.env` beside `compose.yaml`:

```bash
BEACON_PUBLIC_URL=https://beacon.example.com
COMPOSE_PROFILES=https
```

Then run `docker compose up -d`. The certificate is obtained and renewed for you.

If the server has a reverse proxy already, leave out the second line and [set up the proxy](https.md#own-proxy).

## Stop or remove it {#remove}

```bash
docker compose down      # stop, keep the data
docker compose down -v   # stop, and delete all data
```

The data is in SQLite. You can also [use a PostgreSQL you have](../reference/deployment.md#postgresql).

## Next {#next}

- [The first ten minutes](start.md)
- [Turn on two-step sign-in](people.md#two-step)
- [Back up](backup.md)
