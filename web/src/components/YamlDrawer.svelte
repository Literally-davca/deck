<script lang="ts">
  import { onMount, untrack } from "svelte";
  import { EditorState } from "@codemirror/state";
  import { EditorView, lineNumbers, keymap } from "@codemirror/view";
  import { yaml } from "@codemirror/lang-yaml";
  import { defaultKeymap } from "@codemirror/commands";
  import { api } from "../lib/api";

  interface Props {
    boardSlug: string;
    revision: string;
    highlightName?: string;
    onSaved: (newRevision: string) => void;
    onClose: () => void;
  }

  let { boardSlug, revision, highlightName = "", onSaved, onClose }: Props = $props();

  let hostEl = $state<HTMLDivElement | null>(null);
  let view: EditorView | null = null;
  let sourceFile = $state("deck.yaml");
  let errorMsg = $state("");
  let saving = $state(false);
  let fullscreen = $state(true);
  let currentRev = $state(untrack(() => revision));

  async function loadYAML() {
    errorMsg = "";
    try {
      const res = await api<{ file: string; yaml: string; revision: string }>(
        `/api/boards/${encodeURIComponent(boardSlug)}/yaml`
      );
      sourceFile = res.file;
      currentRev = res.revision;
      if (view) {
        view.dispatch({
          changes: { from: 0, to: view.state.doc.length, insert: res.yaml },
        });
      }
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "Failed to load YAML";
    }
  }

  async function saveYAML() {
    if (!view || saving) return;
    saving = true;
    errorMsg = "";
    try {
      const res = await api<{ revision: string }>(
        `/api/boards/${encodeURIComponent(boardSlug)}/yaml`,
        {
          method: "PUT",
          body: JSON.stringify({
            revision: currentRev,
            yaml: view.state.doc.toString(),
          }),
        }
      );
      currentRev = res.revision;
      onSaved(res.revision);
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "YAML validation failed";
    } finally {
      saving = false;
    }
  }

  function handleWindowKey(ev: KeyboardEvent) {
    if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === "s") {
      ev.preventDefault();
      saveYAML();
    } else if (ev.key === "Escape" && fullscreen) {
      onClose();
    }
  }

  onMount(() => {
    if (!hostEl) return;
    view = new EditorView({
      state: EditorState.create({
        doc: "# Loading YAML...",
        extensions: [
          lineNumbers(),
          yaml(),
          keymap.of(defaultKeymap),
          EditorView.theme({
            "&": { height: "100%", backgroundColor: "var(--well)", color: "var(--foam)", fontFamily: "var(--font-mono)", fontSize: "13px" },
            ".cm-scroller": { overflow: "auto" },
            ".cm-gutters": { backgroundColor: "var(--well)", color: "var(--murk)", borderRight: "1px solid var(--rope-strong)" },
            ".cm-activeLine": { backgroundColor: "var(--compass-wash)" },
          }),
        ],
      }),
      parent: hostEl,
    });
    loadYAML();
    return () => view?.destroy();
  });

  $effect(() => {
    currentRev = revision;
    if (view && highlightName) {
      const text = view.state.doc.toString();
      const idx = text.indexOf(highlightName);
      if (idx >= 0) {
        view.dispatch({ selection: { anchor: idx }, scrollIntoView: true });
      }
    }
  });
</script>

<svelte:window onkeydown={handleWindowKey} />

<div
  class="card drawer"
  class:fullscreen
  role="dialog"
  aria-modal={fullscreen}
  aria-label="YAML Editor"
>
  <div class="drawer-head">
    <div style="display:flex;align-items:center;gap:10px;min-width:0;">
      <strong>YAML Editor</strong>
      <span class="mono file-badge">{sourceFile}</span>
      <span class="shortcut-hint mono">Ctrl+S</span>
    </div>
    <div style="display:flex;gap:8px;flex-wrap:wrap;">
      <button type="button" class="btn btn-ghost" onclick={() => (fullscreen = !fullscreen)}>
        {fullscreen ? "Dock Side Drawer" : "Fullscreen"}
      </button>
      <button type="button" class="btn btn-secondary" onclick={loadYAML}>Reload</button>
      <button type="button" class="btn btn-primary" disabled={saving} onclick={saveYAML}>
        {saving ? "Saving..." : "Apply YAML"}
      </button>
      <button type="button" class="btn btn-ghost" onclick={onClose}>Close</button>
    </div>
  </div>
  <div class="drawer-body" bind:this={hostEl}></div>
  {#if errorMsg}
    <div class="drawer-err mono">{errorMsg}</div>
  {/if}
</div>

<style>
  .drawer {
    position: fixed;
    top: 64px;
    right: 16px;
    bottom: 16px;
    width: min(520px, calc(100vw - 32px));
    z-index: 55;
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }
  .drawer.fullscreen {
    inset: 0;
    width: 100vw;
    border-radius: 0;
    z-index: 70;
  }
  .drawer-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    padding: 12px 18px;
    background: var(--pier);
    border-bottom: 1px solid var(--rope-strong);
    gap: 10px;
    flex-wrap: wrap;
  }
  .file-badge {
    font-size: 12px;
    color: var(--compass-text);
  }
  .shortcut-hint {
    font-size: 11px;
    color: var(--haze);
    padding: 1px 6px;
    border: 1px solid var(--rope-strong);
    border-radius: 5px;
  }
  .drawer-body {
    flex: 1;
    overflow: hidden;
  }
  .drawer-err {
    padding: 10px 18px;
    background: var(--adrift-wash);
    color: var(--adrift-text);
    font-size: 12px;
    border-top: 1px solid var(--adrift);
  }
</style>
