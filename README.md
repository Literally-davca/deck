# Deck

A fast, low-RAM homelab dashboard built as a single static Go binary (`CGO_ENABLED=0`) with an embedded Svelte 5 UI — combining Glance-class memory efficiency with lossless two-way **YAML ↔ Drag & Drop** editing.

## Highlights

- **Single `scratch` container (~18 MB static binary):** Zero Node.js, Redis, or Nginx sidecars in production (`linux/amd64`, `linux/arm64`, `linux/arm/v7`).
- **Lossless two-way YAML ↔ Visual Editor:** Edit `deck.yaml` visually with drag-and-drop or directly on disk; `yaml.Node` AST mutations preserve comments and `${ENV_VAR}` / `${secret:...}` placeholders, with `fsnotify` + SSE hot-reload.
- **Zero-DB by default (opt-in SQLite):** Solo, forward-auth, and OIDC JIT deployments run with zero database files; pure-Go SQLite (`deck.db`) activates only when enabling local multi-user accounts, Passkeys, or personal pinned links.
- **Declarative widgets & strict secret isolation:** Server-side proxy strips API keys from browser payloads, enforces endpoint allowlists, and caches responses with `singleflight` + stale-while-revalidate.
- **Read-only Docker/Podman & Moorage integration:** Discovers `deck.*`, `homepage.*`, `glance.*`, and Traefik labels, plus native Moorage summary widgets over HTTP or read-only Unix socket (`MOORAGE_WIDGET_SOCKET`).
- **Web UI Importers & Encrypted Backups:** Import from Homepage, Homarr (v0 JSON / v1-v2 `db.sqlite`), Glance, Dashy, Heimdall, and browser bookmarks with dry-run previews.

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
      - /var/run/docker.sock:/var/run/docker.sock:ro
    security_opt:
      - no-new-privileges:true
```

Open `http://<host>:8090` to run first-time onboarding. When listening on a non-loopback address (`:8090`), check container logs (`docker logs deck`) for the one-time setup bootstrap token.

## Environment Variables

| Variable | Default | Description |
|---|---|---|
| `DECK_LISTEN` | `:8090` | HTTP listen address |
| `DECK_DATA_DIR` | `./data` (`/data` in container) | Directory for `deck.yaml`, `secrets.yaml`, `custom.css`, `icons/`, `memes/` |
| `DECK_RESET_AUTH` | `false` | Set `true` once to clear `auth.password_hash` in `secrets.yaml` for break-glass recovery |

> **Safe CSS recovery:** Append `?nocss=1` to the URL if custom rules in `custom.css` ever obscure the UI.

## Documentation

- [Custom CSS & Theming Reference](docs/custom-css.md) — CSS variables, root state attributes (`data-mode`, `data-preset`), DOM selectors, and ready-to-use styling recipes.
