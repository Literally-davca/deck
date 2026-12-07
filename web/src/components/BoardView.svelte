<script lang="ts">
  import { rowTrack } from "../lib/grid";
  import { untrack } from "svelte";
  import {
    api,
    safeHref,
    type Actor,
    type BoardPayload,
    type BoardSummary,
    type ContainerStatus,
    type PersonalBookmark,
    type PinnedLink,
  } from "../lib/api";
  import { clampSpan, groupColumns } from "../lib/grid";
  import { viewLevel, VIEW_BADGE } from "../lib/access";
  import WatchStrip from "./WatchStrip.svelte";
  import WidgetCard from "./WidgetCard.svelte";

  interface Props {
    boards: BoardSummary[];
    board: BoardPayload | null;
    boardLoading?: boolean;
    actor: Actor;
    authMode: string;
    activeSlug: string;
    globalPinnedLinks: PinnedLink[];
    containers?: Record<string, ContainerStatus>;
    onSelectBoard: (slug: string) => void;
    onEnterEdit: () => void;
    onAddFirstTile?: () => void;
    onOpenSettings: () => void;
    onOpenImport?: () => void;
    onOpenLogin: () => void;
    onLogout: () => void;
    onOpenCommandPalette?: () => void;
    onRefresh?: () => void;
    onShare?: () => void;
    onFixItem?: (itemID: string) => void;
  }

  let {
    boards,
    board,
    boardLoading = false,
    actor,
    authMode,
    activeSlug,
    globalPinnedLinks = [],
    containers = {},
    onSelectBoard,
    onEnterEdit,
    onAddFirstTile,
    onOpenSettings,
    onOpenImport,
    onOpenLogin,
    onLogout,
    onOpenCommandPalette,
    onRefresh,
    onShare,
    onFixItem,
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

  const paletteKey =
    typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform) ? "⌘K" : "Ctrl K";
  const canEditHere = $derived(Boolean(board?.can_edit && !board?.read_only && !board?.kiosk));
  // Discovered tiles come from container labels, so there is nothing to edit.
  const fixableIds = $derived(
    new Set(
      canEditHere
        ? [...(board?.items || []), ...(board?.groups || []).flatMap((g) => g.items || [])]
            .filter((it) => !it.discovered)
            .map((it) => it.id)
        : []
    )
  );
  const fixTile = $derived(canEditHere ? onFixItem : undefined);

  const boardCols = $derived(board?.cols || 12);
  const boardMaxWidth = $derived(
    board?.max_width === "full" || board?.max_width === "100%"
      ? "100%"
      : board?.max_width
        ? board.max_width
        : "var(--container-max)"
  );
  const rowHeightCSS = $derived(rowTrack(board?.row_height_px));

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
  const pinnedBarHasLinks = $derived(globalPinnedLinks.length > 0 || bookmarks.length > 0 || showBmForm);
  const totalVisibleTiles = $derived(
    filteredStandalone.length + filteredGroups.reduce((sum, g) => sum + (g.items?.length || 0), 0)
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
                aria-current={b.slug === activeSlug ? "page" : undefined}
                onclick={() => onSelectBoard(b.slug)}
              >
                {b.title}
                {#if b.view_access && authMode !== "none"}
                  <small>{VIEW_BADGE[viewLevel(b.view_access)]}</small>
                {/if}
              </button>
            {/each}
          </nav>
        {/if}
      </div>

      <div class="top-actions">
        <div class="search-field">
          <input
            bind:this={searchEl}
            bind:value={searchTerm}
            class="input search-box"
            placeholder="Search services ( / )"
            aria-label="Search services"
          />
          <button type="button" class="cmd-pill" onclick={() => onOpenCommandPalette?.()} title="Run an action or jump anywhere" aria-label="Open command palette">
            {paletteKey}
          </button>
        </div>
        {#if board && onShare && actor.role === "admin" && authMode !== "none" && !board.read_only}
          <button class="btn btn-ghost" onclick={onShare}>Share</button>
        {/if}
        {#if board?.can_edit && !board?.read_only}
          <button class="btn btn-secondary" onclick={onEnterEdit}>Edit</button>
        {/if}
        {#if actor.role === "admin" || authMode === "none"}
          <button class="btn btn-ghost" onclick={onOpenSettings}>Settings</button>
        {/if}
        {#if actor.authenticated}
          <button class="btn btn-ghost" onclick={onLogout} title={`Signed in as ${actor.display_name || actor.subject}`}>Sign out</button>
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
    <section class="personal-bar" class:is-empty={!pinnedBarHasLinks}>
      <div class="personal-head">
        {#if pinnedBarHasLinks}
          <span class="section-title">Pinned Links</span>
        {/if}
        {#if actor.authenticated || canManageGlobalPins}
          <button
            class="btn btn-ghost pin-add"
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
            {@const gpHref = safeHref(gp.href)}
            <div class="bm-chip card global-pin">
              <span class="pin-tag" title="Global pinned link visible to everyone">Global</span>
              {#if gpHref}
                <a href={gpHref} target="_blank" rel="noopener noreferrer">{gp.title}</a>
              {:else}
                <span>{gp.title}</span>
              {/if}
              {#if canManageGlobalPins}
                <button class="bm-del" onclick={() => deleteGlobalPin(gp.id)} aria-label="Remove global pinned link">×</button>
              {/if}
            </div>
          {/each}
          {#each bookmarks as bm}
            {@const bmHref = safeHref(bm.href)}
            <div class="bm-chip card">
              {#if bmHref}
                <a href={bmHref} target="_blank" rel="noopener noreferrer">{bm.title}</a>
              {:else}
                <span>{bm.title}</span>
              {/if}
              <button class="bm-del" onclick={() => deletePersonalBookmark(bm.id)} aria-label="Remove bookmark">×</button>
            </div>
          {/each}
        </div>
      {/if}
    </section>
  {/if}

  {#if board && !searchTerm.trim()}
    <WatchStrip boardSlug={board.slug} {fixableIds} onFix={fixTile} />
  {/if}

  {#if boardLoading && !board}
    <div class="card empty-state" aria-busy="true">
      <div class="skeleton" style="height:22px;width:180px;margin:0 auto 10px;"></div>
      <p>Loading board...</p>
    </div>
  {:else if !board}
    <div class="card empty-state">
      <h2>No accessible boards</h2>
      <p>Your account does not currently have view access to any board, or no boards are configured.</p>
    </div>
  {:else if totalVisibleTiles === 0}
    <div class="card empty-state">
      <h2>{searchTerm ? "No matching services" : "This board has no tiles yet"}</h2>
      <p>{searchTerm ? "Try another search term." : "Add your first service or widget in Edit Mode, or import from Homepage, Homarr, Dashy, Glance, Heimdall, or Bookmarks."}</p>
      {#if !searchTerm}
        <div style="display:flex;gap:8px;justify-content:center;flex-wrap:wrap;margin-top:12px;">
          {#if board.can_edit && !board.read_only}
            <button class="btn btn-primary" onclick={() => (onAddFirstTile ? onAddFirstTile() : onEnterEdit())}>+ Add Tile / Widget</button>
          {/if}
          {#if (actor.role === "admin" || authMode === "none") && onOpenImport}
            <button class="btn btn-secondary" onclick={onOpenImport}>Import Services</button>
          {/if}
        </div>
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
              authenticated={actor.authenticated}
              {authMode}
              groupCols={boardCols}
              containerStatus={item.container ? containers[item.container] || null : null}
              onFix={item.discovered ? undefined : fixTile}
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
                authenticated={actor.authenticated}
                {authMode}
                groupCols={gCols}
                containerStatus={item.container ? containers[item.container] || null : null}
                onFix={item.discovered ? undefined : fixTile}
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
  .search-field {
    position: relative;
    width: 300px;
  }
  .search-box {
    width: 100%;
    padding-right: 64px;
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
    position: absolute;
    right: 5px;
    top: 50%;
    translate: 0 -50%;
    border: 1px solid var(--rope-strong);
    background: transparent;
    color: var(--haze);
    border-radius: 5px;
    padding: 1px 6px;
    font-size: 11px;
    font-family: var(--font-mono);
    cursor: pointer;
  }
  .cmd-pill:hover {
    color: var(--foam);
  }
  .tab-btn small {
    font-size: 11px;
    color: var(--haze);
    margin-left: 4px;
    font-weight: 400;
  }
  .pin-add {
    margin-left: auto;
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
    .shell {
      padding: 12px 12px 24px;
      gap: 10px;
    }
    .topbar {
      gap: 8px;
      padding: 8px 0;
    }
    .cmd-pill,
    .tab-btn small {
      display: none;
    }
    .search-box {
      padding-right: 10px;
    }
    .top-actions {
      width: 100%;
    }
    .board-tabs {
      overflow-x: auto;
    }
    .tab-btn {
      min-height: 36px;
      white-space: nowrap;
    }
    .personal-bar.is-empty {
      display: none;
    }
    .board-groups-grid,
    .deck-grid {
      grid-template-columns: minmax(0, 1fr) !important; /* plain 1fr grows to the widest tile's content */
    }
    .search-field {
      width: 100%;
    }
  }
</style>
