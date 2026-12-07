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
  let bootError = $state("");
  let boards = $state<BoardSummary[]>([]);
  let activeSlug = $state("main");
  let board = $state<BoardPayload | null>(null);
  let boardLoading = $state(true);
  let containers = $state<Record<string, ContainerStatus>>({});

  let editMode = $state(false);
  let editAutoOpenAdd = $state(false);
  let editFixItem = $state("");
  let shareOpen = $state(false);
  let ShareComp = $state<typeof import("./components/ShareDialog.svelte").default | null>(null);
  let settingsOpen = $state(false);
  type SettingsSection =
    | "theme"
    | "css"
    | "oidc"
    | "users"
    | "audit"
    | "icons"
    | "import"
    | "backup"
    | "homeassistant"
    | "dockermoorage";
  const VALID_SETTINGS_SECTIONS = new Set<SettingsSection>([
    "theme", "css", "oidc", "users", "audit", "icons", "import", "backup", "homeassistant", "dockermoorage",
  ]);
  let settingsSection = $state<SettingsSection>("theme");
  let loginOpen = $state(false);
  let loginInitialError = $state("");
  let loginForceLocal = $state(false);
  let paletteOpen = $state(false);
  let cssVersion = $state("1");
  let appliedThemeProps: string[] = [];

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
    for (const prop of appliedThemeProps) {
      root.style.removeProperty(prop);
    }
    appliedThemeProps = [];
    if (t?.accent) {
      root.style.setProperty("--compass", t.accent);
      appliedThemeProps.push("--compass");
    }
    if (t?.tokens) {
      for (const [k, v] of Object.entries(t.tokens)) {
        if (k.startsWith("--")) {
          root.style.setProperty(k, v);
          appliedThemeProps.push(k);
        }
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
    bootError = "";
    let b: BootstrapResponse;
    try {
      b = await api<BootstrapResponse>("/api/bootstrap");
    } catch (e) {
      bootError = e instanceof Error ? e.message : "Failed to reach Deck server";
      return;
    }
    boot = b;
    if (!b.initialized || b.needs_password_reset) {
      boardLoading = false;
      if (!OnboardingComp) {
        OnboardingComp = (await import("./components/OnboardingWizard.svelte")).default;
      }
      return;
    }
    applyTheme(b.theme);
    injectCustomCSS();
    if (b.config_error && !b.revision) {
      boards = [];
      board = null;
      boardLoading = false;
      return;
    }

    boardLoading = true;
    try {
      const list = await api<BoardSummary[]>("/api/boards");
      boards = list || [];
    } catch {
      boards = [];
    }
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
    } finally {
      boardLoading = false;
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

  async function enterEdit(autoOpenAdd = false, fixItem = "") {
    if (!EditModeComp) {
      EditModeComp = (await import("./components/EditModeOverlay.svelte")).default;
    }
    editAutoOpenAdd = autoOpenAdd;
    editFixItem = fixItem;
    editMode = true;
  }

  async function openShare() {
    if (!ShareComp) {
      ShareComp = (await import("./components/ShareDialog.svelte")).default;
    }
    shareOpen = true;
  }

  function parseSettingsPath(pathname: string): SettingsSection | null {
    const m = pathname.match(/^\/settings(?:\/([a-z]+))?\/?$/);
    if (!m) return null;
    const sec = (m[1] || "theme") as SettingsSection;
    return VALID_SETTINGS_SECTIONS.has(sec) ? sec : "theme";
  }

  async function openSettings(section: SettingsSection = "theme", pushHistory = true) {
    if (!SettingsComp) {
      SettingsComp = (await import("./components/SettingsModal.svelte")).default;
    }
    settingsSection = section;
    settingsOpen = true;
    if (pushHistory && typeof window !== "undefined") {
      const target = `/settings/${section}`;
      if (window.location.pathname !== target) {
        window.history.pushState({}, "", target);
      }
    }
  }

  function closeSettings(pushHistory = true) {
    settingsOpen = false;
    if (pushHistory && typeof window !== "undefined" && window.location.pathname.startsWith("/settings")) {
      const boardPath = activeSlug && activeSlug !== "main" ? `/b/${activeSlug}` : "/";
      window.history.pushState({}, "", boardPath);
    }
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

  function parseLoginError(code: string): string {
    switch (code) {
      case "oidc_denied":
      case "access_denied":
        return "SSO sign-in was denied or cancelled by your identity provider.";
      case "oidc_state":
        return "SSO session state expired or could not be verified. Please try again.";
      case "oidc_group_denied":
        return "Your SSO account is not in an allowed Deck group.";
      default:
        return code ? `Sign-in error: ${code}` : "";
    }
  }

  onMount(() => {
    const params = new URLSearchParams(window.location.search);
    const errParam = params.get("error") || "";
    const localParam = params.get("local") === "1";
    const isLoginPath = window.location.pathname === "/login";
    const initialSettingsSec = parseSettingsPath(window.location.pathname);

    void refreshAll().then(() => {
      const isAuthed = Boolean(boot?.actor?.authenticated);
      const isAdmin = boot?.actor?.role === "admin" || boot?.auth_mode === "none";

      if (initialSettingsSec && isAdmin && boot?.initialized) {
        void openSettings(initialSettingsSec, false);
      }

      if (isLoginPath || errParam || localParam) {
        if (isAuthed) {
          // Already signed in: ignore stale /login?error=... links and clean URL.
          loginInitialError = "";
          loginForceLocal = false;
          window.history.replaceState({}, "", "/");
        } else {
          if (errParam) loginInitialError = parseLoginError(errParam);
          if (localParam) loginForceLocal = true;
          void openLogin();
          if (isLoginPath || errParam) {
            window.history.replaceState({}, "", localParam ? "/?local=1" : "/");
          }
        }
      }
    });

    const onPopState = () => {
      const sec = parseSettingsPath(window.location.pathname);
      if (sec) {
        const isAdmin = boot?.actor?.role === "admin" || boot?.auth_mode === "none";
        if (isAdmin) {
          void openSettings(sec, false);
        }
        return;
      }
      settingsOpen = false;
      const m = window.location.pathname.match(/^\/b\/([a-z0-9-]+)/);
      const slug = m?.[1] || boards[0]?.slug || "main";
      void refreshAll(slug);
    };
    window.addEventListener("popstate", onPopState);
    const es = new EventSource("/api/events");
    es.addEventListener("config", () => {
      if (!editMode) refreshAll(activeSlug);
    });
    es.addEventListener("css", (ev) => {
      cssVersion = String((ev as MessageEvent).data || Date.now());
      injectCustomCSS();
    });
    return () => {
      es.close();
      window.removeEventListener("popstate", onPopState);
    };
  });
</script>

<svelte:window onkeydown={handleAppKey} />

{#if bootError}
  <div style="padding:32px;max-width:560px;margin:40px auto;" class="card">
    <h2 style="margin-top:0;">Unable to load Deck</h2>
    <p style="color:var(--adrift-text);">{bootError}</p>
    <button class="btn btn-primary" onclick={() => refreshAll()}>Retry</button>
  </div>
{:else if !boot}
  <div style="padding:32px;color:var(--haze);">Loading Deck...</div>
{:else if (!boot.initialized || boot.needs_password_reset) && OnboardingComp}
  <OnboardingComp
    needsSetupToken={Boolean(boot.needs_setup_token)}
    recoveryMode={Boolean(boot.needs_password_reset)}
    onComplete={() => refreshAll()}
  />
{:else if boot.initialized}
  {#if boot.config_error && !board}
    <div style="padding:32px;max-width:640px;margin:40px auto;" class="card">
      <h2 style="margin-top:0;">Configuration Error</h2>
      <p style="color:var(--adrift-text);" class="mono">
        {boot.config_error.file}:{boot.config_error.line || 1}: {boot.config_error.message}
      </p>
      <p style="color:var(--haze);font-size:13px;">Fix <code class="mono">deck.yaml</code> on disk and click Retry.</p>
      <button class="btn btn-primary" onclick={() => refreshAll()}>Retry</button>
    </div>
  {:else}
  {#if boot.config_error}
    <div style="background:var(--adrift-wash);color:var(--adrift-text);padding:10px 18px;font-size:13px;">
      YAML error ({boot.config_error.file}:{boot.config_error.line || 1}): {boot.config_error.message} — serving last valid configuration.
    </div>
  {/if}

  {#if editMode && board && EditModeComp}
    <!-- The editor copies the board it was opened on; another board needs a fresh one. -->
    {#key board.slug}
    <EditModeComp
      {board}
      {containers}
      lowPower={Boolean(boot.theme?.low_power)}
      autoOpenAdd={editAutoOpenAdd}
      autoEditItem={editFixItem}
      authMode={boot.auth_mode || "edit-only"}
      isAdmin={boot.actor?.role === "admin" || boot.auth_mode === "none"}
      onSaved={() => { editMode = false; editAutoOpenAdd = false; refreshAll(activeSlug); }}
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
            view_access: meta.view_access ?? board.view_access,
            edit_access: meta.edit_access ?? board.edit_access,
          };
        }
      }}
      onBoardCreated={async (slug) => {
        editAutoOpenAdd = false;
        editFixItem = "";
        window.history.pushState({}, "", `/b/${slug}`);
        await refreshAll(slug);
      }}
      onCancel={() => { editMode = false; editAutoOpenAdd = false; }}
    />
    {/key}
  {:else}
    <BoardView
      {boards}
      {board}
      {boardLoading}
      {containers}
      actor={boot.actor || { subject: "", role: "anonymous", authenticated: false }}
      authMode={boot.auth_mode || "edit-only"}
      {activeSlug}
      globalPinnedLinks={boot.pinned_links || []}
      onSelectBoard={(slug) => { window.history.pushState({}, "", `/b/${slug}`); refreshAll(slug); }}
      onEnterEdit={() => enterEdit(false)}
      onAddFirstTile={() => enterEdit(true)}
      onOpenSettings={() => openSettings("theme")}
      onOpenImport={() => openSettings("import")}
      onOpenLogin={openLogin}
      onLogout={logout}
      onOpenCommandPalette={openCommandPalette}
      onRefresh={() => refreshAll(activeSlug)}
      onShare={openShare}
      onFixItem={(id) => enterEdit(false, id)}
    />
  {/if}
  {/if}

  {#if shareOpen && board && ShareComp}
    <ShareComp
      slug={board.slug}
      title={board.title}
      revision={board.revision}
      viewAccess={board.view_access}
      editAccess={board.edit_access}
      onChanged={() => refreshAll(activeSlug)}
      onClose={() => (shareOpen = false)}
    />
  {/if}

  {#if paletteOpen && PaletteComp}
    <PaletteComp
      {boards}
      {board}
      canEdit={Boolean(board?.can_edit)}
      isAdmin={boot.actor?.role === "admin" || boot.auth_mode === "none"}
      onSelectBoard={(slug) => { window.history.pushState({}, "", `/b/${slug}`); refreshAll(slug); }}
      onEnterEdit={() => enterEdit(false)}
      onOpenSettings={() => openSettings("theme")}
      onRefresh={() => refreshAll(activeSlug)}
      onClose={() => (paletteOpen = false)}
    />
  {/if}

  {#if settingsOpen && SettingsComp}
    <SettingsComp
      revision={boot.revision || ""}
      readOnly={Boolean(boot.read_only)}
      passkeysEnabled={Boolean(boot.passkeys_enabled)}
      localUsersEnabled={Boolean(boot.local_users_enabled)}
      initialSection={settingsSection}
      theme={boot.theme || {}}
      onSectionChange={(sec) => {
        settingsSection = sec;
        if (typeof window !== "undefined") {
          window.history.replaceState({}, "", `/settings/${sec}`);
        }
      }}
      onUpdated={() => refreshAll(activeSlug)}
      onClose={() => closeSettings(true)}
    />
  {/if}

  {#if loginInitialError && !loginOpen}
    <div style="background:var(--adrift-wash);color:var(--adrift-text);padding:10px 18px;font-size:13px;display:flex;justify-content:space-between;align-items:center;">
      <span>{loginInitialError}</span>
      <button type="button" class="btn btn-ghost" onclick={() => (loginInitialError = "")}>Dismiss</button>
    </div>
  {/if}

  {#if loginOpen && LoginComp}
    <LoginComp
      oidcEnabled={Boolean(boot.oidc_enabled)}
      oidcDisplayName={boot.oidc_display_name}
      oidcAutoRedirect={Boolean(boot.oidc_auto_redirect)}
      oidcHideLocal={Boolean(boot.oidc_hide_local)}
      passkeysEnabled={Boolean(boot.passkeys_enabled)}
      initialError={loginInitialError}
      forceLocal={loginForceLocal}
      onSuccess={() => { loginOpen = false; loginInitialError = ""; refreshAll(activeSlug); }}
      onClose={() => (loginOpen = false)}
    />
  {/if}
{/if}
