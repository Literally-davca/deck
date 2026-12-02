<script lang="ts">
  import { untrack } from "svelte";
  import {
    api,
    type Actor,
    type BoardPayload,
    type BoardSummary,
    type ContainerStatus,
    type PersonalBookmark,
    type PinnedLink,
  } from "../lib/api";
  import { clampSpan, groupColumns } from "../lib/grid";
  import WidgetCard from "./WidgetCard.svelte";

  interface Props {
    boards: BoardSummary[];
    board: BoardPayload | null;
    actor: Actor;
    authMode: string;
    activeSlug: string;
    globalPinnedLinks: PinnedLink[];
    containers?: Record<string, ContainerStatus>;
    onSelectBoard: (slug: string) => void;
    onEnterEdit: () => void;
    onOpenSettings: () => void;
    onOpenLogin: () => void;
    onLogout: () => void;
    onOpenCommandPalette?: () => void;
    onRefresh?: () => void;
  }

  let {
    boards,
    board,
    actor,
    authMode,
    activeSlug,
    globalPinnedLinks = [],
    containers = {},
    onSelectBoard,
    onEnterEdit,
    onOpenSettings,
    onOpenLogin,
    onLogout,
    onOpenCommandPalette,
    onRefresh,
  }: Props = $props();

  let searchTerm = $state("");
  let searchEl = $state<HTMLInputElement | null>(null);
  let bookmarks = $state<PersonalBookmark[]>([]);
  let newBmTitle = $state("");
  let newBmHref = $state("");
  let newBmScope = $state<"personal" | "global">("personal");
  let showBmForm = $state(false);

  const canManageGlobalPins = $derived(
    !board?.kiosk && (authMode === "none" || (actor.authenticated && (actor.role === "admin" || actor.role === "editor")))
  );

  async function loadPersonalBookmarks() {
    if (!actor.authenticated || board?.kiosk) {
      bookmarks = [];
      return;
    }
    try {
      const res = await api<PersonalBookmark[] | null>("/api/me/bookmarks");
      bookmarks = res || [];
    } catch {
      bookmarks = [];
    }
  }

  async function addPinnedLink(ev: Event) {
    ev.preventDefault();
    if (!newBmTitle.trim() || !newBmHref.trim()) return;
    if (newBmScope === "global" && canManageGlobalPins) {
      await api<PinnedLink>("/api/pinned-links", {
        method: "POST",
        body: JSON.stringify({ title: newBmTitle.trim(), href: newBmHref.trim() }),
      });
      newBmTitle = "";
      newBmHref = "";
      showBmForm = false;
      onRefresh?.();
      return;
    }
    const created = await api<PersonalBookmark>("/api/me/bookmarks", {
      method: "POST",
      body: JSON.stringify({ title: newBmTitle.trim(), href: newBmHref.trim() }),
    });
    bookmarks = [...bookmarks, created];
    newBmTitle = "";
    newBmHref = "";
    showBmForm = false;
  }

  async function deletePersonalBookmark(id: string) {
    await api(`/api/me/bookmarks/${encodeURIComponent(id)}`, { method: "DELETE" });
    bookmarks = bookmarks.filter((b) => b.id !== id);
  }

  async function deleteGlobalPin(id: string) {
    await api(`/api/pinned-links/${encodeURIComponent(id)}`, { method: "DELETE" });
    onRefresh?.();
  }

  $effect(() => {
    if (actor.authenticated) {
      untrack(() => loadPersonalBookmarks());
    } else {
      bookmarks = [];
    }
  });

  function onGlobalKey(ev: KeyboardEvent) {
    if (ev.key === "/" && document.activeElement?.tagName !== "INPUT" && document.activeElement?.tagName !== "TEXTAREA") {
      ev.preventDefault();
      searchEl?.focus();
    }
  }

  const boardCols = $derived(board?.cols || 12);
  const boardMaxWidth = $derived(
    board?.max_width === "full" || board?.max_width === "100%"
      ? "100%"
      : board?.max_width
        ? board.max_width
        : "var(--container-max)"
  );
  const rowHeightCSS = $derived(board?.row_height_px && board.row_height_px > 0 ? `${board.row_height_px}px` : "auto");

  const filteredStandalone = $derived.by(() => {
    if (!board?.items) return [];
    const q = searchTerm.trim().toLowerCase();
    if (!q) return board.items;
    return board.items.filter(
      (it) =>
        it.name.toLowerCase().includes(q) ||
        (it.description || "").toLowerCase().includes(q) ||
        (it.href || "").toLowerCase().includes(q)
    );
  });

  const filteredGroups = $derived.by(() => {
    if (!board) return [];
    const q = searchTerm.trim().toLowerCase();
    if (!q) return board.groups || [];
    return (board.groups || [])
      .map((g) => ({
        ...g,
        items: (g.items || []).filter(
          (it) =>
            it.name.toLowerCase().includes(q) ||
            (it.description || "").toLowerCase().includes(q) ||
            (it.href || "").toLowerCase().includes(q)
        ),
      }))
      .filter((g) => g.items.length > 0);
  });

  const showPinnedBar = $derived(
    !board?.kiosk && (globalPinnedLinks.length > 0 || actor.authenticated || canManageGlobalPins)
  );
