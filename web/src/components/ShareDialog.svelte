<script lang="ts">
  import { dismiss } from "../lib/dismiss";
  import { onMount, untrack } from "svelte";
  import { api } from "../lib/api";
  import { EDIT_RULES, VIEW_RULES, editLevel, viewLevel, type EditLevel, type ViewLevel } from "../lib/access";

  interface Props {
    slug: string;
    title: string;
    revision: string;
    viewAccess?: string[] | string;
    editAccess?: string[] | string;
    onChanged: (patch: { revision: string; view_access?: string[]; edit_access?: string[] }) => void;
    onClose: () => void;
  }

  let { slug, title, revision, viewAccess, editAccess, onChanged, onClose }: Props = $props();

  const initialView = untrack(() => viewLevel(viewAccess));
  const initialEdit = untrack(() => editLevel(editAccess));
  let view = $state<ViewLevel>(initialView);
  let edit = $state<EditLevel>(initialEdit);
  let rev = untrack(() => revision);
  let saving = $state(false);
  let errorMsg = $state("");

  let linkStep = $state<"idle" | "confirm" | "busy">("idle");
  let linkURL = $state("");
  let copied = $state(false);

  let dialogEl = $state<HTMLDialogElement | null>(null);
  onMount(() => dialogEl?.showModal());

  // Whoever may edit a board can always view it, so "Admins only" can't leave editors in.
  const effectiveEdit = $derived<EditLevel>(view === "admin" ? "admin" : edit);
  const changed = $derived(view !== initialView || effectiveEdit !== initialEdit);

  const effect = $derived(
    view === "public"
      ? "Anyone who can open Deck sees this board."
      : view === "authenticated"
        ? "People must sign in to see this board."
        : view === "admin"
          ? "Editors and viewers won't see this board."
          : "Access follows the custom rule in your YAML."
  );

  async function save(ev: Event) {
    ev.preventDefault();
    saving = true;
    errorMsg = "";
    try {
      const patch: { view_access?: string[]; edit_access?: string[] } = {};
      if (view !== "custom") patch.view_access = VIEW_RULES[view];
      if (effectiveEdit !== "custom") patch.edit_access = EDIT_RULES[effectiveEdit];
      const res = await api<{ revision: string }>(`/api/boards/${encodeURIComponent(slug)}`, {
        method: "PUT",
        body: JSON.stringify({ revision: rev, ...patch }),
      });
      onChanged({ revision: res.revision, ...patch });
      onClose();
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "Couldn't save access";
    } finally {
      saving = false;
    }
  }

  async function createLink() {
    if (linkStep === "idle") {
      linkStep = "confirm";
      return;
    }
    linkStep = "busy";
    errorMsg = "";
    copied = false;
    try {
      const res = await api<{ url: string; revision?: string }>(`/api/boards/${encodeURIComponent(slug)}/kiosk-token`, {
        method: "POST",
      });
      linkURL = `${window.location.origin}${res.url}`;
      if (res.revision) {
        rev = res.revision;
        onChanged({ revision: res.revision });
      }
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "Couldn't create the link";
    } finally {
      linkStep = "idle";
    }
  }

  async function copyLink() {
    try {
      await navigator.clipboard.writeText(linkURL);
      copied = true;
    } catch {
      // Clipboard needs HTTPS or localhost; the field stays selectable.
      errorMsg = "Copying is blocked here. Select the link and copy it manually.";
    }
  }
</script>

