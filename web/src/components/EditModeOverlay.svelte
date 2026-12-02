<script lang="ts">
  import { untrack } from "svelte";
  import { api, type BoardPayload, type ItemConfig } from "../lib/api";
  import { GridTransaction, clampSpan } from "../lib/grid";

  interface Props {
    board: BoardPayload;
    onSaved: () => void;
    onCancel: () => void;
  }

  let { board, onSaved, onCancel }: Props = $props();

  const tx = new GridTransaction(untrack(() => board.groups || []));
  let groups = $state(tx.groups);
  let canUndo = $state(false);
  let canRedo = $state(false);
  let saving = $state(false);
  let errorMsg = $state("");
  let liveAnnouncement = $state("");
  let dragFrom = $state<{ g: number; i: number } | null>(null);
  let grabbedKey = $state<{ g: number; i: number } | null>(null);
  let lastTouchedName = $state("");

  let yamlOpen = $state(false);
  let YamlDrawerComp = $state<typeof import("./YamlDrawer.svelte").default | null>(null);

  let addModalOpen = $state(false);
  let newGroupIdx = $state(0);
  let newName = $state("");
  let newHref = $state("");
  let newWidgetType = $state("");
  let newWidgetURL = $state("");
  let newWidgetSecretName = $state("");
  let newWidgetSecretValue = $state("");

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

  function onDragStart(g: number, i: number) {
    dragFrom = { g, i };
    lastTouchedName = groups[g]?.items[i]?.name || "";
  }

  function onDropItem(toG: number, toI: number) {
    if (!dragFrom) return;
    tx.moveItem(dragFrom.g, dragFrom.i, toG, toI);
    dragFrom = null;
    syncState(`Moved tile to group ${toG + 1}, position ${toI + 1}`);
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

  async function saveNewTile(ev: Event) {
    ev.preventDefault();
    if (!newName.trim()) return;
    const id = newName.trim().toLowerCase().replace(/[^a-z0-9]+/g, "-");
    let widget: ItemConfig["widget"] | undefined = undefined;
    if (newWidgetType) {
      let apiKeyRef = "";
      if (newWidgetSecretValue.trim()) {
        const keyName = (newWidgetSecretName.trim() || `${id}_key`).replace(/[^a-z0-9_]/gi, "_");
        const secRes = await api<{ ref: string }>("/api/admin/secrets", {
          method: "POST",
          body: JSON.stringify({ key: keyName, value: newWidgetSecretValue.trim() }),
        });
        apiKeyRef = secRes.ref;
      }
      widget = {
        type: newWidgetType,
        url: newWidgetURL.trim() || undefined,
        ...(apiKeyRef ? { api_key: apiKeyRef } : {}),
      } as ItemConfig["widget"];
    }
    tx.addItem(newGroupIdx, {
      id,
      name: newName.trim(),
      href: newHref.trim() || undefined,
      w: widget ? 4 : 3,
      h: widget ? 2 : 1,
      widget,
    });
    syncState(`Added ${newName}`);
    addModalOpen = false;
    newName = "";
    newHref = "";
    newWidgetType = "";
    newWidgetURL = "";
    newWidgetSecretName = "";
    newWidgetSecretValue = "";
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

<div class="edit-wrap">
  <div class="card edit-toolbar">
    <div class="tb-left">
      <strong>Edit Mode</strong>
      <span class="tb-sub mono">{board.slug}</span>
      <button class="btn btn-secondary" disabled={!canUndo} onclick={() => { tx.undo(); syncState("Undone"); }}>Undo</button>
      <button class="btn btn-secondary" disabled={!canRedo} onclick={() => { tx.redo(); syncState("Redone"); }}>Redo</button>
      <button class="btn btn-secondary" onclick={() => (addModalOpen = true)}>+ Add tile</button>
      <button class="btn btn-secondary" onclick={() => { tx.addGroup("New Group"); syncState("Added group"); }}>+ Group</button>
      <button class="btn btn-secondary" onclick={toggleYAML}>{yamlOpen ? "Hide YAML" : "YAML"}</button>
    </div>
    <div class="tb-right">
      <button class="btn btn-ghost" onclick={onCancel}>Cancel</button>
      <button class="btn btn-primary" disabled={saving} onclick={commitSave}>
        {saving ? "Saving..." : "Save"}
      </button>
    </div>
  </div>

  {#if errorMsg}
    <div class="err-banner">{errorMsg}</div>
  {/if}

  <div class="sr-only" aria-live="polite">{liveAnnouncement}</div>

  {#each groups as group, gIdx}
    <section class="edit-group">
      <div class="eg-head">
        <input class="input eg-name" bind:value={group.name} aria-label="Group name" />
        <span class="mono" style="font-size:12px;color:var(--haze);">{group.items.length} items</span>
      </div>
      <div class="edit-grid" role="list">
        {#each group.items as item, iIdx (item.id || item.name + iIdx)}
          <div
            class="card edit-tile"
            class:grabbed={grabbedKey?.g === gIdx && grabbedKey?.i === iIdx}
            style={`grid-column: span ${clampSpan(item.w, 3)};`}
            draggable="true"
            role="listitem"
            ondragstart={() => onDragStart(gIdx, iIdx)}
            ondragover={(ev) => ev.preventDefault()}
            ondrop={() => onDropItem(gIdx, iIdx)}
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
            <div class="et-controls">
              <button type="button" class="btn btn-ghost" onclick={() => { tx.resizeItem(gIdx, iIdx, -1, 0); syncState(); }} aria-label="Shrink width">-W</button>
              <button type="button" class="btn btn-ghost" onclick={() => { tx.resizeItem(gIdx, iIdx, 1, 0); syncState(); }} aria-label="Expand width">+W</button>
              <button type="button" class="btn btn-danger" onclick={() => { tx.removeItem(gIdx, iIdx); syncState("Removed tile"); }} aria-label="Remove tile">Remove</button>
            </div>
          </div>
        {/each}
      </div>
    </section>
  {/each}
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

{#if addModalOpen}
  <div class="modal-backdrop" role="dialog" aria-modal="true" aria-label="Add tile">
    <form class="card modal-card" onsubmit={saveNewTile}>
      <h3>Add Service or Widget</h3>
      <label class="f">
        <span>Group</span>
        <select class="input" bind:value={newGroupIdx}>
          {#each groups as g, idx}
            <option value={idx}>{g.name}</option>
          {/each}
        </select>
      </label>
      <label class="f"><span>Name</span><input class="input" bind:value={newName} required /></label>
      <label class="f"><span>URL (optional)</span><input class="input" bind:value={newHref} placeholder="https://..." /></label>
      <label class="f">
        <span>Widget Type</span>
        <select class="input" bind:value={newWidgetType}>
          <option value="">Link only</option>
          <option value="server-stats">Host Server Stats</option>
          <option value="moorage">Moorage Summary</option>
          <option value="docker-containers">Docker Containers</option>
          <option value="ping">HTTP Ping</option>
          <option value="pihole">Pi-hole</option>
          <option value="adguard">AdGuard Home</option>
          <option value="sonarr">Sonarr</option>
          <option value="radarr">Radarr</option>
          <option value="jellyfin">Jellyfin</option>
          <option value="meme">Meme a Day / Hour</option>
          <option value="rss">RSS Feed</option>
          <option value="weather">Weather</option>
        </select>
      </label>
      {#if newWidgetType && newWidgetType !== "server-stats"}
        <label class="f"><span>Widget API URL</span><input class="input" bind:value={newWidgetURL} placeholder="http://service:port" /></label>
        <label class="f"><span>Secret Key Name (saved in secrets.yaml)</span><input class="input mono" bind:value={newWidgetSecretName} placeholder="e.g. sonarr_key" /></label>
        <label class="f"><span>API Key / Token (optional)</span><input class="input" type="password" bind:value={newWidgetSecretValue} /></label>
      {/if}
      <div style="display:flex;justify-content:flex-end;gap:8px;margin-top:6px;">
        <button type="button" class="btn btn-ghost" onclick={() => (addModalOpen = false)}>Cancel</button>
        <button type="submit" class="btn btn-primary">Add to board</button>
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
  }
  .eg-head {
    display: flex;
    align-items: center;
    gap: 12px;
    margin-bottom: 10px;
  }
  .eg-name {
    max-width: 240px;
  }
  .edit-grid {
    display: grid;
    grid-template-columns: repeat(12, minmax(0, 1fr));
    gap: var(--grid-gap);
    padding: 10px;
    border-radius: 12px;
    background: repeating-linear-gradient(90deg, rgba(44, 197, 192, 0.04) 0, rgba(44, 197, 192, 0.04) calc(8.333% - 1px), transparent calc(8.333% - 1px), transparent 8.333%);
    border: 1px dashed var(--rope-strong);
  }
  .edit-tile {
    padding: 12px;
    cursor: grab;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .edit-tile.grabbed {
    box-shadow: 0 0 0 2px var(--compass), 0 0 0 6px var(--compass-wash);
  }
  .et-top {
    display: flex;
    justify-content: space-between;
    align-items: center;
  }
  .et-grab-btn {
    border: none;
    background: transparent;
    padding: 2px 4px;
    border-radius: 6px;
    cursor: grab;
    text-align: left;
    color: var(--foam);
  }
  .et-dim {
    font-size: 11px;
    color: var(--haze);
  }
  .et-controls {
    display: flex;
    gap: 4px;
    flex-wrap: wrap;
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
</style>
