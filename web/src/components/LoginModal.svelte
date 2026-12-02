<script lang="ts">
  import { api } from "../lib/api";

  interface Props {
    oidcEnabled: boolean;
    passkeysEnabled: boolean;
    onSuccess: () => void;
    onClose: () => void;
  }

  let { oidcEnabled, passkeysEnabled, onSuccess, onClose }: Props = $props();

  let username = $state("admin");
  let password = $state("");
  let errorMsg = $state("");
  let busy = $state(false);

  async function submitLogin(ev: Event) {
    ev.preventDefault();
    busy = true;
    errorMsg = "";
    try {
      await api("/api/auth/login", {
        method: "POST",
        body: JSON.stringify({ username, password }),
      });
      onSuccess();
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "Sign in failed";
    } finally {
      busy = false;
    }
  }
</script>

<div class="modal-backdrop" role="dialog" aria-modal="true" aria-label="Sign in">
  <form class="card modal-card" onsubmit={submitLogin}>
    <div class="modal-head">
      <h2>Sign in to Deck</h2>
      <button type="button" class="btn btn-ghost" onclick={onClose}>Close</button>
    </div>

    {#if oidcEnabled}
      <a class="btn btn-secondary" href="/api/auth/oidc/start">Continue with SSO (OIDC)</a>
    {/if}

    <label class="field">
      <span>Username</span>
      <input class="input" bind:value={username} required />
    </label>

    <label class="field">
      <span>Password</span>
      <input class="input" type="password" bind:value={password} required />
    </label>

    {#if errorMsg}
      <div class="err-box">{errorMsg}</div>
    {/if}

    <div class="modal-actions">
      {#if passkeysEnabled}
        <span class="hint">Passkeys configurable in Settings</span>
      {/if}
      <button class="btn btn-primary" type="submit" disabled={busy}>
        {busy ? "Signing in..." : "Sign in"}
      </button>
    </div>
  </form>
</div>

<style>
  .modal-backdrop {
    position: fixed;
    inset: 0;
    background: rgba(5, 10, 14, 0.72);
    display: grid;
    place-items: center;
    z-index: 50;
    padding: 16px;
  }
  .modal-card {
    width: 100%;
    max-width: 380px;
    padding: 20px;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .modal-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
  }
  .modal-head h2 {
    margin: 0;
    font-size: 18px;
  }
  .field {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 13px;
  }
  .err-box {
    color: var(--adrift-text);
    background: var(--adrift-wash);
    padding: 8px 10px;
    border-radius: 8px;
    font-size: 12px;
  }
  .modal-actions {
    display: flex;
    justify-content: space-between;
    align-items: center;
    margin-top: 4px;
  }
  .hint {
    font-size: 11px;
    color: var(--haze);
  }
</style>
