<script lang="ts">
  import { untrack } from "svelte";
  import { flip } from "svelte/animate";
  import { api, type BoardPayload, type GroupConfig, type ItemConfig } from "../lib/api";
  import { GridTransaction, clampSpan, groupColumns } from "../lib/grid";
  import WidgetStudioModal from "./WidgetStudioModal.svelte";

  interface Props {
    board: BoardPayload;
    lowPower?: boolean;
    onSaved: () => void;
    onBoardCreated?: (slug: string) => void;
    onCancel: () => void;
  }

  let { board, lowPower = false, onSaved, onBoardCreated, onCancel }: Props = $props();

  // Ensure unique stable IDs for FLIP animations & Undo/Redo
  function normalizeUIDs(src: GroupConfig[]): GroupConfig[] {
    const seenG = new Set<string>();
    const seenI = new Set<string>();
    return (src || []).map((g, gi) => {
      let gid = (g.id || g.name || `group-${gi}`).toLowerCase().replace(/[^a-z0-9-]+/g, "-") || `group-${gi}`;
      while (seenG.has(gid)) gid += `-${gi}`;
      seenG.add(gid);
      const items = (g.items || []).map((it, ii) => {
        let iid = (it.id || it.name || `item-${gi}-${ii}`).toLowerCase().replace(/[^a-z0-9-]+/g, "-") || `item-${gi}-${ii}`;
        while (seenI.has(iid)) iid += `-${ii}`;
        seenI.add(iid);
        return { ...it, id: iid };
      });
      return { ...g, id: gid, items };
    });
  }

  const tx = new GridTransaction(untrack(() => normalizeUIDs(board.groups || [])));
  let groups = $state(tx.groups);
  let canUndo = $state(false);
  let canRedo = $state(false);
  let saving = $state(false);
  let errorMsg = $state("");
  let liveAnnouncement = $state("");

  // Drag state (tiles vs groups)
  let draggingItemID = $state<string | null>(null);
  let draggingGroupID = $state<string | null>(null);
  let dropTargetGroupID = $state<string | null>(null);
  let lastSwapAt = 0;

  let grabbedKey = $state<{ g: number; i: number } | null>(null);
  let lastTouchedName = $state("");

  let yamlOpen = $state(false);
  let YamlDrawerComp = $state<typeof import("./YamlDrawer.svelte").default | null>(null);

  // Widget Studio state
  let studioOpen = $state(false);
  let studioInitialGroup = $state(0);
  let studioEditLoc = $state<{ g: number; i: number } | null>(null);

  // Add Board modal state
  let newBoardOpen = $state(false);
  let newBoardSlug = $state("");
  let newBoardTitle = $state("");
  let newBoardKiosk = $state(false);
  let newBoardView = $state("public");
  let creatingBoard = $state(false);
  let newBoardErr = $state("");

  const prefersReduced =
    typeof window !== "undefined" && window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
  const flipDuration = $derived(lowPower || prefersReduced ? 0 : 210);

  function syncState(announce = "") {
    groups = [...tx.groups];
    canUndo = tx.canUndo;
    canRedo = tx.canRedo;
    if (announce) liveAnnouncement = announce;
  }

  async function toggleYAML() {
    if (!yamlOpen && !YamlDrawerComp) {
      const mod = await import("./YamlDrawer.svelte");
      YamlDrawerComp = mod.default;
    }
    yamlOpen = !yamlOpen;
  }

  function findItemLoc(itemID: string): { g: number; i: number } | null {
    for (let g = 0; g < tx.groups.length; g++) {
      const idx = tx.groups[g].items.findIndex((it) => it.id === itemID);
      if (idx !== -1) return { g, i: idx };
    }
    return null;
  }

  function findGroupLoc(groupID: string): number {
    return tx.groups.findIndex((g) => g.id === groupID);
  }

  function onTileDragStart(ev: DragEvent, item: ItemConfig) {
    ev.stopPropagation();
    draggingGroupID = null;
    draggingItemID = item.id;
    lastTouchedName = item.name;
    tx.beginDrag();
    if (ev.dataTransfer) {
      ev.dataTransfer.effectAllowed = "move";
      ev.dataTransfer.setData("text/plain", item.id);
    }
  }

  function onTileDragOver(ev: DragEvent, targetGroupIdx: number, targetItem: ItemConfig) {
    if (!draggingItemID || draggingItemID === targetItem.id) return;
    ev.preventDefault();
    ev.stopPropagation();
    const now = Date.now();
    if (now - lastSwapAt < 130) return;
    const from = findItemLoc(draggingItemID);
    const to = findItemLoc(targetItem.id);
    if (!from || !to) return;
    lastSwapAt = now;
    dropTargetGroupID = tx.groups[targetGroupIdx]?.id || null;
    tx.moveItem(from.g, from.i, to.g, to.i, false);
    groups = [...tx.groups];
  }

  function onGroupSurfaceDragOver(ev: DragEvent, targetGroupIdx: number) {
    if (draggingItemID) {
      ev.preventDefault();
      dropTargetGroupID = tx.groups[targetGroupIdx]?.id || null;
      return;
    }
    if (draggingGroupID) {
      const targetGID = tx.groups[targetGroupIdx]?.id;
      if (!targetGID || targetGID === draggingGroupID) return;
      ev.preventDefault();
      const now = Date.now();
      if (now - lastSwapAt < 160) return;
      const fromG = findGroupLoc(draggingGroupID);
      if (fromG !== -1 && fromG !== targetGroupIdx) {
        lastSwapAt = now;
        tx.moveGroup(fromG, targetGroupIdx, false);
        groups = [...tx.groups];
      }
    }
  }

  function onGroupSurfaceDrop(ev: DragEvent, targetGroupIdx: number) {
    ev.preventDefault();
    if (draggingItemID) {
      const from = findItemLoc(draggingItemID);
      if (from && from.g !== targetGroupIdx) {
        const destLen = tx.groups[targetGroupIdx]?.items.length || 0;
        tx.moveItem(from.g, from.i, targetGroupIdx, destLen, false);
      }
      finishDrag("Moved tile");
      return;
    }
    if (draggingGroupID) {
      finishDrag("Reordered group");
    }
  }

  function onGroupHandleDragStart(ev: DragEvent, group: GroupConfig) {
    ev.stopPropagation();
    draggingItemID = null;
    draggingGroupID = group.id || group.name;
    tx.beginDrag();
    if (ev.dataTransfer) {
      ev.dataTransfer.effectAllowed = "move";
      ev.dataTransfer.setData("text/plain", draggingGroupID);
    }
  }

  function finishDrag(msg = "") {
    if (draggingItemID || draggingGroupID) {
      tx.commitDrag();
      draggingItemID = null;
      draggingGroupID = null;
      dropTargetGroupID = null;
      syncState(msg);
    }
  }

  function cancelActiveDrag() {
    if (!draggingItemID && !draggingGroupID) return;
    tx.cancelDrag();
    draggingItemID = null;
    draggingGroupID = null;
    dropTargetGroupID = null;
    syncState("Drag cancelled");
  }

  function onWindowKey(ev: KeyboardEvent) {
    if (ev.key === "Escape" && (draggingItemID || draggingGroupID)) {
      cancelActiveDrag();
    }
  }

  function onTileKeyDown(ev: KeyboardEvent, g: number, i: number) {
    if (ev.key === " " || ev.key === "Enter") {
      ev.preventDefault();
      if (grabbedKey && grabbedKey.g === g && grabbedKey.i === i) {
        grabbedKey = null;
        liveAnnouncement = "Dropped tile";
      } else {
        grabbedKey = { g, i };
        lastTouchedName = groups[g]?.items[i]?.name || "";
        liveAnnouncement = `Grabbed ${lastTouchedName}. Use arrow keys to move, Shift+Arrows to resize, Enter to drop.`;
      }
      return;
    }
    if (!grabbedKey || grabbedKey.g !== g || grabbedKey.i !== i) return;
    if (ev.key === "Escape") {
      grabbedKey = null;
      liveAnnouncement = "Cancelled keyboard move";
      return;
    }
    if (ev.shiftKey) {
      if (ev.key === "ArrowRight") {
        ev.preventDefault();
        tx.resizeItem(g, i, 1, 0);
        syncState(`Width increased to ${tx.groups[g].items[i].w}`);
      } else if (ev.key === "ArrowLeft") {
        ev.preventDefault();
        tx.resizeItem(g, i, -1, 0);
        syncState(`Width decreased to ${tx.groups[g].items[i].w}`);
      }
      return;
    }
    if (ev.key === "ArrowRight" || ev.key === "ArrowDown") {
      ev.preventDefault();
      const next = Math.min(groups[g].items.length - 1, i + 1);
      tx.moveItem(g, i, g, next);
      grabbedKey = { g, i: next };
      syncState(`Moved to position ${next + 1}`);
    } else if (ev.key === "ArrowLeft" || ev.key === "ArrowUp") {
      ev.preventDefault();
      const prev = Math.max(0, i - 1);
      tx.moveItem(g, i, g, prev);
      grabbedKey = { g, i: prev };
      syncState(`Moved to position ${prev + 1}`);
    }
  }

  function openAddStudio(gIdx = 0) {
    studioEditLoc = null;
    studioInitialGroup = gIdx;
    studioOpen = true;
  }

  function openEditStudio(gIdx: number, iIdx: number) {
    studioEditLoc = { g: gIdx, i: iIdx };
    studioInitialGroup = gIdx;
    studioOpen = true;
  }

  function handleStudioSave(targetG: number, item: ItemConfig) {
    if (studioEditLoc) {
      tx.updateItem(studioEditLoc.g, studioEditLoc.i, targetG, item);
      syncState(`Updated ${item.name}`);
    } else {
      tx.addItem(targetG, item);
      syncState(`Added ${item.name}`);
    }
    lastTouchedName = item.name;
    studioOpen = false;
    studioEditLoc = null;
  }

  function handleStudioDelete() {
    if (!studioEditLoc) return;
    tx.removeItem(studioEditLoc.g, studioEditLoc.i);
    syncState("Removed tile");
    studioOpen = false;
    studioEditLoc = null;
  }

  function handleRemoveGroup(gIdx: number) {
    const g = groups[gIdx];
    if (g?.items.length > 0 && !confirm(`Delete group "${g.name}" and its ${g.items.length} item(s)? (You can Undo before saving.)`)) {
      return;
    }
    tx.removeGroup(gIdx);
    syncState("Removed group");
  }

  async function submitNewBoard(ev: Event) {
    ev.preventDefault();
    creatingBoard = true;
    newBoardErr = "";
    try {
      const viewRule =
        newBoardView === "authenticated"
          ? ["authenticated"]
          : newBoardView === "admin"
            ? ["role:admin"]
            : ["public"];
      const res = await api<{ slug: string; revision: string }>("/api/boards", {
        method: "POST",
        body: JSON.stringify({
          revision: board.revision,
          slug: newBoardSlug.trim().toLowerCase(),
          title: newBoardTitle.trim() || newBoardSlug.trim(),
          kiosk: newBoardKiosk,
          view_access: viewRule,
        }),
      });
      newBoardOpen = false;
      newBoardSlug = "";
      newBoardTitle = "";
      if (onBoardCreated) {
        onBoardCreated(res.slug);
      } else {
        onSaved();
      }
    } catch (e) {
      newBoardErr = e instanceof Error ? e.message : "Failed to create board";
    } finally {
      creatingBoard = false;
    }
  }

  async function commitSave() {
    saving = true;
    errorMsg = "";
    try {
      await api(`/api/boards/${encodeURIComponent(board.slug)}/layout`, {
        method: "PUT",
        body: JSON.stringify({ revision: board.revision, groups }),
      });
      onSaved();
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "Failed to save layout";
    } finally {
      saving = false;
    }
  }
