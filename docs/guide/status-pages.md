# Publish a status page

By the end of this page, your users have a page that tells them how your services are doing. Beacon makes it from what it already has, so there is nothing to update by hand.

The page says:

- whether your services work;
- how they did over the last 90 days;
- what is going wrong, and what is being done about it;
- what work is planned.

It draws on the probes' results, the alert groups and the maintenance windows. When the probes agree a service is down, the page says so. When the alert resolves, the incident does too.

Beacon serves the pages itself, and readers do not sign in.

- Every page is available at `/status/<name>` on Beacon's main host.
- `/status` shows the default page. The main host's `/` shows that page when it shares the host. Otherwise `/` is a landing page with links to the status pages and the console.
- A page with [a host of its own](#a-host-of-its-own) also appears at `/` on that host.

**You need:**

- Beacon running with at least two probe locations reporting ([Monitor a service](monitoring.md)). A page shows what the probes agree on.
- An owner account for publishing in the console, or a credential with `config:write` for [editing the configuration](#define-your-own-page).

## Create a public page {#create-a-public-page}

1. **Add the page.** Sign in at `/workspace` on Beacon's main host and open **Status pages**. Select **Add status page**: a name such as `customer-status` for its address, a title your users will recognise, and the monitors to show. Each becomes a component; give it a public title of its own when its monitor's name is internal.
2. **Edit the page in place**: its description, logo, footer, groups of components, a pinned announcement and whether components show their certificates' days left. Review the incident updates and maintenance announcements the page will make public. It shows incidents on its monitors, with updates from notes that begin with `public:`.
3. **Publish**, then open `/status/customer-status` in a signed-out browser and check its title, components, incidents and maintenance. A browser may cache the earlier response for up to 30 seconds. The change is a version in the configuration history and can be reverted.

On an installation with no status pages, the first page is the default at `/` and `/status`. An additional page has its own `/status/<name>` address and keeps the existing default in place; set `default: true` on the page you want as the default [in its definition](#define-your-own-page).

## The page you already have

The reference deployment ships one page, `status`, in `deploy/catalog/status_pages.yaml`. It is titled "Example Status" and has two components:

- **Website**: the service `example.com`.
- **Status and alerts**: `beacon`, Beacon's own status host.

Open `https://status.example.com/` after [On a server](../self-hosting/install.md). Until the first probe has reported, it says **No data yet**. A minute or two after the first results, each component shows its state. The page says **All systems operational** when both work.

From top to bottom, a page shows:

- **The overall state** in one line: all systems operational, a component down or partly down, maintenance in progress, or no data yet.
- **Active incidents**, with their updates; **maintenance**, ongoing and scheduled.
- **Components**, each with its state now and a bar of the last 90 days (on a phone, the last 30 days). One cell is a day: operational, partial outage, outage, maintenance or no data.
  - Open **Daily history** to read each date, state and availability across all 90 days, on any screen.
  - Under it, a row of the last 30 minutes one by one, in the same colours, as Uptime Kuma's pages show a monitor's latest beats. The minute just ended is left out, as the probes may not have reported it yet.
- **The last 30 days**: the incidents and maintenance that ended, each linking to its own page (`/status/<name>/incidents/<id>`).
- **The probe locations** by their public names, and **Sign in** to the console.

The pages are on the family's site design (`@openlinkos/ui`), in English, Chinese or both. They are readable on a phone, light or dark as the reader's system is, and need no script.

## Manage components {#manage-components}

In the console, open the page under **Status pages**. Add a component for a monitor, change the monitors a component is made of, put components under group headings and order them, or remove one. Any label selector (`page`) a component has keeps adding the monitors that carry the label.

Before you publish, check which monitors become visible and which leave the page. After publishing, open the public link in a signed-out browser to check what visitors see. Browser caches can take up to 30 seconds to refresh. The change has its own entry in the configuration history and can be reverted there.

## Define your own page

A page is part of the catalogue, under `status_pages`, beside the locations and resources. A page is:

- imported from the catalogue's files at the first start, and with `beacon config import`;
- changed in the console, through the API and on the command line;
- checked with the rest of the configuration;
- a version in the history, which can be reverted.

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
    brand: beacon                    # the design system's brand it wears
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

You will see the new version and the page's entry, and the change is echoed to the alert chat. Status pages are changed by people; an agent reads a page with `GET /api/v1/status/<name>`.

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

A `menu` gives the page the family menu in its header and the columns of its footer, as the family's other sites have it. Every field of a page is in the catalogue reference: [The catalogue](../reference/catalogue.md).

### Components and labels

A component is backed by some monitors. It names them in one of two ways:

- **`services`** names them by id ([Monitor a service](monitoring.md#add-an-http-monitor)).
- **`page`** names them by a label. A component with `page: mirrors` is backed by every monitor whose `labels` hold `page: mirrors`. Adding a mirror's monitor then adds it to the page.

A monitor labelled `visibility: internal` never backs a component through `page`.

A component whose monitors do not exist is taken, with a warning, because monitors are often added after the page that shows them. The warning is in the change's `warnings`, and `beacon config import` prints it too, `-dry-run` included. It reads like this: `status page "public": component "website" names monitor "www.example.com", which does not exist; it shows no data until it does`.

When a service of the layout from before monitors became several monitors, the components that named it name them all.

### Languages

Every text (`title`, `description`, a group's or a link's `title`) is one string for every language, or one per language: `{en: Status, zh: …}`. A page in two languages has a language menu in its header. Its pages and links take `?lang=zh`.

In the console, **Languages** at the foot of the page's editor sets `languages`. A page made in the Chinese console starts in Chinese.

Without `?lang=`, readers see the page:

- in the first of its languages that their browser asks for (`Accept-Language`);
- in its first language when the browser asks for neither, as search engines usually do.

The JSON, the feed and the badges are read by programs. They are in the first language unless `?lang=` says otherwise.

## What the page says, and why

A component's state now is the worst of:

- **maintenance**, while a maintenance window covers one of its services; a window an agent or a token planned does not hide an outage, which shows instead;
- the **incidents** firing on its services: `ServiceDown` is an outage, the other alerts a partial outage;
- the **probes' agreement** in the last minutes.

The probes' agreement works like this:

- A location fails a service once it has failed it for 3 minutes.
- The service is **down** when at least two locations fail it, and they are at least half of those reporting.
- It is **partly down** when at least two fail, but fewer than half.
- One location's hiccup is never shown.

So a page never says a service works while an alert about it fires. The probes' agreement can show an outage a little before the alert fires, while the monitor's retries run. A component of several monitors takes the worst of them.

No probe checks a [push monitor](heartbeats.md) or a group. For them, the page shows what Beacon judged:

- Every minute, Beacon writes each one's state to VictoriaMetrics as `beacon_monitor_up`: 1 up, 0 down.
- The page reads that series in place of the probes' agreement, for the state now and for every day of the bar.
- A paused monitor, or one in maintenance or never heard from, has no value, so its minutes are no data.

Nothing reporting is **no data**: no probe has sent a result for the component's monitors in the last minutes. The causes and what to do are in [A status page shows no data](../self-hosting/troubleshooting.md#a-status-page-shows-no-data).

Each day of the bar is the same agreement, minute by minute, with the incidents and the maintenance windows laid over it. Availability is the share of the minutes with results, outside maintenance, that were not down.

Days begin at midnight in the `timezone` setting (**Time zone** in **Settings › General**). Beacon computes:

- the last 90 days, at the start;
- today, again every minute;
- a past day, every 10 minutes until six hours after it ended, for results that probes queued while their path was down.

## Incidents and updates

An incident is an outage of an alert group on the page's monitors: each time the group's alert fires is an incident of its own, so the earlier outages of a monitor that fails again stay listed. It is critical or warning, and its alert is one the page counts (`alerts`).

By default, the page counts `ServiceDown`, `ServiceDegraded` and `MainlandPathDegraded`, the availability alerts of the reference rules. So an expiring certificate is not a public incident.

Beacon makes the incident's title in the page's language, from its impact and the components it touches, such as "Outage: Website". The alert's own text, which may name internal things, is never shown.

Beacon keeps a copy of each incident for 91 days, so an incident and its page outlive the alert group. Resolved groups go after 7 days.

An incident's updates, the newest first:

- **Detected**, when it started.
- **Investigating**, when someone acknowledged it.
- The **notes** that people and agents leave on the alert group.
- **Resolved**, when the alert resolved.

Detected and Resolved say what found the incident, in the page's language:

- **A probed monitor**: the probes. They see it failing from some, or from at least half, of their locations, and then working again.
- **A push monitor** is checked from no location. Its scheduled job has not reported in time, or reported a failure, and then reports in again.
- **A group** follows its monitors. At least one of its parts is failing, and then they work again.

Notes are written for the people working the alert. So by default only those that begin with `public:` are published, without the prefix. A page with `notes: all` publishes every note.

To tell your users what is happening, leave such a note from the console, with `add_note`, or with an `alerts:write` token:

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  https://status.example.com/api/v1/alerts/0cdfbada62dd/notes \
  -d '{"text": "public: The site is back for most users; we are watching the last region."}'
```

## Maintenance

Maintenance is planned work on some monitors ([Maintenance](monitoring.md#maintenance)): once, until ended, or recurring weekly, monthly or by a cron expression. The pages:

- announce it ahead of time;
- show its components in maintenance while it is in force, and mark those days;
- show recurring maintenance's next occurrence;
- say that maintenance until ended lasts until the work is done, rather than naming an end. Once ended, it is listed with the time it ended.

| To | REST | MCP tool |
| --- | --- | --- |
| Plan maintenance | `POST /api/v1/maintenance` | `schedule_maintenance` |
| End it early, or call it off | `DELETE /api/v1/maintenance/{id}` | `schedule_maintenance` with `end` |

Both take the scope `maintenance:write`. To plan one window:

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  https://status.example.com/api/v1/maintenance \
  -d '{"services": ["example.com"], "starts_at": "2026-11-03T02:00:00Z", "ends_at": "2026-11-03T03:00:00Z",
       "title": "Database upgrade", "description": "The site is read-only for a few minutes."}'
```

A single window lasts at most 7 days and starts within 90. A start in the past is now, so that a window never covers what already happened. While a person's maintenance is in force, its monitors raise no alerts, so what the work breaks pages nobody. Ending it brings the alerts back.

Maintenance an agent or a standalone token plans is an agent's, as its silence is ([Take over an alert](on-call.md#take-over-an-alert)). It quiets nothing, so people are still paged for what breaks. The pages announce it, and show its components in maintenance while they work, but an outage meanwhile shows as an outage and counts against availability. `GET /api/v1/maintenance` marks it `by_agent`.

A silence a person made another way (`POST /api/v1/alerts/{id}/silence`, `beacon silence create`) is shown as maintenance too, if its comment begins with `maintenance:`. An agent's or a token's silence is not. Planning and ending are recorded in the audit log and echoed to the alert chat.

## In the browser {#in-the-browser}

A page open in a browser reads its state again every 5 minutes without reloading, so a wall screen or a tab left open stays current.

- It fetches its own address and puts the new content in place, keeping where the reader has scrolled to and which day histories are open.
- It waits while the tab is hidden.
- `refresh_seconds` sets how often, 30 to 86400 seconds.
- The script that does it is Beacon's own file (`/static/status-refresh.js`). Without script the page is the same, only not refreshed.

**Hide from search engines.** With `noindex: true` (**Hide from search engines** in the console's editor), the page, its incidents, its JSON and its feed carry `X-Robots-Tag: noindex, nofollow`, and the HTML a `robots` meta tag.

`robots.txt` still lets crawlers read the page: one that may not read it never sees the `noindex`, and may list its address from links elsewhere. The page stays public: anyone with its address can read it.

**Custom CSS.** `css` (**Custom CSS** in the editor) restyles the page and its incidents, and no other page. Beacon serves it as a stylesheet of its own, `/status/<name>/style.css` (`/style.css` on the page's own host), after its own, so its rules win.

The pages' Content-Security-Policy stays as it is: styles, fonts and script from Beacon only, nothing inline. So that the page cannot be made to load anything, a stylesheet is refused when it holds:

- `url(`, `image(`, `image-set(`, `cross-fade(`, `element(` or `src(`, in any case: images and fonts from elsewhere, and tracking pixels;
- `@import`, `@font-face` or `@namespace`;
- a backslash, since an escape can spell any of those (`\75 rl(` is `url(`), or `<`;
- `expression(` or `javascript:`;
- control characters, or more than 16 KiB.

Within those limits it can change anything the page draws, the design system's variables included:

```yaml
    css: |
      :root { --ol-accent: #0b7285; }
      .bc-status-hero { border-radius: 0; }
```

It can also hide what visitors need, such as the state of a component, or the line about Beacon, which `branding.powered_by` turns off properly. Keep what it does to colours and sizes, and check the page in both themes. A stylesheet that would load something is refused with `config.invalid`, and is not served if one ever reaches the database another way.

**Analytics.** `analytics` (**Analytics** in the editor) counts the page's readers with a web analytics service, as Uptime Kuma's pages can:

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

The page loads that service's script. Its Content-Security-Policy adds that service's address to what scripts may load and fetch, and no other. Google Analytics and Matomo need starting: Beacon's own small script (`/static/status-analytics.js`) does it from the page, so there is still no inline script.

The service sees every reader of the page and incident pages. Say so wherever your site says what it collects.

## A host of its own

A page with `host` is also served at `/` on that host name. Use a host name distinct from the one in `public_url`. Its JSON is at `/status.json`, its feed at `/feed.atom` and its badges at `/badge.svg`.

Nothing else of Beacon answers on that host: not the console, the API or MCP. So the page has no **Sign in** there.

The page then lives on its host. When it is the default page, Beacon's own root is no longer the page but the landing page. The landing page leads to each status page Beacon serves, and into the console. So Beacon's host name is the console's, and the page's host name is the page's.

The page stays under `/status/<name>` on Beacon's host as well, naming its own host as its canonical address. Its JSON, feed and badges keep answering there, for links already given out.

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

## JSON, feed and badges

| Path | What |
| --- | --- |
| `/status/<name>.json` (`/status.json` for the default page) | The page's state: components with their state, 90 days of history and their last 30 minutes (`recent`: each minute's `at` and `status`), the incidents with their updates, the maintenance windows, the links. Its shape is stable: fields are added, never changed or removed |
| `/status/<name>/feed.atom` | The incidents and maintenance windows as an Atom feed |
| `/status/<name>/badge.svg` and `/status/<name>/components/<component>/badge.svg` | A badge with the page's, or one component's, state, in the design system's colours, or in the `style`, `label`, `labelColor` and `color` its address gives ([Badges](monitoring.md#badges)) |
| `/status/<name>/monitors/<id>/badge.svg?kind=…` | A badge of one monitor the page shows: its state, uptime over 24 hours, 7 or 30 days, a year or a window of your own, the latest or average response time, or the days its certificate or domain has left ([Badges](monitoring.md#badges)) |

They take `?lang=` as the page does. Other sites may embed and fetch them (`Access-Control-Allow-Origin: *`).

An agent gets the same JSON with `GET /api/v1/status/<name>` (`status:read`). It names no monitor id and no token: what is public is the page's own text. The JSON carries the page's `logo`, `footer` and `pinned` announcement too.

## Branding

Every public page says what it runs on. The footer has the line **Powered by Beacon, open source**, linking to [beacon.openlinkos.com](https://beacon.openlinkos.com/) and to the code on [GitHub](https://github.com/openlinkos/beacon).

A team that wants its status pages to carry only its own name may leave the line out. An owner clears **Say "Powered by Beacon" on the public pages** in **Settings › General** (`branding.powered_by`). **Name on the public pages** there (`branding.title`) names the page at `/` when there is no status page (`Beacon` when left out).

With the REST API:

```bash
curl -X PATCH https://status.example.com/api/v1/settings/general \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"if_version": 12, "settings": {"branding": {"title": "Example Operations", "powered_by": false}}}'
```

`if_version` is the version `GET /api/v1/settings/general` answers. The change applies at once.

`powered_by` is for the public pages only. The console always shows Beacon's version and the project's links ([Review what agents did](console.md)).

How the pages are served:

- A page is computed at most every 30 seconds.
- Every answer is public and cacheable (`Cache-Control: public, max-age=30` and an `ETag`), so a browser or an edge cache asks again cheaply and gets `304 Not Modified`.
- A page asked for by someone signed in is `private, max-age=30`, so no shared cache keeps it.
- Unlike the console's pages, status pages are not marked `noindex` unless they ask to be ([In the browser](#in-the-browser)).

## Check it

1. **Read one component's bar.** After the first probes report, open the page. Each cell of the last days should be operational, with the share of the day it was available in its title.
2. **Add the drill's service to your page**: a component with `services: [drill]`, which the shipped page does not carry.
3. **[Rehearse an outage](drills.md).** While the drill's alert fires, the component says **Outage**, with the incident under it.
4. **Leave a note beginning `public:` on the alert group.** Watch it appear as the incident's update.
5. **End the drill.** Watch both go, then remove the component.

If a component says **No data yet**, see [A status page shows no data](../self-hosting/troubleshooting.md#a-status-page-shows-no-data).

## Next

- [Rehearse an outage](drills.md): see the page change before your users do, on Beacon's own drill service.
- [Invite your team](people.md): the people and the roles behind the page's updates.
- [Review what agents did](console.md): the same incidents, with the sessions and notes behind them, for the team.
