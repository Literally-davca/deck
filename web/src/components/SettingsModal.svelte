<script lang="ts">
  import { onMount, untrack } from "svelte";
  import { EditorState } from "@codemirror/state";
  import { EditorView, lineNumbers } from "@codemirror/view";
  import { css as cssLang } from "@codemirror/lang-css";
  import { api, type ThemeConfig } from "../lib/api";
  import { THEME_PACKS } from "../lib/themes";

  interface Props {
    revision: string;
    theme: ThemeConfig;
    onUpdated: () => void;
    onClose: () => void;
  }

  let { revision, theme, onUpdated, onClose }: Props = $props();

  let tab = $state<"appearance" | "import" | "backup" | "users" | "audit">("appearance");
  let statusMsg = $state("");
  let errorMsg = $state("");

  // Appearance + Custom CSS
  const initTheme = untrack(() => theme);
  let preset = $state(initTheme.preset || "calm");
  let mode = $state(initTheme.mode || "dark");
  let pack = $state(initTheme.pack || "compass-teal");
  let accent = $state(initTheme.accent || "#2CC5C0");
  let lowPower = $state(Boolean(initTheme.low_power));
  let cssHost = $state<HTMLDivElement | null>(null);
  let cssView: EditorView | null = null;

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

  async function saveAppearance() {
    errorMsg = "";
    statusMsg = "";
    try {
      const selectedPack = THEME_PACKS.find((p) => p.id === pack);
      const tokens = { ...(selectedPack?.tokens || {}), "--compass": accent };
      await api("/api/theme", {
        method: "PUT",
        body: JSON.stringify({
          revision,
          theme: { preset, mode, pack, accent, low_power: lowPower, tokens },
        }),
      });
      statusMsg = "Theme settings saved.";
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
      onUpdated();
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "Failed to save custom.css";
    }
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
    const res = await fetch("/api/admin/backup/export", {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-Deck-CSRF": "1" },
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
  }

  async function createUser(ev: Event) {
    ev.preventDefault();
    await api("/api/admin/users", {
      method: "POST",
      body: JSON.stringify({ username: newUsername, role: newUserRole, password: newUserPass }),
    });
    newUsername = "";
    newUserPass = "";
    await loadUsers();
  }

  async function rotateSessions() {
    await api("/api/admin/sessions/rotate", { method: "POST" });
    statusMsg = "All active sessions rotated.";
  }

  async function loadAudit() {
    auditEvents = (await api("/api/admin/audit")) || [];
  }

  onMount(() => {
    if (cssHost) {
      cssView = new EditorView({
        state: EditorState.create({
          doc: "/* loading custom.css... */",
          extensions: [
            lineNumbers(),
            cssLang(),
            EditorView.theme({
              "&": { height: "180px", backgroundColor: "var(--well)", color: "var(--foam)", fontFamily: "var(--font-mono)", fontSize: "12px" },
            }),
          ],
        }),
        parent: cssHost,
      });
      loadCustomCSS();
    }
    return () => cssView?.destroy();
  });
</script>

<div class="modal-backdrop" role="dialog" aria-modal="true" aria-label="Deck Settings">
  <div class="card settings-shell">
    <div class="s-head">
      <div class="s-tabs">
        <button class="btn btn-ghost" class:active={tab === "appearance"} onclick={() => (tab = "appearance")}>Appearance & CSS</button>
        <button class="btn btn-ghost" class:active={tab === "import"} onclick={() => (tab = "import")}>Import</button>
        <button class="btn btn-ghost" class:active={tab === "backup"} onclick={() => (tab = "backup")}>Backup</button>
        <button class="btn btn-ghost" class:active={tab === "users"} onclick={() => { tab = "users"; loadUsers(); }}>Users & RBAC</button>
        <button class="btn btn-ghost" class:active={tab === "audit"} onclick={() => { tab = "audit"; loadAudit(); }}>Audit Log</button>
      </div>
      <button class="btn btn-ghost" onclick={onClose}>Close</button>
    </div>

    <div class="s-body">
      {#if statusMsg}<div class="ok-box">{statusMsg}</div>{/if}
      {#if errorMsg}<div class="err-box">{errorMsg}</div>{/if}

      {#if tab === "appearance"}
        <div class="row-2">
          <label class="f">
            <span>Density Preset</span>
            <select class="input" bind:value={preset}>
              <option value="calm">Calm (Default)</option>
              <option value="dense">Dense (Glance-style)</option>
              <option value="backdrop">Backdrop (Translucent)</option>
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

        <div class="f">
          <span>Theme Gallery Pack</span>
          <div class="pack-grid">
            {#each THEME_PACKS as tp}
              <button type="button" class="card pack-btn" class:selected={pack === tp.id} onclick={() => { pack = tp.id; accent = tp.accent; mode = tp.mode; }}>
                <span class="swatch" style={`background:${tp.accent}`}></span>
                <strong>{tp.name}</strong>
              </button>
            {/each}
          </div>
        </div>

        <div class="row-2">
          <label class="f"><span>Accent Hex</span><input class="input mono" bind:value={accent} /></label>
          <label class="f" style="justify-content:center;"><input type="checkbox" bind:checked={lowPower} /> Low-power UI (disable blur)</label>
        </div>
        <button class="btn btn-primary" onclick={saveAppearance}>Save Theme Tokens</button>

        <div class="f" style="margin-top:12px;">
          <div style="display:flex;justify-content:space-between;align-items:center;">
            <span>Custom CSS (<code class="mono">config/custom.css</code> · safe recovery <code class="mono">?nocss=1</code>)</span>
            <button class="btn btn-secondary" onclick={saveCustomCSS}>Save custom.css</button>
          </div>
          <div bind:this={cssHost} class="css-box"></div>
        </div>
      {:else if tab === "import"}
        <p class="hint">Import Homepage YAML/zip, Homarr JSON/SQLite, Glance YAML, Dashy conf.yml, Heimdall SQLite, or browser bookmarks HTML.</p>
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
        <button class="btn btn-secondary" disabled={!importFile} onclick={runImportPreview}>Run Dry-Run Preview</button>

        {#if importReport}
          <div class="card report-box">
            <div>Detected <strong>{importReport.source}</strong>: {importReport.detected_boards} board(s), {importReport.imported_groups} groups, {importReport.imported_items} items.</div>
            {#if importReport.unsupported?.length}
              <div class="hint">Unsupported widgets downgraded to links: {importReport.unsupported.join(", ")}</div>
            {/if}
            <pre class="mono preview-yaml">{importReport.preview_yaml}</pre>
            <div style="display:flex;gap:8px;">
              <button class="btn btn-secondary" onclick={() => applyImport("merge")}>Merge into Board</button>
              <button class="btn btn-danger" onclick={() => applyImport("replace")}>Replace (auto .bak)</button>
            </div>
          </div>
        {/if}
      {:else if tab === "backup"}
        <label class="f"><span>Optional Encryption Passphrase (encrypts secrets.yaml)</span><input class="input" type="password" bind:value={backupPassphrase} /></label>
        <button class="btn btn-primary" onclick={downloadBackup}>Download Backup Bundle (.tar.gz)</button>
        <hr style="border-color:var(--rope-strong);width:100%;" />
        <input type="file" accept=".tar.gz,.tgz" onchange={(e) => (restoreFile = (e.currentTarget as HTMLInputElement).files?.[0] || null)} />
        <div style="display:flex;gap:8px;">
          <button class="btn btn-secondary" disabled={!restoreFile} onclick={previewBackup}>Preview Bundle</button>
          <button class="btn btn-danger" disabled={!restoreFile} onclick={restoreBackup}>Restore Bundle</button>
        </div>
        {#if restorePreview}
          <div class="hint mono">{restorePreview.files.join(", ")}</div>
        {/if}
      {:else if tab === "users"}
        <form class="row-2" onsubmit={createUser}>
          <input class="input" bind:value={newUsername} placeholder="Username" required />
          <select class="input" bind:value={newUserRole}>
            <option value="viewer">viewer</option>
            <option value="editor">editor</option>
            <option value="admin">admin</option>
          </select>
          <input class="input" type="password" bind:value={newUserPass} placeholder="Password (min 8)" minlength="8" required />
          <button class="btn btn-primary" type="submit">Add / Update User</button>
        </form>
        <button class="btn btn-secondary" onclick={rotateSessions}>Rotate Session Signing Key (Log Out All)</button>
        {#each users as u}
          <div class="list-item card"><span>{u.username}</span><span class="mono">{u.role}</span></div>
        {/each}
      {:else if tab === "audit"}
        {#each auditEvents as ev}
          <div class="list-item card mono" style="font-size:12px;">
            <span>{ev.ts} · {ev.actor} · {ev.action} {ev.target}</span>
            <span style="color:var(--haze);">{ev.detail}</span>
          </div>
        {/each}
      {/if}
    </div>
  </div>
</div>

<style>
  .modal-backdrop {
    position: fixed;
    inset: 0;
    background: rgba(5, 10, 14, 0.78);
    display: grid;
    place-items: center;
    z-index: 55;
    padding: 16px;
  }
  .settings-shell {
    width: 100%;
    max-width: 780px;
    max-height: 88vh;
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }
  .s-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    padding: 10px 14px;
    border-bottom: 1px solid var(--rope-strong);
    gap: 8px;
  }
  .s-tabs {
    display: flex;
    gap: 4px;
    flex-wrap: wrap;
  }
  .s-tabs .active {
    background: var(--compass-wash);
    color: var(--compass-text);
  }
  .s-body {
    padding: 18px;
    overflow: auto;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .row-2 {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
    gap: 10px;
  }
  .f {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 13px;
  }
  .pack-grid {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .pack-btn {
    border: none;
    padding: 8px 10px;
    display: flex;
    align-items: center;
    gap: 8px;
    cursor: pointer;
    font-size: 12px;
  }
  .pack-btn.selected {
    box-shadow: 0 0 0 2px var(--compass);
  }
  .swatch {
    width: 14px;
    height: 14px;
    border-radius: 4px;
  }
  .css-box {
    border: 1px solid var(--rope-strong);
    border-radius: 8px;
    overflow: hidden;
  }
  .preview-yaml {
    max-height: 200px;
    overflow: auto;
    background: var(--well);
    padding: 10px;
    border-radius: 8px;
    font-size: 12px;
  }
  .report-box {
    padding: 12px;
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
    padding: 8px 12px;
    border-radius: 8px;
    background: rgba(76, 195, 138, 0.14);
    color: var(--afloat);
    font-size: 13px;
  }
  .err-box {
    padding: 8px 12px;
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
</style>
