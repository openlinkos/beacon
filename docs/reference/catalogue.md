---
description: "The YAML files that beacon config export writes and beacon config import reads: probe locations, monitors, resources, status pages, Docker hosts."
pageClass: rf-page rf-fields-page
---

<script setup>
import "../.vitepress/reference/ref.css"
</script>

# Configuration files

`beacon config export` writes the monitoring configuration as YAML, and `beacon config import` reads it. [Notification channels](channels.md) and [settings](config.md) are not in it.

```bash
docker compose exec beacon beacon config export /tmp/config
docker compose cp beacon:/tmp/config config

chmod -R a+rX config
docker compose cp config/. beacon:/tmp/import
docker compose exec beacon beacon config import /tmp/import -dry-run
docker compose exec beacon beacon config import /tmp/import
```

An import replaces everything: anything that is not in the files is removed. `-dry-run` prints what would change. If a file has an unknown field, a duplicate ID or a value out of range, the whole import is refused with `config.invalid`. Each import is a version under **Audits › Changes**, where it can be reverted.

| File | Holds |
| --- | --- |
| `catalog/*.yaml` | [Locations](#locations), [resources](#resources), [status pages](#status-pages), [Docker hosts](#docker-hosts) |
| `monitors/*.yaml` | [Monitors](#monitors), the colours of tags, and the [alert rules](alert-rules.md) people added or changed (`monitors/alert_rules.yaml`) |

The API takes the same fields as JSON.

## Locations {#locations}

```yaml
locations:
  - id: edge-1
    name: United States - Los Angeles
    region: overseas
    network: CN2
    address: edge-1.example.net
    rotation: cdn.example.com
    probe:
      timeout: 30s
      retries: 1
```

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `id` |  | Up to 63 of `a-z0-9-` | Required |
| `name` |  |  | Required, public: a place and a network |
| `region` |  | `overseas`, `mainland` | Required. Outside or in mainland China |
| `network` |  |  | Shown with the name |
| `address` |  |  | A CDN node's address |
| `rotation` |  |  | The CDN's DNS name. Beacon compares its answer with the nodes' health |
| `standby` | `false` |  | In the rotation only when another node fails |
| `probe.timeout` | `0s` | At most `1m` | The minimum timeout of a check at this location |
| `probe.retries` | 0 | 0–2 | Retries immediately when there is no answer |

## Monitors {#monitors}

```yaml
monitors:
  - id: shop
    name: Shop
    type: http
    target: https://shop.example.com/healthz
    retries: 2
    locations: [edge-1]
    tags: [{name: team, value: web}]
    cert_expiry_days: 14
    http:
      keyword: ok
  - id: backup
    name: Nightly backup
    type: push
    interval: 90000
  - id: web-container
    name: Web container
    type: docker
    target: web
    locations: [edge-1]
    docker: {host: build-1}
tags:
  - {name: team, color: "#2563eb"}
```

The fields are in [Monitor types](monitors.md). The token of a push monitor is not exported.

### Tags {#tags}

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `name` |  | Up to 40 characters |  |
| `color` |  | `#rrggbb` |  |

## Resources {#resources}

```yaml
resources:
  - {name: edge-1, kind: vps, expires: 2027-04-02}
  - {name: example.com, kind: domain, expires: 2027-01-15, note: renews automatically}
```

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `name` |  |  | Required |
| `kind` |  | `vps`, `domain`, `cert`, `token`, `service` | Required |
| `expires` |  | `YYYY-MM-DD` | Required |
| `note` |  |  |  |

An alert warns 30 days before a resource expires, and is critical from 7 days.

## Status pages {#status-pages}

```yaml
status_pages:
  - name: public
    title: {en: Example status, zh: 示例状态}
    default: true
    languages: [en, zh]
    components:
      - {name: shop, title: Shop, services: [shop]}
      - {name: backup, title: Backup, services: [backup]}
    groups:
      - {title: Services, components: [shop, backup]}
```

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `name` |  | `a-z0-9-` | Required. The page is at `/status/NAME` |
| `title` |  | Up to 120 characters | Required. A text, or one for each language: `{en: …, zh: …}`. The other texts can be written the same way |
| `description` |  | Up to 1000 characters |  |
| `footer` |  | Up to 500 characters |  |
| `host` |  |  | A domain of its own, served at `/` |
| `default` | `false` |  | Shown at `/` of Beacon. One page at most |
| `languages` |  | `en`, `zh` | The default first |
| `logo` |  | An `https` URL |  |
| `components[].name` |  | `a-z0-9-` | Required |
| `components[].title` |  |  | Required |
| `components[].description` |  |  |  |
| `components[].services` |  | Monitor IDs | This, or `page` |
| `components[].page` |  |  | The monitors whose label `page` has this value |
| `groups[].title` |  |  |  |
| `groups[].description` |  |  |  |
| `groups[].components` |  | Component names | Each in one group at most |
| `alerts` | The availability alerts | Alert names | The alerts that count as incidents |
| `notes` | `public` | `public`, `all` | Which notes are published: those that begin with `public:`, or all |
| `pinned.title` |  | Up to 200 characters | The announcement |
| `pinned.body` |  | Up to 4000 characters |  |
| `pinned.style` | `info` | `info`, `warning`, `danger`, `success` |  |
| `show_cert_expiry` | `false` |  | Days left of each component's certificates |
| `refresh_seconds` | 300 | 30–86400 |  |
| `noindex` | `false` |  | Ask search engines to leave it out |
| `css` |  | Up to 16 KiB | May load nothing: no `url(`, `@import` or `@font-face` |
| `links.home` |  | `https`, `http`, `mailto` | Also `links.docs`, `links.abuse`, `links.privacy` |
| `menu.title` |  |  | A menu in the header |
| `menu.groups[].title` |  |  |  |
| `menu.groups[].links` |  | `{title, url}` |  |
| `analytics.provider` |  | `plausible`, `umami`, `matomo`, `google` |  |
| `analytics.site_id` |  |  | The site as the service knows it |
| `analytics.url` |  | An `https` URL | The script (Plausible, Umami), or the server (Matomo) |
| `brand` | `beacon` | `beacon`, `linkos`, `linkos-status`, `linkos-mirrors`, `openlinkos` |  |

## Docker hosts {#docker-hosts}

```yaml
docker_hosts:
  - name: build-1
    address: tcp://docker-1.example.com:2376
    tls: true
    ca_file: docker-ca.pem
    cert_file: docker-cert.pem
    key_file: docker-key.pem
```

| Field | Default | Values | What it is |
| --- | --- | --- | --- |
| `name` |  | Up to 63 of `a-z0-9-` | Required |
| `address` |  | `tcp://host:port` | Required |
| `tls` | `false` |  |  |
| `ca_file` |  |  | In the probes' [secrets directory](monitors.md#secrets) |
| `cert_file` |  |  | In the probes' [secrets directory](monitors.md#secrets) |
| `key_file` |  |  | In the probes' [secrets directory](monitors.md#secrets) |
| `server_name` | The address's host |  |  |
| `ignore_tls` | `false` |  |  |
