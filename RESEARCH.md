# Deck — Competitive Architecture & RAM Research

> **Status:** Initial competitive analysis for **Deck** (`open-source` / `MIT`) conducted on `2026-12-02` by inspecting cloned upstream source repositories and running `rea` (`rea-agents@6.7.0`) static/binary analysis.
>
> **Scope discipline:** Every section below separates **Observed** facts (backed by inspected repository files or REA Evidence IDs), **Inferred** conclusions, and **Unknowns** (gaps not measurable on this host, such as live Linux container RSS).

---

## 1. Executive Comparison

| Dimension | **Homarr** (`v2.15.0`) | **Homepage** (`v2.8.0`) | **Glance** (main `287788a3`) | **Deck** (Target Design) |
|---|---|---|---|---|
| **Core Runtime** | `node:24.22.3-trixie-slim` + `nginx 1.30.7` + `redis 8.8.4` (`Dockerfile`, `scripts/run.sh`) | `node:24-alpine` running Next.js `16.4.5` standalone (`Dockerfile`, `package.json`) | Single static `CGO_ENABLED=0` Go `1.27.3` binary on `alpine:3.24.3` (`Dockerfile`, `go.mod`) | Single static `CGO_ENABLED=0` Go binary + embedded Svelte 5 SPA (aligned with `Moorage`) |
| **Container Processes** | **3 long-lived daemons** (`nginx`, `redis-server`, `node apps/nextjs/server.js` embedding `@homarr/tasks` + `@homarr/websocket`) + startup DB migration | **1 Node.js process** (`node server.js` via `su-exec`) | **1 Go process** (`glance --config ...`) | **1 Go process** (no Redis, no Nginx sidecar, no Node.js) |
| **Persistence / Config** | SQLite (`better-sqlite3`) or PostgreSQL + Redis; GUI-managed DB tables (`board`, `layout`, `section`, `section_layout`, `item`, `item_layout`) | Flat YAML files (`settings.yaml`, `services.yaml`, `widgets.yaml`, `bookmarks.yaml`, `docker.yaml`, `kubernetes.yaml`, `proxmox.yaml`) | Flat YAML (`glance.yml` + `!include:` / `$include:` + `${ENV}` / `${secret:...}`) | **Two-way lossless YAML ↔ GUI**: AST-preserving YAML on disk as source of truth |
| **Drag & Drop Editor** | Yes — `@dnd-kit/*` + custom transactional grid engine (`packages/boards/src/grid/engine.ts`) with responsive breakpoints | **None** (strictly YAML `weight` + `layout`; only optional MCP writes YAML) | **None** for layout (only `localStorage`-backed task reordering inside `to-do` widget) | **Yes** — lightweight visual drag-and-drop grid editor that writes back cleanly to YAML without stripping comments |
| **Config Reload** | Immediate DB mutation + tRPC/WebSocket sync | Client polls `/api/hash` on mount/focus -> calls `/api/revalidate` + full `window.location.reload()` | `fsnotify` watcher (`500ms` debounce) rebuilds app & restarts `http.Server` | `fsnotify` watcher -> atomic config swap + SSE push to UI (no HTTP server restart, no full page reload) |
| **Widget / Integration Model** | tRPC routers + `packages/integrations` + 2-tier L1 `Map` (`1000` entries) + L2 Redis + `croner` jobs + WS/SSE subscriptions | 168 declarative `widget.js` specs + shared proxies (`genericProxyHandler`, `credentialedProxyHandler`, `jsonrpc`, etc.) + Next.js dynamic UI chunks | 28 Go widgets rendered server-side via `html/template`, lazy on-demand refresh with `workerPoolDo` & per-widget TTL | **Declarative proxy/widget specs** (Homepage pattern) executed in Go with bounded worker pools, stale-while-revalidate cache & SSRF guards |
| **Docker Auto-Discovery** | `dockerode` endpoint manager (`socket`/`tcp`/`tls`) with admin-only inventory, stats, logs & start/stop/restart | `dockerode` (`socket`/HTTP proxy/TLS) reading `homepage.*` & `homepage.instance.*` labels + Kubernetes Ingress/CRD discovery | Raw Docker socket/HTTP `/containers/json` reading `glance.*` labels (list/state only; no `/stats` or lifecycle actions) | Direct Go Docker/Podman socket & proxy client supporting `deck.*` + read-compatible `homepage.*` / Traefik labels |
| **Auth & Exposure** | Built-in NextAuth v5 (credentials, LDAP, OIDC, API keys, granular group/board/integration RBAC) | Optional `next-auth` + `HOMEPAGE_ALLOWED_HOSTS` | Built-in HMAC session cookie auth + IP rate limit (`5 / 5m`) | Provisional **`hybrid`**: unauthenticated read-only boards optional OR behind forward-auth/OIDC; edit mode & API proxy writes strictly authenticated |
| **Observed / Structural RAM Drivers** | Multi-runtime (`nginx` + `redis` + Node 24), `preloadEntriesOnStart: true`, 7 Redis clients, startup icon DB sync, L1/DNS maps | Node 24 + Next 16 + React 19 + `memory-cache` (`homepageDashboardData`, env vars, `cachedRequest`), per-request YAML parsing, `SWR` polling | Static Go binary (`22.7 MB` on Win64), `html/template` SSR, zero DB/Redis, lazy per-page refresh | Target `< 25 MB` idle RSS: single Go binary, zero Node/Redis, bounded cache with strict TTL & response caps |

