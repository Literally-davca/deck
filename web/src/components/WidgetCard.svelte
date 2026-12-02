<script lang="ts">
  import { api, type ItemConfig } from "../lib/api";

  interface Props {
    boardSlug: string;
    item: ItemConfig;
    kiosk?: boolean;
  }

  let { boardSlug, item, kiosk = false }: Props = $props();

  let loading = $state(false);
  let stale = $state(false);
  let errorMsg = $state("");
  let data = $state<Record<string, unknown> | null>(null);
  let lightboxOpen = $state(false);
  let memeCooldown = $state(false);
  let searchQuery = $state("");

  async function loadWidget(refresh = false) {
    if (!item.widget) return;
    loading = true;
    errorMsg = "";
    try {
      const q = refresh ? "?refresh=1" : "";
      const res = await api<{ data?: Record<string, unknown>; stale?: boolean; error?: string }>(
        `/api/boards/${encodeURIComponent(boardSlug)}/widgets/${encodeURIComponent(item.id)}${q}`
      );
      if (res.data) {
        data = res.data;
      }
      stale = Boolean(res.stale);
      if (res.error && !res.data) {
        errorMsg = res.error;
      }
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "Failed to load widget";
    } finally {
      loading = false;
    }
  }

  async function nextMeme() {
    if (memeCooldown) return;
    memeCooldown = true;
    try {
      const res = await api<{ data?: Record<string, unknown>; error?: string }>(
        `/api/boards/${encodeURIComponent(boardSlug)}/widgets/${encodeURIComponent(item.id)}/next`,
        { method: "POST" }
      );
      if (res.data) data = res.data;
      stale = false;
      errorMsg = "";
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "Please wait before loading next meme";
    } finally {
      setTimeout(() => (memeCooldown = false), 10_000);
    }
  }

  $effect(() => {
    if (item.widget) {
      loadWidget(false);
    }
  });

  function handleWindowKey(ev: KeyboardEvent) {
    if (ev.key === "Escape" && lightboxOpen) {
      lightboxOpen = false;
    }
  }

  function submitWebSearch(ev: Event) {
    ev.preventDefault();
    const engine = typeof data?.engine === "string" ? data.engine : "https://duckduckgo.com/?q=";
    if (searchQuery.trim()) {
      window.open(engine + encodeURIComponent(searchQuery.trim()), "_blank", "noopener,noreferrer");
    }
  }
</script>

<svelte:window onkeydown={handleWindowKey} />

