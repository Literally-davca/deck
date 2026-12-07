<script lang="ts">
  import { onMount } from "svelte";
  import { api, safeHref, type BoardPayload, type BoardSummary, type ItemConfig } from "../lib/api";

  interface Props {
    boards: BoardSummary[];
    board: BoardPayload | null;
    canEdit: boolean;
    isAdmin: boolean;
    onSelectBoard: (slug: string) => void;
    onEnterEdit: () => void;
    onOpenSettings: () => void;
    onRefresh: () => void;
    onClose: () => void;
  }

  let {
    boards,
    board,
    canEdit,
    isAdmin,
    onSelectBoard,
    onEnterEdit,
    onOpenSettings,
    onRefresh,
    onClose,
  }: Props = $props();

  let query = $state("");
  let inputEl = $state<HTMLInputElement | null>(null);
  let feedback = $state("");
  let activeIdx = $state(0);
  let pendingConfirm = $state<PaletteCommand | null>(null);

  interface PaletteCommand {
    id: string;
    label: string;
    hint: string;
    kind: string;
    confirm?: boolean;
    confirmText?: string;
    run: () => void;
  }

  const allItems = $derived.by(() => {
    const out: ItemConfig[] = [];
    if (board?.items) out.push(...board.items);
    for (const g of board?.groups || []) {
      if (g.items) out.push(...g.items);
    }
    return out;
  });

  const commands = $derived.by(() => {
    const list: PaletteCommand[] = [];
    for (const it of allItems) {
      if (it.widget?.type === "action" || it.widget?.type === "home-assistant") {
        list.push({
          id: `act-${it.id}`,
          label: `Run: ${it.name}`,
          hint: it.widget.type === "action" ? String(it.widget.options?.mode || "action").toUpperCase() : "Home Assistant",
          kind: "Action",
          confirm: Boolean(it.widget.confirm),
          confirmText: it.widget.confirm_text || `Execute action on ${it.name}?`,
          run: async () => {
            try {
              const res = await api<{ message?: string; action?: string }>(
                `/api/boards/${encodeURIComponent(board?.slug || "main")}/widgets/${encodeURIComponent(it.id)}/action`,
                { method: "POST" }
              );
              feedback = res.message || res.action || `Triggered ${it.name}`;
              onRefresh();
              setTimeout(onClose, 700);
            } catch (e) {
              feedback = e instanceof Error ? e.message : "Action failed";
            }
          },
        });
      }
      const targetHref = safeHref(it.href);
      if (targetHref) {
        list.push({
          id: `open-${it.id}`,
          label: it.name,
          hint: it.description || targetHref,
          kind: "Open",
          run: () => {
            window.open(targetHref, "_blank", "noopener,noreferrer");
            onClose();
          },
        });
      }
    }
    for (const b of boards) {
      list.push({
        id: `board-${b.slug}`,
        label: `Switch to board: ${b.title}`,
        hint: `/b/${b.slug}`,
        kind: "Board",
        run: () => {
          onSelectBoard(b.slug);
          onClose();
        },
      });
    }
    if (canEdit && !board?.read_only) {
      list.push({
        id: "cmd-edit",
        label: "Enter Edit Mode",
        hint: "Rearrange tiles, pin to grid, add widgets",
        kind: "Workspace",
        run: () => {
          onClose();
          onEnterEdit();
        },
      });
    }
    if (isAdmin) {
      list.push({
        id: "cmd-settings",
        label: "Open Deck Settings",
        hint: "Theme, CSS, OIDC, Home Assistant, Icons, Backup",
        kind: "Workspace",
        run: () => {
          onClose();
          onOpenSettings();
        },
      });
    }
    const q = query.trim().toLowerCase();
    if (!q) return list.slice(0, 14);
    return list
      .filter((c) => c.label.toLowerCase().includes(q) || c.hint.toLowerCase().includes(q) || c.kind.toLowerCase().includes(q))
      .slice(0, 14);
  });

  function triggerCommand(cmd: PaletteCommand) {
    if (cmd.confirm) {
      pendingConfirm = cmd;
      return;
    }
    cmd.run();
  }

  function confirmPending() {
    if (!pendingConfirm) return;
    const cmd = pendingConfirm;
    pendingConfirm = null;
    cmd.run();
  }

  function onKey(ev: KeyboardEvent) {
    if (pendingConfirm) {
      if (ev.key === "Escape") {
        ev.preventDefault();
        pendingConfirm = null;
      } else if (ev.key === "Enter") {
        ev.preventDefault();
        confirmPending();
      }
      return;
    }
    if (ev.key === "Escape") {
      ev.preventDefault();
      onClose();
    } else if (ev.key === "ArrowDown") {
      ev.preventDefault();
      activeIdx = Math.min(commands.length - 1, activeIdx + 1);
    } else if (ev.key === "ArrowUp") {
      ev.preventDefault();
      activeIdx = Math.max(0, activeIdx - 1);
    } else if (ev.key === "Enter" && commands[activeIdx]) {
      ev.preventDefault();
      triggerCommand(commands[activeIdx]);
    }
  }

  onMount(() => {
    inputEl?.focus();
  });
