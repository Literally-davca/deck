# Custom CSS & Theming Reference

Deck supports full visual customization without rebuilding the app or maintaining a fork. You can customize colors, surfaces, fonts, spacing, borders, cards, and layout either through **`custom.css`** or via **`theme.tokens`** in `deck.yaml`.

---

## 1. How Custom CSS Works

- **File path on disk:** `<DECK_DATA_DIR>/custom.css` (inside the container: `/data/custom.css`, alongside `deck.yaml` and `secrets.yaml`).
- **UI editor:** Open **Settings → Appearance & CSS** in the web UI, edit directly in the CodeMirror CSS editor, and click **Save custom.css**.
- **Live hot-reload:** Editing `/data/custom.css` on disk or saving from the UI triggers an `fsnotify` + Server-Sent Events (`css` event) reload — browsers apply the updated stylesheet immediately without a full page refresh.
- **Safe recovery (`?nocss=1`):** If a CSS rule ever hides controls, locks scrolling, or makes the UI unreadable, open:
  ```text
  http://<your-host>:8090/?nocss=1
  ```
  Deck skips `/data/custom.css` for that page load so you can fix or clear your CSS cleanly.

### Specificity & `theme.tokens` Precedence

Deck's selected theme pack and accent color (`theme.accent` and `theme.tokens` in `deck.yaml`) are applied as **inline CSS properties on `<html>`** (`document.documentElement.style.setProperty(...)`).

Because inline styles on `<html>` override `:root` rules inside an external stylesheet:
- Prefer targeting `body`, `[data-mode="dark"] body`, `[data-mode="light"] body`, or adding `!important` when overriding a token that is also defined in `theme.tokens` (such as `--compass` or `--deep-water`).
- For Svelte component class overrides (e.g. `.tile`, `.topbar`, `.deck-grid`), Svelte adds scoped attribute selectors (higher specificity than a single class). Prefix selectors with `body` (for example `body .tile`) or use `!important` when overriding layout/padding rules on components.

You can also set any CSS custom property directly in `deck.yaml`:

```yaml
theme:
  preset: calm          # calm | dense | backdrop
  mode: dark            # dark | light | system
  pack: compass-teal    # compass-teal | moorage-buoy | nordic-slate | warm-sailcloth | high-contrast
  accent: "#2CC5C0"
  low_power: false      # disables backdrop blur & glass transparency when true
  tokens:
    "--radius-card": "16px"
    "--container-max": "1440px"
```

---

## 2. HTML Root State Attributes

Deck sets state attributes on `<html>`, allowing you to scope CSS rules by theme mode, density preset, or low-power mode:

| Attribute | Possible Values | Description |
|---|---|---|
| `[data-mode]` | `"dark"`, `"light"` | Active resolved color mode (`system` resolves to `dark` or `light`) |
| `[data-preset]` | `"calm"`, `"dense"`, `"backdrop"` | Active spacing & surface preset |
| `[data-low-power]` | `"true"`, `"false"` | Whether `theme.low_power` is enabled (disables `backdrop-filter` blur) |

Example:

```css
html[data-mode="dark"] body {
  --deep-water: #090d12;
}

html[data-preset="dense"] body .tile-name {
  font-size: 13px;
}
```

---

## 3. CSS Custom Properties Reference

### Surfaces & Shadows

| Variable | Dark Default (`[data-mode="dark"]`) | Light Default (`[data-mode="light"]`) | Used For |
|---|---|---|---|
| `--deep-water` | `#0f1a1f` | `#f6f3ee` | Page / viewport background |
| `--pier` | `#16242a` | `#ffffff` | Default solid card & modal surface |
| `--pier-raised` | `#1c2d34` | `#ffffff` | Elevated surfaces (toolbar, monogram icon tile) |
| `--well` | `#0b1418` | `#efebe4` | Inputs, code editors, meme image frame |
| `--card-bg` | `var(--pier)` (or translucent in `backdrop`) | `var(--pier)` (or translucent in `backdrop`) | `.card` background |
| `--card-blur` | `none` (`blur(12px)` in `backdrop`) | `none` (`blur(12px)` in `backdrop`) | `.card` `backdrop-filter` |
| `--card-shadow` | `none` | `0 1px 2px -1px rgba(20, 35, 42, 0.06), 0 2px 4px rgba(20, 35, 42, 0.04)` | Extra card shadow layer |

### Text Hierarchy