<article class="card tile" style={`grid-column: span ${Math.max(1, Math.min(12, item.w || 3))};`}>
  <div class="tile-head">
    <div class="tile-title-wrap">
      {#if item.icon}
        <img class="tile-icon" src={`/api/icons/${encodeURIComponent(item.icon)}`} alt="" width="28" height="28" loading="lazy" />
      {:else}
        <span class="tile-mono-icon" aria-hidden="true">{item.name.slice(0, 2).toUpperCase()}</span>
      {/if}
      <div class="tile-meta">
        {#if item.href}
          <a class="tile-name" href={item.href} target="_blank" rel="noopener noreferrer">{item.name}</a>
        {:else}
          <span class="tile-name">{item.name}</span>
        {/if}
        {#if item.description}
          <span class="tile-desc" title={item.description}>{item.description}</span>
        {/if}
      </div>
    </div>
    <div class="tile-badges">
      {#if item.discovered}
        <span class="badge-disc" title="Discovered from container labels">Docker</span>
      {/if}
      {#if stale}
        <span class="badge-stale" title="Serving cached fallback while upstream is unreachable">Stale</span>
      {/if}
      {#if item.widget?.type === "ping" && data}
        <span class="status-dot" class:up={data.up === true} class:down={data.up === false} title={data.up ? `Up (${data.latency_ms}ms)` : "Down"}></span>
      {/if}
    </div>
  </div>

  {#if item.widget}
    {#if loading && !data}
      <div class="skeleton-row">
        <div class="skeleton" style="height:18px;width:45%"></div>
        <div class="skeleton" style="height:14px;width:70%"></div>
      </div>
    {:else if errorMsg && !data}
      <div class="w-error">
        <span>{errorMsg}</span>
        <button class="btn btn-secondary" onclick={() => loadWidget(true)}>Retry</button>
      </div>
    {:else if data}
      {#if item.widget.type === "server-stats"}
        <div class="metrics-row">
          <div><span class="m-lbl">CPU</span><span class="m-val mono">{data.cpu_percent}%</span></div>
          <div><span class="m-lbl">RAM</span><span class="m-val mono">{data.ram_percent}%</span></div>
          <div><span class="m-lbl">Disk</span><span class="m-val mono">{data.disk_percent}%</span></div>
        </div>
      {:else if item.widget.type === "moorage" && data.summary}
        {@const sum = data.summary as Record<string, number>}
        <div class="metrics-row">
          <div><span class="m-lbl">Hosts</span><span class="m-val mono">{sum.hostsOnline}/{sum.hostsTotal}</span></div>
          <div><span class="m-lbl">Stacks</span><span class="m-val mono">{sum.stacksRunning}/{sum.stacksTotal}</span></div>
          <div><span class="m-lbl">Updates</span><span class="m-val mono" class:accent={sum.updatesAvailable > 0}>{sum.updatesAvailable}</span></div>
        </div>
      {:else if item.widget.type === "docker-containers" && Array.isArray(data)}
        <div class="list-compact">
          {#each (data as Array<{ name: string; state: string }>).slice(0, 5) as c}
            <div class="list-row">
              <span>{c.name}</span>
              <span class="pill-mini" class:up={c.state === "running"}>{c.state}</span>
            </div>
          {/each}
        </div>
      {:else if item.widget.type === "ping"}
        <div class="metrics-row">
          <div><span class="m-lbl">Status</span><span class="m-val">{data.up ? "Up" : "Down"}</span></div>
          <div><span class="m-lbl">Latency</span><span class="m-val mono">{data.latency_ms ?? 0} ms</span></div>
        </div>
      {:else if item.widget.type === "meme"}
        <div class="meme-box">
          <button class="meme-thumb-btn" onclick={() => (lightboxOpen = true)} aria-label="Open full meme in lightbox">
            <img class="meme-thumb" src={String(data.image_url || "")} alt={String(data.title || "Meme")} loading="lazy" />
          </button>
          <div class="meme-foot">
            <span class="meme-title" title={String(data.title || "")}>{data.title || "Meme"}</span>
            <span class="m-lbl">{data.source}</span>
          </div>
        </div>
      {:else if item.widget.type === "rss" && Array.isArray(data.items)}
        <div class="list-compact">
          {#each (data.items as Array<{ title: string; link: string }>).slice(0, 4) as entry}
            <a class="list-link" href={entry.link} target="_blank" rel="noopener noreferrer">{entry.title}</a>
          {/each}
        </div>
      {:else if item.widget.type === "releases" && Array.isArray(data.releases)}
        <div class="list-compact">
          {#each (data.releases as Array<{ tag_name: string; html_url: string }>).slice(0, 4) as rel}
            <a class="list-link mono" href={rel.html_url} target="_blank" rel="noopener noreferrer">{rel.tag_name}</a>
          {/each}
        </div>
      {:else if item.widget.type === "weather" && data.current}
        {@const cur = data.current as Record<string, unknown>}
        <div class="metrics-row">
          <div><span class="m-lbl">{data.location || "Weather"}</span><span class="m-val mono">{cur.temperature_2m}°C</span></div>
          <div><span class="m-lbl">Wind</span><span class="m-val mono">{cur.wind_speed_10m} km/h</span></div>
        </div>
      {:else if item.widget.type === "search"}
        <form onsubmit={submitWebSearch} class="search-inline">
          <input class="input" bind:value={searchQuery} placeholder={String(data.placeholder || "Web search...")} />
          <button class="btn btn-secondary" type="submit">Go</button>
        </form>
      {:else if Array.isArray(data.metrics)}
        <div class="metrics-row">
          {#each data.metrics as Array<{ label: string; value: string; unit?: string }> as m}
            <div>
              <span class="m-lbl">{m.label}</span>
              <span class="m-val mono">{m.value}{m.unit || ""}</span>
            </div>
          {/each}
        </div>
      {/if}
    {/if}
  {/if}
</article>

{#if lightboxOpen && item.widget?.type === "meme" && data}
  <div class="lightbox-backdrop" role="dialog" aria-modal="true" aria-label="Meme Lightbox">
    <div class="card lightbox-panel">
      <div class="lightbox-head">
        <div>
          <strong>{data.title || "Meme"}</strong>
          <span class="m-lbl" style="margin-left:8px;">{data.source}</span>
        </div>
        <div style="display:flex;gap:8px;align-items:center;">
          {#if data.post_url}
            <a class="btn btn-secondary" href={String(data.post_url)} target="_blank" rel="noopener noreferrer">Source</a>
          {/if}
          {#if !kiosk}
            <button class="btn btn-secondary" disabled={memeCooldown} onclick={nextMeme}>
              {memeCooldown ? "Wait..." : "Next meme"}
            </button>
          {/if}
          <button class="btn btn-primary" onclick={() => (lightboxOpen = false)}>Close</button>
        </div>
      </div>
      <div class="lightbox-body">
        <img src={String(data.image_url || "")} alt={String(data.title || "Meme")} />
      </div>
    </div>
  </div>
{/if}

<style>
  .tile {
    padding: var(--card-pad-y) var(--card-pad-x);
    min-height: var(--tile-height);
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .tile-head {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 8px;
  }
  .tile-title-wrap {
    display: flex;
    align-items: center;
    gap: 10px;
    min-width: 0;
  }
  .tile-icon {
    border-radius: 6px;
    flex-shrink: 0;
    object-fit: contain;
  }
  .tile-mono-icon {
    width: 28px;
    height: 28px;
    border-radius: 6px;
    background: var(--pier-raised);
    color: var(--compass-text);
    display: grid;
    place-items: center;
    font-size: 11px;
    font-weight: 600;
    flex-shrink: 0;
  }
  .tile-meta {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .tile-name {
    font-size: 14px;
    font-weight: 500;
    color: var(--foam);
    text-decoration: none;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  a.tile-name:hover {
    color: var(--compass-text);
  }
  .tile-desc {
    font-size: 12px;
    color: var(--haze);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .tile-badges {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-shrink: 0;
  }
  .badge-disc,
  .badge-stale {
    font-size: 11px;
    padding: 1px 6px;
    border-radius: 999px;
  }
  .badge-disc {
    background: var(--info-wash);
    color: var(--info-text);
  }
  .badge-stale {
    background: rgba(245, 196, 81, 0.16);
    color: var(--signal);
  }
  .status-dot {
    width: 8px;
    height: 8px;
    border-radius: 999px;
    background: var(--becalmed);
  }
  .status-dot.up {
    background: var(--afloat);
  }
  .status-dot.down {
    background: var(--adrift);
  }
  .metrics-row {
    display: flex;
    flex-wrap: wrap;
    gap: 14px;
  }
  .metrics-row > div {
    display: flex;
    flex-direction: column;
  }
  .m-lbl {
    font-size: 11px;
    color: var(--haze);
  }
  .m-val {
    font-size: 16px;
    font-weight: 600;
    color: var(--foam);
  }
  .m-val.accent {
    color: var(--compass-text);
  }
  .skeleton-row {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .w-error {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
    font-size: 12px;
    color: var(--adrift-text);
  }
  .list-compact {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 12px;
  }
  .list-row {
    display: flex;
    justify-content: space-between;
    color: var(--mist);
  }
  .list-link {
    color: var(--mist);
    text-decoration: none;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .list-link:hover {
    color: var(--compass-text);
  }
  .pill-mini {
    font-size: 11px;
    color: var(--haze);
  }
  .pill-mini.up {
    color: var(--afloat);
  }
  .meme-box {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .meme-thumb-btn {
    padding: 0;
    border: none;
    background: var(--well);
    border-radius: 8px;
    overflow: hidden;
    cursor: zoom-in;
    height: 150px;
  }
  .meme-thumb {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }
  .meme-foot {
    display: flex;
    justify-content: space-between;
    gap: 8px;
    align-items: center;
  }
  .meme-title {
    font-size: 12px;
    color: var(--mist);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .search-inline {
    display: flex;
    gap: 6px;
  }
  .lightbox-backdrop {
    position: fixed;
    inset: 0;
    background: rgba(5, 10, 14, 0.82);
    display: grid;
    place-items: center;
    z-index: 60;
    padding: 16px;
  }
  .lightbox-panel {
    max-width: 90vw;
    max-height: 90vh;
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }
  .lightbox-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 16px;
    padding: 12px 16px;
    border-bottom: 1px solid var(--rope-strong);
  }
  .lightbox-body {
    padding: 12px;
    overflow: auto;
    display: grid;
    place-items: center;
  }
  .lightbox-body img {
    max-width: 85vw;
    max-height: 75vh;
    object-fit: contain;
    border-radius: 8px;
  }
  @media (max-width: 1023px) {
    .tile {
      grid-column: span 6 !important;
    }
  }
  @media (max-width: 639px) {
    .tile {
      grid-column: span 1 !important;
    }
  }
</style>
