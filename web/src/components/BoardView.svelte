<script lang="ts">
  import { api, type Actor, type BoardPayload, type BoardSummary, type PersonalBookmark } from "../lib/api";
  import WidgetCard from "./WidgetCard.svelte";

  interface Props {
    boards: BoardSummary[];
    board: BoardPayload | null;
    actor: Actor;
    authMode: string;
    activeSlug: string;
    onSelectBoard: (slug: string) => void;
    onEnterEdit: () => void;
    onOpenSettings: () => void;
    onOpenLogin: () => void;
    onLogout: () => void;
  }

  let {
    boards,
    board,
    actor,
    authMode,
    activeSlug,
    onSelectBoard,
    onEnterEdit,
    onOpenSettings,
    onOpenLogin,
    onLogout,
  }: Props = $props();

  let searchTerm = $state("");
  let searchEl = $state<HTMLInputElement | null>(null);
  let bookmarks = $state<PersonalBookmark[]>([]);
  let newBmTitle = $state("");
  let newBmHref = $state("");
  let showBmForm = $state(false);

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

  async function addPersonalBookmark(ev: Event) {
    ev.preventDefault();
    if (!newBmTitle.trim() || !newBmHref.trim()) return;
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

  $effect(() => {
    if (actor.authenticated) {
      loadPersonalBookmarks();
    }
  });

  function onGlobalKey(ev: KeyboardEvent) {
    if ((ev.key === "/" || (ev.key.toLowerCase() === "k" && (ev.ctrlKey || ev.metaKey))) && document.activeElement?.tagName !== "INPUT" && document.activeElement?.tagName !== "TEXTAREA") {
      ev.preventDefault();
      searchEl?.focus();
    }
  }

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
</script>

<svelte:window onkeydown={onGlobalKey} />

<div class="shell">
  {#if !board?.kiosk}
    <header class="topbar">
      <div class="brand">
        <span class="logo-mark" aria-hidden="true">D</span>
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
        <input
          bind:this={searchEl}
          bind:value={searchTerm}
          class="input search-box"
          placeholder="Quick launch... (/)"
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

  {#if actor.authenticated && !board?.kiosk}
    <section class="personal-bar">
      <div class="personal-head">
        <span class="section-title">Personal Pinned Links</span>
        <button class="btn btn-ghost" onclick={() => (showBmForm = !showBmForm)}>
          {showBmForm ? "Cancel" : "+ Pin link"}
        </button>
      </div>
      {#if showBmForm}
        <form class="bm-form" onsubmit={addPersonalBookmark}>
          <input class="input" bind:value={newBmTitle} placeholder="Title" required />
          <input class="input" bind:value={newBmHref} placeholder="https://..." required />
          <button class="btn btn-primary" type="submit">Save</button>
        </form>
      {/if}
      {#if bookmarks.length > 0}
        <div class="bm-list">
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
  {:else if filteredGroups.length === 0}
    <div class="card empty-state">
      <h2>{searchTerm ? "No matching services" : "Add your first service or scan Docker"}</h2>
      <p>{searchTerm ? "Try another search term." : "Switch to Edit mode or configure Docker discovery in Settings."}</p>
      {#if board.can_edit && !board.read_only && !searchTerm}
        <button class="btn btn-primary" onclick={onEnterEdit}>Open Edit Mode</button>
      {/if}
    </div>
  {:else}
    {#each filteredGroups as group}
      <section class="group-section">
        <h2 class="section-title">{group.name} <span class="count">{group.items?.length || 0}</span></h2>
        <div class="deck-grid">
          {#each group.items || [] as item (item.id || item.name)}
            <WidgetCard boardSlug={board.slug} {item} kiosk={board.kiosk} />
          {/each}
        </div>
      </section>
    {/each}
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
  .logo-mark {
    width: 28px;
    height: 28px;
    border-radius: 7px;
    background: var(--compass);
    color: var(--compass-ink);
    display: grid;
    place-items: center;
    font-weight: 600;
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
  .deck-grid {
    display: grid;
    grid-template-columns: repeat(12, minmax(0, 1fr));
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
    .deck-grid {
      grid-template-columns: repeat(6, minmax(0, 1fr));
    }
  }
  @media (max-width: 639px) {
    .deck-grid {
      grid-template-columns: 1fr;
    }
    .search-box {
      width: 100%;
    }
  }
</style>