</script>

<svelte:window onkeydown={onGlobalKey} />

<div class="shell" style={`max-width:${boardMaxWidth};`}>
  {#if !board?.kiosk}
    <header class="topbar">
      <div class="brand">
        <img class="logo-mark-img" src="/favicon.svg" alt="" width="28" height="28" />
        <span class="brand-title">{board?.title || "Deck"}</span>
        {#if boards.length > 1}
          <nav class="board-tabs" aria-label="Boards">
            {#each boards as b}
              <button
                class="tab-btn"
                class:active={b.slug === activeSlug}
                onclick={() => onSelectBoard(b.slug)}
              >
                {b.title}
              </button>
            {/each}
          </nav>
        {/if}
      </div>

      <div class="top-actions">
        <button type="button" class="btn btn-ghost cmd-pill" onclick={() => onOpenCommandPalette?.()} title="Command Palette (Ctrl+K)">
          ⌘K
        </button>
        <input
          bind:this={searchEl}
          bind:value={searchTerm}
          class="input search-box"
          placeholder="Filter... (/)"
          aria-label="Filter services"
        />
        {#if board?.can_edit && !board?.read_only}
          <button class="btn btn-secondary" onclick={onEnterEdit}>Edit</button>
        {/if}
        {#if actor.role === "admin" || authMode === "none"}
          <button class="btn btn-ghost" onclick={onOpenSettings}>Settings</button>
        {/if}
        {#if actor.authenticated}
          <button class="btn btn-ghost" onclick={onLogout}>Sign out ({actor.display_name || actor.subject})</button>
        {:else if authMode !== "none"}
          <button class="btn btn-primary" onclick={onOpenLogin}>Sign in</button>
        {/if}
      </div>
    </header>
  {/if}

  {#if board?.read_only}
    <div class="banner-info">Configuration is mounted read-only; visual layout edits are disabled.</div>
  {/if}
  {#if board?.discovery_warning}
    <div class="banner-warn">Docker discovery warning: {board.discovery_warning}</div>
  {/if}

  {#if showPinnedBar}
    <section class="personal-bar">
      <div class="personal-head">
        <span class="section-title">Pinned Links</span>
        {#if actor.authenticated || canManageGlobalPins}
          <button
            class="btn btn-ghost"
            onclick={() => {
              showBmForm = !showBmForm;
              if (!actor.authenticated && canManageGlobalPins) newBmScope = "global";
            }}
          >
            {showBmForm ? "Cancel" : "+ Pin link"}
          </button>
        {/if}
      </div>
      {#if showBmForm}
        <form class="bm-form" onsubmit={addPinnedLink}>
          <input class="input" bind:value={newBmTitle} placeholder="Title" required />
          <input class="input" bind:value={newBmHref} placeholder="https://..." required />
          {#if actor.authenticated && canManageGlobalPins}
            <select class="input bm-scope" bind:value={newBmScope} aria-label="Pin scope">
              <option value="personal">Personal (only me)</option>
              <option value="global">Global (all viewers)</option>
            </select>
          {/if}
          <button class="btn btn-primary" type="submit">Save</button>
        </form>
      {/if}
      {#if globalPinnedLinks.length > 0 || bookmarks.length > 0}
        <div class="bm-list">
          {#each globalPinnedLinks as gp}
            <div class="bm-chip card global-pin">
              <span class="pin-tag" title="Global pinned link visible to everyone">Global</span>
              <a href={gp.href} target="_blank" rel="noopener noreferrer">{gp.title}</a>
              {#if canManageGlobalPins}
                <button class="bm-del" onclick={() => deleteGlobalPin(gp.id)} aria-label="Remove global pinned link">×</button>
              {/if}
            </div>
          {/each}
          {#each bookmarks as bm}
            <div class="bm-chip card">
              <a href={bm.href} target="_blank" rel="noopener noreferrer">{bm.title}</a>
              <button class="bm-del" onclick={() => deletePersonalBookmark(bm.id)} aria-label="Remove bookmark">×</button>
            </div>
          {/each}
        </div>
      {/if}
    </section>
  {/if}

  {#if !board}
    <div class="card empty-state">
      <h2>No accessible boards</h2>
      <p>Your account does not currently have view access to any board, or no boards are configured.</p>
    </div>
  {:else if filteredGroups.length === 0 && filteredStandalone.length === 0}
    <div class="card empty-state">
      <h2>{searchTerm ? "No matching services" : "Add your first service or scan Docker"}</h2>
      <p>{searchTerm ? "Try another search term." : "Switch to Edit mode or configure Docker discovery in Settings."}</p>
      {#if board.can_edit && !board.read_only && !searchTerm}
        <button class="btn btn-primary" onclick={onEnterEdit}>Open Edit Mode</button>
      {/if}
    </div>
  {:else}
    {#if filteredStandalone.length > 0}
      <section class="standalone-section" aria-label="Standalone widgets">
        <div
          class="deck-grid"
          style={`grid-template-columns: repeat(${boardCols}, minmax(0, 1fr)); grid-auto-rows: ${rowHeightCSS};`}
        >
          {#each filteredStandalone as item (item.id || item.name)}
            <WidgetCard
              boardSlug={board.slug}
              {item}
              kiosk={board.kiosk}
              canEdit={board.can_edit}
              groupCols={boardCols}
              containerStatus={item.container ? containers[item.container] || null : null}
            />
          {/each}
        </div>
      </section>
    {/if}

    <div class="board-groups-grid" style={`grid-template-columns: repeat(${boardCols}, minmax(0, 1fr));`}>
      {#each filteredGroups as group}
        {@const gCols = groupColumns(group, boardCols)}
        {@const gW = clampSpan(group.w, boardCols, boardCols)}
        {@const gH = Math.max(0, Math.min(12, group.h || 0))}
        <section
          class="group-section"
          style={`grid-column: span ${gW};${gH > 0 ? ` grid-row: span ${gH};` : ""}`}
        >
          <h2 class="section-title">{group.name} <span class="count">{group.items?.length || 0}</span></h2>
          <div
            class="deck-grid"
            style={`grid-template-columns: repeat(${gCols}, minmax(0, 1fr)); grid-auto-rows: ${rowHeightCSS};`}
          >
            {#each group.items || [] as item (item.id || item.name)}
              <WidgetCard
                boardSlug={board.slug}
                {item}
                kiosk={board.kiosk}
                canEdit={board.can_edit}
                groupCols={gCols}
                containerStatus={item.container ? containers[item.container] || null : null}
              />
            {/each}
          </div>
        </section>
      {/each}
    </div>
  {/if}
</div>

<style>
  .shell {
    max-width: var(--container-max);
    margin: 0 auto;
    padding: 20px;
    display: flex;
    flex-direction: column;
    gap: 20px;
  }
  .topbar {
    display: flex;
    flex-wrap: wrap;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
  }
  .brand {
    display: flex;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
  }
  .logo-mark-img {
    width: 28px;
    height: 28px;
    border-radius: 7px;
    display: block;
    flex-shrink: 0;
  }
  .brand-title {
    font-size: 18px;
    font-weight: 600;
    letter-spacing: -0.015em;
  }
  .board-tabs {
    display: flex;
    gap: 4px;
  }
  .tab-btn {
    border: none;
    background: transparent;
    color: var(--mist);
    padding: 5px 10px;
    border-radius: 8px;
    cursor: pointer;
    font-size: 13px;
  }
  .tab-btn.active {
    background: var(--compass-wash);
    color: var(--compass-text);
    font-weight: 500;
  }
  .top-actions {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .search-box {
    width: 220px;
  }
  .section-title {
    font-size: 13px;
    font-weight: 600;
    color: var(--mist);
    margin: 0 0 10px 0;
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .count {
    font-size: 11px;
    color: var(--haze);
  }
  .standalone-section {
    display: flex;
    flex-direction: column;
  }
  .cmd-pill {
    font-size: 12px;
    font-family: var(--font-mono);
    padding: 0 10px;
  }
  .board-groups-grid {
    display: grid;
    grid-auto-flow: dense;
    gap: 20px;
    align-items: start;
  }
  .group-section {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .deck-grid {
    display: grid;
    grid-auto-flow: dense;
    gap: var(--grid-gap);
  }
  .empty-state {
    padding: 36px 24px;
    text-align: center;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 10px;
  }
  .empty-state h2 {
    margin: 0;
    font-size: 18px;
  }
  .empty-state p {
    margin: 0;
    color: var(--haze);
  }
  .banner-info,
  .banner-warn {
    padding: 10px 14px;
    border-radius: 8px;
    font-size: 13px;
  }
  .banner-info {
    background: var(--info-wash);
    color: var(--info-text);
  }
  .banner-warn {
    background: rgba(245, 196, 81, 0.14);
    color: var(--signal);
  }
  .personal-bar {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .personal-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
  }
  .bm-form {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
  }
  .bm-form .input {
    max-width: 240px;
  }
  .bm-scope {
    max-width: 190px;
  }
  .bm-list {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .bm-chip {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    padding: 5px 10px;
    font-size: 13px;
  }
  .bm-chip.global-pin {
    border: 1px solid color-mix(in srgb, var(--compass) 28%, transparent);
  }
  .pin-tag {
    font-size: 10px;
    text-transform: uppercase;
    padding: 1px 5px;
    border-radius: 999px;
    background: var(--compass-wash);
    color: var(--compass-text);
    font-weight: 600;
  }
  .bm-chip a {
    color: var(--foam);
    text-decoration: none;
  }
  .bm-del {
    border: none;
    background: transparent;
    color: var(--haze);
    cursor: pointer;
    font-size: 15px;
    line-height: 1;
  }
  @media (max-width: 1023px) {
    .board-groups-grid {
      grid-template-columns: repeat(6, minmax(0, 1fr)) !important;
    }
    .group-section {
      grid-column: 1 / -1 !important;
      grid-row: span 1 !important;
    }
    .deck-grid {
      grid-template-columns: repeat(6, minmax(0, 1fr)) !important;
    }
  }
  @media (max-width: 639px) {
    .board-groups-grid,
    .deck-grid {
      grid-template-columns: 1fr !important;
    }
    .search-box {
      width: 100%;
    }
  }
</style>