</script>

<svelte:window onkeydown={onWindowKey} />

<div class="edit-wrap">
  <div class="card edit-toolbar">
    <div class="tb-left">
      <strong>Edit Mode</strong>
      <span class="tb-sub mono">/b/{board.slug}</span>
      <button class="btn btn-secondary" disabled={!canUndo} onclick={() => { tx.undo(); syncState("Undone"); }}>Undo</button>
      <button class="btn btn-secondary" disabled={!canRedo} onclick={() => { tx.redo(); syncState("Redone"); }}>Redo</button>
      <button class="btn btn-primary" onclick={() => openAddStudio(0)}>+ Add Tile / Widget</button>
      <button class="btn btn-secondary" onclick={() => { tx.addGroup("New Group"); syncState("Added group"); }}>+ Group</button>
      <button class="btn btn-secondary" onclick={() => (newBoardOpen = true)}>+ New Board</button>
      <button class="btn btn-secondary" onclick={toggleYAML}>{yamlOpen ? "Hide YAML" : "YAML"}</button>
    </div>
    <div class="tb-right">
      <button class="btn btn-ghost" onclick={onCancel}>Cancel</button>
      <button class="btn btn-primary" disabled={saving} onclick={commitSave}>
        {saving ? "Saving..." : "Save Layout"}
      </button>
    </div>
  </div>

  {#if errorMsg}
    <div class="err-banner">{errorMsg}</div>
  {/if}

  <div class="sr-only" aria-live="polite">{liveAnnouncement}</div>

  <div class="edit-board-grid">
    {#each groups as group, gIdx (group.id || group.name)}
      {@const gCols = groupColumns(group)}
      {@const gW = clampSpan(group.w, 12, 12)}
      {@const gH = clampSpan(group.h, 1, 6)}
      <div
        class="card edit-group"
        class:drop-hover={dropTargetGroupID === (group.id || group.name)}
        class:dragging-group={draggingGroupID === (group.id || group.name)}
        style={`grid-column: span ${gW}; grid-row: span ${gH};`}
        role="region"
        aria-label={`Group ${group.name}`}
        animate:flip={{ duration: flipDuration }}
        ondragover={(ev) => onGroupSurfaceDragOver(ev, gIdx)}
        ondrop={(ev) => onGroupSurfaceDrop(ev, gIdx)}
        ondragend={() => finishDrag()}
      >
        <div class="eg-head">
          <button
            type="button"
            class="eg-handle"
            draggable="true"
            ondragstart={(ev) => onGroupHandleDragStart(ev, group)}
            title="Drag group to reorder"
            aria-label={`Reorder group ${group.name}`}
          >⋮⋮</button>
          <input class="input eg-name" bind:value={group.name} aria-label="Group name" />

          <div class="eg-size-pills" title="Group width & row span">
            {#each [4, 6, 8, 12] as wOpt}
              <button
                type="button"
                class="sz-pill"
                class:active={gW === wOpt}
                onclick={() => { tx.resizeGroup(gIdx, wOpt, gH); syncState(`Group width ${wOpt}/12`); }}
              >{wOpt === 12 ? "Full" : wOpt === 8 ? "⅔" : wOpt === 6 ? "½" : "⅓"}</button>
            {/each}
            <button
              type="button"
              class="sz-pill"
              onclick={() => { tx.resizeGroup(gIdx, gW, Math.max(1, gH - 1)); syncState(); }}
              title="Decrease group row height"
            >-H</button>
            <span class="mono" style="font-size:11px;color:var(--haze);">{gH}r</span>
            <button
              type="button"
              class="sz-pill"
              onclick={() => { tx.resizeGroup(gIdx, gW, Math.min(6, gH + 1)); syncState(); }}
              title="Span multiple rows"
            >+H</button>
          </div>

          <div class="eg-actions">
            <button type="button" class="btn btn-ghost eg-btn" onclick={() => openAddStudio(gIdx)}>+ Tile</button>
            <button type="button" class="btn btn-danger eg-btn" onclick={() => handleRemoveGroup(gIdx)} aria-label="Remove group">×</button>
          </div>
        </div>

        <div
          class="edit-grid"
          style={`grid-template-columns: repeat(${gCols}, minmax(0, 1fr));`}
          role="list"
        >
          {#each group.items as item, iIdx (item.id)}
            <div
              class="card edit-tile"
              class:grabbed={grabbedKey?.g === gIdx && grabbedKey?.i === iIdx}
              class:lifted={draggingItemID === item.id}
              style={`grid-column: span ${Math.min(gCols, clampSpan(item.w, 3))}; grid-row: span ${clampSpan(item.h, 1, 6)};`}
              draggable="true"
              role="listitem"
              animate:flip={{ duration: flipDuration }}
              ondragstart={(ev) => onTileDragStart(ev, item)}
              ondragover={(ev) => onTileDragOver(ev, gIdx, item)}
              ondrop={(ev) => { ev.preventDefault(); ev.stopPropagation(); finishDrag(`Moved ${lastTouchedName}`); }}
              ondragend={() => finishDrag()}
              ondblclick={() => openEditStudio(gIdx, iIdx)}
            >
              <div class="et-top">
                <button
                  type="button"
                  class="et-grab-btn"
                  onkeydown={(ev) => onTileKeyDown(ev, gIdx, iIdx)}
                  aria-label={`Reorder or resize ${item.name}`}
                >
                  <strong>{item.name}</strong>
                </button>
                <span class="mono et-dim">{clampSpan(item.w, 3)}×{item.h || 1}</span>
              </div>
              {#if item.widget?.type}
                <span class="et-type mono">{item.widget.type}</span>
              {/if}
              <div class="et-controls">
                <button type="button" class="btn btn-secondary et-edit-btn" onclick={() => openEditStudio(gIdx, iIdx)}>Edit</button>
                <button type="button" class="btn btn-ghost" onclick={() => { tx.resizeItem(gIdx, iIdx, -1, 0); syncState(); }} aria-label="Shrink width">-W</button>
                <button type="button" class="btn btn-ghost" onclick={() => { tx.resizeItem(gIdx, iIdx, 1, 0); syncState(); }} aria-label="Expand width">+W</button>
                <button type="button" class="btn btn-ghost" onclick={() => { tx.resizeItem(gIdx, iIdx, 0, -1); syncState(); }} aria-label="Shrink height">-H</button>
                <button type="button" class="btn btn-ghost" onclick={() => { tx.resizeItem(gIdx, iIdx, 0, 1); syncState(); }} aria-label="Expand height">+H</button>
                <button type="button" class="btn btn-danger" onclick={() => { tx.removeItem(gIdx, iIdx); syncState("Removed tile"); }} aria-label="Remove tile">×</button>
              </div>
            </div>
          {/each}

          <div class="group-drop-hint" class:active={Boolean(draggingItemID)}>
            {group.items.length === 0 ? `Drop widgets into "${group.name}"` : "+ Drop here"}
          </div>
        </div>
      </div>
    {/each}
  </div>
</div>

{#if yamlOpen && YamlDrawerComp}
  <YamlDrawerComp
    boardSlug={board.slug}
    revision={board.revision}
    highlightName={lastTouchedName}
    onSaved={() => onSaved()}
    onClose={() => (yamlOpen = false)}
  />
{/if}

{#if studioOpen}
  <WidgetStudioModal
    {groups}
    initialGroupIdx={studioInitialGroup}
    editGroupIdx={studioEditLoc?.g ?? null}
    editItemIdx={studioEditLoc?.i ?? null}
    existingItem={studioEditLoc ? groups[studioEditLoc.g]?.items[studioEditLoc.i] ?? null : null}
    onSave={handleStudioSave}
    onDelete={studioEditLoc ? handleStudioDelete : undefined}
    onClose={() => { studioOpen = false; studioEditLoc = null; }}
  />
{/if}

{#if newBoardOpen}
  <div class="modal-backdrop" role="dialog" aria-modal="true" aria-label="Create new board">
    <form class="card modal-card" onsubmit={submitNewBoard}>
      <h3>Create New Board</h3>
      <p class="hint">Adds a board tab (<code class="mono">/b/&lt;slug&gt;</code>) to <code class="mono">deck.yaml</code>. Single-board layouts migrate safely to <code class="mono">boards.main</code>.</p>
      <label class="f">
        <span>Title</span>
        <input class="input" bind:value={newBoardTitle} placeholder="e.g. Family, Media, Kiosk" required />
      </label>
      <label class="f">
        <span>URL Slug (<code class="mono">a-z, 0-9, -</code>)</span>
        <input
          class="input mono"
          bind:value={newBoardSlug}
          placeholder={newBoardTitle ? newBoardTitle.toLowerCase().replace(/[^a-z0-9]+/g, "-") : "family"}
          pattern="^[a-z0-9-]+$"
          required
        />
      </label>
      <label class="f">
        <span>Visibility</span>
        <select class="input" bind:value={newBoardView}>
          <option value="public">Public (anyone who can open Deck)</option>
          <option value="authenticated">Signed-in users only</option>
          <option value="admin">Admins only</option>
        </select>
      </label>
      <label style="display:flex;align-items:center;gap:8px;font-size:13px;">
        <input type="checkbox" bind:checked={newBoardKiosk} /> Enable Kiosk mode by default (hides topbar & controls)
      </label>
      {#if newBoardErr}
        <div class="err-banner">{newBoardErr}</div>
      {/if}
      <div style="display:flex;justify-content:flex-end;gap:8px;margin-top:6px;">
        <button type="button" class="btn btn-ghost" onclick={() => (newBoardOpen = false)}>Cancel</button>
        <button type="submit" class="btn btn-primary" disabled={creatingBoard}>
          {creatingBoard ? "Creating..." : "Create Board"}
        </button>
      </div>
    </form>
  </div>
{/if}

<style>
  .edit-wrap {
    max-width: var(--container-max);
    margin: 0 auto;
    padding: 20px;
    display: flex;
    flex-direction: column;
    gap: 18px;
  }
  .edit-toolbar {
    position: sticky;
    top: 12px;
    z-index: 30;
    padding: 10px 14px;
    display: flex;
    flex-wrap: wrap;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
    background: var(--pier-raised);
  }
  .tb-left,
  .tb-right {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .tb-sub {
    font-size: 12px;
    color: var(--compass-text);
  }
  .err-banner {
    padding: 10px 14px;
    border-radius: 8px;
    background: var(--adrift-wash);
    color: var(--adrift-text);
    font-size: 13px;
  }
  .edit-board-grid {
    display: grid;
    grid-template-columns: repeat(12, minmax(0, 1fr));
    grid-auto-flow: dense;
    gap: 16px;
    align-items: start;
  }
  .edit-group {
    padding: 12px;
    display: flex;
    flex-direction: column;
    gap: 10px;
    min-height: 150px;
    border: 1px dashed var(--rope-strong);
    transition: border-color 140ms ease, background-color 140ms ease;
  }
  .edit-group.drop-hover {
    border-color: var(--compass);
    background: color-mix(in srgb, var(--compass) 7%, var(--card-bg));
  }
  .edit-group.dragging-group {
    opacity: 0.65;
  }
  .eg-head {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .eg-handle {
    border: 1px solid var(--rope-strong);
    background: var(--well);
    color: var(--haze);
    border-radius: 6px;
    padding: 4px 7px;
    cursor: grab;
    font-size: 13px;
    line-height: 1;
  }
  .eg-name {
    max-width: 190px;
  }
  .eg-size-pills {
    display: flex;
    align-items: center;
    gap: 4px;
    margin-left: auto;
  }
  .sz-pill {
    border: 1px solid var(--rope-strong);
    background: var(--well);
    color: var(--mist);
    border-radius: 5px;
    padding: 3px 6px;
    font-size: 11px;
    cursor: pointer;
  }
  .sz-pill.active {
    border-color: var(--compass);
    background: var(--compass-wash);
    color: var(--compass-text);
    font-weight: 600;
  }
  .eg-actions {
    display: flex;
    gap: 4px;
  }
  .eg-btn {
    height: 28px;
    padding: 0 8px;
    font-size: 12px;
  }
  .edit-grid {
    display: grid;
    gap: var(--grid-gap);
    padding: 10px;
    border-radius: 10px;
    background: var(--well);
    flex: 1;
    align-content: start;
  }
  .edit-tile {
    padding: 10px 12px;
    cursor: grab;
    display: flex;
    flex-direction: column;
    gap: 6px;
    transition: transform 140ms ease, box-shadow 140ms ease, opacity 140ms ease;
  }
  .edit-tile.lifted {
    opacity: 0.45;
    box-shadow: 0 0 0 2px var(--compass);
  }
  .edit-tile.grabbed {
    box-shadow: 0 0 0 2px var(--compass), 0 0 0 6px var(--compass-wash);
  }
  .et-top {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 6px;
  }
  .et-grab-btn {
    border: none;
    background: transparent;
    padding: 2px 4px;
    border-radius: 6px;
    cursor: grab;
    text-align: left;
    color: var(--foam);
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .et-dim {
    font-size: 11px;
    color: var(--haze);
    flex-shrink: 0;
  }
  .et-type {
    font-size: 10px;
    color: var(--compass-text);
  }
  .et-controls {
    display: flex;
    gap: 4px;
    flex-wrap: wrap;
    margin-top: auto;
  }
  .et-controls .btn {
    height: 26px;
    padding: 0 7px;
    font-size: 11px;
  }
  .et-edit-btn {
    color: var(--compass-text);
  }
  .group-drop-hint {
    grid-column: 1 / -1;
    border: 1px dashed var(--rope-strong);
    border-radius: 8px;
    padding: 10px;
    text-align: center;
    font-size: 12px;
    color: var(--haze);
    transition: border-color 140ms ease, color 140ms ease, background-color 140ms ease;
  }
  .group-drop-hint.active {
    border-color: var(--compass);
    color: var(--compass-text);
    background: var(--compass-wash);
  }
  .sr-only {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0, 0, 0, 0);
  }
  .modal-backdrop {
    position: fixed;
    inset: 0;
    background: rgba(5, 10, 14, 0.72);
    display: grid;
    place-items: center;
    z-index: 60;
    padding: 16px;
  }
  .modal-card {
    width: 100%;
    max-width: 440px;
    padding: 20px;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .modal-card h3 {
    margin: 0;
  }
  .f {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 13px;
  }
  .hint {
    margin: 0;
    font-size: 12px;
    color: var(--haze);
  }
  @media (max-width: 1023px) {
    .edit-board-grid {
      grid-template-columns: repeat(6, minmax(0, 1fr));
    }
    .edit-group {
      grid-column: 1 / -1 !important;
      grid-row: span 1 !important;
    }
  }
  @media (max-width: 639px) {
    .edit-board-grid {
      grid-template-columns: 1fr;
    }
  }
</style>
