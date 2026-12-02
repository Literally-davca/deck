<script lang="ts">
  import { api, type ThemeConfig } from "../lib/api";

  interface Props {
    needsSetupToken: boolean;
    onComplete: () => void;
  }

  let { needsSetupToken, onComplete }: Props = $props();

  let setupToken = $state("");
  let title = $state("Deck");
  let authMode = $state<"edit-only" | "required" | "none">("edit-only");
  let password = $state("");
  let preset = $state<"calm" | "dense" | "backdrop">("calm");
  let mode = $state<"dark" | "light" | "system">("dark");
  let errorMsg = $state("");
  let busy = $state(false);

  $effect(() => {
    document.documentElement.setAttribute("data-preset", preset);
    const resolved = mode === "system" ? (window.matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark") : mode;
    document.documentElement.setAttribute("data-mode", resolved);
  });

  async function submitSetup(ev: Event) {
    ev.preventDefault();
    busy = true;
    errorMsg = "";
    try {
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
      <span class="logo-mark">D</span>
      <div>
        <h1>Welcome to Deck</h1>
        <p>Fast, RAM-friendly service dashboard with lossless YAML + Drag & Drop.</p>
      </div>
    </div>

    {#if needsSetupToken}
      <label class="field">
        <span>One-time Setup Token (check server stdout)</span>
        <input class="input mono" bind:value={setupToken} required placeholder="Paste bootstrap token..." />
      </label>
    {/if}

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

    {#if authMode !== "none"}
      <label class="field">
        <span>Admin Password (min 8 chars)</span>
        <input class="input" type="password" bind:value={password} minlength="8" required />
      </label>
    {/if}

    <div class="field">
      <div style="display:flex;justify-content:space-between;align-items:center;">
        <span>Visual Preset (Live Preview)</span>
        <div class="mode-pills">
          {#each ["dark", "light", "system"] as m}
            <button type="button" class="btn btn-ghost" class:active-mode={mode === m} onclick={() => (mode = m as "dark" | "light" | "system")}>{m}</button>
          {/each}
        </div>
      </div>

      <div class="preview-grid">
        {#each [
          { id: "calm", name: "Calm", desc: "Solid surfaces, 1px ring, 12px air" },
          { id: "dense", name: "Dense", desc: "Glance-style high density, 8px gap" },
          { id: "backdrop", name: "Backdrop", desc: "Wallpaper-first translucent cards" },
        ] as p}
          <button type="button" class="card preview-card" class:selected={preset === p.id} onclick={() => (preset = p.id as "calm" | "dense" | "backdrop")}>
            <div class="mini-board" data-preset={p.id}>
              <div class="mini-tile"></div>
              <div class="mini-tile"></div>
              <div class="mini-tile wide"></div>
            </div>
            <strong>{p.name}</strong>
            <small>{p.desc}</small>
          </button>
        {/each}
      </div>
    </div>

    {#if errorMsg}
      <div class="err-box">{errorMsg}</div>
    {/if}

    <div class="setup-foot">
      <button class="btn btn-primary" type="submit" disabled={busy}>
        {busy ? "Initializing..." : "Create deck.yaml & Launch"}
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
    max-width: 680px;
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
  .logo-mark {
    width: 36px;
    height: 36px;
    border-radius: 8px;
    background: var(--compass);
    color: var(--compass-ink);
    display: grid;
    place-items: center;
    font-weight: 600;
    font-size: 18px;
    flex-shrink: 0;
  }
  .field {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-size: 13px;
  }
  .opt-grid,
  .preview-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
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
  .mini-board {
    height: 54px;
    border-radius: 8px;
    background: var(--deep-water);
    padding: 6px;
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 4px;
    margin-bottom: 6px;
  }
  .mini-board[data-preset="dense"] {
    gap: 2px;
    padding: 4px;
  }
  .mini-tile {
    background: var(--pier);
    border-radius: 4px;
    border: 1px solid var(--rope-strong);
  }
  .mini-tile.wide {
    grid-column: span 2;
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
