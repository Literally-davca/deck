<script lang="ts">
  import { dismiss } from "../lib/dismiss";
  import { onMount, untrack } from "svelte";
  import { EditorState } from "@codemirror/state";
  import { EditorView, lineNumbers } from "@codemirror/view";
  import { css as cssLang } from "@codemirror/lang-css";
  import {
    api,
    getCSRFCookie,
    type CustomIconInfo,
    type HASettingsPayload,
    type OIDCSettingsPayload,
    type ThemeConfig,
  } from "../lib/api";
  import { THEME_PACKS } from "../lib/themes";
  import { registerPasskey, type PasskeyInfo } from "../lib/webauthn";

  interface Props {
    revision: string;
    readOnly?: boolean;
    passkeysEnabled?: boolean;
    localUsersEnabled?: boolean;
    initialSection?: SectionID;
    theme: ThemeConfig;
    onSectionChange?: (sec: SectionID) => void;
    onUpdated: () => void;
    onClose: () => void;
  }

  type SectionID =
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

  let {
    revision,
    readOnly = false,
    passkeysEnabled = false,
    localUsersEnabled = false,
    initialSection = "theme",
    theme,
    onSectionChange,
    onUpdated,
    onClose,
  }: Props = $props();

  let activeSection = $state<SectionID>(untrack(() => initialSection));
  let sidebarQuery = $state("");
  let mobileMenuOpen = $state(false);
  let statusMsg = $state("");
  let errorMsg = $state("");
  let sectionDirty = $state(false);

  // Shared secrets key names (names only)
  let secretKeys = $state<string[]>([]);

  // Appearance + Custom CSS
  const initTheme = untrack(() => theme);
  function parsePx(raw: string | undefined, fallback: number): number {
    const m = String(raw || "").match(/(\d+)/);
    return m ? Number(m[1]) : fallback;
  }
  let preset = $state(initTheme.preset || "calm");
  let mode = $state(initTheme.mode || "dark");
  let pack = $state(initTheme.pack || "compass-teal");
  let accent = $state(initTheme.accent || "#2CC5C0");
  let radiusPx = $state(parsePx(initTheme.tokens?.["--radius-card"] || initTheme.radius, 12));
  let gapPx = $state(parsePx(initTheme.tokens?.["--grid-gap"], 12));
  let lowPower = $state(Boolean(initTheme.low_power));
  let cssHost = $state<HTMLDivElement | null>(null);
  let cssView: EditorView | null = null;

  // OIDC SSO
  let oidcEnabled = $state(false);
  let oidcDisplayName = $state("SSO (OIDC)");
  let oidcIssuer = $state("");
  let oidcClientID = $state("");
  let oidcRedirectURL = $state("");
  let oidcGroupsClaim = $state("groups");
  let oidcAllowedGroups = $state("");
  let oidcAdminGroups = $state("");
  let oidcEditorGroups = $state("");
  let oidcCABundle = $state("");
  let oidcAutoRedirect = $state(false);
  let oidcHideLocal = $state(false);
  let oidcHasSecret = $state(false);
  let oidcSecretMode = $state<"keep" | "existing" | "new" | "clear">("keep");
  let oidcSecretRef = $state("");
  let oidcNewSecretName = $state("oidc_client_secret");
  let oidcNewSecretVal = $state("");
  let oidcTestResult = $state<{ ok: boolean; msg: string } | null>(null);
  let oidcBusy = $state(false);

  // Home Assistant Integration
  let haURL = $state("");
  let haCABundle = $state("");
  let haHasToken = $state(false);
  let haTokenMode = $state<"keep" | "existing" | "new" | "clear">("keep");
  let haTokenRef = $state("");
  let haNewTokenName = $state("ha_token");
  let haNewTokenVal = $state("");
  let haTestResult = $state<{ ok: boolean; msg: string } | null>(null);
  let haBusy = $state(false);

  // Custom Icons Library
  let iconsList = $state<CustomIconInfo[]>([]);
  let iconUploading = $state(false);
  const customIcons = $derived(iconsList.filter((i) => i.custom));
  const cachedIcons = $derived(iconsList.filter((i) => !i.custom));

  // Importer
  let importSource = $state("auto");
  let importFile = $state<File | null>(null);
  let importReport = $state<{ source: string; detected_boards: number; imported_groups: number; imported_items: number; unsupported?: string[]; warnings?: string[]; preview_yaml: string } | null>(null);

  // Backup
  let backupPassphrase = $state("");
  let restoreFile = $state<File | null>(null);
  let restorePreview = $state<{ files: string[]; needs_passphrase: boolean } | null>(null);

  // Users & Audit
  let users = $state<Array<{ username: string; display_name: string; role: string }>>([]);
  let newUsername = $state("");
  let newUserRole = $state("viewer");
  let newUserPass = $state("");
  let auditEvents = $state<Array<{ ts: string; actor: string; action: string; target: string; detail: string }>>([]);

  const navGroups: Array<{ group: string; items: Array<{ id: SectionID; label: string; desc: string }> }> = [
    {
      group: "Appearance",
      items: [
        { id: "theme", label: "Theme & Colors", desc: "Presets, packs, accent color, low-power" },
        { id: "css", label: "Custom CSS", desc: "Live CodeMirror editor for custom.css" },
      ],
    },
    {
      group: "Access & Security",
      items: [
        { id: "oidc", label: "OIDC / SSO", desc: "Authentik, Authelia, Pocket ID, Keycloak" },
        { id: "users", label: "Users & RBAC", desc: "Local SQLite accounts & session rotation" },
        { id: "audit", label: "Audit Log", desc: "Security & configuration change trail" },
      ],
    },
    {
      group: "Data & Tools",
      items: [
        { id: "icons", label: "Icons Library", desc: "Upload & manage SVG/PNG/WebP/ICO icons" },
        { id: "import", label: "Import", desc: "Homepage, Homarr, Glance, Dashy, Heimdall" },
        { id: "backup", label: "Backup & Restore", desc: "Encrypted config & secrets bundle" },
      ],
    },
    {
      group: "Integrations",
      items: [
        { id: "homeassistant", label: "Home Assistant", desc: "Live entity widgets & toggle buttons" },
        { id: "dockermoorage", label: "Docker & Moorage", desc: "Container discovery & host socket notes" },
      ],
    },
  ];

  const filteredNav = $derived(
    navGroups
      .map((g) => ({
        ...g,
        items: g.items.filter(
          (it) =>
            !sidebarQuery.trim() ||
            it.label.toLowerCase().includes(sidebarQuery.trim().toLowerCase()) ||
            it.desc.toLowerCase().includes(sidebarQuery.trim().toLowerCase())
        ),
      }))
      .filter((g) => g.items.length > 0)
  );

  const callbackURI = $derived(
    typeof window !== "undefined" ? `${window.location.origin}/api/auth/oidc/callback` : "/api/auth/oidc/callback"
  );

  function selectSection(id: SectionID) {
    if (id !== activeSection && sectionDirty && !confirm("You have unsaved changes in this section. Switch sections and discard them?")) {
      return;
    }
    activeSection = id;
    sectionDirty = false;
    mobileMenuOpen = false;
    statusMsg = "";
    errorMsg = "";
    onSectionChange?.(id);
    if (id === "oidc") loadOIDC();
    if (id === "homeassistant") loadHA();
    if (id === "icons") loadIcons();
    if (id === "users") loadUsers();
    if (id === "audit") loadAudit();
    if (id === "css") setTimeout(mountCSSEditor, 0);
  }

  function requestCloseSettings() {
    if (sectionDirty && !confirm("You have unsaved changes. Close Settings and discard them?")) {
      return;
    }
    onClose();
  }

  function formatAuditTime(raw: string): string {
    if (!raw) return "";
    const d = new Date(raw);
    return Number.isNaN(d.getTime()) ? raw : d.toLocaleString();
  }

  const discoverySampleYAML = `discovery:
  docker:
    - name: local
      socket: /var/run/docker.sock
      include_stats: true
  kubernetes:
    - name: homelab-k3s
      # Leave api_server & kubeconfig empty when running in-cluster (ServiceAccount),
      # or point to a kubeconfig / api_server + \${secret:k8s_token}.
      namespaces: [default, media]
  # For Moorage, mount ONLY Moorage's read-only MOORAGE_WIDGET_SOCKET (never admin moorage.sock),
  # or use HTTP with a scoped widget token:
  moorage:
    socket: /run/moorage/widget.sock
    # url: http://moorage:5080
    # token: \${secret:moorage_widget_token}`;

  async function loadSecretsList() {
    try {
      const res = await api<{ keys: string[] }>("/api/admin/secrets");
      secretKeys = res.keys || [];
    } catch {
      secretKeys = [];
    }
  }

  async function loadOIDC() {
    try {
      const d = await api<OIDCSettingsPayload>("/api/admin/auth/oidc");
      oidcEnabled = d.enabled;
      oidcDisplayName = d.display_name || "SSO (OIDC)";
      oidcIssuer = d.issuer || "";
      oidcClientID = d.client_id || "";
      oidcRedirectURL = d.redirect_url || "";
      oidcGroupsClaim = d.groups_claim || "groups";
      oidcAllowedGroups = (d.allowed_groups || []).join(", ");
      oidcAdminGroups = (d.admin_groups || []).join(", ");
      oidcEditorGroups = (d.editor_groups || []).join(", ");
      oidcCABundle = d.ca_bundle || "";
      oidcAutoRedirect = d.auto_redirect;
      oidcHideLocal = d.hide_local;
      oidcHasSecret = d.has_client_secret;
      oidcSecretRef = d.client_secret_ref || "";
      oidcSecretMode = d.has_client_secret ? "keep" : "new";
      sectionDirty = false;
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "Failed to load OIDC settings";
    }
  }

  function applyOIDCPreset(kind: "authentik" | "authelia" | "pocketid" | "keycloak" | "custom") {
    oidcGroupsClaim = "groups";
    if (kind === "authentik") {
      oidcDisplayName = "Continue with Authentik";
      if (!oidcIssuer) oidcIssuer = "https://auth.example.com/application/o/deck/";
    } else if (kind === "authelia") {
      oidcDisplayName = "Continue with Authelia";
      if (!oidcIssuer) oidcIssuer = "https://auth.example.com";
    } else if (kind === "pocketid") {
      oidcDisplayName = "Continue with Pocket ID";
      if (!oidcIssuer) oidcIssuer = "https://id.example.com";
    } else if (kind === "keycloak") {
      oidcDisplayName = "Continue with Keycloak";
      if (!oidcIssuer) oidcIssuer = "https://kc.example.com/realms/homelab";
    } else {
      oidcDisplayName = "Continue with SSO";
    }
  }

  async function saveOIDC(ev: Event) {
    ev.preventDefault();
    oidcBusy = true;
    errorMsg = "";
    statusMsg = "";
    try {
      let secretRef = "";
      if (oidcSecretMode === "existing") secretRef = oidcSecretRef;
      else if (oidcSecretMode === "new" && oidcNewSecretVal.trim()) {
        const res = await api<{ ref: string }>("/api/admin/secrets", {
          method: "POST",
          body: JSON.stringify({ key: oidcNewSecretName.trim() || "oidc_client_secret", value: oidcNewSecretVal.trim() }),
        });
        secretRef = res.ref;
        await loadSecretsList();
      }
      const splitCSV = (s: string) => s.split(",").map((v) => v.trim()).filter(Boolean);
      await api("/api/admin/auth/oidc", {
        method: "PUT",
        body: JSON.stringify({
          revision,
          enabled: oidcEnabled,
          display_name: oidcDisplayName,
          issuer: oidcIssuer,
          client_id: oidcClientID,
          client_secret_ref: secretRef,
          clear_client_secret: oidcSecretMode === "clear",
          redirect_url: oidcRedirectURL,
          groups_claim: oidcGroupsClaim || "groups",
          allowed_groups: splitCSV(oidcAllowedGroups),
          admin_groups: splitCSV(oidcAdminGroups),
          editor_groups: splitCSV(oidcEditorGroups),
          ca_bundle: oidcCABundle,
          auto_redirect: oidcAutoRedirect,
          hide_local: oidcHideLocal,
        }),
      });
      statusMsg = "OIDC settings saved and provider cache refreshed.";
      sectionDirty = false;
      onUpdated();
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "Failed to save OIDC settings";
    } finally {
      oidcBusy = false;
    }
  }

  async function testOIDCDiscovery() {
    oidcTestResult = null;
    oidcBusy = true;
    try {
      const res = await api<{ ok: boolean; discovery: { issuer?: string; authorization_endpoint?: string } }>("/api/admin/auth/oidc/test", {
        method: "POST",
        body: JSON.stringify({ issuer: oidcIssuer, ca_bundle: oidcCABundle }),
      });
      oidcTestResult = {
        ok: true,
        msg: `Discovery OK · issuer=${res.discovery?.issuer || oidcIssuer}`,
      };
    } catch (e) {
      oidcTestResult = { ok: false, msg: e instanceof Error ? e.message : "Discovery failed" };
    } finally {
      oidcBusy = false;
    }
  }

  async function loadHA() {
    try {
      const d = await api<HASettingsPayload>("/api/admin/integrations/home-assistant");
      haURL = d.url || "";
      haCABundle = d.ca_bundle || "";
      haHasToken = d.has_token;
      haTokenRef = d.token_ref || "";
      haTokenMode = d.has_token ? "keep" : "new";
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "Failed to load Home Assistant settings";
    }
  }

  async function testHA() {
    haTestResult = null;
    haBusy = true;
    try {
      const res = await api<{ ok: boolean; location_name?: string; version?: string }>("/api/admin/integrations/home-assistant/test", {
        method: "POST",
        body: JSON.stringify({
          url: haURL,
          token_ref: haTokenMode === "existing" ? haTokenRef : "",
          ephemeral_token: haTokenMode === "new" ? haNewTokenVal : "",
          ca_bundle: haCABundle,
        }),
      });
      haTestResult = { ok: true, msg: `Connected to "${res.location_name || "Home Assistant"}" (v${res.version || "?"})` };
    } catch (e) {
      haTestResult = { ok: false, msg: e instanceof Error ? e.message : "Home Assistant connection failed" };
    } finally {
      haBusy = false;
    }
  }

  async function saveHA(ev: Event) {
    ev.preventDefault();
    haBusy = true;
    errorMsg = "";
    statusMsg = "";
    try {
      let tokRef = "";
      if (haTokenMode === "existing") tokRef = haTokenRef;
      else if (haTokenMode === "new" && haNewTokenVal.trim()) {
        const res = await api<{ ref: string }>("/api/admin/secrets", {
          method: "POST",
          body: JSON.stringify({ key: haNewTokenName.trim() || "ha_token", value: haNewTokenVal.trim() }),
        });
        tokRef = res.ref;
        await loadSecretsList();
      }
      await api("/api/admin/integrations/home-assistant", {
        method: "PUT",
        body: JSON.stringify({
          revision,
          url: haURL,
          token_ref: tokRef,
          clear_token: haTokenMode === "clear",
          ca_bundle: haCABundle,
        }),
      });
      statusMsg = "Home Assistant integration saved.";
      sectionDirty = false;
      onUpdated();
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "Failed to save Home Assistant integration";
    } finally {
      haBusy = false;
    }
  }

  async function loadIcons() {
    try {
      const res = await api<{ icons: CustomIconInfo[] }>("/api/admin/icons");
      iconsList = res.icons || [];
    } catch {
      iconsList = [];
    }
  }

  async function uploadIconFromSettings(file: File | null | undefined) {
    if (!file) return;
    iconUploading = true;
    errorMsg = "";
    try {
      const fd = new FormData();
      fd.append("file", file);
      await api("/api/admin/icons", { method: "POST", body: fd });
      statusMsg = `Uploaded ${file.name}.`;
      await loadIcons();
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "Icon upload failed";
    } finally {
      iconUploading = false;
    }
  }

  async function deleteIcon(name: string) {
    try {
      await api(`/api/admin/icons/${encodeURIComponent(name)}`, { method: "DELETE" });
      await loadIcons();
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "Failed to delete icon";
    }
  }

  async function saveAppearance() {
    errorMsg = "";
    statusMsg = "";
    try {
      const selectedPack = THEME_PACKS.find((p) => p.id === pack);
      const btnRadius = Math.max(2, Math.round(radiusPx * 0.67));
      const tokens = {
        ...(selectedPack?.tokens || {}),
        "--compass": accent,
        "--radius-card": `${radiusPx}px`,
        "--radius-btn": `${btnRadius}px`,
        "--grid-gap": `${gapPx}px`,
      };
      await api("/api/theme", {
        method: "PUT",
        body: JSON.stringify({
          revision,
          theme: { preset, mode, pack, accent, radius: `${radiusPx}px`, low_power: lowPower, tokens },
        }),
      });
      statusMsg = "Theme settings saved.";
      sectionDirty = false;
      onUpdated();
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "Failed to update theme";
    }
  }

  async function loadCustomCSS() {
    const res = await fetch("/api/custom.css");
    const txt = await res.text();
    if (cssView) {
      cssView.dispatch({ changes: { from: 0, to: cssView.state.doc.length, insert: txt } });
    }
    sectionDirty = false;
  }

  async function saveCustomCSS() {
    if (!cssView) return;
    errorMsg = "";
    statusMsg = "";
    try {
      await api("/api/custom.css", {
        method: "PUT",
        body: JSON.stringify({ css: cssView.state.doc.toString() }),
      });
      statusMsg = "custom.css saved & hot-reloaded.";
      sectionDirty = false;
      onUpdated();
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "Failed to save custom.css";
    }
  }

  function mountCSSEditor() {
    if (!cssHost || cssView) return;
    cssView = new EditorView({
      state: EditorState.create({
        doc: "/* loading custom.css... */",
        extensions: [
          lineNumbers(),
          cssLang(),
          EditorView.updateListener.of((u) => {
            if (u.docChanged) sectionDirty = true;
          }),
          EditorView.theme({
            "&": { height: "380px", backgroundColor: "var(--well)", color: "var(--foam)", fontFamily: "var(--font-mono)", fontSize: "13px" },
          }),
        ],
      }),
      parent: cssHost,
    });
    loadCustomCSS();
  }

  async function runImportPreview() {
    if (!importFile) return;
    errorMsg = "";
    const fd = new FormData();
    fd.append("source", importSource);
    fd.append("file", importFile);
    try {
      importReport = await api("/api/admin/import/preview", { method: "POST", body: fd });
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "Import preview failed";
    }
  }

  async function applyImport(applyMode: "merge" | "replace") {
    if (!importFile) return;
    const fd = new FormData();
    fd.append("source", importSource);
    fd.append("mode", applyMode);
    fd.append("file", importFile);
    try {
      await api("/api/admin/import/apply", { method: "POST", body: fd });
      statusMsg = `Imported successfully (${applyMode}).`;
      onUpdated();
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "Import failed";
    }
  }

  async function downloadBackup() {
    errorMsg = "";
    const res = await fetch("/api/admin/backup/export", {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json", "X-Deck-CSRF": getCSRFCookie() },
      body: JSON.stringify({ passphrase: backupPassphrase }),
    });
    if (!res.ok) {
      errorMsg = "Backup export failed";
      return;
    }
    const blob = await res.blob();
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = "deck-backup.tar.gz";
    a.click();
  }

  async function previewBackup() {
    if (!restoreFile) return;
    const fd = new FormData();
    fd.append("file", restoreFile);
    restorePreview = await api("/api/admin/backup/preview", { method: "POST", body: fd });
  }

  async function restoreBackup() {
    if (!restoreFile) return;
    const fd = new FormData();
    fd.append("file", restoreFile);
    fd.append("passphrase", backupPassphrase);
    await api("/api/admin/backup/restore", { method: "POST", body: fd });
    statusMsg = "Backup restored.";
    onUpdated();
  }

  async function loadUsers() {
    users = (await api("/api/admin/users")) || [];
    if (passkeysEnabled) {
      try {
        passkeys = (await api<PasskeyInfo[]>("/api/auth/passkey")) || [];
      } catch {
        passkeys = [];
      }
    }
  }

  let passkeys = $state<PasskeyInfo[]>([]);
  let newPasskeyName = $state("");
  let passkeyBusy = $state(false);

  async function addPasskey(ev: Event) {
    ev.preventDefault();
    passkeyBusy = true;
    errorMsg = "";
    try {
      await registerPasskey(newPasskeyName);
      newPasskeyName = "";
      statusMsg = "Passkey registered on this account.";
      passkeys = (await api<PasskeyInfo[]>("/api/auth/passkey")) || [];
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "Failed to register passkey";
    } finally {
      passkeyBusy = false;
    }
  }

  async function deletePasskey(id: string) {
    await api(`/api/auth/passkey/${encodeURIComponent(id)}`, { method: "DELETE" });
    statusMsg = "Passkey removed.";
    passkeys = passkeys.filter((p) => p.id !== id);
  }

  async function createUser(ev: Event) {
    ev.preventDefault();
    errorMsg = "";
    statusMsg = "";
    try {
      await api("/api/admin/users", {
        method: "POST",
        body: JSON.stringify({ username: newUsername, role: newUserRole, password: newUserPass }),
      });
      newUsername = "";
      newUserPass = "";
      statusMsg = "User created.";
      await loadUsers();
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "Failed to create user";
    }
  }

  async function deleteUser(username: string) {
    if (!confirm(`Delete local user "${username}"?`)) return;
    errorMsg = "";
    statusMsg = "";
    try {
      await api(`/api/admin/users/${encodeURIComponent(username)}`, { method: "DELETE" });
      statusMsg = `User ${username} deleted.`;
      await loadUsers();
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "Failed to delete user";
    }
  }

  async function rotateSessions() {
    if (!confirm("Rotate the session signing key? This immediately logs out all signed-in users across all devices.")) {
      return;
    }
    await api("/api/admin/sessions/rotate", { method: "POST" });
    statusMsg = "All active sessions rotated.";
  }

  async function loadAudit() {
    auditEvents = (await api("/api/admin/audit")) || [];
  }

  onMount(() => {
    loadSecretsList();
    if (activeSection === "oidc") loadOIDC();
    if (activeSection === "homeassistant") loadHA();
    if (activeSection === "icons") loadIcons();
    if (activeSection === "users") loadUsers();
    if (activeSection === "audit") loadAudit();
    if (activeSection === "css") setTimeout(mountCSSEditor, 0);
    return () => cssView?.destroy();
  });

  $effect(() => {
    if (initialSection && initialSection !== activeSection) {
      activeSection = initialSection;
      if (initialSection === "oidc") loadOIDC();
      if (initialSection === "homeassistant") loadHA();
      if (initialSection === "icons") loadIcons();
      if (initialSection === "users") loadUsers();
      if (initialSection === "audit") loadAudit();
      if (initialSection === "css") setTimeout(mountCSSEditor, 0);
    }
  });