---

## 2. Deep-Dive Findings by Competitor

### 2.1 Homarr (`v2.15.0`, commit `89c6723238d7880c3bb09b5a8ebaef0fa7ed96e4`)

#### Why Homarr's Resource Footprint Is Heavy (Observed)
1. **Three concurrent daemons inside one container (`scripts/run.sh:143-174`, `Dockerfile:5-58`):**
   - `nginx` (`1.30.7`) listens on port `7575`, proxies `/websockets` to `127.0.0.1:3001`, and proxies `/` to `127.0.0.1:3000` (`nginx.conf:15-33`).
   - `redis-server` (`8.8.4`) runs locally unless `REDIS_IS_EXTERNAL=true` (`scripts/run.sh:146-151`), persisting RDB snapshots to `/appdata/redis` (`packages/redis/redis.conf:2-5`).
   - `node apps/nextjs/server.js` runs Next.js `16.4.6` + React `19.2.9` + Mantine `9.6.0` + Drizzle ORM (`better-sqlite3` or `pg`), and via `apps/nextjs/src/instrumentation-node.ts:1-35` **also** starts `@homarr/tasks` (`croner`) and `@homarr/websocket` (`ws` on port `3001`) inside the same Node process.
2. **Preloading & V8 memory pressure:**
   - `apps/nextjs/next.config.ts:85` sets `experimental.preloadEntriesOnStart: true`, pulling route entrypoints into V8 memory on boot.
   - `scripts/run.sh:158` explicitly passes `NODE_OPTIONS="--max-semi-space-size=4 ..."` to constrain V8 young-generation RSS growth.
3. **Proliferation of Redis clients & L1 caches:**
   - `packages/redis/src/lib/channel.ts:10-19,83,891` allocates 5 module-level `ioredis` clients (`publisher`, `lastDataClient`, `boundedCacheClient`, `getSetClient`, `queueClient`), alongside `ChannelSubscriptionTracker.redis` (`packages/redis/src/lib/channel-subscription-tracker.ts:22`) and `RedisTransport.redis` (`packages/core/src/infrastructure/logs/transports/redis-transport.ts:42`) for Winston log streaming.
   - `createRequestHandler` (`packages/request-handler/src/lib/request-handler.ts:28,135`) keeps a per-instance L1 `Map` (`MAX_CACHE_SIZE = 1000`), `DnsCacheManager` (`packages/core/src/infrastructure/dns/init.ts:17-25`) caches up to `1000` DNS entries, and `iconsUpdaterJob` (`packages/cron-jobs/src/jobs/icons-updater.ts:14-17,125,154`) runs on startup (`runOnStart: true`) to fetch icon manifests and bulk-upsert thousands of DB rows in 5,000-row batches.