</script>

<div class="pal-backdrop" role="dialog" aria-modal="true" aria-label="Command Palette">
  <div class="card pal-shell">
    <div class="pal-head">
      <input
        bind:this={inputEl}
        bind:value={query}
        class="pal-input"
        placeholder="Type a service, Wake-on-LAN, HA action, or board name..."
        onkeydown={onKey}
      />
      <button type="button" class="btn btn-ghost" onclick={onClose}>Esc</button>
    </div>
    {#if pendingConfirm}
      <div class="pal-fb" style="display:flex;justify-content:space-between;align-items:center;gap:10px;background:var(--adrift-wash);color:var(--foam);">
        <span>{pendingConfirm.confirmText || `Confirm ${pendingConfirm.label}?`}</span>
        <span style="display:flex;gap:6px;">
          <button type="button" class="btn btn-ghost" onclick={() => (pendingConfirm = null)}>Cancel</button>
          <button type="button" class="btn btn-primary" onclick={confirmPending}>Run</button>
        </span>
      </div>
    {/if}
    {#if feedback}
      <div class="pal-fb">{feedback}</div>
    {/if}
    <div class="pal-list">
      {#each commands as cmd, idx (cmd.id)}
        <button
          type="button"
          class="pal-row"
          class:active={idx === activeIdx}
          onmouseenter={() => (activeIdx = idx)}
          onclick={() => triggerCommand(cmd)}
        >
          <div class="pal-main">
            <strong>{cmd.label}</strong>
            <small>{cmd.hint}</small>
          </div>
          <span class="pal-kind mono">{cmd.kind}</span>
        </button>
      {:else}
        <div class="pal-empty">No matching actions, services, or boards.</div>
      {/each}
    </div>
  </div>
</div>

<style>
  .pal-backdrop {
    position: fixed;
    inset: 0;
    background: rgba(5, 10, 14, 0.72);
    display: flex;
    justify-content: center;
    align-items: flex-start;
    padding-top: min(14vh, 110px);
    padding-left: 16px;
    padding-right: 16px;
    z-index: 80;
  }
  .pal-shell {
    width: 100%;
    max-width: 620px;
    overflow: hidden;
    display: flex;
    flex-direction: column;
  }
  .pal-head {
    display: flex;
    align-items: center;
    padding: 10px 14px;
    border-bottom: 1px solid var(--rope-strong);
    gap: 8px;
  }
  .pal-input {
    flex: 1;
    border: none;
    background: transparent;
    color: var(--foam);
    font-size: 15px;
    outline: none;
  }
  .pal-fb {
    padding: 8px 14px;
    background: var(--compass-wash);
    color: var(--compass-text);
    font-size: 12px;
  }
  .pal-list {
    max-height: 56vh;
    overflow: auto;
    padding: 6px;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .pal-row {
    border: none;
    background: transparent;
    padding: 9px 12px;
    border-radius: 8px;
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
    cursor: pointer;
    text-align: left;
    color: var(--foam);
  }
  .pal-row.active,
  .pal-row:hover {
    background: var(--compass-wash);
  }
  .pal-main {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .pal-main strong {
    font-size: 13px;
  }
  .pal-main small {
    font-size: 11px;
    color: var(--haze);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .pal-kind {
    font-size: 11px;
    color: var(--compass-text);
    flex-shrink: 0;
  }
  .pal-empty {
    padding: 20px;
    text-align: center;
    color: var(--haze);
    font-size: 13px;
  }
</style>
