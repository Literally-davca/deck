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
- [UPS and Power NUT](#ups-and-power-nut)
- [Storage Backups and Sync](#storage-backups-and-sync)
- [Security and Identity](#security-and-identity)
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
| `options` | `map` | Widget-specific | Extra typed parameters documented per widget below (including shared `max_items` and `show`). |

### Tile Display Options (`options.max_items` & `options.show`)

Any list- or metric-based tile accepts two shared display options inside `widget.options` (each tab in a `tabs` widget reads its own `options`):

| Option | Type | Range / Values | Description |
|---|---|---|---|
| `options.max_items` | `int` | `0..30` | Caps list rows shown on the tile. `0` hides list rows while preserving the summary/header; omitting the key uses the widget's default. On `rss` (`8..20`) and `releases` (`5..20`), the backend fetch limit also scales within its bounded range. |
| `options.show` | `[]string` | Widget-specific keys | Filters visible metrics or tile sections. Omitting `show` (or providing only unknown keys) falls back to the widget's defaults. |

Known `options.show` keys:
- **`moorage`:** `summary`, `problems`, `updates`, `hosts`, `cpu`, `ram`, `disk` (default enables all except `disk`).
- **`beszel`:** `status`, `cpu`, `ram`, `disk`, `temp`.
- **`server-stats`:** `cpu`, `ram`, `disk`.
- **`metrics-row` widgets** (e.g. `proxmox`, `sonarr`, `radarr`, `truenas`, `pbs`, `syncthing`, `crowdsec`, `authentik`, `http-json`): normalized lowercase metric labels (spaces/punctuation replaced by `_`, e.g. `active_bans`, `failed_logins_24h`).

```yaml
widget:
  type: moorage
  socket: /run/moorage/widget.sock
  options:
    max_items: 4
    show: [summary, problems, updates, hosts, cpu, ram]
```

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

Personal notes in a tab are kept under the tab's `id`, or its position when it has none. The editor adds ids; if you reorder `notes` tabs by hand, first give each one an `id` equal to its current position (`id: "0"`, `id: "1"`).

---

## Home Assistant

Both `home-assistant` and `ha-room` reuse the global `integrations.home_assistant` config (recommended) or per-widget `url` + `token` (a custom `url` on another origin cannot reuse the global token):

```yaml
integrations:
  home_assistant:
    url: http://homeassistant.local:8123
    token: "${secret:ha_token}"
    # ca_bundle: /data/ha-ca.pem
```

### Single Entity (`home-assistant`)

- **Type:** `home-assistant`
- **Required widget option:** `options.entity_id`
- **Optional:** `url` + `token`, `options.tap_action` (`toggle` | `turn_on` | `turn_off` | `activate` | `none`), `options.secondary_attribute`, `confirm`, `confirm_text`, `allow_viewers`, `refresh` (default `10s`).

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

### Room Card (`ha-room`)

- **Type:** `ha-room`
- **Required:** `options.entities` (`1..6` entries of `{ entity_id, label?, kind?, icon? }`, where `kind` is `"sensor"` or `"toggle"` — defaults to `"toggle"` for `light`, `switch`, `fan`, `input_boolean`, `cover`, `script`, `scene` and `"sensor"` otherwise).
- **Optional:** `url` + `token` (per-widget override), `confirm`, `confirm_text`, `allow_viewers` (toggles are validated server-side against `options.entities` and blocked in Kiosk/Edit mode), `refresh` (default `15s`).

```yaml
- id: living-room
  name: Living Room
  icon: mdi:sofa
  w: 4
  h: 2
  widget:
    type: ha-room
    allow_viewers: true
    confirm: false
    options:
      entities:
        - entity_id: sensor.living_room_temperature
          label: Temp
          kind: sensor
        - entity_id: sensor.living_room_humidity
          label: Humidity
          kind: sensor
        - entity_id: light.living_room_ceiling
          label: Ceiling
          kind: toggle
          icon: mdi:ceiling-light
        - entity_id: switch.tv_plug
          label: TV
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
- **`moorage`:** Resolves connection in priority order: widget `socket` → widget `url` (+ `token` or global token if same origin) → global `discovery.moorage` → env `MOORAGE_WIDGET_SOCKET`. (`refresh` default `30s`). Supports `options.max_items` (`0..30`; `0` hides problem/update stack rows and hosts while keeping summary counters) and `options.show` (`summary`, `problems`, `updates`, `hosts`, `cpu`, `ram`, `disk`).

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
| `beszel` | `url` + credentials | `username` + `password` (PocketBase) or `token` | `options.system` (optional host name/ID), `options.sparklines` (`bool`, default `true` for single-system, `false` for overview), `options.history` (`"1h"` \| `"6h"` \| `"24h"`), `options.max_items`, `options.show` | `15s` |
| `proxmox` | `url`, `token` | `token` (or `api_key`, format `user@pam!id=secret`) | `options.insecure_tls` (`bool`) | `20s` |
| `prometheus` | `url` | optional `token` (Bearer) | `options.query` (default `up`) | `30s` |
| `uptimekuma` | `url` | none | — | `30s` |
| `ping` | `url` (or item `ping`/`href`) | none | — | `30s` |
| `certificate-expiry` | `options.targets` (or `url`) | none | `options.targets` (1–12 `https://` or `host[:port]` strings or `{ label, host }`), `options.warn_days` (`30`), `options.crit_days` (`7`), `options.insecure_tls` (`false`), `options.max_items` (`6`) | `6h` |
| `status-matrix` | `options.targets` | none | `options.targets` (1–12 `http://`, `https://`, or `tcp://host:port` strings or `{ name, url }`), `options.accept_4xx` (`false`), `options.insecure_tls` (`false`), `options.max_items` (`12`) | `30s` |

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
      system: ""        # omit or leave empty for all-hosts overview
      sparklines: true  # default true for single-system, false for overview
      history: "6h"     # 1h | 6h | 24h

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

- id: tls-certs
  name: TLS Certificates
  w: 4
  h: 2
  widget:
    type: certificate-expiry
    refresh: 6h
    options:
      warn_days: 30
      crit_days: 7
      insecure_tls: false
      max_items: 6
      targets:
        - label: Deck
          host: https://deck.example.com
        - host: nas.lan:8443

- id: service-matrix
  name: Core Probes
  w: 4
  h: 2
  widget:
    type: status-matrix
    refresh: 30s
    options:
      accept_4xx: false
      insecure_tls: true
      max_items: 12
      targets:
        - name: Traefik
          url: https://traefik.lan/ping
        - name: Postgres
          url: tcp://192.168.1.20:5432
```

---

## UPS and Power NUT

| Type | Required | Auth Field(s) | Options | Default Refresh |
|---|---|---|---|---|
| `ups-nut` | `url` (or `options.host`) | none | `url` (`host[:port]`, `nut://host[:port]`, `tcp://host[:port]`, default port `3493`), `options.host` / `options.port` (YAML fallback), `options.ups` (auto-discovered via `LIST UPS` if omitted), `options.warn_battery` (default `20`) | `15s` |

```yaml
- id: rack-ups
  name: Rack UPS
  w: 4
  h: 2
  widget:
    type: ups-nut
    url: nut://192.168.1.15:3493
    refresh: 15s
    options:
      ups: apc-rack        # optional; omit to auto-discover first UPS
      warn_battery: 20     # warn when battery <= 20%
```

---

## Storage Backups and Sync

| Type (Aliases) | Required | Auth Field(s) | Options | Default Refresh |
|---|---|---|---|---|
| `truenas` | `url`, `api_key` | `api_key` or `token` (`Bearer`) | `options.insecure_tls` (`false`), `options.max_items` (`5`) | `60s` |
| `proxmox-backup-server` (`pbs`) | `url`, `token` | `token` or `api_key` (`user@realm!tokenid:secret` or `PBSAPIToken=...`) | `options.insecure_tls` (`false`), `options.max_items` (`4`) | `60s` |
| `syncthing` | `url`, `api_key` | `api_key` or `token` (`X-API-Key`) | `options.insecure_tls` (`false`), `options.max_items` (`5`) | `30s` |

```yaml
- id: truenas
  name: TrueNAS Scale
  w: 4
  h: 2
  widget:
    type: truenas
    url: https://truenas.lan
    api_key: "${secret:truenas_api_key}"
    options:
      insecure_tls: true
      max_items: 5

- id: pbs
  name: Proxmox Backup Server
  w: 4
  h: 2
  widget:
    type: proxmox-backup-server # alias: pbs
    url: https://pbs.lan:8007
    token: "${secret:pbs_token}" # e.g. monitor@pbs!deck:xxxxxxxx-xxxx-...
    options:
      insecure_tls: true
      max_items: 4

- id: syncthing
  name: Syncthing
  w: 4
  h: 2
  widget:
    type: syncthing
    url: http://syncthing.lan:8384
    api_key: "${secret:syncthing_api_key}"
    options:
      max_items: 5
```

---

## Security and Identity

| Type | Required | Auth Field(s) | Options | Default Refresh |
|---|---|---|---|---|
| `crowdsec` | `url`, `api_key` | `api_key` or `token` (`X-Api-Key`) | `options.include_capi` (`false`), `options.warn_threshold` (`0` = disabled), `options.insecure_tls` (`false`), `options.max_items` (`4`) | `60s` |
| `authentik` | `url`, `token` | `token` or `api_key` (`Bearer`) | `options.warn_failed_logins` (`0` = disabled), `options.insecure_tls` (`false`) | `60s` |

CrowdSec leaves the CAPI community blocklist out of the request unless `include_capi` is on. Authentik counts failed logins of the last 24 hours up to 1000, and shows outposts only when the token may read their health.

```yaml
- id: crowdsec
  name: CrowdSec LAPI
  w: 4
  h: 2
  widget:
    type: crowdsec
    url: http://crowdsec.lan:8080
    api_key: "${secret:crowdsec_api_key}"
    options:
      include_capi: false
      warn_threshold: 10
      max_items: 4

- id: authentik
  name: Authentik SSO
  w: 4
  h: 2
  widget:
    type: authentik
    url: https://auth.example.com
    token: "${secret:authentik_token}"
    options:
      warn_failed_logins: 5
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

| Type | Required | Auth Field(s) | Options | Default Refresh |
|---|---|---|---|---|
| `rss` | `url` | none | `options.max_items` (`8..20`, default `8`) | `30m` |
| `releases` | `options.repos` (1–12) | optional `token` (GitHub PAT) | `options.repos` (single-repo shorthand `options.repo` or `url`), `options.max_items` (`5..20`, default `5`) | `1h` |
| `weather` | none (defaults Prague) | none | `options.location`, `options.lat`, `options.lon` | `30m` |
| `calendar` | none (date card) or `url` / `options.feeds` | optional `username`+`password` (Basic) or `token` (Bearer), sent only to feeds on the first feed's server (as are `headers`) | `options.label`, `options.feeds` (1–4 `{ id, name, url, color }`), `options.days` (`1..60`, default `14`), `options.max_items` (default `5`) | Static or `30m` |
| `notes` | none | none (requires Deck sign-in to save) | none (per-user SQLite notes, max `16 KiB`) | Interactive |
| `clock` | none | none | `options.zones` (up to 6 `{ label, tz }`), `options.format` (`"24h"` \| `"12h"`), `options.show_seconds` (`false`), `options.countdown` (`{ label, target }`) | Static |
| `energy-spot` | `options.zone` (`api`) or `options.entity_id` (`ha`) | optional `token` (per-widget HA override) | `options.source` (`"api"` \| `"ha"`), `options.zone` (`"CZ"`), `options.entity_id`, `options.unit` (`"kwh"` \| `"mwh"`), `options.currency` (`"EUR"`), `options.fx_rate` (`1`), `options.window_hours` (`1..6`, default `2`) | `30m` (`api`) / `5m` (`ha`) |
| `search` | none | none | `options.engine`, `options.placeholder` | Static |

```yaml
- id: rss-news
  name: Tech News
  w: 6
  h: 2
  widget:
    type: rss
    url: https://lobste.rs/rss
    refresh: 30m
    options:
      max_items: 10

- id: gh-releases
  name: Deck Releases
  w: 4
  h: 3
  widget:
    type: releases
    # token: "${secret:github_pat}" # optional
    options:
      repos:                 # owner/name or a github.com link, up to 12
        - Literally-davca/deck
        - https://github.com/henrygd/beszel
      max_items: 8           # newest commits shown, 5-20 (display up to 30)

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

# Static date-only calendar card (no feeds configured):
- id: today
  name: Calendar
  w: 3
  h: 1
  widget:
    type: calendar
    options:
      label: Today

# Multi-feed ICS agenda (store private ICS URLs in secrets.yaml):
- id: agenda
  name: Upcoming Events
  w: 4
  h: 3
  widget:
    type: calendar
    refresh: 30m
    # username: "${secret:cal_user}" # optional Basic auth
    # password: "${secret:cal_pass}"
    options:
      label: Agenda
      days: 14               # 1..60
      max_items: 5
      feeds:
        - id: work
          name: Work
          url: "${secret:ics_work_url}"
          color: "#2CC5C0"
        - id: holidays
          name: Holidays
          url: https://example.com/holidays.ics
          color: "#F5C451"

- id: quick-notes
  name: Scratchpad
  w: 4
  h: 3
  widget:
    type: notes

- id: world-clock
  name: World Clock
  w: 4
  h: 2
  widget:
    type: clock
    options:
      format: "24h"          # 24h | 12h
      show_seconds: false
      zones:
        - label: Prague
          tz: Europe/Prague
        - label: UTC
          tz: UTC
        - label: New York
          tz: America/New_York
      countdown:
        label: Release
        target: "2026-12-31T23:59:59Z"

- id: spot-cz
  name: Electricity Spot (CZ)
  w: 4
  h: 2
  widget:
    type: energy-spot
    refresh: 30m
    options:
      source: api            # api | ha
      zone: CZ               # e.g. CZ, DE-LU, AT, PL, SK, FR, NL, GB
      unit: kwh              # kwh | mwh
      currency: CZK
      fx_rate: 25.2
      window_hours: 2        # 1..6

# Optional Home Assistant sensor mode for energy-spot:
# - id: spot-ha
#   name: Spot Price (HA)
#   w: 4
#   h: 2
#   widget:
#     type: energy-spot
#     refresh: 5m
#     # url: http://homeassistant.local:8123 # optional override
#     # token: "${secret:ha_token}"
#     options:
#       source: ha
#       entity_id: sensor.nordpool_kwh_cz_eur_3_10_021
#       unit: kwh
#       currency: EUR
#       fx_rate: 1
#       window_hours: 2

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
- **Optional:** `cadence` (`daily` default, `hourly`, or duration like `4h`), `url` (for `lemmy`/`rss`/`json`), `subreddits` (list for `meme-api`), `options.instance` (default `https://lemmy.world`) and `options.community` (default `memes`) for `lemmy`, `allow_nsfw` (default `false`).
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
