<script lang="ts">
  import { dismiss } from "../lib/dismiss";
  import { onMount, untrack } from "svelte";
  import { EditorState } from "@codemirror/state";
  import { EditorView, lineNumbers, keymap } from "@codemirror/view";
  import { yaml } from "@codemirror/lang-yaml";
  import { HighlightStyle, syntaxHighlighting } from "@codemirror/language";
  import { tags } from "@lezer/highlight";
  import { defaultKeymap } from "@codemirror/commands";
  import { api } from "../lib/api";
  import { WIDGET_YAML_DOCS_URL } from "../lib/templates";

  const deckYAMLHighlight = HighlightStyle.define([
    { tag: [tags.propertyName, tags.definition(tags.propertyName), tags.labelName], color: "var(--compass-text)" },
    { tag: [tags.string, tags.special(tags.string)], color: "var(--afloat)" },
    { tag: [tags.number, tags.integer, tags.float], color: "var(--signal)" },
    { tag: [tags.bool, tags.null, tags.atom, tags.keyword], color: "var(--info-text)", fontWeight: "600" },
    { tag: tags.comment, color: "var(--mist)", fontStyle: "italic" },
    { tag: [tags.punctuation, tags.separator, tags.bracket, tags.squareBracket, tags.brace], color: "var(--foam)" },
    { tag: [tags.meta, tags.tagName], color: "var(--signal)" },
    { tag: tags.invalid, color: "var(--adrift-text)", textDecoration: "underline wavy" },
  ]);

  interface LintIssue {
    line: number;
    message: string;
  }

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
  let errorLine = $state<number | null>(null);
  let saving = $state(false);
  let fullscreen = $state(true);
  let currentRev = $state(untrack(() => revision));
  let savedDoc = $state("");
  let dirty = $state(false);
  let lintWarnings = $state<LintIssue[]>([]);

  function parseErrorLine(msg: string): number | null {
    const m = msg.match(/(?:\.ya?ml:|\bline\s+)(\d+)/i);
    if (!m) return null;
    const n = Number(m[1]);
    return Number.isFinite(n) && n > 0 ? n : null;
  }

  function jumpToLine(lineNo: number) {
    if (!view || lineNo < 1) return;
    const clamped = Math.min(lineNo, view.state.doc.lines);
    const lineObj = view.state.doc.line(clamped);
    view.dispatch({
      selection: { anchor: lineObj.from, head: lineObj.to },
      scrollIntoView: true,
    });
    view.focus();
  }

  function lintYAML(text: string): LintIssue[] {
    const issues: LintIssue[] = [];
    const lines = text.split("\n");
    const bracketStack: Array<{ ch: string; line: number }> = [];
    let blockScalarIndent: number | null = null;

    for (let idx = 0; idx < lines.length; idx++) {
      const lineNo = idx + 1;
      const line = lines[idx];
      const indent = line.length - line.trimStart().length;
      const trimmed = line.trim();

      if (blockScalarIndent !== null) {
        if (!trimmed || indent > blockScalarIndent) continue;
        blockScalarIndent = null;
      }

      if (line.includes("\t")) {
        issues.push({ line: lineNo, message: `Line ${lineNo}: tab characters are invalid in YAML indentation (use spaces)` });
      }
      if (!trimmed || trimmed.startsWith("#")) continue;

      let inS = false;
      let inD = false;
      for (let i = 0; i < line.length; i++) {
        const ch = line[i];
        if (ch === "#" && !inS && !inD && (i === 0 || line[i - 1] === " ")) break;
        if (ch === "'" && !inD) {
          inS = !inS;
        } else if (ch === '"' && !inS && line[i - 1] !== "\\") {
          inD = !inD;
        } else if (!inS && !inD) {
          if (ch === "[" || ch === "{") {
            bracketStack.push({ ch, line: lineNo });
          } else if (ch === "]" || ch === "}") {
            const expected = ch === "]" ? "[" : "{";
            const top = bracketStack[bracketStack.length - 1];
            if (!top || top.ch !== expected) {
              issues.push({ line: lineNo, message: `Line ${lineNo}: unexpected '${ch}' without matching '${expected}'` });
            } else {
              bracketStack.pop();
            }
          }
        }
      }
      if (inS || inD) {
        issues.push({ line: lineNo, message: `Line ${lineNo}: unclosed quote` });
      }
      // Track block scalars (| or > at end of value)
      if (/:\s*[|>][+-]?\d*\s*(?:#.*)?$/.test(trimmed)) {
        blockScalarIndent = indent;
      }
      if (issues.length >= 6) break;
    }
    for (const unclosed of bracketStack) {
      if (issues.length >= 6) break;
      const closeCh = unclosed.ch === "[" ? "]" : "}";
      issues.push({ line: unclosed.line, message: `Line ${unclosed.line}: unclosed '${unclosed.ch}' (missing '${closeCh}')` });
    }
    return issues;
  }

  async function loadYAML(forceReload = false) {
    if (forceReload && dirty && !confirm("Reload YAML from disk and discard unsaved edits?")) {
      return;
    }
    errorMsg = "";
    try {
      const res = await api<{ file: string; yaml: string; revision: string }>(
        `/api/boards/${encodeURIComponent(boardSlug)}/yaml`
      );
      sourceFile = res.file;
      currentRev = res.revision;
      savedDoc = res.yaml;
      dirty = false;
      lintWarnings = lintYAML(res.yaml);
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
    errorLine = null;
    const body = view.state.doc.toString();
    try {
      const res = await api<{ revision: string }>(
        `/api/boards/${encodeURIComponent(boardSlug)}/yaml`,
        {
          method: "PUT",
          body: JSON.stringify({
            revision: currentRev,
            yaml: body,
          }),
        }
      );
      currentRev = res.revision;
      savedDoc = body;
      dirty = false;
      onSaved(res.revision);
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "YAML validation failed";
      errorLine = parseErrorLine(errorMsg);
      if (errorLine) {
        jumpToLine(errorLine);
      }
    } finally {
      saving = false;
    }
  }

  function requestClose() {
    if (dirty && !confirm("You have unsaved YAML edits. Discard them and close?")) {
      return;
    }
    onClose();
  }

  function handleWindowKey(ev: KeyboardEvent) {
    if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === "s") {
      ev.preventDefault();
      saveYAML();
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
          syntaxHighlighting(deckYAMLHighlight),
          keymap.of(defaultKeymap),
          EditorView.updateListener.of((u) => {
            if (u.docChanged) {
              const cur = u.state.doc.toString();
              dirty = cur !== savedDoc;
              lintWarnings = lintYAML(cur);
            }
          }),
          EditorView.theme({
            "&": { height: "100%", backgroundColor: "var(--well)", color: "var(--foam)", fontFamily: "var(--font-mono)", fontSize: "13px" },
            ".cm-content": { caretColor: "var(--compass-text)" },
            ".cm-cursor, .cm-dropCursor": { borderLeftColor: "var(--compass-text)" },
            ".cm-scroller": { overflow: "auto" },
            ".cm-gutters": { backgroundColor: "var(--well)", color: "var(--mist)", borderRight: "1px solid var(--rope-strong)" },
            ".cm-activeLine": { backgroundColor: "var(--compass-wash)" },
            ".cm-selectionBackground, ::selection": { backgroundColor: "var(--info-wash) !important" },
          }),
        ],
      }),
      parent: hostEl,
    });
    loadYAML(false);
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
  use:dismiss={{ close: requestClose, escOnly: true }}