#### What Homarr Gets Right (Design Lessons for Deck)
- **Transactional grid engine (`packages/boards/src/grid/engine.ts:22-141`):** Separating drag/resize preview state from committed state (`beginGridTransaction`, `previewGridMove`, `previewGridResize`, `commitGridTransaction`, `cancelGridTransaction`) and computing collision resolution deterministically makes drag-and-drop predictable and undoable.
- **Responsive breakpoint model (`packages/boards/src/layout-selection.ts:17-30`):** Storing layouts per breakpoint (e.g., mobile vs base vs wide) instead of forcing one fixed column count avoids mangling mobile layouts when desktop columns are rearranged.
- **Selective live push vs polling:** Only genuinely streaming features (Docker logs, system stats SSE, cron status) use push; normal widget queries poll at per-widget intervals (`packages/widgets/src/refetch-intervals.ts:7-54`).

---

### 2.2 Homepage (`v2.8.0`, commit `936d5dfe6b2ecf73a2c33c14d1bdcdde52f8d7e6`)

#### Architecture & RAM Drivers (Observed)
1. **Single Next.js standalone Node.js process (`Dockerfile:33-65`, `next.config.js:6`):**
   - Lighter than Homarr because there is no Nginx sidecar, no Redis daemon, no SQLite/Postgres DB, and no separate WebSocket server.
   - Still pays baseline **Node.js 24 + Next.js 16 + React 19** memory overhead plus server-side dependencies (`dockerode`, `@kubernetes/client-node`, `systeminformation`, `winston`, `next-auth`, `next-i18next`).
   - `src/widgets/widgets.js:1-334` eagerly imports metadata descriptors for all **168 widget types** on the server, while `src/widgets/components.js:3-174` uses `next/dynamic` so the browser only downloads JS chunks for active widgets.
2. **Unbounded `memory-cache` & per-request YAML parsing:**
   - `getDashboardData` (`src/utils/config/dashboard.js:36-55`) caches `homepageDashboardData` (including full translations) indefinitely until `/api/revalidate`.
   - `getCachedEnvironmentVars()` (`src/utils/config/config.js:53-63`) and auth/prefix caches in custom proxies (`beszel/proxy.js`, `unifi.js`, `synology.js`, etc.) store entries in `memory-cache` without a global memory cap.
   - Conversely, API routes like `/api/services` and `/api/services/proxy` (`getServiceItem` in `src/utils/config/service-helpers.js:780-805`) re-read and parse YAML files per request and traverse `servicesFromConfig()` -> `servicesFromDocker()` -> `servicesFromKubernetes()`.
3. **Polling-based hot reload (`src/pages/index.jsx:54-81`, `src/pages/api/hash.js:8-39`):**
   - Instead of `fsnotify`, the browser polls `/api/hash` (SHA-256 over YAML/CSS/JS config files + build timestamp) on mount and window focus, then calls `/api/revalidate` and `window.location.reload()`.
4. **No visual editor:**
   - Zero DnD libraries in `package.json` and no UI layout editor. The only config-writing code is the optional MCP integration (`src/utils/mcp/homepage-mcp.js:184,432`, disabled unless `HOMEPAGE_MCP_ENABLED=true`).