| Variable | Dark Default | Light Default | Used For |
|---|---|---|---|
| `--foam` | `#e8eeee` | `#14232a` | Primary text, titles, metric values |
| `--mist` | `#b7c4c6` | `#3e5258` | Secondary labels, section headers, list items |
| `--haze` | `#7d8f93` | `#6a7c80` | Muted descriptions, counts, hints |
| `--murk` | `#5e7074` | `#97a4a7` | Subtle/disabled labels |

### Borders (`rope`)

| Variable | Dark Default | Light Default | Used For |
|---|---|---|---|
| `--rope` | `rgba(232, 238, 238, 0.06)` | `rgba(20, 35, 42, 0.08)` | 1px card ring (`box-shadow`) |
| `--rope-strong` | `rgba(232, 238, 238, 0.1)` | `rgba(20, 35, 42, 0.12)` | Input borders, dividers |
| `--rope-stronger` | `rgba(232, 238, 238, 0.14)` | `rgba(20, 35, 42, 0.18)` | `.btn-secondary` outline |

### Accent & Semantic States

| Variable | Dark Default | Light Default | Used For |
|---|---|---|---|
| `--compass` | `#2cc5c0` | `#2cc5c0` | Primary accent (`.btn-primary`, focus rings, logo mark) |
| `--compass-ink` | `#062424` | `#062424` | Text color on `--compass` backgrounds |
| `--compass-wash` | `rgba(44, 197, 192, 0.13)` | `rgba(44, 197, 192, 0.14)` | Active tab highlight, focus halo, grabbed tile ring |
| `--compass-text` | `#5ee0db` | `#0d7a76` | Accent text & hover links |
| `--afloat` | `#4cc38a` | `#1e8e5a` | Healthy / Up status (`ping` dot, running container pill) |
| `--adrift` | `#f2555a` | `#d63a40` | Down / Error dot |
| `--adrift-text` | `#ff8a8e` | `#b8282e` | Error text & `.btn-danger` |
| `--adrift-wash` | `rgba(242, 85, 90, 0.15)` | `rgba(214, 58, 64, 0.12)` | Error banners |
| `--signal` | `#f5c451` | `#b7860b` | Warning banner & `Stale` cache badge |
| `--info` | `#4da3ff` | `#1d6fd8` | Informational accent |
| `--info-text` | `#8cc4ff` | `#1858ac` | `Docker` badge text & info banners |
| `--info-wash` | `rgba(77, 163, 255, 0.16)` | `rgba(29, 111, 216, 0.12)` | `Docker` badge background & info banners |
| `--becalmed` | `#7d8f93` | `#6a7c80` | Neutral / unknown status |

### Typography, Layout & Radius

| Variable | Default (`:root`) | Notes / Preset Overrides |
|---|---|---|
| `--font-ui` | `"Onest", -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif` | Main UI font |
| `--font-mono` | `"JetBrains Mono", ui-monospace, SFMono-Regular, monospace` | Metric numbers, code, `.mono` |
| `--grid-gap` | `12px` | `calm`: `12px` · `dense`: `8px` · `backdrop`: `12px` |
| `--card-pad-y` | `16px` | `calm`: `16px` · `dense`: `10px` · `backdrop`: `14px` |
| `--card-pad-x` | `20px` | `calm`: `20px` · `dense`: `12px` · `backdrop`: `18px` |
| `--tile-height` | `64px` | Minimum `.tile` height (`dense`: `48px`) |
| `--radius-card` | `12px` | Border radius of `.card` / `.tile` |
| `--radius-btn` | `8px` | Border radius of `.btn` / `.input` |
| `--container-max` | `1280px` | Max width of `.shell` and `.edit-wrap` |

---

## 4. Built-in Theme Packs

| Pack ID | Name | Base Mode | Accent |
|---|---|---|---|
| `compass-teal` | Compass Teal (Default) | `dark` | `#2CC5C0` |
| `moorage-buoy` | Moorage Harbor | `dark` | `#FF7A45` |
| `nordic-slate` | Nordic Slate | `dark` | `#60A5FA` |
| `warm-sailcloth` | Warm Sailcloth | `light` | `#0D7A76` |
| `high-contrast` | High Contrast | `dark` | `#38BDF8` |

---

## 5. DOM Class Selectors Reference

### Global UI Primitives (`app.css`)

