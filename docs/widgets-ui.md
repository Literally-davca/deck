# Deck Widgets Guide (Web UI / Widget Studio)

This guide explains how to add and configure every tile and widget type inside **Deck's visual Widget Studio** (`Edit` → `+ Add` in the bottom toolbar; to change a tile, click it and choose **Connection, icon and more…**, or press **Fix** on an error card).

> Looking for `deck.yaml` / `boards/*.yaml` syntax instead? See the **[YAML Widget & Board Reference](widgets-yaml.md)**.

## Quick Contents

- [Common Tile Settings & Secrets](#common-tile-settings-and-secrets)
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

The add dialog starts with a search box. When Docker discovery is enabled, **Found on your network** lists running containers Deck recognizes and pre-fills the address (this host + the published port; check it if the service runs elsewhere). **Test connection** tries the values you typed without saving them.

In Edit mode a click on a tile opens its panel (name, link, address, width, height, remove). **Share** in the header (admins, when sign-in is on) sets who can see and change the board and creates the wall display link.

## Common Tile Settings and Secrets

Every tile in Widget Studio shares these core controls:

| Field | Required | Description |
|---|---|---|
| **Name** | Yes | Display title shown on the tile card. |
| **Target Group** | Yes | Which board group (or **Standalone Canvas**) owns the tile. |
| **Link URL (`Href`)** | No | Opens when clicking the tile title (`http://`, `https://`, `mailto:`, or relative `/path`). |
| **Icon & Icon Color** | No | Pick from Dashboard Icons, Material Design Icons (`mdi:*`), Emoji (`emoji:*`), or upload SVG, PNG, JPG, GIF, WebP, AVIF, BMP or ICO (max 512 KB each). Compressed uploads work too: `.svgz`, `.gz`, or a `.zip` with up to 100 icons (max 5 MB). |
| **Tile Style & Accent** | No | `card` (default) or compact `button` (Home Assistant / Mushroom style) with optional custom accent color. |
| **Size (`W × H`) & Bounds** | No | Grid width (`1–24` cols) and row span (`1–12`). Leave `min`/`max` at `0` for template defaults. |
| **Auto height** | No | The tile is as tall as its content (useful for memes). Pick **Auto** here, **Fit content** in the tile panel, **Auto height** on a group, or **⋯ → Auto height for all tiles**. |
| **Docker Container Badge** | No | Container name (e.g. `jellyfin`) to display a live running/CPU badge when Docker discovery is enabled. |
| **Refresh Interval** | No | Override cache TTL (e.g. `15s`, `1m`, `5m`). Leave empty for each widget's built-in default. |
| **Rows shown (`max_items`)** | No | Cap list rows shown on a tile (`0–30`). `0` hides list rows while keeping the summary/header; leave empty for the widget's built-in default. Editable in both the floating **Edit Inspector** and **Widget Studio** (per child tab for `tabs` stacks). |
| **Visible metrics (`show`)** | No | Pick which metrics or tile sections are shown (available in both the **Edit Inspector** and **Widget Studio**; resets cleanly to defaults when unchanged, and prevents unchecking the last remaining metric). |
| **Hide on Mobile** | No | Hides the tile on narrow screens (`< 640px`). |

### How Secrets Work in Widget Studio

Deck never stores plaintext API keys, tokens, or passwords in `deck.yaml`. In Widget Studio (admin role):

1. **Paste the key or password** into the single credential field. Deck saves it in `secrets.yaml` (`0600`) and writes `${secret:name}` to the widget (the name can be changed under **Advanced**).
2. **Use a saved secret:** open that section and pick a name (values are never sent back to the browser).
3. **When editing:** an empty field keeps the stored credential; tick **Remove the stored credential** to drop it. **Test connection** only uses what is typed, so paste the credential again to test it.

> Non-admin editors can move, resize, and edit non-secret tiles, but cannot read, attach, or redirect widgets that use server-side secrets.

---

## Service Link

Plain bookmark/service tile without a backend widget proxy.

- **Required:** `Name` (and usually `Link URL`).
- **Optional:** `Description`, `Icon` + `Icon Color`, `Docker Container` badge (shows live `Up`/CPU% if Docker discovery is enabled), `Ping URL` (background reachability dot), `Hide on Mobile`.
- **Tip:** Switch **Tile Style** to `button` for compact quick-launch rows.

---

## Custom HTTP JSON Pro

Build a custom metric card from any JSON HTTP API without writing code.

- **Required:**
  - **Widget URL:** Full HTTP(S) endpoint returning JSON.
  - **Fields (`GJSON Path`):** One or more rows with `Label`, `GJSON Path`, optional `Unit`, and optional `Format` (`raw`, `number`, `percent`, `bytes`).
- **Optional:**
  - **Curated Recipes:** One-click presets pre-fill the URL placeholder, HTTP method, headers, and GJSON field paths:
    - **Infrastructure & Health:** **Gatus**, **Scrutiny**, **Healthchecks.io**, **Gluetun**, **Generic Health**, and **WUD (What's Up Docker)** (`GET /api/containers` → Containers `#`, Updates `#(updateAvailable==true)#|#`).
    - **Reading, Recipes & Bookmarks:** **FreshRSS** (`GET /api/greader.php/reader/api/0/unread-count?output=json` with `Authorization: GoogleLogin auth=${secret:freshrss_token}` → Unread `max`), **Mealie** (`GET /api/households/statistics` with `Authorization: Bearer ${secret:mealie_token}` → Recipes `totalRecipes`, Users `totalUsers`), and **Karakeep / Hoarder** (`GET /api/v1/users/me/stats` with `Authorization: Bearer ${secret:karakeep_token}` → Bookmarks `numBookmarks`, Lists `numLists`, Highlights `numHighlights`).
    - **Audio & Media:** **Navidrome** (`GET /rest/getScanStatus?f=json&v=1.16.1&c=deck` → Songs `subsonic-response.scanStatus.count`, Folders `subsonic-response.scanStatus.folderCount`) and **Audiobookshelf** (`GET /api/libraries` with `Authorization: Bearer ${secret:audiobookshelf_token}` → Libraries `libraries.#`).
  - **HTTP Method:** `GET` (default) or `POST` (with optional JSON **Request Body**).
  - **Custom Headers:** Key/value pairs; sensitive headers (`Authorization`, `X-Api-Key`, `*Token*`, `*Secret*`, `*Key*`) must reference `${secret:key}` or `${ENV_VAR}`.
  - **Refresh:** Default `30s`.
- **GJSON Path Tips:**
  - Dot notation: `data.version`, `0.name`, `checks.#` (array length).
  - Native GJSON pipes (`|`) work directly, e.g. `checks.#(status=="up")#|#` counts matching entries.
  - Fallback alternatives use double pipe (`||`), e.g. `dns_queries_today||queries.total`.

---

## Tabbed Widget Stack

Combines 2–3 widgets into a single compact card with tab buttons (for example: `Host` | `Containers` | `Moorage`).

- **Required:** At least one tab with a **Label** and nested **Widget** configuration.
- **Optional:** Mix metric widgets and action widgets (each tab can independently run actions and refreshes).
- **Tip:** Recommended minimum size is `4×2` so tab headers and content have breathing room.

---

## Home Assistant

Live Home Assistant entity cards powered by either the global **Settings → Home Assistant** integration (URL + Long-Lived Access Token stored in `secrets.yaml`) or a per-widget `URL` + `Token`.

### Home Assistant Entity (`home-assistant`)

Single entity state badge and optional 1-click toggle/trigger button.

- **Required:**
  - **Entity ID:** e.g. `light.living_room`, `switch.office_desk`, `sensor.room_temperature`, `scene.movie_night`, `script.goodnight`. Use the built-in autocomplete picker once HA is connected.
- **Optional:**
  - **Tap Action:** `toggle` (default for lights/switches/fans/locks), `turn_on`, `turn_off`, `activate` (scenes/scripts), or `none` (read-only sensor).
  - **Secondary Attribute:** Extra HA attribute name (e.g. `brightness`, `current_temperature`, `battery_level`).
  - **Confirm before running** & **Confirm Text:** Prompts the user before firing the HA service call.
  - **Allow Viewers:** Lets signed-in `viewer` users invoke the button (default: editors/admins only).
  - **Tile Style:** `button` gives a compact HA/Mushroom tile that lights up when the entity is active.
  - **Refresh:** Default `10s`.

### Home Assistant Room Card (`ha-room`)

Compact multi-entity room card combining a top read-only sensor strip with bottom interactive toggle pills (`1–6` entities per tile).

- **Required:**
  - **Entities (`1–6`):** Each entry specifies `Entity ID`, optional display `Label`, `Kind` (`auto`, `sensor`, or `toggle` — automatically defaults to `toggle` for `light`, `switch`, `fan`, `input_boolean`, `cover`, `script`, and `scene`), and optional `Icon`.
- **Optional:**
  - **Confirm before running** & **Confirm Text:** Prompts before toggling any pill on the card.
  - **Allow Viewers:** Lets signed-in `viewer` users toggle switches/lights (blocked in Kiosk mode and Edit Mode; the backend verifies every toggled `entity_id` against the persisted tile's allowlisted `toggle` entities).
  - **Refresh:** Default `15s`. Unavailable individual entities show `unavailable` / `-` inline without failing the whole room card.

---

## Action Buttons

Interactive 1-click tiles for **Wake-on-LAN** and **HTTP Webhooks**.

### Wake-on-LAN (`mode: wol`)

Sends a UDP magic packet from the Deck server and optionally probes whether the host is awake.

- **Required:**
  - **MAC Address:** e.g. `AA:BB:CC:DD:EE:FF`.
- **Optional:**
  - **Button Label:** Default `Wake PC`.
  - **Broadcast IP & UDP Port:** Defaults `255.255.255.255` and `9`.
  - **Online Status Host & Port:** Optional TCP host + port (e.g. `192.168.1.50` + `22`) or HTTP(S) URL for unprivileged live Online/Offline status + latency probe (refreshes every `15s` and re-probes right after sending a packet).
  - **Confirm before running** & **Allow Viewers.**

### HTTP Webhook (`mode: webhook`)

Fires an authenticated HTTP request (e.g. n8n, Home Assistant webhook, CI deploy hook).

- **Required:**
  - **Webhook URL:** Target HTTP(S) URL.
- **Optional:**
  - **Button Label:** Default `Trigger`.
  - **Method:** `POST` (default), `GET`, `PUT`, `PATCH`, or `DELETE`.
  - **Request Body:** Optional JSON or text payload.
  - **Secret / Token:** Sent as Bearer token (or custom headers in YAML).
  - **Confirm before running:** Defaults **ON** for new webhooks; live preview never executes the webhook (`Not executed`).
  - **Allow Viewers:** Default off (editors/admins only).

---

## Host Docker and Moorage

Local infrastructure overview widgets.

| Widget | Required | Optional | Default Refresh | Metrics Shown |
|---|---|---|---|---|
| **Host Server Stats** (`server-stats`) | None | `Refresh` | `15s` | Host CPU %, RAM %, Disk % |
| **Docker Containers** (`docker-containers`) | `discovery.docker` in `deck.yaml` | `Refresh` | `30s` | Container list with state badges (`running`/`exited`) |
| **Moorage Summary** (`moorage`) | One of: widget `Socket`, widget `URL` + `Token`, global `discovery.moorage`, or env `MOORAGE_WIDGET_SOCKET` | `Refresh`, `Rows shown` (`max_items`), `Visible metrics` (`summary`, `problems`, `updates`, `hosts`, `cpu`, `ram`, `disk`) | `30s` | Hosts online/total, Stacks running/partial/total, Updates, Checks (with failing check names), **Problem stacks** (`partial`/`degraded`/`error` — also raised in **Needs attention**), **Updates available** stack names, and per-host CPU/RAM/Disk (setting `Rows shown` to `0` hides stack and host rows while keeping summary counters) |

> **Moorage Socket Security Note:** Always connect to Moorage's dedicated read-only widget socket (`MOORAGE_WIDGET_SOCKET`, e.g. `/run/moorage/widget.sock`) or HTTP with a scoped widget token — never mount Moorage's admin CLI socket (`moorage.sock`).

---

## Monitoring and Virtualization

| Widget | Required | Auth / Secret | Optional Fields | Default Refresh | Metrics Shown |
|---|---|---|---|---|---|
| **Beszel Hub** (`beszel`) | `URL`, Credentials | PocketBase `Username` (email) + `Password` (or `Token`) | `System` (blank = fleet overview; host name/ID = single-host detail), **Sparklines** (`sparklines`: on by default for single-system, opt-in for overview), **History window** (`1h` \| `6h` \| `24h`), `Visible metrics` (`status`, `cpu`, `ram`, `disk`, `temp`) | `15s` | Fleet list or single-host Status, CPU %, RAM %, Disk %, Temp °C, plus inline SVG CPU/RAM history sparklines from Beszel `system_stats` |
| **Proxmox VE** (`proxmox`) | `URL`, `Token` | API token (`user@realm!tokenid=secret`; `PVEAPITOKEN=` prefix added automatically) | `Allow self-signed TLS` (`insecure_tls`) | `20s` | Nodes online, VMs running, LXCs running, cluster CPU/RAM |
| **Prometheus Query** (`prometheus`) | `URL`, `PromQL Query` | Optional Bearer `Token` | `Query` (default `up`) | `30s` | Query status + first result value |
| **Uptime Kuma** (`uptimekuma`) | `URL` (base URL with public status page `default`) | None | `Refresh` | `30s` | Active monitor count |
| **HTTP Ping Check** (`ping`) | `URL` (falls back to tile `Href`) | None | `Refresh` | `30s` | Up/Down status dot + HTTP status + latency ms (`HEAD` with automatic `GET` fallback) |
| **TLS Certificate Expiry** (`certificate-expiry`) | `Targets` (1–12 `https://` URLs or `host[:port]`, or fallback `URL`) | None | `Warn days` (default `30`), `Crit days` (default `7`), `Allow self-signed TLS` (`insecure_tls`), `Rows shown` (`max_items`, default `6`) | `6h` | Days until expiry per host, sorted errors/expired/soonest first (`unverified` badge when `insecure_tls` is enabled; alerts in **Needs attention** below `warn_days`/`crit_days`) |
| **Status Matrix** (`status-matrix`) | `Targets` (1–12 `http://`, `https://`, or `tcp://host:port` endpoints) | None | `Accept HTTP 4xx as up` (`accept_4xx`), `Allow self-signed TLS` (`insecure_tls`), `Rows shown` (`max_items`, default `12`) | `30s` | Compact green/red status dot grid with per-target HTTP/TCP latency (ms) and down-target alerts in **Needs attention** |

---

## UPS and Power NUT

| Widget | Required | Auth / Secret | Optional Fields | Default Refresh | Metrics Shown |
|---|---|---|---|---|---|
| **UPS / NUT** (`ups-nut`) | `Target` (`host[:port]`, `nut://host[:port]`, or `tcp://host[:port]`, default port `3493`; Studio does not auto-prepend `http://`) | None | `UPS Name` (leave blank to auto-discover via `LIST UPS`), `Warn battery %` (default `20`) | `15s` | UPS status (`OL` Online / `OB` On Battery / `LB` Low Battery), battery %, load %, runtime remaining, and optional input/output voltages (raises **Needs attention** on `OB`, `LB`/`FSD`/`RB`, or low battery) |

---

## Storage Backups and Sync

| Widget | Required | Auth / Secret | Optional Fields | Default Refresh | Metrics Shown |
|---|---|---|---|---|---|
| **TrueNAS** (`truenas`) | `URL`, `API Key` | Bearer API Key (`Settings → API Keys`) | `Allow self-signed TLS` (`insecure_tls`), `Rows shown` (`max_items`, default `5`) | `60s` | ZFS pool health (`ONLINE` / `DEGRADED`) and capacity usage %, plus non-dismissed active system alerts |
| **Proxmox Backup Server** (`proxmox-backup-server` / `pbs`) | `URL`, `Token` | API Token (`user@realm!tokenid:secret`; `PBSAPIToken=` prefix added automatically) | `Allow self-signed TLS` (`insecure_tls`), `Rows shown` (`max_items`, default `4`) | `60s` | Datastore count, used capacity %, deduplication ratio, and 24h failed tasks (omits tasks cleanly if token lacks `/tasks` permission) |
| **Syncthing** (`syncthing`) | `URL`, `API Key` | `X-API-Key` (`Actions → Settings → General → API Key`) | `Allow self-signed TLS` (`insecure_tls`), `Rows shown` (`max_items`, default `5`) | `30s` | Connected/total active devices, synced/total unpaused folders (up to 12), needed items, and per-folder sync states (`error`, `out-of-sync`, `syncing`, `up-to-date`) |

---

## Security and Identity

| Widget | Required | Auth / Secret | Optional Fields | Default Refresh | Metrics Shown |
|---|---|---|---|---|---|
| **CrowdSec** (`crowdsec`) | `URL`, `API Key` | LAPI key via `X-Api-Key` | `Include CAPI blocklist` (`include_capi`, default off), `Warn threshold` (default `0` = disabled), `Allow self-signed TLS` (`insecure_tls`), `Rows shown` (`max_items`, default `4`) | `60s` | Active local bans count, 24h alerts (omitted cleanly for bouncer-only keys), top scenario, and recent alert/decision list |
| **Authentik** (`authentik`) | `URL`, `Token` | Bearer API Token (`Directory → Tokens and App passwords`) | `Warn failed logins 24h` (default `0` = disabled), `Allow self-signed TLS` (`insecure_tls`) | `60s` | Aggregate active users count, 24h failed login count, and outpost health (`name` + healthy/unhealthy only — zero PII) |

---

## DNS and VPN

| Widget | Required | Auth / Secret | Optional Fields | Default Refresh | Metrics Shown |
|---|---|---|---|---|---|
| **Pi-hole DNS** (`pihole`) | `URL` | Optional `API Key` (v5 query auth / v6 stats) | `Refresh` | `30s` | Queries, Blocked, Blocked % |
| **AdGuard Home** (`adguard`) | `URL`, Credentials | `Username` + `Password` (HTTP Basic Auth) | `Refresh` | `30s` | Queries, Blocked, Avg Latency |
| **Tailscale Network** (`tailscale`) | `Token` | Tailscale API key (Bearer) | `Tailnet` (default `-`), `URL` (override for Headscale/proxy) | `60s` | Online/Total devices + device list |
| **WireGuard (`wg-easy`)** (`wg-easy`) | `URL` | Optional admin `Password` (session login) | `Allow self-signed TLS` (`insecure_tls`) | `30s` | Active peers (handshake < 3 min), total RX, total TX |
| **Speedtest Tracker** (`speedtest-tracker`) | `URL` | Optional Bearer `Token` | `Refresh` | `2m` | Latest Download Mbps, Upload Mbps, Ping ms |

---

## Reverse Proxies and Firewalls

| Widget | Required | Auth / Secret | Optional Fields | Default Refresh | Metrics Shown |
|---|---|---|---|---|---|
| **Traefik Proxy** (`traefik`) | `URL` (dashboard API enabled) | Optional `Username` + `Password` (Basic) or `Token` (Bearer) | `Refresh` | `30s` | HTTP Routers, Services, Middlewares, Errors (if > 0) |
| **Nginx Proxy Manager** (`npm`) | `URL`, Credentials | `Username` (email) + `Password` (JWT login) OR Bearer `Token` | `Refresh` | `30s` | Enabled/Total Proxy Hosts, SSL Certificates |
| **UniFi Network** (`unifi`) | `URL`, Credentials | `API Key` (`X-API-KEY`) OR `Username` + `Password` (UniFi OS & classic controller) | `Site` (default `default`), `Allow self-signed TLS` (`insecure_tls`) | `30s` | WAN health, active Clients, adopted Devices |
| **OPNsense Firewall** (`opnsense`) | `URL`, Credentials | `Username` (API key) + `Password` (API secret) — or `key:secret` in `API Key` | `Allow self-signed TLS` (`insecure_tls`) | `30s` | Gateways online/total, RTT, Packet Loss |

---

## Media Servers and Requests

| Widget | Required | Auth / Secret | Default Refresh | Metrics Shown |
|---|---|---|---|---|
| **Jellyfin** (`jellyfin`) | `URL`, `API Key` | `X-Emby-Token` header | `20s` | Server name, Version |
| **Plex Media Server** (`plex`) | `URL`, `Token` | `X-Plex-Token` header | `20s` | Active Streams |
| **Tautulli** (`tautulli`) | `URL`, `API Key` | `apikey` query param | `20s` | Active Streams, Transcodes, Bandwidth (Mbps) |
| **Overseerr / Jellyseerr** (`overseerr`) | `URL`, `API Key` | `X-Api-Key` header | `60s` | Pending, Approved, Available requests |

---

## Arr Stack

All four *arr widgets authenticate via `X-Api-Key` (found in each app under **Settings → General → API Key**).

| Widget | Required | Auth / Secret | Default Refresh | Metrics Shown |
|---|---|---|---|---|
| **Sonarr** (`sonarr`) | `URL`, `API Key` | `X-Api-Key` | `60s` | Queue count, Warnings, Errors |
| **Radarr** (`radarr`) | `URL`, `API Key` | `X-Api-Key` | `60s` | Queue count, Warnings, Errors |
| **Prowlarr** (`prowlarr`) | `URL`, `API Key` | `X-Api-Key` | `60s` | Enabled/Total Indexers, Total Queries, Total Grabs |
| **Bazarr** (`bazarr`) | `URL`, `API Key` | `X-API-KEY` | `60s` | Wanted Series subtitles, Wanted Movie subtitles, Total Wanted |

---

## Download Clients

| Widget | Required | Auth / Secret | Optional Fields | Default Refresh | Metrics Shown |
|---|---|---|---|---|---|
| **qBittorrent** (`qbittorrent`) | `URL` | Optional `Username` + `Password` (WebUI cookie auth) | `Allow self-signed TLS` (`insecure_tls`) | `15s` | Download speed, Upload speed, Active torrents |
| **SABnzbd** (`sabnzbd`) | `URL`, `API Key` | `apikey` query param (General → API Key) | `Refresh` | `15s` | Download speed, Remaining size, Queue slots |

---

## Productivity and Self-Hosted Apps

| Widget | Required | Auth / Secret | Default Refresh | Metrics Shown |
|---|---|---|---|---|
| **Immich** (`immich`) | `URL`, `API Key` | `x-api-key` header (Account Settings → API Keys) | `60s` | Photos, Videos, Storage used |
| **Paperless-ngx** (`paperless`) | `URL`, `Token` | `Authorization: Token <key>` (Profile → Auth Token) | `60s` | Total Documents, Inbox count, Tags (if > 0) |
| **Nextcloud** (`nextcloud`) | `URL`, Credentials | `Username` + App `Password` (Basic Auth) OR `NC-Token` in `Token` (requires Serverinfo app) | `60s` | Version, Free storage, Active 24h / Total users, App updates |
| **Gitea / Forgejo** (`gitea`) | `URL`, `Token` | `Authorization: token <pat>` (Settings → Applications → Access Token) | `60s` | Repositories, Unread notifications, Open issues |

---

## Feeds Weather and Utilities

| Widget | Required | Optional Fields | Default Refresh | Notes |
|---|---|---|---|---|
| **RSS / Atom Reader** (`rss`) | `URL` (RSS/Atom feed) | `Rows shown` (`max_items`, `8–20`), `Refresh` | `30m` | Displays headlines (default `8`); uses `ETag`/`If-Modified-Since` caching and strips unsafe links. |
| **GitHub Repos** (`releases`) | `Repositories` (one per line, up to 12), `Commits shown` (1–30) | Optional GitHub `Token` (raises rate limit from 60 to 5,000 req/h; needed for private repos) | `1h` | Newest commits across the repositories, with links to each change and repository, the latest release, and icons for a container, Helm chart or language (judged from the files in the repository root). |
| **Weather Forecast** (`weather`) | `Location`, `Latitude`, `Longitude` | Defaults to Prague (`50.0755`, `14.4378`) | `30m` | Powered by Open-Meteo (no API key needed). |
| **Calendar / ICS Agenda** (`calendar`) | None (date card) or 1–4 ICS feed URLs | `Label` (default `Today`/`Calendar`), `Feeds` (up to 4 `{ id, name, url, color }` feeds), `Days ahead` (`1–60`, default `14`), `Rows shown` (`max_items`, default `5`), optional Basic `Username` + `Password` or Bearer `Token` | Static (no feeds) or `30m` (feeds) | Shows a lightweight date card when no feeds are configured, or merges upcoming ICS events (including `RRULE`/`EXDATE` recurrences) color-coded by feed. Private ICS URLs are stored in `secrets.yaml`, redacted from non-admins, and flagged with a warning on public boards. |
| **Quick Notes** (`notes`) | None | None | Interactive (no polling) | Per-user private Markdown scratchpad & interactive `- [ ]` / `- [x]` checklists saved per signed-in user in Deck's SQLite DB (`16 KiB` limit, debounced autosave). Read-only prompt when signed out; disabled in Kiosk mode. |
| **World Clock & Countdown** (`clock`) | None | `Timezones` (up to 6 `{ label, tz }` IANA zones), `Format` (`24h` \| `12h`), `Show seconds`, `Countdown` (`{ label, target }` ISO date/time) | Static (browser tick) | Zero-network local & world clocks plus optional target-date countdown (`Xd Yh` / `Xh Ym` / `Xd ago`). |
| **Electricity Spot Price** (`energy-spot`) | `Source` (`api` or `ha`), `Zone` (for `api`, e.g. `CZ`, `DE-LU`, `AT`, `PL`, `SK`) or `Entity ID` (for `ha`) | `Unit` (`kwh` \| `mwh`), `Currency` (default `EUR`), `FX rate` (default `1`), `Cheapest window hours` (`1–6`, default `2`) | `30m` (`api`) / `5m` (`ha`) | Current electricity spot price, today's min/max, cheapest upcoming consecutive window, and 24h SVG sparkline from `energy-charts.info` or a Home Assistant price sensor. |
| **Quick Web Search** (`search`) | None | `Search Engine URL` (default `https://duckduckgo.com/?q=`), `Placeholder` | Static | Opens query directly in a new tab. |

---

## Meme a Day or Hour

Strictly opt-in fun card that proxies and caches images server-side (max 5 MiB; JPEG/PNG/WebP/GIF) with a click-to-expand Lightbox and 10-second `Next meme` cooldown.

- **Preset / Source (`source`):**
  - `xkcd` — XKCD comics (no extra URL needed).
  - `meme-api` — Reddit via meme-api.com (configure comma-separated **Subreddits**, e.g. `ProgrammerHumor,homelab`).
  - `lemmy` — Lemmy community posts (set community JSON URL).
  - `rss` — Any image-bearing RSS/Atom feed (e.g. CommitStrip).
  - `json` — Custom JSON endpoint returning an image URL.
  - `local` — Cycles through local image files placed in `<dataDir>/memes/` (100% offline).
- **Optional:**
  - **Cadence:** `daily` (default), `hourly`, or custom duration (e.g. `4h`).
  - **Allow NSFW:** Off by default (NSFW posts are filtered out unless explicitly enabled).

---

## Iframe and Addon Panel

Embeds an external web panel inside a sandboxed `<iframe>` (`allow-scripts allow-same-origin allow-forms allow-popups`, `referrerpolicy="no-referrer"`) with `Expand` lightbox and `Open ↗` controls.

- **Required:** `Widget URL` (`http://` or `https://`).
- **Optional:** `Panel Height` (`120`–`900` px, default `260`).
- **Note:** Target services that send `X-Frame-Options: DENY` or restrictive `frame-ancestors` CSP headers will block embedding in browsers (use `Open ↗` or adjust your reverse proxy headers for trusted internal apps).
