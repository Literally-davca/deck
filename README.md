# Deck

A fast, low-RAM homelab dashboard built as a single static Go binary (`CGO_ENABLED=0`) with an embedded Svelte 5 UI — combining Glance-class memory efficiency (~12–15 MiB RSS) with lossless two-way **YAML ↔ Drag & Drop** editing, multi-board RBAC, OIDC/Passkeys, and server-side secret isolation.

## Highlights

- **Single static binary (~18–19 MiB, ~12–13 MiB idle RSS):** Zero Node.js, Redis, or Nginx sidecars in production (`linux/amd64`, `linux/arm64`).
- **Lossless two-way YAML ↔ WYSIWYG Visual Editor:** Rearrange tiles, pin items to `(x, y)` cells, configure board columns/max-width/row-height, or edit YAML directly in a fullscreen CodeMirror 6 editor with syntax highlighting, live lint diagnostics, `Ctrl+S` save, and `fsnotify` + SSE hot-reload. `yaml.Node` AST mutations preserve comments, unknown keys, and `${ENV_VAR}` / `${secret:...}` references.
- **Zero-DB by default (opt-in pure-Go SQLite):** Solo, forward-auth, and OIDC JIT deployments run with zero database files; pure-Go SQLite (`deck.db`, `0600` including `-wal`/`-shm` sidecars) activates only when using local multi-user accounts, WebAuthn Passkeys, SQLite audit logs, or personal bookmarks.
- **Auth, SSO & Per-Board RBAC:**
  - Auth modes: `none`, `edit-only`, and `required`.
  - **OIDC PKCE SSO** with Authentik, Authelia, Pocket ID, and Keycloak presets, HMAC-signed single-use state cookies, custom CA bundle support, and zero-DB `groups` claim JIT mapping (`allowed_groups`, `admin_groups`, `editor_groups`).
  - **WebAuthn Passkeys** (register/sign-in/delete UI, monotonic `signCount` clone detection, policy toggle).
  - **Forward Auth** (explicit header & admin-group allowlists) and **break-glass recovery** (`/login?local=1` + `DECK_RESET_AUTH=true`).
  - **Multiple Boards & Kiosk Mode:** `/b/<slug>` routing, per-board `view`/`edit` ACLs, server-side per-board IDOR isolation, and scoped SHA-256 Kiosk tokens (`/b/<slug>?token=...`).
- **Interactive Action Tiles & Command Palette (`Ctrl+K`):**
  - One-click **Home Assistant** entity toggles/scenes/scripts, **Wake-on-LAN** magic packets with live unprivileged TCP/HTTP online probes, **HTTP Webhooks** with confirmation prompts and `allow_viewers` RBAC, and sandboxed **Iframe / Addon** panels.
  - Compact HA/Mushroom button tile style with custom color tinting and uploaded SVG/PNG/WebP/ICO icons, Dashboard Icons, MDI (`mdi:*`), or Emoji.
  - Global **`Ctrl+K` Command Palette** to launch services, switch boards, run confirm-protected actions, or jump to Edit Mode / Settings.
- **30+ Native Server-Proxied Widgets + HTTP JSON Pro:**
  - **System & Virtualization:** Host System Stats (`server-stats`), Docker Containers (`docker-containers`), **Beszel Hub** (fleet overview & single-host detail), **Proxmox VE**, **Prometheus**, **Uptime Kuma**, **Ping** (HEAD with GET fallback), **Speedtest Tracker**, **Tailscale**, **Moorage**.
  - **Productivity:** **Immich**, **Paperless-ngx**, **Nextcloud**, **Gitea / Forgejo**.
  - **Network & Reverse Proxy:** **Pi-hole**, **AdGuard Home**, **Traefik**, **Nginx Proxy Manager**, **UniFi Network**, **OPNsense**, **WireGuard (`wg-easy`)**.
  - **Media, \*arr & Downloads:** **Sonarr**, **Radarr**, **Prowlarr**, **Bazarr**, **Overseerr / Jellyseerr**, **Jellyfin**, **Plex**, **Tautulli**, **qBittorrent**, **SABnzbd**.
  - **Feeds, Utilities & Custom:** **Tabbed Widget Stacks** (`tabs`), **Custom HTTP JSON Pro** (`GET`/`POST`, JSON body, secret-backed headers, visual GJSON field mapper + formatters, curated recipes for Gatus/Scrutiny/Healthchecks/Gluetun), RSS/Atom, GitHub repositories (commits and releases), Weather, Calendar, Web Search, and opt-in **Meme a Day/Hour** (XKCD, Meme-API, Lemmy, RSS/JSON, or `<dataDir>/memes/`).
- **Read-Only Discovery (Docker, Podman, Kubernetes & Moorage):**
  - **Docker / Podman:** Discovers `deck.*`, `homepage.*`, `glance.*`, and Traefik labels via a 15 s singleflight + SWR cache (bounded 1.5 s cold-miss wait so slow daemons never stall board loads); per-tile container status badges show accurate CPU% and RAM (excluding page cache). For strict read-only API enforcement, connect Deck through a read-only Docker socket proxy rather than mounting `/var/run/docker.sock` directly.
  - **Kubernetes:** Lightweight read-only REST discovery (in-cluster ServiceAccount, `kubeconfig`, or API token) for `Ingress`, Traefik `IngressRoute`, and Gateway API `HTTPRoute` via `deck.*` and `gethomepage.dev/*` annotations, fetched in parallel with the same 15 s SWR cache and 1.5 s cold-miss wait cap.
  - **Moorage:** Connect over HTTP with a scoped widget token (`discovery.moorage.url` + `token`) or zero-config over Moorage's dedicated read-only Unix socket (`MOORAGE_WIDGET_SOCKET`, never the admin CLI `moorage.sock`).
