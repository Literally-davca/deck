<script lang="ts">
  import { onMount } from "svelte";
  import {
    api,
    type BootstrapResponse,
    type BoardPayload,
    type BoardSummary,
    type ContainerStatus,
    type ThemeConfig,
  } from "./lib/api";
  import BoardView from "./components/BoardView.svelte";

  let boot = $state<BootstrapResponse | null>(null);
  let boards = $state<BoardSummary[]>([]);
  let activeSlug = $state("main");
  let board = $state<BoardPayload | null>(null);
  let containers = $state<Record<string, ContainerStatus>>({});

  let editMode = $state(false);
  let settingsOpen = $state(false);
  let loginOpen = $state(false);
  let paletteOpen = $state(false);
  let cssVersion = $state("1");

  // Lazy-loaded chunks (zero edit/admin/codemirror JS loaded in View Mode)
  let OnboardingComp = $state<typeof import("./components/OnboardingWizard.svelte").default | null>(null);
  let EditModeComp = $state<typeof import("./components/EditModeOverlay.svelte").default | null>(null);
  let SettingsComp = $state<typeof import("./components/SettingsModal.svelte").default | null>(null);
  let LoginComp = $state<typeof import("./components/LoginModal.svelte").default | null>(null);
  let PaletteComp = $state<typeof import("./components/CommandPalette.svelte").default | null>(null);

  function applyTheme(t?: ThemeConfig) {
    const preset = t?.preset || "calm";
    const modeRaw = t?.mode || "dark";
    const mode = modeRaw === "system" ? (window.matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark") : modeRaw;
    const root = document.documentElement;
    root.setAttribute("data-preset", preset);
    root.setAttribute("data-mode", mode);
    root.setAttribute("data-low-power", t?.low_power ? "true" : "false");
    if (t?.accent) {
      root.style.setProperty("--compass", t.accent);
    }
    if (t?.tokens) {
      for (const [k, v] of Object.entries(t.tokens)) {
        if (k.startsWith("--")) root.style.setProperty(k, v);
      }
    }
  }

  function injectCustomCSS() {
    const nocss = new URLSearchParams(window.location.search).get("nocss") === "1";
    if (nocss) return;
    let link = document.getElementById("deck-custom-css") as HTMLLinkElement | null;
    if (!link) {
      link = document.createElement("link");
      link.id = "deck-custom-css";
      link.rel = "stylesheet";
      document.head.appendChild(link);
    }
    link.href = `/api/custom.css?v=${cssVersion}`;
  }

  async function refreshAll(requestedSlug?: string) {
    const b = await api<BootstrapResponse>("/api/bootstrap");
    boot = b;
    if (!b.initialized) {
      if (!OnboardingComp) {
        OnboardingComp = (await import("./components/OnboardingWizard.svelte")).default;
      }
      return;
    }
    applyTheme(b.theme);
    injectCustomCSS();

    const list = await api<BoardSummary[]>("/api/boards");
    boards = list || [];
    const pathMatch = window.location.pathname.match(/^\/b\/([a-z0-9-]+)/);
    const slug = requestedSlug || pathMatch?.[1] || boards[0]?.slug || "main";
    activeSlug = slug;

    const qs = window.location.search;
    try {
      const loaded = await api<BoardPayload>(`/api/boards/${encodeURIComponent(slug)}${qs}`);
      board = loaded;
      void loadContainersForBoard(loaded);
    } catch {
      board = null;
      containers = {};
    }
  }

  async function loadContainersForBoard(b: BoardPayload | null) {
    if (!b) {
      containers = {};
      return;
    }
    const hasContainerBinding =
      Boolean(b.items?.some((it) => Boolean(it.container))) ||
      Boolean(b.groups?.some((g) => g.items?.some((it) => Boolean(it.container))));
    if (!hasContainerBinding) {
      containers = {};
      return;
    }
    try {
      const res = await api<{ containers?: Record<string, ContainerStatus> }>(
        `/api/boards/${encodeURIComponent(b.slug)}/containers`
      );
      containers = res.containers || {};
    } catch {
      containers = {};
    }
  }

  async function openCommandPalette() {
    if (!PaletteComp) {
      PaletteComp = (await import("./components/CommandPalette.svelte")).default;
    }
    paletteOpen = !paletteOpen;
  }

  function handleAppKey(ev: KeyboardEvent) {
    if (!boot?.initialized) return;
    if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === "k") {
      ev.preventDefault();
      void openCommandPalette();
    }
  }

  async function enterEdit() {
    if (!EditModeComp) {
      EditModeComp = (await import("./components/EditModeOverlay.svelte")).default;
    }
    editMode = true;
  }

  async function openSettings() {
    if (!SettingsComp) {
      SettingsComp = (await import("./components/SettingsModal.svelte")).default;
    }
    settingsOpen = true;
  }

  async function openLogin() {
    if (!LoginComp) {
      LoginComp = (await import("./components/LoginModal.svelte")).default;
    }
    loginOpen = true;
  }

  async function logout() {
    await api("/api/auth/logout", { method: "POST" });
    editMode = false;
    await refreshAll(activeSlug);
  }

  onMount(() => {
    refreshAll();
    const es = new EventSource("/api/events");
    es.addEventListener("config", () => {
      if (!editMode) refreshAll(activeSlug);
    });
    es.addEventListener("css", (ev) => {
      cssVersion = String((ev as MessageEvent).data || Date.now());
      injectCustomCSS();
    });
    return () => es.close();
  });
