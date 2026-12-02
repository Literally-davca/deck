<script lang="ts">
  import { onMount, untrack } from "svelte";
  import { EditorState } from "@codemirror/state";
  import { EditorView, lineNumbers } from "@codemirror/view";
  import { yaml } from "@codemirror/lang-yaml";
  import { defaultKeymap } from "@codemirror/commands";
  import { keymap } from "@codemirror/view";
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
    if (!view) return;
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

<aside class="card drawer" aria-label="YAML Editor Drawer">
  <div class="drawer-head">
    <div>
      <strong>YAML Editor</strong>
      <span class="mono file-badge">{sourceFile}</span>
    </div>
    <div style="display:flex;gap:6px;">
      <button class="btn btn-secondary" onclick={loadYAML}>Reload</button>
      <button class="btn btn-primary" disabled={saving} onclick={saveYAML}>
        {saving ? "Saving..." : "Apply YAML"}
      </button>
      <button class="btn btn-ghost" onclick={onClose}>Close</button>
    </div>
  </div>
  <div class="drawer-body" bind:this={hostEl}></div>
  {#if errorMsg}
    <div class="drawer-err mono">{errorMsg}</div>
  {/if}
</aside>

<style>
  .drawer {
    position: fixed;
    top: 64px;
    right: 16px;
    bottom: 16px;
    width: min(480px, calc(100vw - 32px));
    z-index: 45;
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }
  .drawer-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    padding: 10px 14px;
    border-bottom: 1px solid var(--rope-strong);
    gap: 8px;
  }
  .file-badge {
    margin-left: 8px;
    font-size: 11px;
    color: var(--compass-text);
  }
  .drawer-body {
    flex: 1;
    overflow: auto;
  }
  .drawer-err {
    padding: 10px 14px;
    background: var(--adrift-wash);
    color: var(--adrift-text);
    font-size: 12px;
    border-top: 1px solid var(--adrift);
  }
</style>
