# Deck Board & Widget YAML Reference

Complete reference for configuring boards, groups, items, secrets, and every built-in widget in `deck.yaml` and `!include: boards/*.yaml` files.

> Configuring widgets visually in the browser? See the **[Web UI / Widget Studio Guide](widgets-ui.md)**.

## Quick Contents

- [Board and Item Schema](#board-and-item-schema)
- [Secrets and Environment Variables](#secrets-and-environment-variables)
- [Service Link](#service-link)
- [Custom HTTP JSON Pro](#custom-http-json-pro)
- [Tabbed Widget Stack](#tabbed-widget-stack)
- [Home Assistant](#home-assistant)
- [Action Buttons](#action-buttons)
- [Host Docker and Moorage](#host-docker-and-moorage)
- [Monitoring and Virtualization](#monitoring-and-virtualization)
- [DNS and VPN](#dns-and-vpn)
- [Reverse Proxies and Firewalls](#reverse-proxies-and-firewalls)
- [Media Servers and Requests](#media-servers-and-requests)
- [Arr Stack](#arr-stack)
- [Download Clients](#download-clients)
- [Productivity and Self-Hosted Apps](#productivity-and-self-hosted-apps)
- [Feeds Weather and Utilities](#feeds-weather-and-utilities)
- [Meme a Day or Hour](#meme-a-day-or-hour)
- [Iframe and Addon Panel](#iframe-and-addon-panel)

---

## Board and Item Schema

A board can live directly under top-level `groups:` (single-board mode), under `boards.<slug>:` in `deck.yaml`, or in a separate included file via `!include: boards/media.yaml`.

```yaml
# Deck YAML widget reference: https://github.com/Literally-davca/deck/blob/main/docs/widgets-yaml.md
title: Main Dashboard
cols: 12                  # 4..24 (default 12)
max_width: 1280px         # 1280px | 1440px | full
row_height_px: 0          # 0 = auto, or 40..240
kiosk: false              # true hides topbar & edit controls
# kiosk_token: "${secret:kiosk_main}" # SHA-256 hash stored in secrets.yaml
access:
  view: ["public"]        # public | authenticated | role:viewer | group:<name> | user:<name>
  edit: ["role:admin"]    # default: admins only; single-board mode also lets editors edit unless view is ["role:admin"]

# Optional ungrouped standalone tiles rendered above groups:
items: []

groups:
  - id: core
    name: Core Services
    w: 12                 # group width in board columns (1..cols)
    h: 0                  # 0 = auto-fit content
    cols: 12              # internal grid columns inside this group
    items:
      - id: my-service    # unique slug per board (recommended for stable widget/cache IDs)
        name: My Service
        href: https://service.lan
        icon: mdi:server  # dashboard-icon slug | mdi:<name> | emoji:<char> | uploaded filename
        icon_color: "#2CC5C0"
        style: card       # card | button
        color: ""         # optional tile accent hex
        description: Short subtitle
        container: my-app # optional Docker container name for live status badge
        ping: ""          # optional ping URL (used by ping widget if widget.url is omitted)
        hide_on_mobile: false
        w: 3              # width in columns (1..24)
        h: 1              # height in rows (1..12)
        fit: false        # true: the tile is as tall as its content (h is ignored)
        min_w: 2          # optional resize bounds in Edit Mode
        max_w: 6
        min_h: 1
        max_h: 3
        x: 1              # optional 1-based pinned column (omit for auto-flow)
        y: 1              # optional 1-based pinned row
        widget:
          type: ping
          url: https://service.lan/health
          refresh: 30s
```

### Common `widget:` Fields

| Key | Type | Applies To | Description |
|---|---|---|---|
| `type` | `string` | All | Built-in widget type identifier (see sections below). |
| `url` | `string` | Most | Upstream service base URL or full endpoint URL. |
| `socket` | `string` | `moorage` | Unix domain socket path (e.g. `/run/moorage/widget.sock`). |
| `api_key` / `token` / `username` / `password` | `string` | Auth widgets | Must use `${secret:<key>}` or `${ENV_VAR}` — never plaintext! |
| `headers` | `map[string]string` | `http-json`, `action` | Custom HTTP headers (sensitive headers require `${secret:...}` / `${ENV_VAR}`). |
| `method` | `string` | `http-json`, `action` | `GET`/`POST` for `http-json`; `GET`/`POST`/`PUT`/`PATCH`/`DELETE` for `action` webhook. |
| `body` | `string` | `http-json`, `action` | Request payload (supports `${secret:...}` interpolation on server). |
| `refresh` | `string` | Most | Go duration overriding cache TTL (`10s`, `1m`, `30m`, `1h`). |
| `confirm` / `confirm_text` | `bool` / `string` | `home-assistant`, `action` | Require confirmation modal before executing the action. |
| `allow_viewers` | `bool` | `home-assistant`, `action` | Allow `viewer` role to invoke the action (default `false`). |
| `fields` | `list` | `http-json` (or override) | GJSON field extractors (`label`, `path`, `unit`, `format`). |
| `tabs` | `list` | `tabs` | Nested `{ label, widget }` entries. |
| `options` | `map` | Widget-specific | Extra typed parameters documented per widget below. |

---

## Secrets and Environment Variables

Never put plaintext API keys or passwords in `deck.yaml` or `boards/*.yaml`. Store them in `<dataDir>/secrets.yaml` (`0600`) or pass process environment variables:

```yaml
# secrets.yaml (0600 — gitignored)
keys:
  sonarr_key: "your-real-api-key"
  ha_token: "your-long-lived-ha-token"
```

Reference them in board YAML with:
- `${secret:sonarr_key}` — resolved server-side from `secrets.yaml`
- `${MY_ENV_VAR}` — resolved server-side from environment variables (`[A-Z0-9_]+`)

> **RBAC note:** Only **admins** can add, modify, or redirect widgets referencing `${secret:...}` or `${ENV_VAR}`. Non-admin editors attempting to attach secrets or change the URL/headers of a secret-bearing widget receive `HTTP 403`.

---

## Service Link

Plain service card with no `widget:` block.

```yaml
- id: router
  name: Home Router
  href: https://192.168.1.1
  icon: mdi:router-wireless
  description: Core LAN gateway
  container: caddy        # optional: attaches Docker status badge
  w: 3
  h: 1
```

---

## Custom HTTP JSON Pro

- **Type:** `http-json`
- **Required:** `url`
- **Optional:** `method` (`GET` default, or `POST`; other methods return an error), `body`, `headers`, `token` (Bearer), `fields` (`label`, `path`, `unit`, `format`: `raw` | `number` | `percent` | `bytes`), `refresh` (default `30s`).
- **Path rules:** Single pipe `|` is native [GJSON](https://github.com/tidwall/gjson) pipe syntax (e.g. `checks.#(status=="up")#|#`); double pipe `||` defines fallback alternatives (e.g. `a.b||c.d`).

```yaml
- id: healthchecks
  name: Healthchecks
  href: https://healthchecks.lan
  w: 4
  h: 2
  widget:
    type: http-json
    url: https://healthchecks.lan/api/v3/checks/
    method: GET
    headers:
      X-Api-Key: "${secret:healthchecks_api_key}"
    refresh: 30s
    fields:
      - label: Checks
        path: "checks.#"
      - label: Up
        path: 'checks.#(status=="up")#|#'
      - label: Down
        path: 'checks.#(status=="down")#|#'
```

---

## Tabbed Widget Stack

- **Type:** `tabs`
- **Required:** `tabs` (list of `{ label, widget }` items — any supported widget type).

```yaml
- id: ops-stack
  name: Server Overview
  w: 6
  h: 2
  widget:
    type: tabs
    tabs:
      - label: Host
        widget:
          type: server-stats
      - label: Containers
        widget:
          type: docker-containers
      - label: Deploy
        widget:
          type: action
          url: https://n8n.lan/webhook/deploy
          confirm: true
          options:
            mode: webhook
            label: Deploy
```

---

## Home Assistant

- **Type:** `home-assistant`
- **Global config (recommended in `deck.yaml`):**
  ```yaml
  integrations:
    home_assistant:
      url: http://homeassistant.local:8123
      token: "${secret:ha_token}"
      # ca_bundle: /data/ha-ca.pem
  ```
- **Required widget option:** `options.entity_id`
- **Optional:** `url` + `token` (per-widget override; a custom `url` on another origin cannot reuse the global token), `options.tap_action` (`toggle` | `turn_on` | `turn_off` | `activate` | `none`), `options.secondary_attribute`, `confirm`, `confirm_text`, `allow_viewers`, `refresh` (default `10s`).

```yaml
- id: office-lamp
  name: Office Lamp
  style: button
  icon: mdi:desk-lamp
  icon_color: "#F5C451"
  w: 3
  h: 1
  widget:
    type: home-assistant
    allow_viewers: true
    options:
      entity_id: light.office_lamp
      tap_action: toggle
      secondary_attribute: brightness
```

---

## Action Buttons

- **Type:** `action`
- **Common options:** `options.mode` (`wol` | `webhook`), `options.label`, `confirm`, `confirm_text`, `allow_viewers`.

### Wake-on-LAN (`options.mode: wol`)

- **Required:** `options.mac`
- **Optional:** `options.broadcast` (default `255.255.255.255`), `options.port` (default `9`), `options.status_host` (IP/hostname or `http(s)://` probe URL), `options.status_port` (TCP port when probing a host), `refresh` (default `15s` when probing).

```yaml
- id: wake-nas
  name: Wake NAS
  style: button
  icon: mdi:power
  w: 3
  h: 1
  widget:
    type: action
    confirm: true
    options:
      mode: wol
      label: Wake NAS
      mac: "AA:BB:CC:DD:EE:FF"
      broadcast: "192.168.1.255"
      port: 9
      status_host: "192.168.1.50"
      status_port: 22
```

### HTTP Webhook (`options.mode: webhook`)

- **Required:** `url`
- **Optional:** `method` or `options.method` (`POST` default, `GET`, `PUT`, `PATCH`, `DELETE`), `body` or `options.body`, `token` (Bearer), `headers`, `confirm` (recommended `true`).

```yaml
- id: n8n-backup
  name: Trigger Backup
  style: button
  icon: mdi:webhook
  w: 3
  h: 1
  widget:
    type: action
    url: https://n8n.lan/webhook/nightly-backup
    method: POST
    token: "${secret:webhook_token}"
    body: '{"source":"deck"}'
    confirm: true
    confirm_text: "Start an immediate backup run?"
    options:
      mode: webhook
      label: Run Backup
```

---

## Host Docker and Moorage

- **`server-stats`:** No required fields (`refresh` default `15s`).
- **`docker-containers`:** Requires top-level `discovery.docker` in `deck.yaml` (`refresh` default `30s`).
- **`moorage`:** Resolves connection in priority order: widget `socket` → widget `url` (+ `token` or global token if same origin) → global `discovery.moorage` → env `MOORAGE_WIDGET_SOCKET`. (`refresh` default `30s`).

```yaml
- id: host-stats
  name: Host Stats
  w: 4
  h: 1
  widget:
    type: server-stats
    refresh: 15s

- id: docker-list
  name: Docker
  w: 4
  h: 2
  widget:
    type: docker-containers

- id: moorage-fleet
  name: Moorage
  href: http://moorage.lan:5080
  w: 6
  h: 2
  widget:
    type: moorage
    # Option A (recommended on same host): read-only widget socket (never admin moorage.sock)
    socket: /run/moorage/widget.sock
    # Option B (remote host): HTTP with scoped widget token
    # url: http://moorage.lan:5080
    # token: "${secret:moorage_widget_token}"
```

---

## Monitoring and Virtualization

| Type | Required | Auth Field(s) | Options | Default Refresh |
|---|---|---|---|---|
| `beszel` | `url` + credentials | `username` + `password` (PocketBase) or `token` | `options.system` (optional host name/ID) | `15s` |
| `proxmox` | `url`, `token` | `token` (or `api_key`, format `user@pam!id=secret`) | `options.insecure_tls` (`bool`) | `20s` |
| `prometheus` | `url` | optional `token` (Bearer) | `options.query` (default `up`) | `30s` |
| `uptimekuma` | `url` | none | — | `30s` |
| `ping` | `url` (or item `ping`/`href`) | none | — | `30s` |

```yaml
- id: beszel
  name: Beszel Hub
  w: 6
  h: 2
  widget:
    type: beszel
    url: http://beszel:8090
    username: "${secret:beszel_user}"
    password: "${secret:beszel_pass}"
    options:
      system: "" # omit or leave empty for all-hosts overview

- id: proxmox
  name: Proxmox VE
  w: 4
  h: 2
  widget:
    type: proxmox
    url: https://pve.lan:8006
    token: "${secret:proxmox_token}"
    options:
      insecure_tls: true

- id: prom
  name: Prometheus
  w: 4
  h: 1
  widget:
    type: prometheus
    url: http://prometheus:9090
    options:
      query: "count(up == 1)"

- id: kuma
  name: Uptime Kuma
  w: 3
  h: 1
  widget:
    type: uptimekuma
    url: http://uptime-kuma:3001
```

---

## DNS and VPN

| Type | Required | Auth Field(s) | Options | Default Refresh |
|---|---|---|---|---|
| `pihole` | `url` | optional `api_key` | — | `30s` |
| `adguard` | `url`, `username`, `password` | Basic Auth | — | `30s` |
| `tailscale` | `token` | `token` (or `api_key`, Bearer) | `options.tailnet` (default `-`), optional `url` | `60s` |
| `wg-easy` | `url` | optional `password` | `options.insecure_tls` (`bool`) | `30s` |
| `speedtest-tracker` | `url` | optional `token` (Bearer) | — | `2m` |

```yaml
- id: pihole
  name: Pi-hole
  w: 4
  h: 1
  widget:
    type: pihole
    url: http://pihole.lan
    api_key: "${secret:pihole_key}"

- id: adguard
  name: AdGuard Home
  w: 4
  h: 1
  widget:
    type: adguard
    url: http://adguard.lan:3000
    username: "${secret:adguard_user}"
    password: "${secret:adguard_pass}"

- id: tailscale
  name: Tailscale
  w: 4
  h: 2
  widget:
    type: tailscale
    token: "${secret:tailscale_token}"
    options:
      tailnet: "-"

- id: wg
  name: WireGuard
  w: 4
  h: 1
  widget:
    type: wg-easy
    url: http://wg-easy:51821
    password: "${secret:wgeasy_pass}"

- id: speedtest
  name: Speedtest
  w: 4
  h: 1
  widget:
    type: speedtest-tracker
    url: http://speedtest.lan
    token: "${secret:speedtest_token}"
```

---

## Reverse Proxies and Firewalls

| Type (Aliases) | Required | Auth Field(s) | Options | Default Refresh |
|---|---|---|---|---|
| `traefik` | `url` | optional `username`+`password` (Basic) or `token` (Bearer) | — | `30s` |
| `npm` (`nginx-proxy-manager`) | `url` + credentials | `username`+`password` (JWT login) or `token` (Bearer) | — | `30s` |
| `unifi` | `url` + credentials | `api_key` (`X-API-KEY`) or `username`+`password` | `options.site` (default `default`), `options.insecure_tls` | `30s` |
| `opnsense` | `url` + credentials | `username` (key) + `password` (secret) or `api_key` (`key:secret`) | `options.insecure_tls` | `30s` |

```yaml
- id: traefik
  name: Traefik
  w: 4
  h: 1
  widget:
    type: traefik
    url: http://traefik:8080

- id: npm
  name: Nginx Proxy Manager
  w: 4
  h: 1
  widget:
    type: npm
    url: http://npm:81
    username: "${secret:npm_email}"
    password: "${secret:npm_pass}"

- id: unifi
  name: UniFi Network
  w: 4
  h: 1
  widget:
    type: unifi
    url: https://192.168.1.1
    api_key: "${secret:unifi_key}"
    options:
      site: default
      insecure_tls: true

- id: opnsense
  name: OPNsense
  w: 4
  h: 1
  widget:
    type: opnsense
    url: https://192.168.1.1
    username: "${secret:opnsense_key}"
    password: "${secret:opnsense_secret}"
    options:
      insecure_tls: true
```

---

## Media Servers and Requests

| Type (Aliases) | Required | Auth Field | Default Refresh |
|---|---|---|---|
| `jellyfin` | `url`, `api_key` | `api_key` (`X-Emby-Token`) | `20s` |
| `plex` | `url`, `token` | `token` (`X-Plex-Token`) | `20s` |
| `tautulli` | `url`, `api_key` | `api_key` (`apikey` query param) | `20s` |
| `overseerr` (`jellyseerr`) | `url`, `api_key` | `api_key` (`X-Api-Key`) | `60s` |

```yaml
- id: jellyfin
  name: Jellyfin
  w: 4
  h: 1
  widget:
    type: jellyfin
    url: http://jellyfin:8096
    api_key: "${secret:jellyfin_key}"

- id: plex
  name: Plex
  w: 4
  h: 1
  widget:
    type: plex
    url: http://plex:32400
    token: "${secret:plex_token}"

- id: tautulli
  name: Tautulli
  w: 4
  h: 1
  widget:
    type: tautulli
    url: http://tautulli:8181
    api_key: "${secret:tautulli_key}"

- id: jellyseerr
  name: Jellyseerr
  w: 4
  h: 1
  widget:
    type: jellyseerr
    url: http://jellyseerr:5055
    api_key: "${secret:jellyseerr_key}"
```

---

## Arr Stack

All four *arr widgets take `url` + `api_key` (`X-Api-Key`), default refresh `60s`:

- `sonarr` — Queue, Warnings, Errors
- `radarr` — Queue, Warnings, Errors
- `prowlarr` — Enabled/Total Indexers, Queries, Grabs
- `bazarr` — Wanted Series, Wanted Movies, Total Wanted

```yaml
- id: sonarr
  name: Sonarr
  w: 4
  h: 1
  widget:
    type: sonarr
    url: http://sonarr:8989
    api_key: "${secret:sonarr_key}"

- id: prowlarr
  name: Prowlarr
  w: 4
  h: 1
  widget:
    type: prowlarr
    url: http://prowlarr:9696
    api_key: "${secret:prowlarr_key}"
```

---

## Download Clients

| Type | Required | Auth Field(s) | Options | Default Refresh |
|---|---|---|---|---|
| `qbittorrent` | `url` | optional `username` + `password` | `options.insecure_tls` (`bool`) | `15s` |
| `sabnzbd` | `url`, `api_key` | `api_key` | — | `15s` |

```yaml
- id: qbit
  name: qBittorrent
  w: 4
  h: 1
  widget:
    type: qbittorrent
    url: http://qbittorrent:8080
    username: "${secret:qbit_user}"
    password: "${secret:qbit_pass}"

- id: sabnzbd
  name: SABnzbd
  w: 4
  h: 1
  widget:
    type: sabnzbd
    url: http://sabnzbd:8080
    api_key: "${secret:sabnzbd_key}"
```

---

## Productivity and Self-Hosted Apps

| Type (Aliases) | Required | Auth Field(s) | Default Refresh |
|---|---|---|---|
| `immich` | `url`, `api_key` | `api_key` (`x-api-key`) | `60s` |
| `paperless` | `url`, `token` | `token` (`Authorization: Token`) | `60s` |
| `nextcloud` | `url` + credentials | `username` + `password` (Basic) OR `token` (`NC-Token`) | `60s` |
| `gitea` (`forgejo`) | `url`, `token` | `token` (`Authorization: token`) | `60s` |

```yaml
- id: immich
  name: Immich
  w: 4
  h: 1
  widget:
    type: immich
    url: http://immich:2283
    api_key: "${secret:immich_key}"

- id: paperless
  name: Paperless-ngx
  w: 4
  h: 1
  widget:
    type: paperless
    url: http://paperless:8000
    token: "${secret:paperless_token}"

- id: nextcloud
  name: Nextcloud
  w: 4
  h: 1
  widget:
    type: nextcloud
    url: https://cloud.lan
    username: "${secret:nc_user}"
    password: "${secret:nc_app_password}"

- id: forgejo
  name: Forgejo
  w: 4
  h: 1
  widget:
    type: forgejo
    url: https://git.lan
    token: "${secret:forgejo_token}"
```

---

## Feeds Weather and Utilities

```yaml
- id: rss-news
  name: Tech News
  w: 6
  h: 2
  widget:
    type: rss
    url: https://lobste.rs/rss
    refresh: 30m

- id: gh-releases
  name: Deck Releases
  w: 4
  h: 2
  widget:
    type: releases
    # token: "${secret:github_pat}" # optional
    options:
      repo: Literally-davca/deck

- id: weather
  name: Prague Weather
  w: 4
  h: 1
  widget:
    type: weather
    refresh: 30m
    options:
      location: Prague
      lat: "50.0755"
      lon: "14.4378"

- id: today
  name: Calendar
  w: 3
  h: 1
  widget:
    type: calendar
    options:
      label: Today

- id: web-search
  name: Search
  w: 6
  h: 1
  widget:
    type: search
    options:
      engine: "https://duckduckgo.com/?q="
      placeholder: "Search the web..."
```

---

## Meme a Day or Hour

- **Type:** `meme`
- **Required:** `source` (`xkcd` | `meme-api` | `lemmy` | `rss` | `json` | `local`)
- **Optional:** `cadence` (`daily` default, `hourly`, or duration like `4h`), `url` (for `lemmy`/`rss`/`json`), `subreddits` (list for `meme-api`), `allow_nsfw` (default `false`).
- For `source: local`, place `.jpg`, `.png`, `.webp`, or `.gif` files in `<dataDir>/memes/`.

```yaml
- id: daily-meme
  name: Meme a Day
  w: 4
  h: 3
  widget:
    type: meme
    source: xkcd        # xkcd | meme-api | lemmy | rss | json | local
    cadence: daily      # daily | hourly | 4h
    allow_nsfw: false
    # subreddits: [ProgrammerHumor, homelab] # for source: meme-api
```

---

## Iframe and Addon Panel

- **Type:** `iframe`
- **Required:** `url` (`http://` or `https://`)
- **Optional:** `options.height_px` (`120`–`900`, default `260`).

```yaml
- id: grafana-panel
  name: Grafana Overview
  w: 6
  h: 3
  widget:
    type: iframe
    url: https://grafana.lan/d-solo/abc/homelab?orgId=1&panelId=2
    options:
      height_px: 320
```
