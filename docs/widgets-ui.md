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
| **Icon & Icon Color** | No | Pick from Dashboard Icons, Material Design Icons (`mdi:*`), Emoji (`emoji:*`), or upload SVG/PNG/WebP/ICO. |
| **Tile Style & Accent** | No | `card` (default) or compact `button` (Home Assistant / Mushroom style) with optional custom accent color. |
| **Size (`W × H`) & Bounds** | No | Grid width (`1–24` cols) and row span (`1–12`). Leave `min`/`max` at `0` for template defaults. |
| **Auto height** | No | The tile is as tall as its content (useful for memes). Pick **Auto** here, **Fit content** in the tile panel, **Auto height** on a group, or **⋯ → Auto height for all tiles**. |
| **Docker Container Badge** | No | Container name (e.g. `jellyfin`) to display a live running/CPU badge when Docker discovery is enabled. |
| **Refresh Interval** | No | Override cache TTL (e.g. `15s`, `1m`, `5m`). Leave empty for each widget's built-in default. |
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
  - **Curated Recipes:** One-click presets for **Gatus**, **Scrutiny**, **Healthchecks.io**, **Gluetun**, and **Generic Health** (pre-fills URL placeholder, method, headers, and field paths).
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

Live Home Assistant entity state badge and optional 1-click toggle/trigger button.

- **Prerequisites:** Configure Home Assistant once globally in **Settings → Home Assistant** (URL + Long-Lived Access Token stored in `secrets.yaml`), or supply per-widget `URL` + `Token`.
- **Required:**
  - **Entity ID:** e.g. `light.living_room`, `switch.office_desk`, `sensor.room_temperature`, `scene.movie_night`, `script.goodnight`. Use the built-in autocomplete picker once HA is connected.
- **Optional:**
  - **Tap Action:** `toggle` (default for lights/switches/fans/locks), `turn_on`, `turn_off`, `activate` (scenes/scripts), or `none` (read-only sensor).
  - **Secondary Attribute:** Extra HA attribute name (e.g. `brightness`, `current_temperature`, `battery_level`).
  - **Confirm before running** & **Confirm Text:** Prompts the user before firing the HA service call.
  - **Allow Viewers:** Lets signed-in `viewer` users invoke the button (default: editors/admins only).
  - **Tile Style:** `button` gives a compact HA/Mushroom tile that lights up when the entity is active.
  - **Refresh:** Default `10s`.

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
| **Moorage Summary** (`moorage`) | One of: widget `Socket`, widget `URL` + `Token`, global `discovery.moorage`, or env `MOORAGE_WIDGET_SOCKET` | `Refresh` | `30s` | Hosts online/total, Stacks running/partial/total, Updates, Checks (with failing check names), per-host CPU/RAM or `offline` |

> **Moorage Socket Security Note:** Always connect to Moorage's dedicated read-only widget socket (`MOORAGE_WIDGET_SOCKET`, e.g. `/run/moorage/widget.sock`) or HTTP with a scoped widget token — never mount Moorage's admin CLI socket (`moorage.sock`).

---

## Monitoring and Virtualization

| Widget | Required | Auth / Secret | Optional Fields | Default Refresh | Metrics Shown |
|---|---|---|---|---|---|
| **Beszel Hub** (`beszel`) | `URL`, Credentials | PocketBase `Username` (email) + `Password` (or `Token`) | `System` (blank = fleet overview; host name/ID = single-host CPU/RAM/Disk/Temp detail) | `15s` | Fleet list or single-host Status, CPU %, RAM %, Disk %, Temp °C |
| **Proxmox VE** (`proxmox`) | `URL`, `Token` | API token (`user@realm!tokenid=secret`; `PVEAPITOKEN=` prefix added automatically) | `Allow self-signed TLS` (`insecure_tls`) | `20s` | Nodes online, VMs running, LXCs running, cluster CPU/RAM |
| **Prometheus Query** (`prometheus`) | `URL`, `PromQL Query` | Optional Bearer `Token` | `Query` (default `up`) | `30s` | Query status + first result value |
| **Uptime Kuma** (`uptimekuma`) | `URL` (base URL with public status page `default`) | None | `Refresh` | `30s` | Active monitor count |
| **HTTP Ping Check** (`ping`) | `URL` (falls back to tile `Href`) | None | `Refresh` | `30s` | Up/Down status dot + HTTP status + latency ms (`HEAD` with automatic `GET` fallback) |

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
| **RSS / Atom Reader** (`rss`) | `URL` (RSS/Atom feed) | `Refresh` | `30m` | Displays up to 8 headlines; uses `ETag`/`If-Modified-Since` caching and strips unsafe links. |
| **GitHub Releases** (`releases`) | `Repository` (`owner/name`) | Optional GitHub `Token` (raises rate limit from 60 to 5,000 req/h) | `1h` | Shows latest 5 releases from GitHub API. |
| **Weather Forecast** (`weather`) | `Location`, `Latitude`, `Longitude` | Defaults to Prague (`50.0755`, `14.4378`) | `30m` | Powered by Open-Meteo (no API key needed). |
| **Today / Calendar** (`calendar`) | None | `Label` (default `Today`) | Static | Lightweight date card. |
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