- `.card` — Base surface container for all tiles, modals, and chips
- `.btn`, `.btn-primary`, `.btn-secondary`, `.btn-ghost`, `.btn-danger` — Buttons
- `.input` — Text inputs & selects
- `.pill` — Rounded badge/pill element
- `.mono`, `.tabular` — Monospace & tabular-nums utility classes
- `.skeleton` — Loading placeholder bars inside widgets

### Board Layout & Topbar (`BoardView.svelte`)

- `.shell` — Outer centered container (`max-width: var(--container-max)`)
- `.topbar` — Top header bar (hidden in Kiosk mode)
- `.brand`, `.logo-mark`, `.brand-title` — Topbar logo and board title
- `.board-tabs`, `.tab-btn`, `.tab-btn.active` — Multi-board switcher tabs
- `.top-actions`, `.search-box` — Quick-launch `/` input + Edit / Settings / Sign in buttons
- `.group-section`, `.section-title`, `.count` — Group wrapper, group heading, and item counter
- `.deck-grid` — 12-column responsive CSS grid (`6` cols `< 1024px`, `1` col `< 640px`)
- `.personal-bar`, `.personal-head`, `.bm-form`, `.bm-list`, `.bm-chip`, `.bm-del` — User personal pinned links bar
- `.banner-info`, `.banner-warn`, `.empty-state` — Top banners & empty-board card

### Service & Widget Tiles (`WidgetCard.svelte`)

- `.tile` — Individual `<article class="card tile">` grid item
- `.tile-head`, `.tile-title-wrap` — Header row with icon & title
- `.tile-icon`, `.tile-mono-icon` — `28×28` service icon or 2-letter monogram fallback
- `.tile-meta`, `.tile-name`, `.tile-desc` — Title link/text and subtitle
- `.tile-badges`, `.badge-disc`, `.badge-stale` — `Docker` auto-discovery badge and `Stale` cache badge
- `.status-dot`, `.status-dot.up`, `.status-dot.down` — Ping health dot
- `.metrics-row`, `.m-lbl`, `.m-val`, `.m-val.accent` — Key-value widget metrics (`server-stats`, `moorage`, `weather`, declarative `*arr`/DNS widgets)
- `.list-compact`, `.list-row`, `.list-link`, `.pill-mini`, `.pill-mini.up` — Compact list widgets (`docker-containers`, `rss`, `releases`)
- `.meme-box`, `.meme-thumb-btn`, `.meme-thumb`, `.meme-foot`, `.meme-title` — Meme widget preview
- `.search-inline` — Inline web quick-search widget form
- `.lightbox-backdrop`, `.lightbox-panel`, `.lightbox-head`, `.lightbox-body` — Meme lightbox overlay

---

## 6. Copy-Paste Recipes

### Custom Wallpaper + Translucent Glass Cards

Set `preset: backdrop` in Settings (or `deck.yaml`), then add a background image in `custom.css`:

```css
body {
  background:
    linear-gradient(rgba(10, 16, 22, 0.55), rgba(10, 16, 22, 0.72)),
    url("https://images.unsplash.com/photo-1518709268805-4e9042af9f23?auto=format&fit=crop&w=1920&q=80")
    center / cover fixed no-repeat;
}

body .tile {
  background: rgba(20, 30, 38, 0.62);
  backdrop-filter: blur(14px) saturate(140%);
  -webkit-backdrop-filter: blur(14px) saturate(140%);
}
```

### Full-Width / Ultrawide Dashboard

```css
body {
  --container-max: 100%;
  --grid-gap: 14px;
}

body .shell {
  padding: 20px 32px;
}
```

### Custom Fonts & Sharper Geometry

```css
@import url("https://fonts.googleapis.com/css2?family=Inter:wght@400;500;600&family=Fira+Code:wght@500&display=swap");

body {
  --font-ui: "Inter", system-ui, sans-serif;
  --font-mono: "Fira Code", monospace;
  --radius-card: 6px;
  --radius-btn: 4px;
}
```

### Tile Hover Lift & Larger Metric Numbers

```css
body .tile {
  transition: transform 150ms ease, box-shadow 150ms ease;
}

body .tile:hover {
  transform: translateY(-2px);
  box-shadow: 0 0 0 1px var(--compass), 0 8px 20px rgba(0, 0, 0, 0.25);
}

body .m-val {
  font-size: 19px;
}
```

### Hide Container Auto-Discovery Badges or Enlarge Icons

```css
body .badge-disc {
  display: none;
}

body .tile-icon,
body .tile-mono-icon {
  width: 34px;
  height: 34px;
  border-radius: 8px;
}
```
