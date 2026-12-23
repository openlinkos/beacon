# Publish a status page

Beacon serves public status pages and updates them from the probes' results, the alerts and maintenance. Readers do not sign in.

- Every page is available at `/status/<name>` on Beacon's main host.
- `/status` shows the default page. The main host's `/` shows that page when it shares the host. Otherwise `/` is a landing page with links to the status pages and the console.
- A page with [a host of its own](#a-host-of-its-own) also appears at `/` on that host.

**You need:**

- At least one probe location reporting ([Monitor a service](monitoring.md)).
- An owner account for publishing in the console, or a credential with `config:write` for [editing the configuration](#define-your-own-page).

## Create a public page {#create-a-public-page}

1. **Add the page.** Sign in at `/workspace` on Beacon's main host, open **Monitoring › Status pages** and choose **Add status page**: a name such as `customer-status` for its address, a title your users will recognise, and the monitors to show. Each becomes a component; give it a public title of its own when its monitor's name is internal.
2. **Edit the page in place** under **Page**: its description, groups of components, an announcement at the top and its footer. **Settings** has its logo, its languages and **Show certificate expiry**. Review the incident updates and maintenance announcements the page will make public. It shows incidents on its monitors, with updates from notes that begin with `public:`.
3. **Publish**, then open `/status/customer-status` in a signed-out browser and check its title, components, incidents and maintenance. A browser may cache the earlier response for up to 30 seconds. The change is a version in **Audits › Changes › Monitoring configuration** and can be reverted there.

The page with `default: true` is at `/` and `/status`; without one, the first by name. To change it, set `default: true` on another page [in its definition](#define-your-own-page), and take it off the page that had it.

## The page you already have

The reference deployment ships one page, `status`, in `deploy/catalog/status_pages.yaml`. It is titled "Example Status" and has two components:

- **Website**: the service `example.com`.
- **Status and alerts**: `beacon`, Beacon's own status host.

Open `https://status.example.com/` after [On a server](../self-hosting/install.md). Until the first probe has reported, it says **No data yet**. A minute or two after the first results, each component shows its state.

## Manage components {#manage-components}

In the console, open the page in **Monitoring › Status pages** to add, change or remove components, put them under group headings and order them. A component's label selector (`page`) keeps adding the monitors that carry the label. Before you publish, check which monitors become visible and which leave the page.

## Define your own page

A page is defined in the catalogue, under `status_pages`, imported on the first install and with `beacon config import`. It can be changed through the API too:

```yaml
status_pages:
  - name: public                     # lower-case letters, digits and dashes: /status/public
    title: Example Status            # a text is one string, or one per language: {en: …, zh: …}
    description: Whether Example's public services work, from where their users are.
    logo: https://example.com/logo.svg   # an https image for the header
    footer: Questions? Write to support@example.com.
    show_cert_expiry: true           # each component: days its soonest certificate has left
    refresh_seconds: 300             # an open page reads itself again this often (300 by default)
    noindex: false                   # true asks search engines to leave the page out
    css: |                           # the page's own stylesheet; it may load nothing
      :root { --ol-accent: #0b7285; }
    analytics:                       # count readers with Plausible, Umami, Matomo or Google Analytics
      provider: plausible
      site_id: status.example.com
    pinned:                          # an announcement at the top, until removed
      title: New sign-in page from Monday
      body: Sign-in moves to https://example.com/login.
      style: info                    # info, warning, danger or success
    default: true                    # the page at / and /status (else the first by name)
    host: uptime.example.com         # optional: served at / on this host name (and no longer at Beacon's /)
    brand: beacon                    # the brand whose style it uses
    languages: [en, zh]              # the first is the default; en when left out
    components:
      - name: website
        title: Website
        services: [example.com, www.example.com]   # the ids of its monitors
      - name: mirrors
        title: {en: Container mirrors}
        page: mirrors                # every monitor labelled page: mirrors
    groups:                          # optional headings over components
      - title: Registries
        components: [mirrors]
    alerts: [ServiceDown, ServiceDegraded, MainlandPathDegraded]   # the alerts that are incidents (these by default)
    notes: public                    # which notes are updates: public (the default) or all
    links:
      home: https://example.com/
      docs: https://docs.example.com/
      abuse: mailto:abuse@example.com
      privacy: https://example.com/privacy
```

Or put the page through the API, with a `config:write` token:

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  "https://status.example.com/api/v1/config/status_pages/public?note=the+public+page" \
  -d '{"title": "Example Status", "components": [{"name": "website", "title": "Website", "services": ["example.com"]}]}'
```

The change is echoed to the alert chat. Status pages are changed by people; an agent reads a page with `GET /api/v1/status/<name>`.

A page is refused unless it passes these checks:

- names in the right form, and unique;
- a title, of at most 120 characters, a description of at most 1000 and a footer of at most 500;
- a logo that is an `https` address;
- a pinned announcement with a title of at most 200 characters, a body of at most 4000, and a style of `info`, `warning`, `danger` or `success`;
- at least one component;
- every component backed by `services` or a `page` label;
- groups that name the page's own components, each component in one group at most;
- links that are `https`, `http` or `mailto`;
- a host name that no other page has;
- `refresh_seconds` of 30 to 86400, and a `css` that loads nothing ([In the browser](#in-the-browser));
- at most one default page.

A `menu` sets the menu in the page's header and the columns of its footer. Every field of a page is in the catalogue reference: [The catalogue](../reference/catalogue.md).

### The monitors of a component {#components-and-labels}

A component names its monitors in one of two ways:

- **`services`** names them by id ([Monitor a service](monitoring.md#add-an-http-monitor)).
- **`page`** names them by a label. A component with `page: mirrors` is backed by every monitor whose `labels` hold `page: mirrors`.

A monitor labelled `visibility: internal` never backs a component through `page`.

A component whose monitors do not exist is taken, with a warning in the change's `warnings`. `beacon config import` prints it too, `-dry-run` included.

### Languages

Every text (`title`, `description`, a group's or a link's `title`) is one string for every language, or one per language: `{en: Status, zh: …}`. A page in two languages has a language menu in its header. Its pages and links take `?lang=zh`.

In the console, **Languages** under the page's **Settings** sets `languages`. A page added while the console is in Chinese is in Chinese.

Without `?lang=`, a page is in the first of its languages that the reader's browser asks for (`Accept-Language`), or in its first language when it asks for none of them. The JSON, the feed and the badges are in the first language.

## How the state is worked out {#what-the-page-says-and-why}

A component's state now is the worst of these, over all its monitors:

- **Under maintenance**, while a maintenance window covers one of its services. A window an agent or a token planned does not hide an outage, which shows instead;
- the **incidents** firing on its services: `ServiceDown` is an **Outage**, the other alerts a **Partial outage**;
- the **probes' agreement** in the last minutes.

The probes' agreement works like this:

- A location fails a service once it has failed it for 3 minutes.
- **Outage**: at least two locations fail the service, and they are at least half of those reporting.
- **Partial outage**: at least two fail it, but fewer than half.

No probe checks a [push monitor](heartbeats.md) or a group. For them, the page shows what Beacon judged, the metric `beacon_monitor_up`: 1 up, 0 down. A paused monitor, or one in maintenance or never heard from, has no value, so its minutes are no data.

A component shows **No data** when no probe has sent a result for its monitors in the last minutes. See [A status page shows no data](../self-hosting/troubleshooting.md#a-status-page-shows-no-data).

Each day of the 90-day bar is the same agreement, minute by minute, with the incidents and the maintenance windows laid over it. Availability is the share of the minutes with results, outside maintenance, that were not down. Days begin at midnight in the `timezone` setting (**Time zone** in **System settings › General**).

## Incident updates {#incidents-and-updates}

Each time an alert on the page's monitors fires is an incident of its own. It is critical or warning, and its alert is one the page counts (`alerts`): `ServiceDown`, `ServiceDegraded` and `MainlandPathDegraded` by default.

Beacon makes the incident's title in the page's language, from its impact and the components it touches, such as "Outage: Website". The alert's own text, which may name internal things, is never shown.

Beacon keeps each incident for 91 days.

An incident's updates, the newest first:

- **Detected**, when it started.
- **Investigating**, when someone acknowledged it.
- The **notes** that people and agents leave on the alert.
- **Resolved**, when the alert resolved.

By default, only notes that begin with `public:` are published, without the prefix. A page with `notes: all` publishes every note.

To tell your users what is happening, leave such a note from the console, with `add_note`, or with an `alerts:write` token:

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  https://status.example.com/api/v1/alerts/0cdfbada62dd/notes \
  -d '{"text": "public: The site is back for most users; we are watching the last region."}'
```

## Maintenance

The pages announce [planned maintenance](monitoring.md#maintenance) ahead of time, and show its components in maintenance while it is in force. Each time recurring maintenance was in force is in the 90-day bar, by the schedule and the monitors it had then; **The last 30 days** lists the latest ten.

| To | REST | MCP tool |
| --- | --- | --- |
| Plan maintenance | `POST /api/v1/maintenance` | `schedule_maintenance` |
| Change it | `PUT /api/v1/maintenance/{id}` | `schedule_maintenance` with `id` |
| End it early, or call it off | `DELETE /api/v1/maintenance/{id}` | `schedule_maintenance` with `end` |

All take the scope `maintenance:write`. To plan one window:

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  https://status.example.com/api/v1/maintenance \
  -d '{"services": ["example.com"], "starts_at": "2026-11-03T02:00:00Z", "ends_at": "2026-11-03T03:00:00Z",
       "title": "Database upgrade", "description": "The site is read-only for a few minutes."}'
```

A single window lasts at most 7 days and starts within 90. A start in the past is now. While a person's maintenance is in force, its monitors raise no alerts. Ending it brings the alerts back.

Maintenance an agent or a standalone token plans mutes nothing: people are still notified of what breaks. The pages show its components in maintenance, but an outage meanwhile shows as an outage and counts against availability. `GET /api/v1/maintenance` marks it `by_agent`.

A silence a person made another way (`POST /api/v1/alerts/{id}/silence`, `beacon silence create`) is shown as maintenance too, if its comment begins with `maintenance:`. An agent's or a token's silence is not.

## In the browser {#in-the-browser}

A page open in a browser reads its state again every 5 minutes, or as `refresh_seconds` (**Refresh every (seconds)** under **Settings**) sets, 30 to 86400 seconds.

**Hide from search engines.** With `noindex: true` (**Hide from search engines** under the page's **Settings**), the page, its incidents, its JSON and its feed carry `X-Robots-Tag: noindex, nofollow`, and the HTML a `robots` meta tag. The page stays public: anyone with its address can read it.

**Custom CSS.** `css` (**Custom CSS** under **Settings**) restyles the page and its incidents, over Beacon's own styles. A stylesheet is refused with `config.invalid` when it holds:

- `url(`, `image(`, `image-set(`, `cross-fade(`, `element(` or `src(`, in any case;
- `@import`, `@font-face` or `@namespace`;
- a backslash or `<`;
- `expression(` or `javascript:`;
- control characters, or more than 16 KiB.

It can use the design system's variables:

```yaml
    css: |
      :root { --ol-accent: #0b7285; }
      .bc-status-hero { border-radius: 0; }
```

Do not hide what visitors need, such as the state of a component. To drop the line about Beacon, use `branding.powered_by`. Check the page in both themes.

**Analytics.** `analytics` (**Analytics** under **Settings**) counts the page's readers with a web analytics service:

| `provider` | `site_id` | `url` |
| --- | --- | --- |
| `plausible` | The domain the site has in Plausible | The script's address; `https://plausible.io/js/script.js` when left out |
| `umami` | The website's id | The script's address, such as `https://umami.example.com/script.js` |
| `matomo` | The site's id, a number | The Matomo server's address; the page loads its `matomo.js` and reports to its `matomo.php` |
| `google` | The measurement id, `G-…` | None |

```yaml
    analytics:
      provider: plausible
      site_id: status.example.com
```

The page loads that service's script, and its Content-Security-Policy adds that service's address.

The service sees every reader of the page and incident pages. Say so wherever your site says what it collects.

## A host of its own

A page with `host` (**Custom domain** under **Settings**) is also served at `/` on that host name. Use a host name distinct from the one in `public_url`. Its JSON is at `/status.json`, its feed at `/feed.atom` and its badges at `/badge.svg`.

Nothing else of Beacon answers on that host: not the console, the API or MCP. The page has no **Sign in** there. When it is the default page, `/` on Beacon's own host becomes the landing page. The page, its JSON, feed and badges stay under `/status/<name>` on Beacon's host as well.

In the reference deployment:

1. **Uncomment the block at the end of `deploy/Caddyfile`**, with your name in place of `uptime.example.com`. Beacon serves the page by the request's `Host` header, so the proxy must not rewrite it:

   ```
   uptime.example.com {
   	import common
   	reverse_proxy beacon:17001 {
   		header_up Host {host}
   		header_up X-Forwarded-For {client_ip}
   	}
   }
   ```

2. **Restart Caddy** so that it reads the file again: `docker compose restart caddy`, in `/opt/beacon`. Caddy gets the name's certificate as for the other hosts.

## Other formats {#json-feed-and-badges}

| Path | What |
| --- | --- |
| `/status/<name>.json` (`/status.json` for the default page) | The page's state: components with their state, 90 days of history and their last 30 minutes (`recent`: each minute's `at` and `status`), the incidents with their updates, the maintenance windows, the links. Its shape is stable: fields are added, never changed or removed |
| `/status/<name>/feed.atom` | The incidents and maintenance windows as an Atom feed |
| `/status/<name>/badge.svg` and `/status/<name>/components/<component>/badge.svg` | A badge with the page's, or one component's, state, in the state's colour, or in the `style`, `label`, `labelColor` and `color` its address gives ([Badges](monitoring.md#badges)) |
| `/status/<name>/monitors/<id>/badge.svg?kind=…` | A badge of one monitor the page shows: its state, uptime over 24 hours, 7 or 30 days, a year or a window of your own, the latest or average response time, or the days its certificate or domain has left ([Badges](monitoring.md#badges)) |

They take `?lang=` as the page does. Other sites may embed and fetch them (`Access-Control-Allow-Origin: *`).

`GET /api/v1/status/<name>` answers the same JSON, with `status:read`. It names no monitor id and no token.

## Branding

The footer of every public page has the line **Powered by Beacon, open source**. To leave it out, an owner clears **Say "Powered by Beacon"** under **Public pages** in **System settings › General** (`branding.powered_by`). **Name** there (`branding.title`) names the page at `/` when there is no status page (`Beacon` when left out).

With the REST API:

```bash
curl -X PATCH https://status.example.com/api/v1/settings/general \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"if_version": 12, "settings": {"branding": {"title": "Example Operations", "powered_by": false}}}'
```

`if_version` is the version `GET /api/v1/settings/general` answers. The change applies at once, to the public pages only.

How the pages are cached:

- A page is computed at most every 30 seconds.
- Every answer is public and cacheable (`Cache-Control: public, max-age=30` and an `ETag`).
- A page asked for by someone signed in is `private, max-age=30`, so no shared cache keeps it.

## Check it

1. **Read one component's bar.** After the first probes report, open the page. Each cell of the last days should be operational.
2. **Add a page for the test**, with a component `services: [drill]`, and give its address to nobody.
3. **[Rehearse an outage](drills.md).** While the drill's alert fires, the component says **Outage**, with the incident under it.
4. **Leave a note beginning `public:` on the alert.** Watch it appear as the incident's update.
5. **End the drill**, check that the component works again and the incident is **Resolved**, then remove the page.

If a component shows **No data**, see [A status page shows no data](../self-hosting/troubleshooting.md#a-status-page-shows-no-data).

## Next

- [Rehearse an outage](drills.md)
- [Invite your team](people.md)
- [The console](console.md)