>
  <div class="drawer-head">
    <div style="display:flex;align-items:center;gap:10px;min-width:0;">
      <strong>YAML Editor</strong>
      <span class="mono file-badge">{sourceFile}</span>
      {#if dirty}
        <span class="shortcut-hint mono" style="color:var(--warn, #e3a008);border-color:var(--warn, #e3a008);">Unsaved</span>
      {/if}
      <span class="shortcut-hint mono">Ctrl+S</span>
    </div>
    <div style="display:flex;gap:8px;flex-wrap:wrap;">
      <a class="btn btn-ghost" href={WIDGET_YAML_DOCS_URL} target="_blank" rel="noopener noreferrer" title="Open Board & Widget YAML Reference on GitHub">
        YAML Docs ↗
      </a>
      <button type="button" class="btn btn-ghost" onclick={() => (fullscreen = !fullscreen)}>
        {fullscreen ? "Dock Side Drawer" : "Fullscreen"}
      </button>
      <button type="button" class="btn btn-secondary" onclick={() => loadYAML(true)}>Reload</button>
      <button type="button" class="btn btn-primary" disabled={saving} onclick={saveYAML}>
        {saving ? "Saving..." : "Apply YAML"}
      </button>
      <button type="button" class="btn btn-ghost" onclick={requestClose}>Close</button>
    </div>
  </div>
  {#if lintWarnings.length > 0}
    <div class="drawer-err mono" style="background:rgba(227,160,8,0.12);color:var(--signal);border-top:0;border-bottom:1px solid rgba(227,160,8,0.3);display:flex;flex-wrap:wrap;gap:8px;align-items:center;">
      {#each lintWarnings as issue}
        <button
          type="button"
          class="lint-jump mono"
          onclick={() => jumpToLine(issue.line)}
        >{issue.message}</button>
      {/each}
    </div>
  {/if}
  <div class="drawer-body" bind:this={hostEl}></div>
  {#if errorMsg}
    <div class="drawer-err mono" style="display:flex;align-items:center;justify-content:space-between;gap:10px;flex-wrap:wrap;">
      <span>{errorMsg}</span>
      {#if errorLine}
        <button type="button" class="btn btn-ghost" style="padding:3px 8px;font-size:12px;" onclick={() => errorLine && jumpToLine(errorLine)}>
          Jump to line {errorLine}
        </button>
      {/if}
    </div>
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
  .lint-jump {
    background: none;
    border: 1px solid rgba(245, 196, 81, 0.35);
    border-radius: 5px;
    color: inherit;
    font-size: 12px;
    padding: 2px 7px;
    cursor: pointer;
    text-align: left;
  }
  .lint-jump:hover {
    background: rgba(245, 196, 81, 0.14);
  }
</style>
