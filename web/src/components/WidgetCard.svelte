<script lang="ts">
  import { untrack } from "svelte";
  import { api, type ContainerStatus, type ItemConfig } from "../lib/api";

  interface Props {
    boardSlug: string;
    item: ItemConfig;
    kiosk?: boolean;
    canEdit?: boolean;
    groupCols?: number;
    containerStatus?: ContainerStatus | null;
    inEditWrapper?: boolean;
    previewMode?: boolean;
    previewData?: Record<string, unknown> | null;
    previewLoading?: boolean;
    previewError?: string;
  }

  let {
    boardSlug,
    item,
    kiosk = false,
    canEdit = false,
    groupCols = 12,
    containerStatus = null,
    inEditWrapper = false,
    previewMode = false,
    previewData = null,
    previewLoading = false,
    previewError = "",
  }: Props = $props();

  let loading = $state(false);
  let stale = $state(false);
  let errorMsg = $state("");
  let data = $state<Record<string, unknown> | null>(null);
  let activeTab = $state(0);
  let lightboxOpen = $state(false);
  let iframeLightbox = $state(false);
  let memeCooldown = $state(false);
  let searchQuery = $state("");

  let actionBusy = $state(false);
  let actionFeedback = $state<{ ok: boolean; msg: string } | null>(null);
  let confirmOpen = $state(false);

  const effectiveData = $derived((previewMode ? previewData : data) as Record<string, any> | null);
  const effectiveLoading = $derived(previewMode ? previewLoading : loading);
  const effectiveError = $derived(previewMode ? previewError : errorMsg);

  async function loadWidget(refresh = false, tabOverride?: number) {
    if (previewMode || !item.widget) return;
    loading = true;
    errorMsg = "";
    try {
      const params = new URLSearchParams();
      if (refresh) params.set("refresh", "1");
      if (item.widget.type === "tabs") {
        params.set("tab", String(tabOverride ?? activeTab));
      }
      const qs = params.toString();
      const q = qs ? `?${qs}` : "";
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

  function selectTab(idx: number) {
    activeTab = idx;
    if (!previewMode) {
      loadWidget(false, idx);
    }
  }

  async function nextMeme() {
    if (previewMode || memeCooldown) return;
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

  function requestTriggerAction() {
    if (kiosk || actionBusy) return;
    if (item.widget?.confirm) {
      confirmOpen = true;
      return;
    }
    executeAction();
  }

  async function executeAction() {
    confirmOpen = false;
    if (previewMode) {
      actionFeedback = { ok: true, msg: "Preview action simulated" };
      setTimeout(() => (actionFeedback = null), 2000);
      return;
    }
    actionBusy = true;
    actionFeedback = null;
    try {
      const res = await api<{ ok: boolean; message?: string; action?: string; data?: Record<string, unknown> }>(
        `/api/boards/${encodeURIComponent(boardSlug)}/widgets/${encodeURIComponent(item.id)}/action`,
        { method: "POST" }
      );
      if (res.data) {
        data = res.data;
      }
      actionFeedback = { ok: true, msg: res.message || res.action || "Done" };
      const isWoL = item.widget?.options?.mode === "wol" || res.action === "wol";
      if (isWoL && (item.widget?.options?.status_host || effectiveData?.status_host)) {
        setTimeout(() => loadWidget(true), 4500);
      }
    } catch (e) {
      actionFeedback = { ok: false, msg: e instanceof Error ? e.message : "Action failed" };
    } finally {
      actionBusy = false;
      setTimeout(() => (actionFeedback = null), 3500);
    }
  }

  $effect(() => {
    if (previewMode) return;
    const widgetType = item.widget?.type;
    const widgetId = item.id;
    const statusHost = String(item.widget?.options?.status_host || "");
    if (widgetType && widgetId) {
      void statusHost;
      untrack(() => loadWidget(false));
    }
  });

  function handleWindowKey(ev: KeyboardEvent) {
    if (ev.key === "Escape") {
      lightboxOpen = false;
      iframeLightbox = false;
      confirmOpen = false;
    }
  }

  function submitWebSearch(ev: Event) {
    ev.preventDefault();
    const engine = typeof effectiveData?.engine === "string" ? effectiveData.engine : "https://duckduckgo.com/?q=";
    if (searchQuery.trim()) {
      window.open(engine + encodeURIComponent(searchQuery.trim()), "_blank", "noopener,noreferrer");
    }
  }

  const colSpan = $derived(Math.max(1, Math.min(groupCols, item.w || 3)));
  const rowSpan = $derived(Math.max(1, Math.min(12, item.h || 1)));
  const isPinned = $derived(Boolean((item.x && item.x > 0) || (item.y && item.y > 0)));
  const isButtonStyle = $derived(item.style === "button");
  const isActiveState = $derived(Boolean(effectiveData?.active));
  const tileAccent = $derived(item.color || item.icon_color || "");
  const canInvokeWidgetAction = $derived(
    !kiosk &&
      (canEdit || Boolean(item.widget?.allow_viewers)) &&
      ((item.widget?.type === "action") ||
        (item.widget?.type === "home-assistant" &&
          String(effectiveData?.tap_action || item.widget?.options?.tap_action || "") !== "none" &&
          String(effectiveData?.tap_action || item.widget?.options?.tap_action || "") !== ""))
  );
  const tileStyle = $derived.by(() => {
    const parts: string[] = [];
    if (!inEditWrapper) {
      parts.push(`--col-span:${colSpan}`, `--row-span:${rowSpan}`);
      if (isPinned) {
        parts.push(`--pin-col:${Math.max(1, item.x || 1)}`, `--pin-row:${Math.max(1, item.y || 1)}`);
      }
    }
    if (tileAccent) {
      parts.push(`--tile-accent:${tileAccent}`);
    }
    return parts.join(";");
  });
</script>

<svelte:window onkeydown={handleWindowKey} />

<article
  class="card tile"
  class:ha-button-tile={isButtonStyle}
  class:ha-active={isButtonStyle && isActiveState}
  class:pinned={isPinned && !inEditWrapper}
  class:hide-mobile={Boolean(item.hide_on_mobile) && !inEditWrapper}
  class:in-edit={inEditWrapper}
  style={tileStyle}
>
  <div class="tile-head">
    <div class="tile-title-wrap">
      <div
        class="icon-frame"
        class:tinted={Boolean(item.icon_color || (isButtonStyle && isActiveState))}
        style={item.icon_color ? `--ic-color:${item.icon_color};` : ""}
      >
        {#if item.icon?.startsWith("emoji:")}
          <span class="tile-emoji" aria-hidden="true">{item.icon.slice(6)}</span>
        {:else if item.icon?.startsWith("mdi:") && (item.icon_color || isButtonStyle)}
          <span
            class="tile-mdi-mask"
            style={`background-color:${item.icon_color || (isActiveState ? "var(--compass)" : "var(--foam)")}; -webkit-mask-image:url(/api/icons/${encodeURIComponent(item.icon)}); mask-image:url(/api/icons/${encodeURIComponent(item.icon)});`}
            aria-hidden="true"
          ></span>
        {:else if item.icon}
          <img class="tile-icon" src={`/api/icons/${encodeURIComponent(item.icon)}`} alt="" width="28" height="28" loading="lazy" />
        {:else}
          <span class="tile-mono-icon" aria-hidden="true">{item.name.slice(0, 2).toUpperCase()}</span>
        {/if}
      </div>
      <div class="tile-meta">
        {#if item.href}
          <a class="tile-name" href={item.href} target="_blank" rel="noopener noreferrer">{item.name}</a>
        {:else}
          <span class="tile-name">{item.name}</span>
        {/if}
        {#if item.description}
          <span class="tile-desc" title={item.description}>{item.description}</span>
        {:else if item.widget?.type === "home-assistant" && effectiveData?.state !== undefined}
          <span class="tile-desc mono">{String(effectiveData.state)}{effectiveData.unit ? ` ${String(effectiveData.unit)}` : ""}</span>
        {/if}
      </div>
    </div>

    <div class="tile-badges">
      {#if containerStatus}
        <span
          class="badge-container"
          class:running={containerStatus.state === "running"}
          class:stopped={containerStatus.state !== "running"}
          title={`${containerStatus.name} (${containerStatus.status})`}
        >
          <span class="mini-dot"></span>
          {containerStatus.state === "running"
            ? containerStatus.cpu_percent && containerStatus.cpu_percent > 0
              ? `${Math.round(containerStatus.cpu_percent)}%`
              : "Up"
            : containerStatus.state}
        </span>
      {:else if item.discovered}
        <span class="badge-disc" title="Discovered from container labels">Docker</span>
      {/if}
      {#if item.hide_on_mobile && inEditWrapper}
        <span class="badge-disc" title="Hidden on small screens (<640px)">Mobile off</span>
      {/if}
      {#if stale}
        <span class="badge-stale" title="Serving cached fallback while upstream is unreachable">Stale</span>
      {/if}
      {#if item.widget?.type === "ping" && effectiveData}
        <span class="status-dot" class:up={effectiveData.up === true} class:down={effectiveData.up === false} title={effectiveData.up ? `Up (${effectiveData.latency_ms}ms)` : "Down"}></span>
      {/if}
      {#if item.widget?.type === "action" && effectiveData?.status_host}
        <span
          class="status-dot"
          class:up={effectiveData.online === true}
          class:down={effectiveData.online === false}
          title={effectiveData.online ? `Online (${effectiveData.probe || "probe"} · ${effectiveData.latency_ms ?? 0}ms)` : `Offline (${effectiveData.status_host})`}
        ></span>
      {/if}
      {#if item.widget?.type === "home-assistant" && canInvokeWidgetAction}
        <button
          type="button"
          class="ha-toggle-btn"
          class:active={isActiveState}
          disabled={actionBusy}
          onclick={requestTriggerAction}
          title="Trigger Home Assistant action"
        >
          {actionBusy ? "..." : isActiveState ? "ON" : "Run"}
        </button>
      {/if}
    </div>
  </div>

  {#snippet widgetBody(wType: string, wData: Record<string, any>)}
    {#if wType === "server-stats"}
      <div class="metrics-row">
        <div><span class="m-lbl">CPU</span><span class="m-val mono">{wData.cpu_percent}%</span></div>
        <div><span class="m-lbl">RAM</span><span class="m-val mono">{wData.ram_percent}%</span></div>
        <div><span class="m-lbl">Disk</span><span class="m-val mono">{wData.disk_percent}%</span></div>
      </div>
    {:else if wType === "moorage" && wData.summary}
      {@const sum = wData.summary as Record<string, number>}
      <div class="metrics-row">
        <div><span class="m-lbl">Hosts</span><span class="m-val mono">{sum.hostsOnline}/{sum.hostsTotal}</span></div>
        <div><span class="m-lbl">Stacks</span><span class="m-val mono">{sum.stacksRunning}/{sum.stacksTotal}</span></div>
        <div><span class="m-lbl">Updates</span><span class="m-val mono" class:accent={sum.updatesAvailable > 0}>{sum.updatesAvailable}</span></div>
      </div>
    {:else if wType === "beszel" && wData.mode === "overview" && Array.isArray(wData.systems)}
      {@const systems = wData.systems as Array<{ name: string; status: string; cpu: string; mem: string; disk: string }>}
      <div class="list-compact">
        <div class="list-row">
          <span class="m-lbl">Systems</span>
          <span class="pill-mini" class:up={Number(wData.online) === Number(wData.total)}>{wData.online}/{wData.total} up</span>
        </div>
        {#each systems.slice(0, 5) as sys}
          <div class="list-row">
            <span class="row-host">
              <span class="status-dot" class:up={sys.status === "up"} class:down={sys.status !== "up"}></span>
              <span>{sys.name}</span>
            </span>
            <span class="mono m-lbl">CPU {sys.cpu}% · RAM {sys.mem}%</span>
          </div>
        {/each}
      </div>
    {:else if wType === "tailscale" && Array.isArray(wData.devices)}
      {@const devices = wData.devices as Array<{ name: string; ip: string; online: boolean }>}
      <div class="list-compact">
        <div class="list-row">
          <span class="m-lbl">Tailnet</span>
          <span class="pill-mini up">{wData.online}/{wData.total} online</span>
        </div>
        {#each devices.slice(0, 5) as dev}
          <div class="list-row">
            <span class="row-host">
              <span class="status-dot" class:up={dev.online} class:down={!dev.online}></span>
              <span>{dev.name}</span>
            </span>
            <span class="mono m-lbl">{dev.ip}</span>
          </div>
        {/each}
      </div>
    {:else if wType === "docker-containers" && (Array.isArray(wData) || Array.isArray(wData.items))}
      {@const cList = Array.isArray(wData) ? wData : (wData.items as Array<{ name: string; state: string }>)}
      <div class="list-compact">
        {#each cList.slice(0, 5) as c}
          <div class="list-row">
            <span>{c.name}</span>
            <span class="pill-mini" class:up={c.state === "running"}>{c.state}</span>
          </div>
        {/each}
      </div>
    {:else if wType === "ping"}
      <div class="metrics-row">
        <div><span class="m-lbl">Status</span><span class="m-val">{wData.up ? "Up" : "Down"}</span></div>
        <div><span class="m-lbl">Latency</span><span class="m-val mono">{wData.latency_ms ?? 0} ms</span></div>
      </div>
    {:else if wType === "home-assistant"}
      {#if !isButtonStyle}
        <div class="metrics-row">
          <div>
            <span class="m-lbl">{String(wData.friendly_name || wData.entity_id || "Entity")}</span>
            <span class="m-val mono" class:accent={isActiveState}>
              {String(wData.state ?? "-")}{wData.unit ? ` ${String(wData.unit)}` : ""}
            </span>
          </div>
          {#if wData.secondary_value !== undefined}
            <div>
              <span class="m-lbl">{String(wData.secondary_label || "Detail")}</span>
              <span class="m-val mono">{String(wData.secondary_value)}</span>
            </div>
          {/if}
        </div>
      {/if}
    {:else if wType === "action"}
      <div class="action-row">
        <button
          type="button"
          class="btn btn-primary action-trigger"
          disabled={actionBusy || kiosk || (!canEdit && !item.widget?.allow_viewers)}
          onclick={requestTriggerAction}
        >
          {actionBusy ? "Running..." : String(wData.label || item.widget?.options?.label || "Trigger")}
        </button>
        {#if wData.status_host}
          <span class="pill-mini" class:up={wData.online === true}>
            {wData.online ? `Online (${wData.latency_ms ?? 0}ms)` : "Offline"}
          </span>
        {/if}
        {#if actionFeedback}
          <span class="act-msg" class:ok={actionFeedback.ok} class:fail={!actionFeedback.ok}>{actionFeedback.msg}</span>
        {/if}
      </div>
    {:else if wType === "iframe"}
      {@const frameURL = String(wData.url || item.widget?.url || "")}
      {@const frameH = Number(wData.height_px || 240)}
      <div class="iframe-wrap">
        <div class="iframe-bar">
          <span class="mono iframe-host">{frameURL}</span>
          <div style="display:flex;gap:6px;">
            <button type="button" class="btn btn-ghost iframe-btn" onclick={() => (iframeLightbox = true)}>Expand</button>
            <a class="btn btn-ghost iframe-btn" href={frameURL} target="_blank" rel="noopener noreferrer">Open ↗</a>
          </div>
        </div>
        {#if frameURL}
          <iframe
            title={item.name}
            src={frameURL}
            style={`height:${Math.max(120, Math.min(600, frameH))}px;`}
            sandbox="allow-scripts allow-same-origin allow-forms allow-popups"
            referrerpolicy="no-referrer"
            loading="lazy"
          ></iframe>
        {/if}
      </div>
    {:else if wType === "meme"}
      <div class="meme-box">
        {#if wData.image_url}
          <button class="meme-thumb-btn" onclick={() => (lightboxOpen = true)} aria-label="Open full meme in lightbox">
            <img class="meme-thumb" src={String(wData.image_url)} alt={String(wData.title || "Meme")} loading="lazy" />
          </button>
        {:else}
          <div class="meme-placeholder">Meme preview ready (connect or click Refresh)</div>
        {/if}
        <div class="meme-foot">
          <span class="meme-title" title={String(wData.title || "")}>{wData.title || "Meme"}</span>
          <span class="m-lbl">{wData.source}</span>
        </div>
      </div>
    {:else if wType === "rss" && Array.isArray(wData.items)}
      <div class="list-compact">
        {#each (wData.items as Array<{ title: string; link: string }>).slice(0, 4) as entry}
          <a class="list-link" href={entry.link} target="_blank" rel="noopener noreferrer">{entry.title}</a>
        {/each}
      </div>
    {:else if wType === "releases" && Array.isArray(wData.releases)}
      <div class="list-compact">
        {#each (wData.releases as Array<{ tag_name: string; html_url: string }>).slice(0, 4) as rel}
          <a class="list-link mono" href={rel.html_url} target="_blank" rel="noopener noreferrer">{rel.tag_name}</a>
        {/each}
      </div>
    {:else if wType === "weather" && wData.current}
      {@const cur = wData.current as Record<string, unknown>}
      <div class="metrics-row">
        <div><span class="m-lbl">{wData.location || "Weather"}</span><span class="m-val mono">{cur.temperature_2m}°C</span></div>
        <div><span class="m-lbl">Wind</span><span class="m-val mono">{cur.wind_speed_10m} km/h</span></div>
      </div>
    {:else if wType === "calendar"}
      <div class="metrics-row">
        <div><span class="m-lbl">{wData.note || "Today"}</span><span class="m-val mono">{wData.today}</span></div>
      </div>
    {:else if wType === "search"}
      <form onsubmit={submitWebSearch} class="search-inline">
        <input class="input" bind:value={searchQuery} placeholder={String(wData.placeholder || "Web search...")} />
        <button class="btn btn-secondary" type="submit">Go</button>
      </form>
    {:else if Array.isArray(wData.metrics)}
      <div class="metrics-row">
        {#each wData.metrics as Array<{ label: string; value: string; unit?: string }> as m}
          <div>
            <span class="m-lbl">{m.label}</span>
            <span class="m-val mono">{m.value}{m.unit || ""}</span>
          </div>
        {/each}
      </div>
    {/if}
  {/snippet}

  {#if item.widget}
    {#if effectiveLoading && !effectiveData}
      <div class="skeleton-row">
        <div class="skeleton" style="height:18px;width:45%"></div>
        <div class="skeleton" style="height:14px;width:70%"></div>
      </div>
    {:else if effectiveError && !effectiveData}
      <div class="w-error">
        <span>{effectiveError}</span>
        {#if !previewMode}
          <button class="btn btn-secondary" onclick={() => loadWidget(true)}>Retry</button>
        {/if}
      </div>
    {:else if effectiveData}
      {#if item.widget.type === "tabs" && Array.isArray(effectiveData.tabs)}
        {@const tabsMeta = effectiveData.tabs as Array<{ label: string; type: string }>}
        <div class="tab-strip" role="tablist">
          {#each tabsMeta as t, tIdx}
            <button
              type="button"
              role="tab"
              aria-selected={(effectiveData.active_tab ?? activeTab) === tIdx}
              class="tab-pill"
              class:active={(effectiveData.active_tab ?? activeTab) === tIdx}
              onclick={() => selectTab(tIdx)}
            >
              {t.label}
            </button>
          {/each}
        </div>
        {#if effectiveData.tab_error}
          <div class="w-error"><span>{String(effectiveData.tab_error)}</span></div>
        {:else if effectiveData.tab_data}
          {@render widgetBody(String(effectiveData.tab_type || ""), effectiveData.tab_data as Record<string, any>)}
        {/if}
      {:else}
        {@render widgetBody(item.widget.type, effectiveData)}
      {/if}
    {/if}
  {/if}

  {#if actionFeedback && item.widget?.type !== "action"}
    <div class="act-msg" class:ok={actionFeedback.ok} class:fail={!actionFeedback.ok}>{actionFeedback.msg}</div>
  {/if}
</article>

{#if confirmOpen}
  <div class="lightbox-backdrop" role="dialog" aria-modal="true" aria-label="Confirm action">
    <div class="card confirm-card">
      <h3>Confirm {item.name}</h3>
      <p>{item.widget?.confirm_text || `Execute action on ${item.name}?`}</p>
      <div style="display:flex;justify-content:flex-end;gap:8px;">
        <button type="button" class="btn btn-ghost" onclick={() => (confirmOpen = false)}>Cancel</button>
        <button type="button" class="btn btn-primary" onclick={executeAction}>Run</button>
      </div>
    </div>
  </div>
{/if}

{#if lightboxOpen && item.widget?.type === "meme" && effectiveData}
  <div class="lightbox-backdrop" role="dialog" aria-modal="true" aria-label="Meme Lightbox">
    <div class="card lightbox-panel">
      <div class="lightbox-head">
        <div>
          <strong>{effectiveData.title || "Meme"}</strong>
          <span class="m-lbl" style="margin-left:8px;">{effectiveData.source}</span>
        </div>
        <div style="display:flex;gap:8px;align-items:center;">
          {#if effectiveData.post_url}
            <a class="btn btn-secondary" href={String(effectiveData.post_url)} target="_blank" rel="noopener noreferrer">Source</a>
          {/if}
          {#if !kiosk && !previewMode}
            <button class="btn btn-secondary" disabled={memeCooldown} onclick={nextMeme}>
              {memeCooldown ? "Wait..." : "Next meme"}
            </button>
          {/if}
          <button class="btn btn-primary" onclick={() => (lightboxOpen = false)}>Close</button>
        </div>
      </div>
      <div class="lightbox-body">
        <img src={String(effectiveData.image_url || "")} alt={String(effectiveData.title || "Meme")} />
      </div>
    </div>
  </div>
{/if}

{#if iframeLightbox && item.widget?.type === "iframe"}
  {@const frameURL = String(effectiveData?.url || item.widget.url || "")}
  <div class="lightbox-backdrop" role="dialog" aria-modal="true" aria-label={item.name}>
    <div class="card lightbox-panel" style="width:92vw;height:88vh;">
      <div class="lightbox-head">
        <strong>{item.name}</strong>
        <div style="display:flex;gap:8px;">
          <a class="btn btn-secondary" href={frameURL} target="_blank" rel="noopener noreferrer">Open in new tab ↗</a>
          <button class="btn btn-primary" onclick={() => (iframeLightbox = false)}>Close</button>
        </div>
      </div>
      <iframe
        title={item.name}
        src={frameURL}
        style="width:100%;flex:1;border:none;"
        sandbox="allow-scripts allow-same-origin allow-forms allow-popups"
        referrerpolicy="no-referrer"
      ></iframe>
    </div>
  </div>
{/if}

<style>
  .tile {
    grid-column: span var(--col-span, 3);
    grid-row: span var(--row-span, 1);
    padding: var(--card-pad-y) var(--card-pad-x);
    min-height: var(--tile-height);
    display: flex;
    flex-direction: column;
    gap: 10px;
    transition: box-shadow 150ms ease, transform 150ms ease;
  }
  .tile.pinned {
    grid-column: var(--pin-col) / span var(--col-span, 3);
    grid-row: var(--pin-row) / span var(--row-span, 1);
  }
  .tile.in-edit {
    grid-column: auto !important;
    grid-row: auto !important;
    width: 100%;
    height: 100%;
    min-height: 100%;
  }
  .tile.ha-button-tile {
    padding: 12px 14px;
    min-height: 60px;
    justify-content: center;
    background: color-mix(in srgb, var(--tile-accent, var(--card-bg)) 10%, var(--card-bg));
  }
  .tile.ha-button-tile.ha-active {
    box-shadow: 0 0 0 1px color-mix(in srgb, var(--tile-accent, var(--compass)) 55%, transparent), var(--card-shadow);
    background: color-mix(in srgb, var(--tile-accent, var(--compass)) 16%, var(--card-bg));
  }
  .tile-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
  }
  .tile-title-wrap {
    display: flex;
    align-items: center;
    gap: 10px;
    min-width: 0;
  }
  .icon-frame {
    width: 34px;
    height: 34px;
    border-radius: 9px;
    display: grid;
    place-items: center;
    flex-shrink: 0;
  }
  .icon-frame.tinted {
    background: color-mix(in srgb, var(--ic-color, var(--compass)) 18%, var(--pier-raised));
    border: 1px solid color-mix(in srgb, var(--ic-color, var(--compass)) 32%, transparent);
  }
  .ha-button-tile .icon-frame {
    width: 38px;
    height: 38px;
    border-radius: 10px;
    background: color-mix(in srgb, var(--ic-color, var(--tile-accent, var(--compass))) 16%, var(--pier-raised));
  }
  .tile-mdi-mask {
    width: 22px;
    height: 22px;
    display: block;
    -webkit-mask-repeat: no-repeat;
    mask-repeat: no-repeat;
    -webkit-mask-position: center;
    mask-position: center;
    -webkit-mask-size: contain;
    mask-size: contain;
  }
  .tile-emoji {
    font-size: 20px;
    line-height: 1;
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
  .ha-toggle-btn {
    border: 1px solid var(--rope-strong);
    background: var(--pier-raised);
    color: var(--mist);
    border-radius: 999px;
    padding: 4px 10px;
    font-size: 11px;
    font-weight: 600;
    cursor: pointer;
  }
  .ha-toggle-btn.active {
    background: var(--tile-accent, var(--compass));
    color: var(--compass-ink);
    border-color: transparent;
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
  .action-row {
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
  }
  .action-trigger {
    flex-shrink: 0;
  }
  .act-msg {
    font-size: 12px;
  }
  .act-msg.ok {
    color: var(--afloat);
  }
  .act-msg.fail {
    color: var(--adrift-text);
  }
  .iframe-wrap {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .iframe-bar {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
  }
  .iframe-host {
    font-size: 11px;
    color: var(--haze);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .iframe-btn {
    height: 24px;
    padding: 0 8px;
    font-size: 11px;
  }
  .iframe-wrap iframe {
    width: 100%;
    border: 1px solid var(--rope-strong);
    border-radius: 8px;
    background: var(--well);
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
  .meme-placeholder {
    height: 90px;
    border-radius: 8px;
    background: var(--well);
    border: 1px dashed var(--rope-strong);
    display: grid;
    place-items: center;
    font-size: 12px;
    color: var(--haze);
    padding: 8px;
    text-align: center;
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
  .confirm-card {
    width: 100%;
    max-width: 380px;
    padding: 20px;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .confirm-card h3,
  .confirm-card p {
    margin: 0;
  }
  .confirm-card p {
    color: var(--mist);
    font-size: 13px;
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
  .badge-container {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 11px;
    padding: 1px 7px;
    border-radius: 999px;
    background: var(--pier-raised);
    color: var(--haze);
    border: 1px solid var(--rope);
  }
  .badge-container .mini-dot {
    width: 6px;
    height: 6px;
    border-radius: 999px;
    background: var(--becalmed);
  }
  .badge-container.running {
    color: var(--afloat);
    border-color: rgba(61, 214, 140, 0.35);
    background: rgba(61, 214, 140, 0.1);
  }
  .badge-container.running .mini-dot {
    background: var(--afloat);
  }
  .badge-container.stopped {
    color: var(--adrift-text);
    border-color: rgba(242, 95, 92, 0.35);
  }
  .badge-container.stopped .mini-dot {
    background: var(--adrift);
  }
  .row-host {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }
  .tab-strip {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
    border-bottom: 1px solid var(--rope);
    padding-bottom: 6px;
  }
  .tab-pill {
    border: 1px solid transparent;
    background: transparent;
    color: var(--haze);
    border-radius: 999px;
    padding: 2px 8px;
    font-size: 11px;
    cursor: pointer;
  }
  .tab-pill:hover {
    color: var(--foam);
    background: var(--pier-raised);
  }
  .tab-pill.active {
    color: var(--compass-ink);
    background: var(--compass);
    font-weight: 600;
  }
  @media (max-width: 1023px) {
    .tile {
      grid-column: span 6 !important;
      grid-row: span 1 !important;
    }
  }
  @media (max-width: 639px) {
    .tile {
      grid-column: span 1 !important;
      grid-row: span 1 !important;
    }
    .tile.hide-mobile {
      display: none;
    }
  }
</style>