- **Importers, Audit Trail & Encrypted Backups:** Dry-run Web UI importers for **Homepage**, **Homarr** (v0 JSON / v1–v2 SQLite), **Glance**, **Dashy**, **Heimdall**, and browser **Bookmarks HTML**; JSONL/SQLite audit logs; AES-256 encrypted `.tar.gz` config + `secrets.yaml` backup & validated restore.

## Quick Start (Docker Compose — amd64 & Raspberry Pi arm64)

```yaml
services:
  deck:
    image: ghcr.io/literally-davca/deck:latest
    container_name: deck
    restart: unless-stopped
    ports:
      - "8090:8090"
    volumes:
      - ./data:/data
      # Optional: connect via a read-only Docker socket proxy (recommended) instead of mounting docker.sock directly
      # (Note: ":ro" on /var/run/docker.sock does NOT prevent write calls over the Unix socket):
      # - /var/run/docker.sock:/var/run/docker.sock
      # Optional: mount ONLY Moorage's dedicated read-only widget socket (MOORAGE_WIDGET_SOCKET):
      # - /run/moorage/widget.sock:/run/moorage/widget.sock:ro
    # environment:
    #   - MOORAGE_WIDGET_SOCKET=/run/moorage/widget.sock
    security_opt:
      - no-new-privileges:true
```

Open `http://<host>:8090` to run first-time onboarding. When listening on a non-loopback address (`:8090`), check container logs (`docker logs deck`) for the one-time setup bootstrap token.

## Benchmarks (Binary Size & Memory Usage)

Measured directly on `CGO_ENABLED=0` static binaries compiled with `-trimpath -ldflags="-s -w"` (including the embedded Svelte 5 UI, self-hosted fonts, pure-Go SQLite, OIDC, WebAuthn, K8s/Docker discovery, and all built-in widgets):

| Metric | Measured Value | Measurement Notes |
|---|---|---|
| Static binary (`linux/amd64`) | **18.79 MiB** | `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" ./cmd/deck` |
| Static binary (`linux/arm64`) | **17.63 MiB** | `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" ./cmd/deck` |
| Idle memory (`VmRSS`, `linux/amd64` WSL2) | **11.9–13.5 MiB** | Initialized Zero-DB board, `/proc/<pid>/status` `VmRSS` after startup |
| Warm memory (`VmRSS`, `linux/amd64` WSL2) | **14.2–15.3 MiB** | After 60 consecutive HTTP 200 `/api/bootstrap`, `/api/boards/main`, and `/api/boards/main/widgets/host` requests |
| Loaded memory (`VmRSS`, `linux/amd64` WSL2) | **18.5–20.3 MiB** | After 1,000 concurrent HTTP 200 `GET /api/boards/main` requests |

Reproduce locally on Linux:

```sh
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o ./deck ./cmd/deck
mkdir -p /tmp/deck-bench
cat > /tmp/deck-bench/deck.yaml <<'EOF'
version: 1
title: Bench
auth:
  mode: none
groups:
  - name: System
    items:
      - id: host
        name: Host Stats
        widget:
          type: server-stats
EOF
DECK_LISTEN=127.0.0.1:18993 DECK_DATA_DIR=/tmp/deck-bench ./deck &
PID=$!
sleep 1 && grep VmRSS /proc/$PID/status
for i in $(seq 1 20); do
  curl -sf http://127.0.0.1:18993/api/bootstrap >/dev/null
  curl -sf http://127.0.0.1:18993/api/boards/main >/dev/null
  curl -sf http://127.0.0.1:18993/api/boards/main/widgets/host >/dev/null
done
grep VmRSS /proc/$PID/status
kill $PID
rm -rf /tmp/deck-bench
```

## Environment Variables

| Variable | Default | Description |
|---|---|---|
| `DECK_LISTEN` | `:8090` | HTTP listen address |
| `DECK_DATA_DIR` | `./data` (`/data` in container) | Directory for `deck.yaml`, `secrets.yaml`, `custom.css`, `icons/`, `memes/` |
| `DECK_RESET_AUTH` | `false` | Set `true` once to clear `auth.password_hash` in `secrets.yaml` and re-open bootstrap password recovery |
| `MOORAGE_WIDGET_SOCKET` | _(empty)_ | Optional path to Moorage's dedicated read-only widget Unix socket (e.g. `/run/moorage/widget.sock`) used when no Moorage URL/socket is configured in `deck.yaml` |

> **Safe CSS recovery:** Append `?nocss=1` to the URL if custom rules in `custom.css` ever obscure the UI.

## Documentation

- [Widgets Guide — Web UI / Widget Studio](docs/widgets-ui.md) — Required fields, secrets, options, and tips for every tile & widget in the visual editor.
- [Board & Widget YAML Reference](docs/widgets-yaml.md) — Complete `deck.yaml` / `boards/*.yaml` schema, `${secret:...}` rules, and copy-paste snippets for every widget.
- [Custom CSS & Theming Reference](docs/custom-css.md) — CSS variables, root state attributes (`data-mode`, `data-preset`), DOM selectors, and ready-to-use styling recipes.