</script>

<div class="settings-page" role="dialog" aria-modal="true" aria-label="Deck Settings" use:dismiss={{ close: onClose, escOnly: true, guard: true }}>
  <header class="sp-topbar">
    <div style="display:flex;align-items:center;gap:12px;">
      <button type="button" class="btn btn-secondary" onclick={requestCloseSettings}>← Back to dashboard</button>
      <strong>Deck Settings</strong>
      {#if sectionDirty}
        <span class="ro-pill" style="background:rgba(227,160,8,0.16);color:var(--warn, #e3a008);">Unsaved changes</span>
      {/if}
      <button type="button" class="btn btn-ghost mobile-nav-btn" onclick={() => (mobileMenuOpen = !mobileMenuOpen)}>Menu ▾</button>
    </div>
    {#if readOnly}
      <span class="ro-pill">Read-only configuration mount</span>
    {/if}
  </header>

  <div class="sp-body">
    <aside class="sp-sidebar" class:open={mobileMenuOpen}>
      <input class="input" bind:value={sidebarQuery} placeholder="Search settings..." aria-label="Filter settings sections" />
      <nav class="sp-nav">
        {#each filteredNav as grp}
          <div class="sp-nav-group">
            <div class="sp-nav-lbl">{grp.group}</div>
            {#each grp.items as item}
              <button
                type="button"
                class="sp-nav-item"
                class:active={activeSection === item.id}
                onclick={() => selectSection(item.id)}
              >
                <span>{item.label}</span>
              </button>
            {/each}
          </div>
        {/each}
      </nav>
    </aside>

    <main
      class="sp-content"
      oninput={() => { if (["theme", "oidc", "homeassistant"].includes(activeSection)) sectionDirty = true; }}
      onchange={() => { if (["theme", "oidc", "homeassistant"].includes(activeSection)) sectionDirty = true; }}
    >
      <div class="sp-inner">
        {#if statusMsg}<div class="ok-box">{statusMsg}</div>{/if}
        {#if errorMsg}<div class="err-box">{errorMsg}</div>{/if}

        {#if activeSection === "theme"}
          <div class="sec-head">
            <h2>Theme & Colors</h2>
            <p>Pick a density preset, built-in theme pack, or custom accent color. Changes apply across all boards.</p>
          </div>

          <section class="card sec-card">
            <h3>Layout Density & Color Mode</h3>
            <div class="row-2">
              <label class="f">
                <span>Density Preset</span>
                <select class="input" bind:value={preset}>
                  <option value="calm">Calm (Default — balanced air)</option>
                  <option value="dense">Dense (Compact Glance-style)</option>
                  <option value="backdrop">Backdrop (Translucent glass cards)</option>
                </select>
              </label>
              <label class="f">
                <span>Color Mode</span>
                <select class="input" bind:value={mode}>
                  <option value="dark">Dark (deep-water)</option>
                  <option value="light">Light (sailcloth)</option>
                  <option value="system">System</option>
                </select>
              </label>
            </div>
          </section>

          <section class="card sec-card">
            <h3>Theme Gallery Pack</h3>
            <p class="hint">Select a palette pack, then fine-tune your accent hex below.</p>
            <div class="pack-grid">
              {#each THEME_PACKS as tp}
                <button type="button" class="card pack-btn" class:selected={pack === tp.id} onclick={() => { pack = tp.id; accent = tp.accent; mode = tp.mode; sectionDirty = true; }}>
                  <span class="swatch" style={`background:${tp.accent}`}></span>
                  <div style="text-align:left;">
                    <strong>{tp.name}</strong>
                    <div class="hint">{tp.description}</div>
                  </div>
                </button>
              {/each}
            </div>
            <div class="row-2" style="margin-top:8px;">
              <label class="f">
                <span>Accent Color</span>
                <div style="display:flex;align-items:center;gap:8px;">
                  <input
                    type="color"
                    value={/^#[0-9a-f]{6}$/i.test(accent) ? accent : "#2CC5C0"}
                    oninput={(e) => { accent = (e.currentTarget as HTMLInputElement).value; sectionDirty = true; }}
                    aria-label="Accent color picker"
                    style="width:42px;height:36px;padding:2px;border-radius:6px;border:1px solid var(--rope-strong);background:transparent;cursor:pointer;"
                  />
                  <input class="input mono" bind:value={accent} placeholder="#2CC5C0" />
                </div>
              </label>
              <label class="check-line"><input type="checkbox" bind:checked={lowPower} /> Low-power UI (disable backdrop blur & flip animations)</label>
            </div>
            <div class="row-2" style="margin-top:8px;">
              <label class="f">
                <span>Card Corner Radius <span class="mono" style="color:var(--compass-text);">{radiusPx}px</span></span>
                <input
                  type="range"
                  min="0"
                  max="24"
                  step="1"
                  bind:value={radiusPx}
                  oninput={() => { sectionDirty = true; }}
                  aria-label="Card corner radius"
                />
              </label>
              <label class="f">
                <span>Grid Tile Spacing <span class="mono" style="color:var(--compass-text);">{gapPx}px</span></span>
                <input
                  type="range"
                  min="4"
                  max="24"
                  step="1"
                  bind:value={gapPx}
                  oninput={() => { sectionDirty = true; }}
                  aria-label="Grid tile spacing"
                />
              </label>
            </div>
            <div>
              <button class="btn btn-primary" disabled={readOnly} onclick={saveAppearance}>Save Theme Settings</button>
            </div>
          </section>

        {:else if activeSection === "css"}
          <div class="sec-head">
            <h2>Custom CSS</h2>
            <p>Stored at <code class="mono">/data/custom.css</code> with live hot-reload. Append <code class="mono">?nocss=1</code> to recover safely from broken rules.</p>
          </div>
          <section class="card sec-card">
            <div style="display:flex;justify-content:space-between;align-items:center;">
              <span class="hint">Supports <code class="mono">[data-mode="dark"]</code>, <code class="mono">[data-preset="backdrop"]</code>, and <code class="mono">body .tile</code> overrides.</span>
              <button class="btn btn-primary" disabled={readOnly} onclick={saveCustomCSS}>Save custom.css</button>
            </div>
            <div bind:this={cssHost} class="css-box"></div>
          </section>

        {:else if activeSection === "oidc"}
          <div class="sec-head">
            <h2>OIDC / SSO Authentication</h2>
            <p>Connect Authentik, Authelia, Pocket ID, or Keycloak with zero-DB JIT group mapping.</p>
          </div>
          <form class="card sec-card" onsubmit={saveOIDC}>
            <div class="preset-bar">
              <span class="hint">Quick Provider Presets:</span>
              <button type="button" class="btn btn-secondary" onclick={() => applyOIDCPreset("authentik")}>Authentik</button>
              <button type="button" class="btn btn-secondary" onclick={() => applyOIDCPreset("authelia")}>Authelia</button>
              <button type="button" class="btn btn-secondary" onclick={() => applyOIDCPreset("pocketid")}>Pocket ID</button>
              <button type="button" class="btn btn-secondary" onclick={() => applyOIDCPreset("keycloak")}>Keycloak</button>
            </div>

            <div class="cb-box">
              <span class="hint">Redirect URI to paste in your IdP:</span>
              <code class="mono cb-uri">{callbackURI}</code>
              <button type="button" class="btn btn-ghost" onclick={() => navigator.clipboard?.writeText(callbackURI)}>Copy</button>
            </div>

            <label class="check-line"><input type="checkbox" bind:checked={oidcEnabled} /> Enable OIDC Single Sign-On</label>

            <div class="row-2">
              <label class="f"><span>Issuer URL</span><input class="input" bind:value={oidcIssuer} placeholder="https://auth.example.com/application/o/deck/" /></label>
              <label class="f"><span>Button Display Name</span><input class="input" bind:value={oidcDisplayName} placeholder="Continue with Authentik" /></label>
              <label class="f"><span>Client ID</span><input class="input mono" bind:value={oidcClientID} /></label>
              <label class="f"><span>Override Redirect URL (optional)</span><input class="input" bind:value={oidcRedirectURL} placeholder={callbackURI} /></label>
            </div>

            <div class="sec-subbox">
              <span class="hint">Client Secret (stored safely in <code class="mono">secrets.yaml</code>)</span>
              <div class="radio-row">
                {#if oidcHasSecret}<label><input type="radio" bind:group={oidcSecretMode} value="keep" /> Keep current (<code class="mono">{oidcSecretRef}</code>)</label>{/if}
                <label><input type="radio" bind:group={oidcSecretMode} value="existing" /> Pick existing key</label>
                <label><input type="radio" bind:group={oidcSecretMode} value="new" /> Set new key</label>
                <label><input type="radio" bind:group={oidcSecretMode} value="clear" /> Clear (public PKCE client)</label>
              </div>
              {#if oidcSecretMode === "existing"}
                <select class="input mono" bind:value={oidcSecretRef}>
                  <option value="">-- Select secret --</option>
                  {#each secretKeys as sk}
                    <option value={`\${secret:${sk}}`}>${`{secret:${sk}}`}</option>
                  {/each}
                </select>
              {:else if oidcSecretMode === "new"}
                <div class="row-2">
                  <input class="input mono" bind:value={oidcNewSecretName} placeholder="oidc_client_secret" />
                  <input class="input" type="password" bind:value={oidcNewSecretVal} placeholder="Client Secret" />
                </div>
              {/if}
            </div>

            <div class="row-2">
              <label class="f"><span>Groups Claim</span><input class="input mono" bind:value={oidcGroupsClaim} /></label>
              <label class="f"><span>Allowed Groups (comma-separated)</span><input class="input" bind:value={oidcAllowedGroups} placeholder="homelab-users, family" /></label>
              <label class="f"><span>Admin Groups</span><input class="input" bind:value={oidcAdminGroups} placeholder="deck-admins" /></label>
              <label class="f"><span>Editor Groups</span><input class="input" bind:value={oidcEditorGroups} placeholder="deck-editors" /></label>
            </div>

            <label class="f"><span>Custom CA Bundle Path (for self-signed IdP TLS, optional)</span><input class="input mono" bind:value={oidcCABundle} placeholder="/data/ca.crt" /></label>

            <div class="row-2">
              <label class="check-line"><input type="checkbox" bind:checked={oidcAutoRedirect} /> Auto-redirect to IdP on Sign In</label>
              <label class="check-line"><input type="checkbox" bind:checked={oidcHideLocal} /> Hide local password form (break-glass: <code class="mono">?local=1</code>)</label>
            </div>

            {#if oidcTestResult}
              <div class={oidcTestResult.ok ? "ok-box" : "err-box"}>{oidcTestResult.msg}</div>
            {/if}

            <div style="display:flex;gap:10px;flex-wrap:wrap;">
              <button type="button" class="btn btn-secondary" disabled={oidcBusy || !oidcIssuer} onclick={testOIDCDiscovery}>Test Discovery</button>
              <button type="submit" class="btn btn-primary" disabled={oidcBusy || readOnly}>Save OIDC Settings</button>
            </div>
          </form>

        {:else if activeSection === "homeassistant"}
          <div class="sec-head">
            <h2>Home Assistant Integration</h2>
            <p>Configure one server-side Long-Lived Access Token so Deck can display live entity states and trigger lights, switches, or scenes.</p>
          </div>
          <form class="card sec-card" onsubmit={saveHA}>
            <div class="row-2">
              <label class="f"><span>Home Assistant URL</span><input class="input" bind:value={haURL} placeholder="http://homeassistant.local:8123" /></label>
              <label class="f"><span>Custom CA Bundle Path (optional)</span><input class="input mono" bind:value={haCABundle} placeholder="/data/ha-ca.crt" /></label>
            </div>
            <div class="sec-subbox">
              <span class="hint">Long-Lived Access Token (from HA Profile → Security → Long-lived access tokens)</span>
              <div class="radio-row">
                {#if haHasToken}<label><input type="radio" bind:group={haTokenMode} value="keep" /> Keep current (<code class="mono">{haTokenRef}</code>)</label>{/if}
                <label><input type="radio" bind:group={haTokenMode} value="existing" /> Pick from secrets.yaml</label>
                <label><input type="radio" bind:group={haTokenMode} value="new" /> Paste new token</label>
                <label><input type="radio" bind:group={haTokenMode} value="clear" /> Disconnect</label>
              </div>
              {#if haTokenMode === "existing"}
                <select class="input mono" bind:value={haTokenRef}>
                  <option value="">-- Select secret --</option>
                  {#each secretKeys as sk}
                    <option value={`\${secret:${sk}}`}>${`{secret:${sk}}`}</option>
                  {/each}
                </select>
              {:else if haTokenMode === "new"}
                <div class="row-2">
                  <input class="input mono" bind:value={haNewTokenName} placeholder="ha_token" />
                  <input class="input" type="password" bind:value={haNewTokenVal} placeholder="eyJhbGciOi..." />
                </div>
              {/if}
            </div>
            {#if haTestResult}
              <div class={haTestResult.ok ? "ok-box" : "err-box"}>{haTestResult.msg}</div>
            {/if}
            <div style="display:flex;gap:10px;flex-wrap:wrap;">
              <button type="button" class="btn btn-secondary" disabled={haBusy || !haURL} onclick={testHA}>Test Connection</button>
              <button type="submit" class="btn btn-primary" disabled={haBusy || readOnly}>Save Integration</button>
            </div>
          </form>

        {:else if activeSection === "icons"}
          <div class="sec-head">
            <h2>Icons Library</h2>
            <p>Upload custom `.svg`, `.png`, `.webp`, or `.ico` icons (max 512 KB) to <code class="mono">/data/icons/</code>. All icons are automatically included in backups.</p>
          </div>
          <section class="card sec-card">
            <label class="upload-box">
              <input
                type="file"
                accept=".svg,.png,.webp,.ico,image/svg+xml,image/png,image/webp,image/x-icon"
                style="display:none"
                onchange={(e) => uploadIconFromSettings((e.currentTarget as HTMLInputElement).files?.[0])}
              />
              <span>{iconUploading ? "Uploading..." : "Click to choose an icon file (.svg, .png, .webp, .ico)"}</span>
            </label>
            <h3 style="margin:8px 0 6px;font-size:14px;">Uploaded Custom Icons ({customIcons.length})</h3>
            <div class="icons-gallery">
              {#each customIcons as ic}
                <div class="card icon-tile">
                  <img src={ic.url} alt="" width="28" height="28" />
                  <span class="mono" title={ic.name}>{ic.name}</span>
                  <button type="button" class="btn btn-danger" onclick={() => deleteIcon(ic.name)} aria-label={`Delete ${ic.name}`}>×</button>
                </div>
              {:else}
                <p class="hint">No custom icons uploaded yet.</p>
              {/each}
            </div>
            <h3 style="margin:14px 0 6px;font-size:14px;">Cached CDN &amp; MDI Icons ({cachedIcons.length})</h3>
            <div class="icons-gallery">
              {#each cachedIcons as ic}
                <div class="card icon-tile">
                  <img src={ic.url} alt="" width="28" height="28" />
                  <span class="mono" title={ic.name}>{ic.name}</span>
                  <button type="button" class="btn btn-danger" onclick={() => deleteIcon(ic.name)} aria-label={`Delete ${ic.name}`}>×</button>
                </div>
              {:else}
                <p class="hint">No cached CDN/MDI icons on disk yet.</p>
              {/each}
            </div>
          </section>

        {:else if activeSection === "import"}
          <div class="sec-head">
            <h2>Import Configuration</h2>
            <p>Migrate from Homepage, Homarr (JSON/SQLite), Glance, Dashy, Heimdall, or browser bookmarks HTML with a dry-run preview.</p>
          </div>
          <section class="card sec-card">
            <div class="row-2">
              <select class="input" bind:value={importSource}>
                <option value="auto">Auto-detect</option>
                <option value="homepage">Homepage</option>
                <option value="homarr">Homarr (JSON / SQLite)</option>
                <option value="glance">Glance (glance.yml)</option>
                <option value="dashy">Dashy (conf.yml)</option>
                <option value="heimdall">Heimdall (app.sqlite)</option>
                <option value="bookmarks">Bookmarks HTML</option>
              </select>
              <input type="file" onchange={(e) => (importFile = (e.currentTarget as HTMLInputElement).files?.[0] || null)} />
            </div>
            <div>
              <button class="btn btn-secondary" disabled={!importFile} onclick={runImportPreview}>Run Dry-Run Preview</button>
            </div>
            {#if importReport}
              <div class="report-box">
                <div>Detected <strong>{importReport.source}</strong>: {importReport.detected_boards} board(s), {importReport.imported_groups} groups, {importReport.imported_items} items.</div>
                {#if importReport.unsupported?.length}
                  <div class="hint">Unsupported widgets downgraded to links: {importReport.unsupported.join(", ")}</div>
                {/if}
                <pre class="mono preview-yaml">{importReport.preview_yaml}</pre>
                <div style="display:flex;gap:8px;">
                  <button class="btn btn-secondary" disabled={readOnly} onclick={() => applyImport("merge")}>Merge into Board</button>
                  <button class="btn btn-danger" disabled={readOnly} onclick={() => applyImport("replace")}>Replace (auto .bak)</button>
                </div>
              </div>
            {/if}
          </section>

        {:else if activeSection === "backup"}
          <div class="sec-head">
            <h2>Backup & Restore</h2>
            <p>Export <code class="mono">deck.yaml</code>, includes, <code class="mono">custom.css</code>, local icons, and optionally AES-256 encrypted <code class="mono">secrets.yaml</code>.</p>
          </div>
          <section class="card sec-card">
            <label class="f"><span>Optional Encryption Passphrase</span><input class="input" type="password" bind:value={backupPassphrase} /></label>
            <div><button class="btn btn-primary" onclick={downloadBackup}>Download Backup Bundle (.tar.gz)</button></div>
            <hr style="border-color:var(--rope-strong);width:100%;" />
            <input type="file" accept=".tar.gz,.tgz" onchange={(e) => (restoreFile = (e.currentTarget as HTMLInputElement).files?.[0] || null)} />
            <div style="display:flex;gap:8px;">
              <button class="btn btn-secondary" disabled={!restoreFile} onclick={previewBackup}>Preview Bundle</button>
              <button class="btn btn-danger" disabled={!restoreFile || readOnly} onclick={restoreBackup}>Restore Bundle</button>
            </div>
            {#if restorePreview}
              <div class="hint mono">{restorePreview.files.join(", ")}</div>
            {/if}
          </section>

        {:else if activeSection === "users"}
          <div class="sec-head">
            <h2>Users & RBAC</h2>
            <p>Manage local SQLite accounts (<code class="mono">viewer</code>, <code class="mono">editor</code>, <code class="mono">admin</code>) and rotate signing keys.</p>
          </div>
          <section class="card sec-card">
            <form class="row-2" onsubmit={createUser}>
              <input class="input" bind:value={newUsername} placeholder="Username" required />
              <select class="input" bind:value={newUserRole}>
                <option value="viewer">viewer</option>
                <option value="editor">editor</option>
                <option value="admin">admin</option>
              </select>
              <input class="input" type="password" bind:value={newUserPass} placeholder="Password (min 8)" minlength="8" required />
              <button class="btn btn-primary" type="submit">Add User</button>
            </form>
            <div><button class="btn btn-secondary" onclick={rotateSessions}>Rotate Session Signing Key (Log Out All)</button></div>
            {#each users as u}
              <div class="list-item card">
                <span>{u.username}</span>
                <div style="display:flex;align-items:center;gap:8px;">
                  <span class="mono">{u.role}</span>
                  <button type="button" class="btn btn-ghost" onclick={() => deleteUser(u.username)}>Delete</button>
                </div>
              </div>
            {:else}
              {#if !localUsersEnabled}
                <p class="hint">
                  Local SQLite multi-user accounts are currently disabled (Zero-DB mode). To enable them, set
                  <code class="mono">auth.local_users_enabled: true</code> in <code class="mono">deck.yaml</code>
                  (or add a user above to initialize <code class="mono">deck.db</code>).
                </p>
              {:else}
                <p class="hint">No local SQLite user accounts configured yet.</p>
              {/if}
            {/each}
          </section>

          <section class="card sec-card" style="margin-top:12px;">
            <h3 style="margin:0 0 6px;font-size:15px;">Your Passkeys (WebAuthn)</h3>
            {#if !passkeysEnabled}
              <p class="hint">Passkeys are disabled. Set <code class="mono">auth.passkeys_enabled: true</code> in <code class="mono">deck.yaml</code> to enable WebAuthn login.</p>
            {:else}
              <form class="row-2" onsubmit={addPasskey}>
                <input class="input" bind:value={newPasskeyName} placeholder="Device name (e.g. YubiKey / MacBook)" />
                <button class="btn btn-primary" type="submit" disabled={passkeyBusy}>
                  {passkeyBusy ? "Waiting for key..." : "Register Passkey"}
                </button>
              </form>
              {#each passkeys as pk}
                <div class="list-item card">
                  <span>{pk.name || "Passkey"} <small class="mono" style="color:var(--haze);">({pk.id.slice(0, 12)}...)</small></span>
                  <button type="button" class="btn btn-ghost" onclick={() => deletePasskey(pk.id)}>Delete</button>
                </div>
              {:else}
                <p class="hint">No passkeys registered for your current account yet.</p>
              {/each}
            {/if}
          </section>

        {:else if activeSection === "audit"}
          <div class="sec-head">
            <h2>Audit Log</h2>
            <p>Recent logins, layout saves, widget actions, and config updates.</p>
          </div>
          <section class="card sec-card">
            {#each auditEvents as ev}
              <div class="list-item card mono" style="font-size:12px;">
                <span>{formatAuditTime(ev.ts)} · {ev.actor} · {ev.action} {ev.target}</span>
                <span style="color:var(--haze);">{ev.detail}</span>
              </div>
            {:else}
              <p class="hint">No audit entries recorded yet.</p>
            {/each}
          </section>

        {:else if activeSection === "dockermoorage"}
          <div class="sec-head">
            <h2>Docker Discovery & Moorage</h2>
            <p>Connect via a read-only Docker socket proxy (note: bind-mounting <code class="mono">/var/run/docker.sock:ro</code> does not enforce API read-only access) or Moorage's dedicated <code class="mono">MOORAGE_WIDGET_SOCKET</code>, then configure <code class="mono">discovery:</code> in <code class="mono">deck.yaml</code>.</p>
          </div>
          <section class="card sec-card">
            <p class="hint">Container labels supported: <code class="mono">deck.*</code>, <code class="mono">homepage.*</code>, <code class="mono">glance.*</code>, and <code class="mono">traefik.http.routers.*</code>.</p>
            <p class="hint">Widget labels (<code class="mono">deck.widget.*</code>) require explicit opt-in (<code class="mono">allow_widget_labels: true</code>) and never read <code class="mono">secrets.yaml</code>.</p>
            <pre class="mono preview-yaml" style="margin:6px 0;">{discoverySampleYAML}</pre>
            <div style="display:flex;gap:8px;align-items:center;">
              <button
                type="button"
                class="btn btn-secondary"
                onclick={() => { navigator.clipboard?.writeText(discoverySampleYAML); statusMsg = "Discovery YAML snippet copied."; }}
              >
                Copy deck.yaml Snippet
              </button>
              <span class="hint">For Wake-on-LAN buttons inside Docker, run Deck with <code class="mono">network_mode: host</code> or set directed broadcast IP per WoL tile.</span>
            </div>
          </section>
        {/if}
      </div>
    </main>
  </div>
</div>

<style>
  .settings-page {
    position: fixed;
    inset: 0;
    background: var(--deep-water);
    z-index: 55;
    display: flex;
    flex-direction: column;
  }
  .sp-topbar {
    height: 56px;
    padding: 0 20px;
    border-bottom: 1px solid var(--rope-strong);
    background: var(--pier);
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-shrink: 0;
  }
  .ro-pill {
    font-size: 12px;
    padding: 3px 10px;
    border-radius: 999px;
    background: var(--info-wash);
    color: var(--info-text);
  }
  .mobile-nav-btn {
    display: none;
  }
  .sp-body {
    flex: 1;
    display: grid;
    grid-template-columns: 260px 1fr;
    overflow: hidden;
  }
  .sp-sidebar {
    background: var(--pier);
    border-right: 1px solid var(--rope-strong);
    padding: 16px;
    display: flex;
    flex-direction: column;
    gap: 16px;
    overflow: auto;
  }
  .sp-nav {
    display: flex;
    flex-direction: column;
    gap: 16px;
  }
  .sp-nav-group {
    display: flex;
    flex-direction: column;
    gap: 3px;
  }
  .sp-nav-lbl {
    font-size: 11px;
    text-transform: uppercase;
    letter-spacing: 0.05em;
    color: var(--haze);
    font-weight: 600;
    padding: 0 8px 4px;
  }
  .sp-nav-item {
    border: none;
    background: transparent;
    color: var(--mist);
    padding: 8px 10px;
    border-radius: 8px;
    text-align: left;
    cursor: pointer;
    font-size: 13px;
  }
  .sp-nav-item:hover {
    background: var(--rope);
    color: var(--foam);
  }
  .sp-nav-item.active {
    background: var(--compass-wash);
    color: var(--compass-text);
    font-weight: 600;
  }
  .sp-content {
    overflow: auto;
    padding: 28px 32px;
  }
  .sp-inner {
    max-width: 820px;
    margin: 0 auto;
    display: flex;
    flex-direction: column;
    gap: 18px;
  }
  .sec-head h2 {
    margin: 0;
    font-size: 20px;
  }
  .sec-head p {
    margin: 4px 0 0;
    color: var(--haze);
    font-size: 13px;
  }
  .sec-card {
    padding: 18px 20px;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .sec-card h3 {
    margin: 0;
    font-size: 15px;
  }
  .sec-subbox {
    background: var(--well);
    border: 1px solid var(--rope);
    border-radius: 10px;
    padding: 12px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .preset-bar,
  .radio-row,
  .cb-box {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    font-size: 12px;
  }
  .cb-box {
    background: var(--well);
    padding: 8px 12px;
    border-radius: 8px;
  }
  .cb-uri {
    color: var(--compass-text);
    word-break: break-all;
  }
  .row-2 {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
    gap: 10px;
  }
  .f {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 13px;
  }
  .check-line {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 13px;
  }
  .pack-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
    gap: 8px;
  }
  .pack-btn {
    border: 1px solid var(--rope);
    padding: 10px 12px;
    display: flex;
    align-items: center;
    gap: 10px;
    cursor: pointer;
    font-size: 13px;
  }
  .pack-btn.selected {
    border-color: var(--compass);
    box-shadow: 0 0 0 1px var(--compass);
  }
  .swatch {
    width: 18px;
    height: 18px;
    border-radius: 5px;
    flex-shrink: 0;
  }
  .css-box {
    border: 1px solid var(--rope-strong);
    border-radius: 8px;
    overflow: hidden;
  }
  .upload-box {
    border: 1px dashed var(--rope-stronger);
    border-radius: 10px;
    padding: 18px;
    text-align: center;
    cursor: pointer;
    color: var(--mist);
    background: var(--well);
    font-size: 13px;
  }
  .icons-gallery {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(170px, 1fr));
    gap: 8px;
  }
  .icon-tile {
    padding: 8px 10px;
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .icon-tile span {
    font-size: 12px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    flex: 1;
  }
  .preview-yaml {
    max-height: 240px;
    overflow: auto;
    background: var(--well);
    padding: 10px;
    border-radius: 8px;
    font-size: 12px;
  }
  .report-box {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .list-item {
    padding: 8px 12px;
    display: flex;
    justify-content: space-between;
    align-items: center;
  }
  .ok-box {
    padding: 9px 12px;
    border-radius: 8px;
    background: rgba(76, 195, 138, 0.14);
    color: var(--afloat);
    font-size: 13px;
  }
  .err-box {
    padding: 9px 12px;
    border-radius: 8px;
    background: var(--adrift-wash);
    color: var(--adrift-text);
    font-size: 13px;
  }
  .hint {
    font-size: 12px;
    color: var(--haze);
    margin: 0;
  }
  @media (max-width: 820px) {
    .mobile-nav-btn {
      display: inline-flex;
    }
    .sp-body {
      grid-template-columns: 1fr;
    }
    .sp-sidebar {
      display: none;
      border-right: none;
      border-bottom: 1px solid var(--rope-strong);
      max-height: 50vh;
    }
    .sp-sidebar.open {
      display: flex;
    }
    .sp-content {
      padding: 16px;
    }
  }
</style>