#### What Homepage Gets Right (Design Lessons for Deck)
- **Declarative generic widget proxy (`src/widgets/*/widget.js`, `src/utils/proxy/handlers/generic.js`, `credentialed.js`):** Most of Homepage's 168 widgets do not need custom backend logic—they are small declarative descriptors (`api` URL template, auth header scheme, `mappings` / `allowedEndpoints`) handled by a handful of generic proxy handlers.
- **Strict secret stripping & endpoint allowlisting (`src/utils/config/service-helpers.js:265-481`, `src/pages/api/services/proxy.js:11-141`):**
  - `cleanServiceGroups` / `cleanWidgetGroups` strip `username`, `password`, `key`, `apiKey`, `headers`, etc., before anything reaches the browser.
  - Proxy requests cannot pass arbitrary upstream URLs; they reference `(group, service, index)` and are validated against `mappings` or `allowedEndpoints` RegExp plus path segment sanitization (`getSafeSegments` blocks `%`, `/`, `\`, `..`).
- **Docker & Kubernetes label auto-discovery (`src/utils/config/docker.js`, `src/utils/config/service-helpers.js:87-204`):** `homepage.<path>` / `homepage.instance.<name>.<path>` labels with `docker-socket-proxy` HTTP/TLS support allow zero-YAML service registration.
- **Client-side icon delivery (`src/components/resolvedicon.jsx`):** Avoiding server-side icon storage/DB sync eliminates Homarr's startup icon churn (though Deck should add optional disk caching for air-gapped/offline homelabs).

---

### 2.3 Glance (commit `287788a31b84e2c71996b8b0aa0f3f398b794dd1`)

#### How Glance Achieves Minimal RAM (Observed)
1. **Pure-Go single binary (`go.mod:1-15`, `Dockerfile:5-13`):**
   - Compiled with `CGO_ENABLED=0` on Go `1.27.3` (compiled locally with Go `1.27.4` to a `22,725,632`-byte Windows PE binary with only **17** Go module dependencies total).
   - Serves a single `net/http` `http.ServeMux` (`internal/glance/glance.go:445-527`) with assets embedded via `//go:embed` (`internal/glance/embed.go:20-50`).
2. **Lazy on-demand widget evaluation (`internal/glance/glance.go:233-270, 334-367`):**
   - Unlike Homarr's always-running background schedulers, Glance only updates outdated widgets when a client requests `/api/pages/{page}/content/`, fanning out updates across bounded goroutine pools (`workerPoolDo` in `internal/glance/widget-utils.go:196-254`, e.g., 20–30 workers) with strict `10 MB` response body caps (`defaultMaxResponseBodyLength`) and quadratic retry backoff (`retried^2` min).
   - Stale content fallback (`canContinueUpdateAfterHandlingErr` in `internal/glance/widget.go:293-325`) keeps widgets useful even when an upstream API temporarily fails.
3. **Lightweight YAML includes & `fsnotify` hot-reload (`internal/glance/config.go:131-445`):**
   - Supports `!include:` / `$include:`, `${ENV_VAR}`, `${secret:name}` (`/run/secrets/`), and `${readFileFromEnv:...}` before YAML unmarshaling.
   - Watches all included files via `fsnotify.NewWatcher()` with a `500ms` debounce and `os.Stat` retry polling to handle atomic editor saves (`Rename` events).

#### Where Glance Falls Short for Deck's Goals (Observed)
- **Zero visual customization:** No drag-and-drop, no GUI config editing; changing anything requires editing YAML externally (and Glance's `onChange` restarts the entire `http.Server` on `main.go:132-145`).
- **Narrower homelab service catalog:** Has 28 built-in widgets (`server-stats`, `docker-containers`, `monitor`, `dns-stats`, `custom-api`, feeds, etc.), lacking Homepage's rich library of pre-built `*arr` / media / download / hypervisor / backup app widgets without writing custom Go templates in `custom-api`.
- **Page-level lock blocking:** `handlePageContentRequest` holds `page.mu.Lock()` (`glance.go:353-358`) until every outdated widget on the page finishes or hits `defaultClientTimeout` (`5s`).
- **Read-only Docker:** `widget-docker-containers.go` lists containers and `glance.*` labels, without per-container CPU/RAM stats or lifecycle actions.

---

## 3. REA Evidence Ledger

All REA inspections were executed with `rea@6.7.0` (`C:\Users\david\AppData\Roaming\npm\rea.cmd`) against the local scratch artifacts.

| Target | REA Operation | Evidence ID | Key Observed Metrics | Explicit Limitations / Coverage |
|---|---|---|---|---|
| **Glance** (`glance.exe` built locally with `CGO_ENABLED=0`) | `inspect_go_binary` | `ev_da83a35466e92d9b17133604fc6ac23bd3fef62e65a406818974d66c5a35e56b` | PE amd64 64-bit, `22,725,632` bytes (`21.67 MiB`), SHA-256 `dd0f7a8a...06eeebb`, Go `go1.27.4`, `CGO_ENABLED=0`, `vcs.revision=287788a3...`, **17 embedded module deps** | Embedded build metadata only; function symbols/types/runtime RSS are not recovered by `inspect_go_binary`. Built on `windows/amd64` (Linux `amd64`/`arm64` ELF size may differ slightly). |
| **Homepage** (`scratch/refs/homepage/src`) | `analyze_javascript_application` | `ev_5cc41ae6176fab270039799265a4e307594e60229d847dd76f1f278944011406` | `1,148` JS/JSX files parsed (`2,515,762` bytes), `359,353` AST nodes, `6,145` findings, `5,173` graph nodes (`2,174` module nodes, `1,148` assets, `11` endpoints, `9` storage nodes), `5,821` edges | `coverage.status: "partial"`; semantic graph truncated at `52,272` nodes / `49,198` relations due to per-result budget across `widgets/*`. Static text parse only; Next.js `.next/standalone` runtime bundle was not built or executed. |
| **Homarr** (`scratch/refs/homarr/apps/nextjs/scripts`) | `analyze_javascript_application` | `ev_532cc7a450c3161401a73a7abdc69415ab7c8d967ea61b3813692d814b8c8dd3` | `6` standalone build/packaging `.mjs` scripts parsed (`15,156` bytes), `2,150` AST nodes, `101` findings, `60` graph nodes, `113` edges (`coverage.status: "complete"`) | Covers only standalone `.mjs` packaging scripts. Homarr's runtime codebase (`apps/*`, `packages/*`) is TypeScript (`.ts`/`.tsx`) and requires `bun`/`next build` + `node`/`redis`/`nginx` container execution to produce runtime bundles. |

### Observations vs. Inferences vs. Unknowns
- **Observed:** Process topologies, dependency lists, binary size of compiled `glance.exe` (`22.7 MB`), Next.js `preloadEntriesOnStart`, Homarr's 7 Redis clients & `@dnd-kit` transactional engine, Homepage's 168 declarative `widget.js` + proxy architecture, and Glance's lazy `html/template` + `fsnotify` design.
- **Inferred:**
  - Homarr's multi-hundred-MB idle RAM footprint is driven structurally by running `nginx` + `redis-server` + Node 24 (`server.js` + `tasks` + `websocket`) + preloaded Next.js routes + Drizzle/ORM + in-memory L1/DNS maps.
  - Homepage stays significantly lighter than Homarr by dropping Redis, DB, Nginx, and WS, yet remains structurally heavier than Go because of the Node 24 / V8 + Next 16 + React 19 baseline and unbounded `memory-cache`.
  - A Go `1.27` + embedded Svelte 5 SPA architecture (matching `Moorage`, which uses `go 1.27.4`, `go.yaml.in/yaml/v4`, and Svelte `5.58.1` with `@tabler/icons`) can deliver Homarr's visual DnD + Homepage's declarative widgets at Glance-like RAM usage.
- **Unknowns (to verify later in Linux container benchmarks):**
  - Exact live Linux `RSS` / `PSS` memory measurements of Homarr, Homepage, Glance, and Deck under identical widget loads (Docker is not installed on this Windows host).
  - Exact compiled `.next/standalone` bundle size of Homarr `v2.15.0` and Homepage `v2.8.0`.

---

## 4. Architectural Blueprint & Takeaways for Deck

1. **Single Go Binary + Embedded Svelte 5 SPA (Moorage-Aligned Stack)**
   - Reuse the proven `Moorage` baseline: Go backend (`net/http`, `CGO_ENABLED=0`) + embedded Vite/Svelte 5 static bundle (`//go:embed`).
   - Zero Redis, zero Node.js in production, zero external DB required for the core loop.
   - Keep `Svelte` bundle lean (tree-shaken `@tabler/icons`, lazy-loaded edit-mode DnD module so view-only mode pays zero DnD JS/RAM cost).

2. **Comment-Preserving Two-Way YAML ↔ Drag-and-Drop Sync**
   - **Primary pain point solved:** Homepage forces manual YAML editing; Homarr forces a database and breaks GitOps.
   - **Solution:** Parse and mutate YAML via `yaml.Node` AST (`gopkg.in/yaml.v3` or `go.yaml.in/yaml/v4`, already used in `Moorage`) instead of struct-marshaling.
   - When the user drags/resizes/edits a card in the browser, Deck mutates only the targeted `yaml.Node` positions/fields, preserving user comments, key ordering, formatting, and `${ENV_VAR}` placeholders, then writes atomically (`temp file + rename`).
   - An `fsnotify` watcher (borrowing Glance's `500ms` debounce + `Rename` polling) detects external Git/editor changes and pushes an SSE/delta reload event to open browsers **without** restarting the HTTP server.
   - **Transactional grid engine:** Borrow Homarr's clean separation (`begin` / `preview` / `commit` / `cancel` + responsive breakpoint layouts, e.g., desktop `12`-col + mobile stack) implemented cleanly in Svelte without heavy React/Mantine runtime overhead.

3. **Declarative Generic Widget & Proxy Engine (Homepage Pattern in Go)**
   - Implement a small set of Go generic HTTP/JSON/XML/Prometheus/Basic/Header-Auth proxy engines driven by compact declarative widget definitions (embedded YAML/JSON specs, ~15–30 lines per service) instead of per-service Go packages.
   - **Security & reliability defaults:**
     - Never send `apiKey`, `password`, `token`, or `headers` to the browser (strip like Homepage's `cleanServiceGroups`).
     - Validate proxy calls strictly against `(board, item_id, allowed_endpoint)` (no arbitrary URL forwarding).
     - Bounded response sizes (`2–5 MB` max), per-upstream timeouts (`5s`), `singleflight` deduplication, bounded cache TTLs + stale-while-revalidate fallback (so a slow NAS doesn't block page load like Glance's `page.mu.Lock()`).
     - **Lazy/per-widget async streaming:** Return cached/initial layout immediately (`< 10 ms`), then stream or fetch widget data per-widget concurrently so one 5s timeout never stalls the dashboard.

4. **First-Class Docker/Podman Discovery & Moorage Integration**
   - Direct Go Docker/Podman socket & HTTP proxy (`docker-socket-proxy`) client supporting `deck.*` labels plus opt-in read compatibility for `homepage.*`, `glance.*`, and Traefik/Caddy router host labels.
   - **Native Moorage Widget:** Consume Moorage's widget summary token endpoint (stacks healthy/degraded/down counts, pending image updates, host status) out of the box without giving Deck full Docker write access unless explicitly enabled.

5. **Exposure & Auth Model (`hybrid` vs `public` Trade-off)**
   - **Provisional `hybrid` (Recommended):**
     - Board *viewing* can optionally be public (read-only mode, zero secrets leaked) OR gated by reverse-proxy forward-auth (`Remote-User` / `X-Authentik-Username`), built-in local password/Passkey/OIDC, or a simple edit-mode PIN/passphrase.
     - Board *mutations* (YAML writes via DnD, settings edits, widget test calls, Docker actions) and *admin diagnostics* **always** require authentication and CSRF protection.
   - **Why not pure `public`:** A dashboard that edits YAML on disk and proxies internal homelab APIs with stored API keys has an inherently privileged write/admin zone; treating it as `hybrid` ensures DevMap security checks enforce strict separation between public read views and authenticated write/proxy surfaces.
