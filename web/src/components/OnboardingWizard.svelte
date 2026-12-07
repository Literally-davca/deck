<script lang="ts">
  import { api, type ThemeConfig } from "../lib/api";

  interface Props {
    needsSetupToken: boolean;
    recoveryMode?: boolean;
    onComplete: () => void;
  }

  let { needsSetupToken, recoveryMode = false, onComplete }: Props = $props();

  let setupToken = $state("");
  let title = $state("Deck");
  let authMode = $state<"edit-only" | "required" | "none">("edit-only");
  let password = $state("");
  let preset = $state<"calm" | "dense" | "backdrop">("calm");
  let mode = $state<"dark" | "light" | "system">("dark");
  let errorMsg = $state("");
  let busy = $state(false);

  $effect(() => {
    if (recoveryMode) return;
    document.documentElement.setAttribute("data-preset", preset);
    const resolved = mode === "system" ? (window.matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark") : mode;
    document.documentElement.setAttribute("data-mode", resolved);
  });

  async function submitSetup(ev: Event) {
    ev.preventDefault();
    busy = true;
    errorMsg = "";
    try {
      if (recoveryMode) {
        await api("/api/auth/recover", {
          method: "POST",
          body: JSON.stringify({ setup_token: setupToken, password }),
        });
      } else {
        const theme: ThemeConfig = { preset, mode };
        await api("/api/setup", {
          method: "POST",
          body: JSON.stringify({
            setup_token: setupToken,
            title,
            auth_mode: authMode,
            password,
            theme,
          }),
        });
      }
      onComplete();
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "Setup failed";
    } finally {
      busy = false;
    }
  }
</script>

<div class="setup-wrap">
  <form class="card setup-card" onsubmit={submitSetup}>
    <div class="setup-head">
      <img src="/favicon.svg" alt="" width="36" height="36" style="border-radius:9px;display:block;flex-shrink:0;" />
      <div>
        <h1>{recoveryMode ? "Reset Admin Password" : "Welcome to Deck"}</h1>
        <p>{recoveryMode ? "DECK_RESET_AUTH cleared the previous password hash. Set a new admin password below." : "Fast, RAM-friendly service dashboard with lossless YAML + Drag & Drop."}</p>
      </div>
    </div>

    {#if needsSetupToken}
      <label class="field">
        <span>{recoveryMode ? "One-time Recovery Token (check server stdout)" : "One-time Setup Token (check server stdout)"}</span>
        <input class="input mono" bind:value={setupToken} required placeholder="Paste token..." />
      </label>
    {/if}

    {#if !recoveryMode}
    <label class="field">
      <span>Dashboard Title</span>
      <input class="input" bind:value={title} required />
    </label>

    <div class="field">
      <span>Access & Security Mode</span>
      <div class="opt-grid">
        <button type="button" class="card opt-btn" class:selected={authMode === "edit-only"} onclick={() => (authMode = "edit-only")}>
          <strong>View open, Edit protected</strong>
          <small>Anyone can view services; layout, YAML, CSS & secrets require sign-in.</small>
        </button>
        <button type="button" class="card opt-btn" class:selected={authMode === "required"} onclick={() => (authMode = "required")}>
          <strong>Login required for everything</strong>
          <small>Both viewing and editing require authentication.</small>
        </button>
        <button type="button" class="card opt-btn" class:selected={authMode === "none"} onclick={() => (authMode = "none")}>
          <strong>No built-in auth (LAN / Proxy only)</strong>
          <small>Warning: Only safe behind Tailscale, LAN, or reverse-proxy SSO.</small>
        </button>
      </div>
    </div>
    {/if}

    {#if recoveryMode || authMode !== "none"}
      <label class="field">
        <span>{recoveryMode ? "New Admin Password (min 8 chars)" : "Admin Password (min 8 chars)"}</span>
        <input class="input" type="password" bind:value={password} minlength="8" required />
      </label>
    {/if}

    {#if !recoveryMode}
    <div class="field">
      <div style="display:flex;justify-content:space-between;align-items:center;flex-wrap:wrap;gap:8px;">
        <span>Visual Preset & Interactive Live Preview</span>
        <div class="mode-pills">
          {#each ["dark", "light", "system"] as m}
            <button type="button" class="btn btn-ghost" class:active-mode={mode === m} onclick={() => (mode = m as "dark" | "light" | "system")}>{m}</button>
          {/each}
        </div>
      </div>

      <div class="preset-cards">
        {#each [
          { id: "calm", name: "Calm", desc: "Solid surfaces, 1px ring, generous 12px spacing" },
          { id: "dense", name: "Dense", desc: "High-density Glance spacing (8px gaps, 48px tiles)" },
          { id: "backdrop", name: "Backdrop", desc: "Wallpaper-first translucent frosted-glass tiles" },
        ] as p}
          <button type="button" class="card preview-card" class:selected={preset === p.id} onclick={() => (preset = p.id as "calm" | "dense" | "backdrop")}>
            <strong>{p.name}</strong>
            <small>{p.desc}</small>
          </button>
        {/each}
      </div>

      <!-- Realistic Mock Dashboard Preview -->
      <div class="live-stage" class:wallpaper={preset === "backdrop"} data-preset={preset}>
        <div class="stage-bar">
          <div style="display:flex;align-items:center;gap:6px;">
            <img src="/favicon.svg" alt="" width="20" height="20" style="border-radius:5px;display:block;" />
            <strong>{title || "Deck"}</strong>
          </div>
          <span class="mini-search">Quick launch... /</span>
        </div>

        <div class="stage-grid">
          <div class="card mock-tile">
            <div class="mk-head">
              <span class="mk-ic" style="background:rgba(44,197,192,0.18);color:var(--compass-text);">PI</span>
              <div><strong>Pi-hole</strong><small>DNS Sinkhole</small></div>
            </div>
            <div class="mk-stats">
              <div><span>Queries</span><strong class="mono">14.2k</strong></div>
              <div><span>Blocked</span><strong class="mono">23%</strong></div>
            </div>
          </div>

          <div class="card mock-tile">
            <div class="mk-head">
              <span class="mk-ic" style="background:rgba(76,195,138,0.18);color:var(--afloat);">SY</span>
              <div><strong>Host System</strong><small>Linux Server</small></div>
            </div>
            <div class="mk-stats">
              <div><span>CPU</span><strong class="mono">12%</strong></div>
              <div><span>RAM</span><strong class="mono">41%</strong></div>
            </div>
          </div>

          <div class="card mock-tile mk-ha">
            <div class="mk-head">
              <span class="mk-ic" style="background:rgba(65,189,245,0.2);color:#41BDF5;">💡</span>
              <div><strong>Living Room</strong><small class="mono">on · 80%</small></div>
            </div>
            <span class="mk-pill">ON</span>
          </div>

          <div class="card mock-tile">
            <div class="mk-head">
              <span class="mk-ic" style="background:rgba(167,139,250,0.2);color:#A78BFA;">JF</span>
              <div><strong>Jellyfin</strong><small>2 active streams</small></div>
            </div>
            <div class="mk-stats">
              <div><span>Version</span><strong class="mono">10.10</strong></div>
            </div>
          </div>
        </div>
      </div>
    </div>
    {/if}

    {#if errorMsg}
      <div class="err-box">{errorMsg}</div>
    {/if}

    <div class="setup-foot">
      <button class="btn btn-primary" type="submit" disabled={busy}>
        {busy ? "Saving..." : recoveryMode ? "Save New Admin Password" : "Create deck.yaml & Launch"}
      </button>
    </div>
  </form>
</div>

<style>
  .setup-wrap {
    min-height: 100vh;
    display: grid;
    place-items: center;
    padding: 24px;
  }
  .setup-card {
    width: 100%;
    max-width: 780px;
    padding: 24px;
    display: flex;
    flex-direction: column;
    gap: 18px;
  }
  .setup-head {
    display: flex;
    gap: 14px;
    align-items: center;
  }
  .setup-head h1 {
    margin: 0;
    font-size: 22px;
  }
  .setup-head p {
    margin: 2px 0 0;
    color: var(--haze);
    font-size: 13px;
  }
  .field {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-size: 13px;
  }
  .opt-grid,
  .preset-cards {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(190px, 1fr));
    gap: 10px;
  }
  .opt-btn,
  .preview-card {
    padding: 12px;
    text-align: left;
    border: none;
    cursor: pointer;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .opt-btn small,
  .preview-card small {
    color: var(--haze);
    font-size: 12px;
  }
  .selected {
    box-shadow: 0 0 0 2px var(--compass), var(--compass-wash) 0 0 0 5px !important;
  }
  .live-stage {
    border-radius: 12px;
    border: 1px solid var(--rope-strong);
    background: var(--well);
    padding: 14px;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .live-stage.wallpaper {
    background:
      radial-gradient(circle at 18% 20%, rgba(44, 197, 192, 0.28), transparent 48%),
      radial-gradient(circle at 82% 75%, rgba(77, 163, 255, 0.24), transparent 52%),
      var(--well);
  }
  .stage-bar {
    display: flex;
    justify-content: space-between;
    align-items: center;
    font-size: 12px;
  }
  .mini-search {
    font-size: 11px;
    color: var(--haze);
    background: var(--pier);
    border: 1px solid var(--rope-strong);
    border-radius: 6px;
    padding: 3px 10px;
  }
  .stage-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(150px, 1fr));
    gap: var(--grid-gap);
  }
  .mock-tile {
    padding: var(--card-pad-y) var(--card-pad-x);
    min-height: var(--tile-height);
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .mock-tile.mk-ha {
    flex-direction: row;
    align-items: center;
    justify-content: space-between;
    background: color-mix(in srgb, #41bdf5 14%, var(--card-bg));
  }
  .mk-head {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .mk-head div {
    display: flex;
    flex-direction: column;
  }
  .mk-head strong {
    font-size: 12px;
  }
  .mk-head small {
    font-size: 10px;
    color: var(--haze);
  }
  .mk-ic {
    width: 26px;
    height: 26px;
    border-radius: 7px;
    display: grid;
    place-items: center;
    font-size: 11px;
    font-weight: 600;
    flex-shrink: 0;
  }
  .mk-stats {
    display: flex;
    gap: 14px;
  }
  .mk-stats div {
    display: flex;
    flex-direction: column;
  }
  .mk-stats span {
    font-size: 10px;
    color: var(--haze);
  }
  .mk-stats strong {
    font-size: 13px;
  }
  .mk-pill {
    font-size: 10px;
    font-weight: 700;
    padding: 2px 7px;
    border-radius: 999px;
    background: #41bdf5;
    color: #062424;
  }
  .mode-pills .active-mode {
    color: var(--compass-text);
    background: var(--compass-wash);
  }
  .err-box {
    color: var(--adrift-text);
    background: var(--adrift-wash);
    padding: 8px 12px;
    border-radius: 8px;
    font-size: 13px;
  }
  .setup-foot {
    display: flex;
    justify-content: flex-end;
  }
</style>