</script>

<svelte:window onkeydown={handleAppKey} />

{#if !boot}
  <div style="padding:32px;color:var(--haze);">Loading Deck...</div>
{:else if !boot.initialized && OnboardingComp}
  <OnboardingComp needsSetupToken={Boolean(boot.needs_setup_token)} onComplete={() => refreshAll()} />
{:else if boot.initialized}
  {#if boot.config_error}
    <div style="background:var(--adrift-wash);color:var(--adrift-text);padding:10px 18px;font-size:13px;">
      YAML error ({boot.config_error.file}:{boot.config_error.line || 1}): {boot.config_error.message} — serving last valid configuration.
    </div>
  {/if}

  {#if editMode && board && EditModeComp}
    <EditModeComp
      {board}
      {containers}
      lowPower={Boolean(boot.theme?.low_power)}
      onSaved={() => { editMode = false; refreshAll(activeSlug); }}
      onMetaUpdated={(meta) => {
        if (board) {
          board = {
            ...board,
            revision: meta.revision,
            title: meta.title,
            cols: meta.cols,
            max_width: meta.max_width,
            row_height_px: meta.row_height_px,
            kiosk: meta.kiosk,
            view_access: meta.view_access[0] || board.view_access,
          };
        }
      }}
      onBoardCreated={async (slug) => {
        window.history.pushState({}, "", `/b/${slug}`);
        await refreshAll(slug);
      }}
      onCancel={() => (editMode = false)}
    />
  {:else}
    <BoardView
      {boards}
      {board}
      {containers}
      actor={boot.actor || { subject: "", role: "anonymous", authenticated: false }}
      authMode={boot.auth_mode || "edit-only"}
      {activeSlug}
      globalPinnedLinks={boot.pinned_links || []}
      onSelectBoard={(slug) => { window.history.pushState({}, "", `/b/${slug}`); refreshAll(slug); }}
      onEnterEdit={enterEdit}
      onOpenSettings={openSettings}
      onOpenLogin={openLogin}
      onLogout={logout}
      onOpenCommandPalette={openCommandPalette}
      onRefresh={() => refreshAll(activeSlug)}
    />
  {/if}

  {#if paletteOpen && PaletteComp}
    <PaletteComp
      {boards}
      {board}
      canEdit={Boolean(board?.can_edit)}
      isAdmin={boot.actor?.role === "admin" || boot.auth_mode === "none"}
      onSelectBoard={(slug) => { window.history.pushState({}, "", `/b/${slug}`); refreshAll(slug); }}
      onEnterEdit={enterEdit}
      onOpenSettings={openSettings}
      onRefresh={() => refreshAll(activeSlug)}
      onClose={() => (paletteOpen = false)}
    />
  {/if}

  {#if settingsOpen && SettingsComp}
    <SettingsComp
      revision={boot.revision || ""}
      readOnly={Boolean(boot.read_only)}
      theme={boot.theme || {}}
      onUpdated={() => refreshAll(activeSlug)}
      onClose={() => (settingsOpen = false)}
    />
  {/if}

  {#if loginOpen && LoginComp}
    <LoginComp
      oidcEnabled={Boolean(boot.oidc_enabled)}
      oidcDisplayName={boot.oidc_display_name}
      oidcAutoRedirect={Boolean(boot.oidc_auto_redirect)}
      oidcHideLocal={Boolean(boot.oidc_hide_local)}
      passkeysEnabled={Boolean(boot.passkeys_enabled)}
      onSuccess={() => { loginOpen = false; refreshAll(activeSlug); }}
      onClose={() => (loginOpen = false)}
    />
  {/if}
{/if}
