<script lang="ts">
  import { dismiss } from "../lib/dismiss";
  import { onMount, untrack } from "svelte";
  import { api } from "../lib/api";
  import { loginWithPasskey } from "../lib/webauthn";

  interface Props {
    oidcEnabled: boolean;
    oidcDisplayName?: string;
    oidcAutoRedirect?: boolean;
    oidcHideLocal?: boolean;
    passkeysEnabled: boolean;
    initialError?: string;
    forceLocal?: boolean;
    onSuccess: () => void;
    onClose: () => void;
  }

  let {
    oidcEnabled,
    oidcDisplayName = "Continue with SSO (OIDC)",
    oidcAutoRedirect = false,
    oidcHideLocal = false,
    passkeysEnabled,
    initialError = "",
    forceLocal: forceLocalProp = false,
    onSuccess,
    onClose,
  }: Props = $props();

  let username = $state("admin");
  let password = $state("");
  let errorMsg = $state(untrack(() => initialError));
  let busy = $state(false);
  const forceLocal =
    untrack(() => forceLocalProp) ||
    (typeof window !== "undefined" && new URLSearchParams(window.location.search).get("local") === "1");
  let showLocalForm = $state(untrack(() => !oidcHideLocal || forceLocal));

  onMount(() => {
    if (oidcEnabled && oidcAutoRedirect && !forceLocal && !errorMsg) {
      window.location.href = "/api/auth/oidc/start";
    }
  });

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

  async function submitPasskey() {
    busy = true;
    errorMsg = "";
    try {
      await loginWithPasskey(username);
      onSuccess();
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "Passkey sign in failed";
    } finally {
      busy = false;
    }
  }
</script>

<div class="modal-backdrop" role="dialog" aria-modal="true" aria-label="Sign in" use:dismiss={onClose}>
  <form class="card modal-card" onsubmit={submitLogin}>
    <div class="modal-head">
      <h2>Sign in to Deck</h2>
      <button type="button" class="btn btn-ghost" onclick={onClose}>Close</button>
    </div>

    {#if oidcEnabled}
      <a class="btn btn-primary" href="/api/auth/oidc/start">{oidcDisplayName || "Continue with SSO (OIDC)"}</a>
    {/if}

    {#if showLocalForm || !oidcEnabled}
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
          <button type="button" class="btn btn-ghost" disabled={busy} onclick={submitPasskey}>
            Sign in with Passkey
          </button>
        {:else}
          <span></span>
        {/if}
        <button class="btn btn-secondary" type="submit" disabled={busy}>
          {busy ? "Signing in..." : "Sign in"}
        </button>
      </div>
    {:else}
      <div class="breakglass">
        <span class="hint">Local login is hidden by OIDC policy.</span>
        <button type="button" class="btn btn-ghost" onclick={() => (showLocalForm = true)}>Break-glass local sign in</button>
      </div>
    {/if}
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
  .breakglass {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
  }
  .hint {
    font-size: 11px;
    color: var(--haze);
  }
</style>