<dialog bind:this={dialogEl} class="card share" aria-labelledby="share-title" onclose={onClose} use:dismiss={onClose}>
  <form onsubmit={save}>
    <h3 id="share-title">Who can see “{title}”?</h3>

    <fieldset>
      <legend class="sr-only">Who can see this board</legend>
      <label class="choice">
        <input type="radio" bind:group={view} value="public" />
        <span><strong>Anyone who can open Deck</strong><small>No sign-in needed.</small></span>
      </label>
      <label class="choice">
        <input type="radio" bind:group={view} value="authenticated" />
        <span><strong>Signed-in people</strong><small>Admins, editors and viewers.</small></span>
      </label>
      <label class="choice">
        <input type="radio" bind:group={view} value="admin" />
        <span><strong>Admins only</strong><small>Hidden from everyone else.</small></span>
      </label>
      {#if initialView === "custom"}
        <label class="choice">
          <input type="radio" bind:group={view} value="custom" />
          <span><strong>Custom YAML rule</strong><small class="mono">{String(viewAccess)}</small></span>
        </label>
      {/if}
    </fieldset>

    <label class="f">
      <span>Who can change it</span>
      <select
        class="input"
        disabled={view === "admin"}
        value={effectiveEdit}
        onchange={(e) => (edit = (e.currentTarget as HTMLSelectElement).value as EditLevel)}
      >
        <option value="editors">Admins and editors</option>
        <option value="admin">Admins only</option>
        {#if initialEdit === "custom"}
          <option value="custom">Custom YAML rule</option>
        {/if}
      </select>
    </label>

    <div class="wall">
      <div class="wall-head">
        <span>
          <strong>Wall display link</strong>
          <small>Shows this board without signing in. Read only.</small>
        </span>
        <button type="button" class="btn btn-secondary" disabled={linkStep === "busy"} onclick={createLink}>
          {linkStep === "busy" ? "Creating…" : linkStep === "confirm" ? "Yes, replace it" : "New link"}
        </button>
      </div>
      {#if linkStep === "confirm"}
        <p class="warn">A previous link for this board stops working.</p>
      {/if}
      {#if linkURL}
        <div class="copy">
          <input class="input mono" readonly value={linkURL} aria-label="Wall display link" onfocus={(e) => e.currentTarget.select()} />
          <button type="button" class="btn btn-primary" onclick={copyLink}>{copied ? "Copied" : "Copy"}</button>
        </div>
        <p class="warn">Shown only now. Copy it before closing.</p>
      {/if}
    </div>

    <p class="effect" aria-live="polite">{effect}</p>
    {#if errorMsg}
      <p class="err" role="alert">{errorMsg}</p>
    {/if}

    <div class="foot">
      <button type="button" class="btn btn-ghost" onclick={onClose}>{changed ? "Cancel" : "Close"}</button>
      <button type="submit" class="btn btn-primary" disabled={saving || !changed}>{saving ? "Saving…" : "Save"}</button>
    </div>
  </form>
</dialog>

<style>
  .share {
    width: min(480px, calc(100vw - 24px));
    max-height: calc(100vh - 32px);
    padding: 0;
    border: none;
    color: var(--foam);
    background: var(--pier);
  }
  .share::backdrop {
    background: rgba(5, 10, 14, 0.72);
  }
  form {
    display: flex;
    flex-direction: column;
    gap: 14px;
    padding: 20px;
  }
  h3 {
    margin: 0;
    font-size: 16px;
  }
  fieldset {
    border: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 8px;
  }
  .choice {
    display: flex;
    gap: 10px;
    padding: 10px 12px;
    border: 1px solid var(--rope-strong);
    border-radius: 10px;
    cursor: pointer;
  }
  .choice:has(input:checked) {
    border-color: var(--compass);
    background: var(--compass-wash);
  }
  .choice input {
    accent-color: var(--compass);
    margin-top: 4px;
  }
  strong {
    display: block;
    font-weight: 500;
  }
  small {
    display: block;
    font-size: 12px;
    color: var(--mist);
  }
  .f {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 13px;
  }
  .wall {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 12px;
    border-radius: 10px;
    background: var(--well);
  }
  .wall-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
  }
  .copy {
    display: flex;
    gap: 8px;
  }
  p {
    margin: 0;
    font-size: 12px;
  }
  .warn {
    color: var(--signal);
  }
  .effect {
    color: var(--mist);
  }
  .err {
    color: var(--adrift-text);
  }
  .foot {
    display: flex;
    justify-content: space-between;
    gap: 8px;
  }
  .sr-only {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0, 0, 0, 0);
  }
</style>
