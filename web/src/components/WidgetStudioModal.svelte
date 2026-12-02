<script lang="ts">
  import { onMount, untrack } from "svelte";
  import {
    api,
    type GroupConfig,
    type HAEntityOption,
    type ItemConfig,
    type TabWidgetConfig,
    type WidgetConfig,
  } from "../lib/api";
  import {
    COLOR_SWATCHES,
    MEME_PRESETS,
    TEMPLATE_CATEGORIES,
    WIDGET_TEMPLATES,
    sampleDataForWidget,
    type TemplateCategory,
    type WidgetTemplate,
  } from "../lib/templates";
  import IconPicker from "./IconPicker.svelte";
  import WidgetCard from "./WidgetCard.svelte";

  interface Props {
    groups: GroupConfig[];
    boardCols?: number;
    initialGroupIdx?: number;
    editGroupIdx?: number | null;
    editItemIdx?: number | null;
    existingItem?: ItemConfig | null;
    onSave: (targetGroupIdx: number, item: ItemConfig) => void;
    onDelete?: () => void;
    onClose: () => void;
  }

  let {
    groups,
    boardCols = 12,
    initialGroupIdx = 0,
    editGroupIdx = null,
    editItemIdx = null,
    existingItem = null,
    onSave,
    onDelete,
    onClose,
  }: Props = $props();

  const isEditing = untrack(() => Boolean(existingItem && editGroupIdx !== null && editItemIdx !== null));
  let step = $state<"gallery" | "configure">(isEditing ? "configure" : "gallery");

  // Gallery filters
  let catFilter = $state<TemplateCategory>("all");
  let searchQuery = $state("");

  // Item form state
  const initIt = untrack(() => existingItem);
  let targetGroupIdx = $state(untrack(() => (editGroupIdx !== null ? editGroupIdx : initialGroupIdx)));
  let itemID = $state(initIt?.id || "");
  let name = $state(initIt?.name || "");
  let href = $state(initIt?.href || "");
  let description = $state(initIt?.description || "");
  let icon = $state(initIt?.icon || "");
  let iconColor = $state(initIt?.icon_color || "");
  let styleMode = $state<"card" | "button">((initIt?.style as "card" | "button") || "card");
  let cardColor = $state(initIt?.color || "");
  let w = $state(initIt?.w || 3);
  let h = $state(initIt?.h || 1);
  let minW = $state(initIt?.min_w || 0);
  let maxW = $state(initIt?.max_w || 0);
  let minH = $state(initIt?.min_h || 0);
  let maxH = $state(initIt?.max_h || 0);
  let containerName = $state(initIt?.container || "");
  let hideOnMobile = $state(Boolean(initIt?.hide_on_mobile));
  let ping = $state(initIt?.ping || "");

  // Widget fields
  let widgetType = $state(initIt?.widget?.type || "");
  let widgetURL = $state(initIt?.widget?.url || "");
  let widgetRefresh = $state(initIt?.widget?.refresh || "");
  let allowViewers = $state(Boolean(initIt?.widget?.allow_viewers));
  let confirmAction = $state(Boolean(initIt?.widget?.confirm));
  let confirmText = $state(initIt?.widget?.confirm_text || "");

  // Type-specific options
  const initOpts = untrack(() => (initIt?.widget?.options || {}) as Record<string, unknown>);
  let haEntityID = $state(String(initOpts.entity_id || ""));
  let haTapAction = $state(String(initOpts.tap_action || "toggle"));
  let haSecAttr = $state(String(initOpts.secondary_attribute || ""));
  let haEntities = $state<HAEntityOption[]>([]);
  let haEntitiesErr = $state("");

  let actionMode = $state<"webhook" | "wol">(String(initOpts.mode || "webhook") === "wol" ? "wol" : "webhook");
  let actionLabel = $state(String(initOpts.label || "Run"));
  let actionMethod = $state(initIt?.widget?.method || String(initOpts.method || "POST"));
  let actionBody = $state(String(initOpts.body || ""));
  let wolMAC = $state(String(initOpts.mac || ""));
  let wolBroadcast = $state(String(initOpts.broadcast || "255.255.255.255"));
  let wolPort = $state(Number(initOpts.port || 9));
  let wolStatusHost = $state(String(initOpts.status_host || ""));
  let wolStatusPort = $state(Number(initOpts.status_port || 0));

  let beszelSystem = $state(String(initOpts.system || ""));
  let proxmoxInsecureTLS = $state(Boolean(initOpts.insecure_tls));
  let tailscaleTailnet = $state(String(initOpts.tailnet || "-"));
  let tabsList = $state<TabWidgetConfig[]>(
    untrack(() =>
      initIt?.widget?.tabs && initIt.widget.tabs.length > 0
        ? structuredClone(initIt.widget.tabs)
        : [
            { label: "Host", widget: { type: "server-stats" } },
            { label: "Containers", widget: { type: "docker-containers" } },
          ]
    )
  );

  let promQuery = $state(String(initOpts.query || "up"));
  let weatherLoc = $state(String(initOpts.location || "Prague"));
  let weatherLat = $state(String(initOpts.lat || "50.0755"));
  let weatherLon = $state(String(initOpts.lon || "14.4378"));
  let releasesRepo = $state(String(initOpts.repo || ""));
  let searchEngine = $state(String(initOpts.engine || "https://duckduckgo.com/?q="));
  let searchPlaceholder = $state(String(initOpts.placeholder || "Search..."));
  let calLabel = $state(String(initOpts.label || "Today"));
  let iframeHeight = $state(Number(initOpts.height_px || 260));

  // Meme options
  let memePreset = $state(String(initOpts.preset || ""));
  let memeSource = $state(initIt?.widget?.source || "xkcd");
  let memeCadence = $state(initIt?.widget?.cadence || "daily");
  let memeSubreddits = $state((initIt?.widget?.subreddits || []).join(", "));
  let memeAllowNSFW = $state(Boolean(initIt?.widget?.allow_nsfw));

  // Secrets picker state
  let secretKeys = $state<string[]>([]);
  let secretMode = $state<"keep" | "existing" | "new" | "none">(
    initIt?.widget?.has_secrets ? "keep" : "none"
  );
  let selectedSecretKey = $state("");
  let newSecretKeyName = $state("");
  let newSecretValue = $state("");
  let basicUsername = $state("");

  let advancedOpen = $state(false);
  let saving = $state(false);
  let formError = $state("");

  // Preview state
  let previewData = $state<Record<string, unknown> | null>(null);
  let previewLoading = $state(false);
  let previewError = $state("");
  let previewStatus = $state<"sample" | "loading" | "live" | "offline">("sample");
  let previewLatencyMs = $state<number | null>(null);

  const secretTargetField = $derived.by(() => {
    switch (widgetType) {
      case "adguard":
      case "beszel":
        return "password";
      case "jellyfin":
      case "plex":
      case "moorage":
      case "prometheus":
      case "releases":
      case "action":
      case "http-json":
      case "proxmox":
      case "tailscale":
      case "speedtest-tracker":
        return "token";
      default:
        return "api_key";
    }
  });

  const needsSecretUI = $derived(
    [
      "pihole",
      "adguard",
      "sonarr",
      "radarr",
      "jellyfin",
      "plex",
      "moorage",
      "prometheus",
      "http-json",
      "releases",
      "beszel",
      "proxmox",
      "tailscale",
      "speedtest-tracker",
    ].includes(widgetType) || (widgetType === "action" && actionMode === "webhook")
  );

  async function loadSecretsList() {
    try {
      const res = await api<{ keys: string[] }>("/api/admin/secrets");
      secretKeys = res.keys || [];
    } catch {
      secretKeys = [];
    }
  }

  async function loadHAEntities() {
    haEntitiesErr = "";
    try {
      const res = await api<{ entities: HAEntityOption[] }>("/api/admin/integrations/home-assistant/entities");
      haEntities = res.entities || [];
    } catch (e) {
      haEntitiesErr = e instanceof Error ? e.message : "Home Assistant not configured in Settings -> Integrations";
    }
  }

  onMount(() => {
    loadSecretsList();
    if (widgetType === "home-assistant") {
      loadHAEntities();
    }
    if (widgetType && !previewData) {
      previewData = sampleDataForWidget(buildDraftItem(false));
    }
  });

  function applyTemplate(tpl: WidgetTemplate) {
    name = tpl.name === "Service Link" ? "" : tpl.name;
    icon = tpl.icon;
    iconColor = tpl.iconColor || "";
    styleMode = tpl.style || "card";
    w = Math.min(boardCols, tpl.w);
    h = tpl.h;
    minW = tpl.minW || 0;
    maxW = tpl.maxW || 0;
    minH = tpl.minH || 0;
    maxH = tpl.maxH || 0;
    href = tpl.defaultHref || "";
    widgetType = tpl.widgetType;
    widgetURL = tpl.defaultWidgetURL || "";
    widgetRefresh = tpl.defaultRefresh || "";
    newSecretKeyName = tpl.defaultSecretHint || "";
    secretMode = tpl.defaultSecretHint ? "new" : "none";
    newSecretValue = "";

    const opts = tpl.defaultOptions || {};
    if (tpl.widgetType === "home-assistant") {
      haEntityID = String(opts.entity_id || "light.living_room");
      haTapAction = String(opts.tap_action || "toggle");
      loadHAEntities();
    } else if (tpl.widgetType === "action") {
      actionMode = String(opts.mode || "webhook") === "wol" ? "wol" : "webhook";
      actionLabel = String(opts.label || "Trigger");
      actionMethod = String(opts.method || "POST");
      wolMAC = String(opts.mac || "");
      wolBroadcast = String(opts.broadcast || "255.255.255.255");
      wolPort = Number(opts.port || 9);
      wolStatusHost = String(opts.status_host || "");
      wolStatusPort = Number(opts.status_port || 0);
    } else if (tpl.widgetType === "beszel") {
      beszelSystem = String(opts.system || "");
    } else if (tpl.widgetType === "proxmox") {
      proxmoxInsecureTLS = Boolean(opts.insecure_tls);
    } else if (tpl.widgetType === "tailscale") {
      tailscaleTailnet = String(opts.tailnet || "-");
    } else if (tpl.widgetType === "tabs") {
      tabsList = [
        { label: "Host", widget: { type: "server-stats" } },
        { label: "Containers", widget: { type: "docker-containers" } },
      ];
    } else if (tpl.widgetType === "weather") {
      weatherLoc = String(opts.location || "Prague");
      weatherLat = String(opts.lat || "50.0755");
      weatherLon = String(opts.lon || "14.4378");
    } else if (tpl.widgetType === "prometheus") {
      promQuery = String(opts.query || "up");
    } else if (tpl.widgetType === "releases") {
      releasesRepo = String(opts.repo || "");
    } else if (tpl.widgetType === "search") {
      searchEngine = String(opts.engine || "https://duckduckgo.com/?q=");
      searchPlaceholder = String(opts.placeholder || "Search...");
    } else if (tpl.widgetType === "calendar") {
      calLabel = String(opts.label || "Today");
    } else if (tpl.widgetType === "meme") {
      applyMemePreset(String(opts.preset || "xkcd"));
    } else if (tpl.widgetType === "iframe") {
      iframeHeight = Number(opts.height_px || 260);
    }

    previewData = tpl.sampleData ? structuredClone(tpl.sampleData) : null;
    previewStatus = "sample";
    previewError = "";
    step = "configure";
  }

  function applyMemePreset(presetId: string) {
    memePreset = presetId;
    const found = MEME_PRESETS.find((p) => p.id === presetId);
    if (!found) return;
    memeSource = found.source;
    if (found.url !== undefined) widgetURL = found.url;
    if (found.subreddits) memeSubreddits = found.subreddits.join(", ");
    else if (found.source !== "meme-api") memeSubreddits = "";
  }

  function buildDraftItem(includeNewSecretRef: boolean): ItemConfig {
    const slugID = itemID || (name.trim() || widgetType || "tile").toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/(^-|-$)/g, "");
    let widget: WidgetConfig | undefined = undefined;
    if (widgetType) {
      const options: Record<string, unknown> = {};
      if (widgetType === "home-assistant") {
        options.entity_id = haEntityID.trim();
        options.tap_action = haTapAction;
        if (haSecAttr.trim()) options.secondary_attribute = haSecAttr.trim();
      } else if (widgetType === "action") {
        options.mode = actionMode;
        options.label = actionLabel.trim() || "Trigger";
        if (actionMode === "webhook") {
          options.method = actionMethod;
          if (actionBody.trim()) options.body = actionBody.trim();
        } else {
          options.mac = wolMAC.trim();
          options.broadcast = wolBroadcast.trim() || "255.255.255.255";
          options.port = wolPort || 9;
          if (wolStatusHost.trim()) options.status_host = wolStatusHost.trim();
          if (wolStatusPort > 0) options.status_port = wolStatusPort;
        }
      } else if (widgetType === "beszel") {
        if (beszelSystem.trim()) options.system = beszelSystem.trim();
      } else if (widgetType === "proxmox") {
        if (proxmoxInsecureTLS) options.insecure_tls = true;
      } else if (widgetType === "tailscale") {
        options.tailnet = tailscaleTailnet.trim() || "-";
      } else if (widgetType === "prometheus") {
        options.query = promQuery.trim() || "up";
      } else if (widgetType === "weather") {
        options.location = weatherLoc.trim() || "Prague";
        options.lat = weatherLat.trim() || "50.0755";
        options.lon = weatherLon.trim() || "14.4378";
      } else if (widgetType === "releases") {
        options.repo = releasesRepo.trim();
      } else if (widgetType === "search") {
        options.engine = searchEngine.trim() || "https://duckduckgo.com/?q=";
        options.placeholder = searchPlaceholder.trim() || "Search...";
      } else if (widgetType === "calendar") {
        options.label = calLabel.trim() || "Today";
      } else if (widgetType === "iframe") {
        options.height_px = iframeHeight || 260;
      } else if (widgetType === "meme" && memePreset) {
        options.preset = memePreset;
      }

      widget = {
        type: widgetType,
        url: widgetURL.trim() || undefined,
        refresh: widgetRefresh.trim() || undefined,
        ...(widgetType === "action" ? { method: actionMethod } : {}),
        ...(widgetType === "tabs"
          ? {
              tabs: tabsList
                .filter((t) => t.widget?.type)
                .map((t) => ({
                  label: t.label.trim() || t.widget.type,
                  widget: {
                    type: t.widget.type,
                    url: t.widget.url?.trim() || undefined,
                    options: t.widget.options,
                  },
                })),
            }
          : {}),
        ...(widgetType === "meme"
          ? {
              source: memeSource,
              cadence: memeCadence,
              subreddits: memeSubreddits
                .split(",")
                .map((s) => s.trim())
                .filter(Boolean),
              allow_nsfw: memeAllowNSFW,
            }
          : {}),
        ...(widgetType === "action" || widgetType === "home-assistant"
          ? {
              allow_viewers: allowViewers,
              confirm: confirmAction,
              confirm_text: confirmText.trim() || undefined,
            }
          : {}),
        options: Object.keys(options).length > 0 ? options : undefined,
      };

      if (includeNewSecretRef && needsSecretUI) {
        if (secretMode === "existing" && selectedSecretKey) {
          (widget as unknown as Record<string, string>)[secretTargetField] = `\${secret:${selectedSecretKey}}`;
        } else if (secretMode === "new" && newSecretValue.trim()) {
          const cleanK = (newSecretKeyName.trim() || `${slugID}_key`).replace(/[^a-z0-9_]/gi, "_");
          (widget as unknown as Record<string, string>)[secretTargetField] = `\${secret:${cleanK}}`;
        } else if (secretMode === "none" && isEditing) {
          widget.clear_secrets = [secretTargetField, "username", "password", "token", "api_key"];
        }
        if ((widgetType === "adguard" || widgetType === "beszel") && basicUsername.trim()) {
          const userK = (newSecretKeyName.trim() || `${slugID}_user`).replace(/[^a-z0-9_]/gi, "_") + "_user";
          widget.username = `\${secret:${userK}}`;
        }
      }
    }

    return {
      id: slugID,
      name: name.trim() || widgetType || "Untitled",
      href: href.trim() || undefined,
      description: description.trim() || undefined,
      icon: icon.trim() || undefined,
      icon_color: iconColor.trim() || undefined,
      style: styleMode,
      color: cardColor.trim() || undefined,
      container: containerName.trim() || undefined,
      ping: ping.trim() || undefined,
      hide_on_mobile: hideOnMobile || undefined,
      min_w: minW > 0 ? minW : undefined,
      max_w: maxW > 0 ? maxW : undefined,
      min_h: minH > 0 ? minH : undefined,
      max_h: maxH > 0 ? maxH : undefined,
      w,
      h,
      x: initIt?.x || undefined,
      y: initIt?.y || undefined,
      widget,
    };
  }

  function hasValidPreviewTarget(): boolean {
    if (!widgetType) return false;
    if (["server-stats", "docker-containers", "weather", "calendar", "search", "action"].includes(widgetType)) {
      return true;
    }
    if (widgetType === "tabs") return tabsList.length > 0;
    if (widgetType === "tailscale") return secretMode !== "none";
    if (widgetType === "home-assistant") return haEntityID.trim().length > 2;
    if (widgetType === "releases") return releasesRepo.trim().includes("/");
    if (widgetType === "meme") {
      if (memeSource === "rss" || memeSource === "json" || memeSource === "lemmy") {
        return /^https?:\/\/.+/.test(widgetURL.trim());
      }
      return true;
    }
    return /^https?:\/\/[^/\s]+/.test(widgetURL.trim());
  }

  let abortCtrl: AbortController | null = null;
  async function runLivePreview() {
    if (!widgetType || !hasValidPreviewTarget()) return;
    if (abortCtrl) abortCtrl.abort();
    abortCtrl = new AbortController();
    previewLoading = true;
    previewStatus = "loading";
    previewError = "";
    const t0 = performance.now();
    try {
      const draft = buildDraftItem(false);
      const ephemeral: Record<string, string> = {};
      if (draft.widget && needsSecretUI) {
        if (secretMode === "new" && newSecretValue.trim()) {
          ephemeral._preview_key = newSecretValue.trim();
          (draft.widget as unknown as Record<string, string>)[secretTargetField] = "${secret:_preview_key}";
        } else if (secretMode === "existing" && selectedSecretKey) {
          (draft.widget as unknown as Record<string, string>)[secretTargetField] = `\${secret:${selectedSecretKey}}`;
        }
        if ((widgetType === "adguard" || widgetType === "beszel") && basicUsername.trim()) {
          ephemeral._preview_user = basicUsername.trim();
          draft.widget.username = "${secret:_preview_user}";
        }
      }
      const res = await api<{ data?: Record<string, unknown>; error?: string }>("/api/admin/widgets/preview", {
        method: "POST",
        signal: abortCtrl.signal,
        body: JSON.stringify({ item: draft, ephemeral_secrets: ephemeral }),
      });
      if (res.error) {
        previewError = res.error;
        previewStatus = "offline";
      } else if (res.data) {
        previewData = res.data;
        previewStatus = "live";
        previewLatencyMs = Math.round(performance.now() - t0);
      }
    } catch (e) {
      if ((e as Error).name === "AbortError") return;
      previewError = e instanceof Error ? e.message : "Upstream unreachable";
      previewStatus = "offline";
    } finally {
      previewLoading = false;
    }
  }

  // Debounced auto-preview when inputs change on step 2
  $effect(() => {
    if (step !== "configure" || !widgetType) return;
    // Subscribe to reactive fields that affect server preview:
    const _deps = [
      widgetType, widgetURL, haEntityID, haTapAction, haSecAttr, promQuery,
      weatherLoc, weatherLat, weatherLon, releasesRepo, memeSource, memeCadence,
      memeSubreddits, memeAllowNSFW, secretMode, selectedSecretKey, newSecretValue,
      basicUsername, actionMode, actionLabel, wolStatusHost, wolStatusPort,
      beszelSystem, proxmoxInsecureTLS, tailscaleTailnet, tabsList,
      searchEngine, searchPlaceholder, calLabel, iframeHeight,
    ];
    void _deps;
    const timer = setTimeout(() => {
      if (hasValidPreviewTarget()) {
        runLivePreview();
      } else {
        previewData = sampleDataForWidget(untrack(() => buildDraftItem(false)));
        previewStatus = "sample";
        previewError = "";
      }
    }, 650);
    return () => clearTimeout(timer);
  });

  async function handleSubmit(ev: Event) {
    ev.preventDefault();
    if (!name.trim()) {
      formError = "Name is required";
      return;
    }
    saving = true;
    formError = "";
    try {
      const slugID = itemID || name.trim().toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/(^-|-$)/g, "");
      if (needsSecretUI && secretMode === "new" && newSecretValue.trim()) {
        const cleanKey = (newSecretKeyName.trim() || `${slugID}_key`).replace(/[^a-z0-9_]/gi, "_");
        await api<{ ref: string }>("/api/admin/secrets", {
          method: "POST",
          body: JSON.stringify({ key: cleanKey, value: newSecretValue.trim() }),
        });
        newSecretKeyName = cleanKey;
      }
      if ((widgetType === "adguard" || widgetType === "beszel") && secretMode === "new" && basicUsername.trim()) {
        const cleanUserKey = ((newSecretKeyName.trim() || `${slugID}_user`).replace(/[^a-z0-9_]/gi, "_")) + "_user";
        await api("/api/admin/secrets", {
          method: "POST",
          body: JSON.stringify({ key: cleanUserKey, value: basicUsername.trim() }),
        });
      }
      const finalItem = buildDraftItem(true);
      onSave(targetGroupIdx, finalItem);
    } catch (e) {
      formError = e instanceof Error ? e.message : "Failed to save item";
    } finally {
      saving = false;
    }
  }

  const filteredTemplates = $derived(
    WIDGET_TEMPLATES.filter((t) => {
      if (catFilter !== "all" && t.category !== catFilter) return false;
      const q = searchQuery.trim().toLowerCase();
      if (!q) return true;
      return t.name.toLowerCase().includes(q) || t.description.toLowerCase().includes(q) || t.widgetType.toLowerCase().includes(q);
    })
  );

  const previewItem = $derived(buildDraftItem(false));
</script>

<div class="studio-backdrop" role="dialog" aria-modal="true" aria-label={isEditing ? "Edit Widget" : "Add Widget"}>
  <div class="card studio-shell" class:gallery-size={step === "gallery"}>
    <header class="studio-head">
      <div style="display:flex;align-items:center;gap:10px;">
        {#if step === "configure"}
          <button type="button" class="btn btn-ghost" onclick={() => (step = "gallery")}>← Templates</button>
        {/if}
        <div>
          <h3>
            {#if step === "gallery"}
              Choose Service or Widget Template
            {:else if isEditing}
              Edit Tile · {name || existingItem?.name}
            {:else}
              Configure · {name || widgetType || "Service Link"}
            {/if}
          </h3>
        </div>
      </div>
      <button type="button" class="btn btn-ghost" onclick={onClose}>Close</button>
    </header>

    {#if step === "gallery"}
      <div class="gallery-body">
        <div class="gallery-filters">
          <input class="input g-search" bind:value={searchQuery} placeholder="Search templates (e.g. pi-hole, home assistant, wol, meme...)" />
          <div class="cat-pills">
            {#each TEMPLATE_CATEGORIES as cat}
              <button
                type="button"
                class="btn btn-ghost"
                class:active={catFilter === cat.id}
                onclick={() => (catFilter = cat.id)}
              >{cat.label}</button>
            {/each}
          </div>
        </div>

        <div class="tpl-grid">
          {#each filteredTemplates as tpl}
            <button type="button" class="card tpl-card" onclick={() => applyTemplate(tpl)}>
              <div class="tpl-top">
                <span class="tpl-ic">
                  <img src={`/api/icons/${encodeURIComponent(tpl.icon)}`} alt="" width="24" height="24" loading="lazy" />
                </span>
                <span class="mono tpl-size">{tpl.w}×{tpl.h}</span>
              </div>
              <strong>{tpl.name}</strong>
              <small>{tpl.description}</small>
            </button>
          {/each}
        </div>
      </div>
    {:else}
      <form class="studio-split" onsubmit={handleSubmit}>
        <!-- LEFT COLUMN: Sticky Live Preview -->
        <aside class="preview-col">
          <div class="preview-head">
            <span class="lbl-caps">Live Preview</span>
            <div style="display:flex;align-items:center;gap:6px;">
              <span
                class="status-badge"
                class:live={previewStatus === "live"}
                class:offline={previewStatus === "offline"}
              >
                {#if previewStatus === "loading"}
                  Checking...
                {:else if previewStatus === "live"}
                  Live{previewLatencyMs !== null ? ` (${previewLatencyMs} ms)` : ""}
                {:else if previewStatus === "offline"}
                  Offline (save still works)
                {:else}
                  Sample preview
                {/if}
              </span>
              {#if widgetType}
                <button type="button" class="btn btn-ghost refresh-btn" onclick={runLivePreview} title="Refresh live preview">↻</button>
              {/if}
            </div>
          </div>

          <div class="preview-stage">
            <div class="preview-mini-grid">
              <WidgetCard
                boardSlug="_preview"
                item={previewItem}
                groupCols={Math.max(boardCols, w)}
                inEditWrapper={true}
                canEdit={true}
                previewMode={true}
                previewData={previewData}
                previewLoading={previewLoading}
                previewError={previewError}
              />
            </div>
          </div>

          <div class="preview-controls">
            <div class="ctrl-group">
              <span class="lbl-caps">Width (board {boardCols} cols)</span>
              <div class="seg-row">
                {#each [...new Set([2, 3, 4, 6, 8, boardCols].filter((v) => v <= boardCols))] as sz}
                  <button type="button" class="seg-btn" class:active={w === sz} onclick={() => (w = sz)}>
                    {sz === boardCols ? `Full · ${sz}` : sz}
                  </button>
                {/each}
              </div>
            </div>

            <div class="ctrl-group">
              <span class="lbl-caps">Height & Style</span>
              <div class="seg-row">
                {#each [1, 2, 3] as hv}
                  <button type="button" class="seg-btn" class:active={h === hv} onclick={() => (h = hv)}>{hv}r</button>
                {/each}
                <button type="button" class="seg-btn" class:active={styleMode === "card"} onclick={() => (styleMode = "card")}>Card</button>
                <button type="button" class="seg-btn" class:active={styleMode === "button"} onclick={() => (styleMode = "button")}>HA Button</button>
              </div>
            </div>

            <div class="ctrl-group">
              <span class="lbl-caps">Tile Tint Color</span>
              <div class="swatches">
                <button type="button" class="sw-clear" class:selected={!cardColor} onclick={() => (cardColor = "")}>None</button>
                {#each COLOR_SWATCHES as sw}
                  <button
                    type="button"
                    class="sw-dot"
                    class:selected={cardColor === sw}
                    style={`background:${sw}`}
                    aria-label={`Tile color ${sw}`}
                    onclick={() => (cardColor = sw)}
                  ></button>
                {/each}
              </div>
            </div>
          </div>
        </aside>

        <!-- RIGHT COLUMN: Context-Aware Form -->
        <div class="form-col">
          {#if formError}
            <div class="err-box">{formError}</div>
          {/if}

          <section class="f-sec">
            <h4>Basics</h4>
            <div class="row-2">
              <label class="f">
                <span>Placement / Group</span>
                <select class="input" bind:value={targetGroupIdx}>
                  <option value={-1}>Standalone (Ungrouped on canvas)</option>
                  {#each groups as g, idx}
                    <option value={idx}>{g.name}</option>
                  {/each}
                </select>
              </label>
              <label class="f">
                <span>Name</span>
                <input class="input" bind:value={name} required placeholder="e.g. Pi-hole DNS" />
              </label>
            </div>
            <div class="row-2">
              <label class="f">
                <span>Click Link URL (optional)</span>
                <input class="input" bind:value={href} placeholder="https://service.lan" />
              </label>
              <label class="f">
                <span>Subtitle / Description</span>
                <input class="input" bind:value={description} placeholder="Short description" />
              </label>
            </div>
            <div class="f">
              <span>Icon (Upload, Homelab Logo, HA MDI or Emoji)</span>
              <IconPicker value={icon} {iconColor} onChange={(ic, clr) => { icon = ic; iconColor = clr; }} />
            </div>
          </section>

          {#if widgetType}
            <section class="f-sec">
              <h4>Widget Settings · <span class="mono">{widgetType}</span></h4>

              {#if widgetType === "server-stats" || widgetType === "docker-containers"}
                <p class="hint">
                  {#if widgetType === "server-stats"}
                    Reads local CPU, RAM, and disk metrics directly from the Deck host. No URL or API key required.
                  {:else}
                    Lists containers discovered from the read-only Docker socket mounted into Deck.
                  {/if}
                </p>
              {:else if widgetType === "ping"}
                <label class="f">
                  <span>Ping URL</span>
                  <input class="input" bind:value={widgetURL} placeholder="https://service.lan (falls back to Click Link URL)" />
                </label>
              {:else if widgetType === "home-assistant"}
                {#if haEntitiesErr}
                  <div class="warn-hint">{haEntitiesErr}. Configure URL & token in Settings → Integrations → Home Assistant.</div>
                {/if}
                <label class="f">
                  <span>Entity ID</span>
                  <input class="input mono" list="ha-entity-list" bind:value={haEntityID} placeholder="light.living_room" required />
                  <datalist id="ha-entity-list">
                    {#each haEntities as ent}
                      <option value={ent.entity_id}>{ent.name || ent.entity_id} ({ent.state}{ent.unit ? ` ${ent.unit}` : ""})</option>
                    {/each}
                  </datalist>
                </label>
                <div class="row-2">
                  <label class="f">
                    <span>Click Action</span>
                    <select class="input" bind:value={haTapAction}>
                      <option value="toggle">Toggle (default)</option>
                      <option value="turn_on">Turn On</option>
                      <option value="turn_off">Turn Off</option>
                      <option value="none">Read-only (no button)</option>
                    </select>
                  </label>
                  <label class="f">
                    <span>Secondary Attribute (optional)</span>
                    <input class="input mono" bind:value={haSecAttr} placeholder="e.g. brightness, battery_level" />
                  </label>
                </div>
                <div class="check-row">
                  <label><input type="checkbox" bind:checked={allowViewers} /> Allow non-editor viewers to click</label>
                  <label><input type="checkbox" bind:checked={confirmAction} /> Ask confirmation first</label>
                </div>
                {#if confirmAction}
                  <label class="f">
                    <span>Confirmation prompt text</span>
                    <input class="input" bind:value={confirmText} placeholder="Are you sure?" />
                  </label>
                {/if}
              {:else if widgetType === "action"}
                <div class="row-2">
                  <label class="f">
                    <span>Action Mode</span>
                    <select class="input" bind:value={actionMode}>
                      <option value="webhook">HTTP Webhook</option>
                      <option value="wol">Wake-on-LAN (Magic Packet)</option>
                    </select>
                  </label>
                  <label class="f">
                    <span>Button Label</span>
                    <input class="input" bind:value={actionLabel} placeholder="e.g. Wake NAS" />
                  </label>
                </div>
                {#if actionMode === "webhook"}
                  <div class="row-2">
                    <label class="f">
                      <span>HTTP Method</span>
                      <select class="input" bind:value={actionMethod}>
                        <option value="POST">POST</option>
                        <option value="GET">GET</option>
                        <option value="PUT">PUT</option>
                      </select>
                    </label>
                    <label class="f">
                      <span>Webhook URL</span>
                      <input class="input" bind:value={widgetURL} placeholder="https://n8n.lan/webhook/..." required />
                    </label>
                  </div>
                  {#if actionMethod !== "GET"}
                    <label class="f">
                      <span>JSON Body (optional)</span>
                      <textarea class="input mono" style="height:64px;padding:8px;" bind:value={actionBody} placeholder={`{"trigger": "deck"}`}></textarea>
                    </label>
                  {/if}
                {:else}
                  <div class="row-2">
                    <label class="f">
                      <span>Target MAC Address</span>
                      <input class="input mono" bind:value={wolMAC} placeholder="AA:BB:CC:DD:EE:FF" required />
                    </label>
                    <label class="f">
                      <span>Broadcast IP</span>
                      <input class="input mono" bind:value={wolBroadcast} placeholder="255.255.255.255" />
                    </label>
                  </div>
                  <div class="row-2">
                    <label class="f">
                      <span>Status Probe Host / IP (optional live status)</span>
                      <input class="input mono" bind:value={wolStatusHost} placeholder="192.168.1.50 or http://nas.lan" />
                    </label>
                    <label class="f">
                      <span>Status Probe Port (0 = auto common ports)</span>
                      <input class="input mono" type="number" min="0" max="65535" bind:value={wolStatusPort} placeholder="0" />
                    </label>
                  </div>
                  <div class="hint">
                    Uses non-privileged TCP/HTTP reachability checks (compatible with rootless Docker). Broadcasts work best with <code>network_mode: host</code> or directed subnet broadcast.
                  </div>
                {/if}
                <div class="check-row">
                  <label><input type="checkbox" bind:checked={allowViewers} /> Allow viewers to trigger</label>
                  <label><input type="checkbox" bind:checked={confirmAction} /> Ask confirmation before running</label>
                </div>
                {#if confirmAction}
                  <label class="f">
                    <span>Confirmation message</span>
                    <input class="input" bind:value={confirmText} placeholder="Run this action now?" />
                  </label>
                {/if}
              {:else if widgetType === "weather"}
                <label class="f"><span>City Label</span><input class="input" bind:value={weatherLoc} /></label>
                <div class="row-2">
                  <label class="f"><span>Latitude</span><input class="input mono" bind:value={weatherLat} /></label>
                  <label class="f"><span>Longitude</span><input class="input mono" bind:value={weatherLon} /></label>
                </div>
              {:else if widgetType === "rss"}
                <label class="f"><span>RSS / Atom Feed URL</span><input class="input" bind:value={widgetURL} placeholder="https://..." required /></label>
              {:else if widgetType === "releases"}
                <label class="f"><span>GitHub Repository</span><input class="input mono" bind:value={releasesRepo} placeholder="owner/repo" required /></label>
              {:else if widgetType === "search"}
                <label class="f"><span>Search Engine URL Prefix</span><input class="input" bind:value={searchEngine} placeholder="https://duckduckgo.com/?q=" /></label>
                <label class="f"><span>Input Placeholder</span><input class="input" bind:value={searchPlaceholder} /></label>
              {:else if widgetType === "calendar"}
                <label class="f"><span>Card Label</span><input class="input" bind:value={calLabel} /></label>
              {:else if widgetType === "iframe"}
                <label class="f"><span>Embed URL</span><input class="input" bind:value={widgetURL} placeholder="https://grafana.lan/..." required /></label>
                <label class="f">
                  <span>Height (px)</span>
                  <input class="input mono" type="number" min="120" max="700" step="20" bind:value={iframeHeight} />
                </label>
                <p class="hint">Note: Apps sending <code>X-Frame-Options: DENY</code> block framing; Deck keeps a one-click "Open ↗" link on the card.</p>
              {:else if widgetType === "meme"}
                <label class="f">
                  <span>Verified Source Preset</span>
                  <select class="input" value={memePreset} onchange={(e) => applyMemePreset((e.currentTarget as HTMLSelectElement).value)}>
                    <option value="">Custom / Manual</option>
                    {#each MEME_PRESETS as mp}
                      <option value={mp.id}>{mp.label}</option>
                    {/each}
                  </select>
                </label>
                {#if memePreset}
                  <p class="hint">{MEME_PRESETS.find((p) => p.id === memePreset)?.description}</p>
                {/if}
                <div class="row-2">
                  <label class="f">
                    <span>Engine Source</span>
                    <select class="input" bind:value={memeSource}>
                      <option value="xkcd">XKCD</option>
                      <option value="meme-api">Meme-API</option>
                      <option value="lemmy">Lemmy</option>
                      <option value="rss">RSS Feed</option>
                      <option value="json">JSON Endpoint</option>
                      <option value="local">Local Folder (/data/memes/)</option>
                    </select>
                  </label>
                  <label class="f">
                    <span>Rotation Cadence</span>
                    <select class="input" bind:value={memeCadence}>
                      <option value="daily">A Meme a Day (daily)</option>
                      <option value="hourly">An Hour a Meme (hourly)</option>
                      <option value="15m">Every 15 minutes</option>
                    </select>
                  </label>
                </div>
                {#if memeSource === "meme-api"}
                  <label class="f"><span>Subreddits (comma-separated)</span><input class="input" bind:value={memeSubreddits} placeholder="ProgrammerHumor, homelabmemes" /></label>
                {:else if memeSource === "lemmy" || memeSource === "rss" || memeSource === "json"}
                  <label class="f"><span>Feed / Community URL</span><input class="input" bind:value={widgetURL} placeholder="https://..." /></label>
                {/if}
                <label class="check-single"><input type="checkbox" bind:checked={memeAllowNSFW} /> Allow NSFW posts (SFW-only by default)</label>
              {:else if widgetType === "beszel"}
                <div class="row-2">
                  <label class="f">
                    <span>Beszel Hub URL</span>
                    <input class="input" bind:value={widgetURL} placeholder="http://beszel.lan:8090" required />
                  </label>
                  <label class="f">
                    <span>System Name or ID (optional — empty = overview)</span>
                    <input class="input" bind:value={beszelSystem} placeholder="e.g. proxmox-host" />
                  </label>
                </div>
              {:else if widgetType === "proxmox"}
                <label class="f">
                  <span>Proxmox API Base URL</span>
                  <input class="input" bind:value={widgetURL} placeholder="https://10.0.0.2:8006" required />
                </label>
                <label class="check-single">
                  <input type="checkbox" bind:checked={proxmoxInsecureTLS} />
                  Allow self-signed Proxmox TLS certificate
                </label>
                <p class="hint">Enter API Token as <code>user@pam!tokenid=secret-uuid</code> below.</p>
              {:else if widgetType === "tailscale"}
                <div class="row-2">
                  <label class="f">
                    <span>Tailnet (- for default)</span>
                    <input class="input mono" bind:value={tailscaleTailnet} placeholder="-" />
                  </label>
                  <label class="f">
                    <span>API Base URL (optional)</span>
                    <input class="input" bind:value={widgetURL} placeholder="https://api.tailscale.com" />
                  </label>
                </div>
              {:else if widgetType === "tabs"}
                <div class="tabs-builder">
                  <div style="display:flex;justify-content:space-between;align-items:center;">
                    <span class="lbl-caps">Stacked Sub-Widgets</span>
                    <button
                      type="button"
                      class="btn btn-secondary"
                      onclick={() => (tabsList = [...tabsList, { label: `Tab ${tabsList.length + 1}`, widget: { type: "ping", url: "" } }])}
                    >
                      + Add Tab
                    </button>
                  </div>
                  {#each tabsList as tb, tIdx}
                    <div class="tab-item-row">
                      <input class="input" bind:value={tb.label} placeholder="Tab label" />
                      <select class="input" bind:value={tb.widget.type}>
                        <option value="server-stats">Host Stats</option>
                        <option value="docker-containers">Docker Containers</option>
                        <option value="ping">Ping</option>
                        <option value="beszel">Beszel</option>
                        <option value="proxmox">Proxmox VE</option>
                        <option value="tailscale">Tailscale</option>
                        <option value="speedtest-tracker">Speedtest Tracker</option>
                        <option value="pihole">Pi-hole</option>
                        <option value="adguard">AdGuard Home</option>
                        <option value="prometheus">Prometheus</option>
                        <option value="home-assistant">Home Assistant</option>
                        <option value="rss">RSS</option>
                        <option value="releases">Releases</option>
                        <option value="weather">Weather</option>
                        <option value="http-json">HTTP JSON</option>
                      </select>
                      {#if !["server-stats", "docker-containers"].includes(tb.widget.type)}
                        <input
                          class="input"
                          value={tb.widget.url || ""}
                          oninput={(e) => (tb.widget.url = (e.currentTarget as HTMLInputElement).value)}
                          placeholder="URL (if needed)"
                        />
                      {/if}
                      <button
                        type="button"
                        class="btn btn-ghost"
                        disabled={tabsList.length <= 1}
                        onclick={() => (tabsList = tabsList.filter((_, i) => i !== tIdx))}
                        title="Remove tab"
                      >
                        ×
                      </button>
                    </div>
                  {/each}
                </div>
              {:else}
                <!-- Declarative homelab widgets: pihole, adguard, sonarr, radarr, jellyfin, plex, uptimekuma, moorage, prometheus, speedtest-tracker, http-json -->
                <label class="f">
                  <span>Service API Base URL</span>
                  <input class="input" bind:value={widgetURL} placeholder="http://10.0.0.2:8080" required />
                </label>
                {#if widgetType === "prometheus"}
                  <label class="f">
                    <span>PromQL Query</span>
                    <input class="input mono" bind:value={promQuery} placeholder="up" />
                  </label>
                {/if}
              {/if}

              {#if needsSecretUI}
                <div class="secret-box">
                  <span class="lbl-caps">API Key / Credential (stored in secrets.yaml)</span>
                  <div class="secret-modes">
                    {#if initIt?.widget?.has_secrets}
                      <label><input type="radio" bind:group={secretMode} value="keep" /> Keep current</label>
                    {/if}
                    <label><input type="radio" bind:group={secretMode} value="existing" /> Pick from secrets.yaml</label>
                    <label><input type="radio" bind:group={secretMode} value="new" /> Enter new key</label>
                    <label><input type="radio" bind:group={secretMode} value="none" /> No auth / Clear</label>
                  </div>

                  {#if secretMode === "existing"}
                    <select class="input mono" bind:value={selectedSecretKey}>
                      <option value="">-- Select key from secrets.yaml --</option>
                      {#each secretKeys as sk}
                        <option value={sk}>${`{secret:${sk}}`}</option>
                      {/each}
                    </select>
                  {:else if secretMode === "new"}
                    <div class="row-2">
                      {#if widgetType === "adguard" || widgetType === "beszel"}
                        <label class="f">
                          <span>{widgetType === "beszel" ? "Hub Login Email" : "Username"}</span>
                          <input class="input" bind:value={basicUsername} placeholder={widgetType === "beszel" ? "admin@example.com" : ""} />
                        </label>
                      {/if}
                      <label class="f">
                        <span>{widgetType === "adguard" || widgetType === "beszel" ? "Password" : "API Key / Token"}</span>
                        <input class="input" type="password" bind:value={newSecretValue} placeholder="Paste key..." />
                      </label>
                    </div>
                  {/if}
                </div>
              {/if}
            </section>
          {/if}

          <details class="adv-details" bind:open={advancedOpen}>
            <summary>Advanced (Container badge, Mobile visibility, Bounds, Refresh, Secret key)</summary>
            <div class="adv-grid">
              <label class="f">
                <span>Docker Container Name (live status badge)</span>
                <input class="input mono" bind:value={containerName} placeholder="e.g. jellyfin, nginx" />
              </label>
              <label class="f">
                <span>Custom Refresh Interval</span>
                <input class="input mono" bind:value={widgetRefresh} placeholder="e.g. 30s, 5m" />
              </label>
              {#if needsSecretUI && secretMode === "new"}
                <label class="f">
                  <span>Custom Secret Key Name</span>
                  <input class="input mono" bind:value={newSecretKeyName} placeholder="auto-generated from name" />
                </label>
              {/if}
              <label class="f">
                <span>Override Ping Health URL</span>
                <input class="input" bind:value={ping} placeholder="https://..." />
              </label>
              <label class="f">
                <span>Min / Max Columns (0 = default)</span>
                <div style="display:flex;gap:6px;">
                  <input class="input mono" type="number" min="0" max={boardCols} bind:value={minW} placeholder="min W" />
                  <input class="input mono" type="number" min="0" max={boardCols} bind:value={maxW} placeholder="max W" />
                </div>
              </label>
              <label class="f">
                <span>Min / Max Rows (0 = default)</span>
                <div style="display:flex;gap:6px;">
                  <input class="input mono" type="number" min="0" max="12" bind:value={minH} placeholder="min H" />
                  <input class="input mono" type="number" min="0" max="12" bind:value={maxH} placeholder="max H" />
                </div>
              </label>
            </div>
            <label class="check-single" style="margin-top:8px;">
              <input type="checkbox" bind:checked={hideOnMobile} />
              Hide this widget on small mobile screens (&lt; 640px)
            </label>
          </details>

          <footer class="studio-foot">
            <div>
              {#if isEditing && onDelete}
                <button type="button" class="btn btn-danger" onclick={onDelete}>Remove Tile</button>
              {/if}
            </div>
            <div style="display:flex;gap:8px;">
              <button type="button" class="btn btn-ghost" onclick={onClose}>Cancel</button>
              <button type="submit" class="btn btn-primary" disabled={saving}>
                {saving ? "Saving..." : isEditing ? "Apply Changes" : "Add to Board"}
              </button>
            </div>
          </footer>
        </div>
      </form>
    {/if}
  </div>
</div>

<style>
  .studio-backdrop {
    position: fixed;
    inset: 0;
    background: rgba(5, 10, 14, 0.78);
    display: grid;
    place-items: center;
    z-index: 65;
    padding: 16px;
  }
  .studio-shell {
    width: 100%;
    max-width: 1040px;
    max-height: 90vh;
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }
  .studio-shell.gallery-size {
    max-width: 920px;
  }
  .studio-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    padding: 12px 18px;
    border-bottom: 1px solid var(--rope-strong);
  }
  .studio-head h3 {
    margin: 0;
    font-size: 16px;
  }
  .gallery-body {
    padding: 18px;
    overflow: auto;
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .gallery-filters {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .cat-pills {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .cat-pills .active {
    background: var(--compass-wash);
    color: var(--compass-text);
  }
  .tpl-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(195px, 1fr));
    gap: 10px;
  }
  .tpl-card {
    padding: 14px;
    border: 1px solid var(--rope);
    text-align: left;
    cursor: pointer;
    display: flex;
    flex-direction: column;
    gap: 6px;
    transition: border-color 140ms ease, transform 140ms ease;
  }
  .tpl-card:hover {
    border-color: var(--compass);
    transform: translateY(-1px);
  }
  .tpl-top {
    display: flex;
    justify-content: space-between;
    align-items: center;
  }
  .tpl-ic {
    width: 32px;
    height: 32px;
    border-radius: 8px;
    background: var(--pier-raised);
    display: grid;
    place-items: center;
  }
  .tpl-size {
    font-size: 11px;
    color: var(--haze);
  }
  .tpl-card small {
    color: var(--haze);
    font-size: 12px;
    line-height: 1.35;
  }
  .studio-split {
    display: grid;
    grid-template-columns: 380px 1fr;
    overflow: hidden;
    flex: 1;
  }
  .preview-col {
    background: var(--well);
    border-right: 1px solid var(--rope-strong);
    padding: 16px;
    display: flex;
    flex-direction: column;
    gap: 14px;
    overflow: auto;
  }
  .preview-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
  }
  .lbl-caps {
    font-size: 11px;
    text-transform: uppercase;
    letter-spacing: 0.04em;
    color: var(--haze);
    font-weight: 600;
  }
  .status-badge {
    font-size: 11px;
    padding: 2px 8px;
    border-radius: 999px;
    background: var(--pier-raised);
    color: var(--mist);
  }
  .status-badge.live {
    background: rgba(76, 195, 138, 0.16);
    color: var(--afloat);
  }
  .status-badge.offline {
    background: rgba(245, 196, 81, 0.16);
    color: var(--signal);
  }
  .refresh-btn {
    height: 24px;
    padding: 0 7px;
  }
  .preview-stage {
    padding: 14px;
    border-radius: 12px;
    background: var(--deep-water);
    border: 1px solid var(--rope);
  }
  .preview-mini-grid {
    display: grid;
    grid-template-columns: repeat(12, minmax(0, 1fr));
  }
  .preview-mini-grid :global(.tile) {
    grid-column: 1 / -1 !important;
  }
  .preview-controls {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .ctrl-group {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .seg-row {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
  }
  .seg-btn {
    border: 1px solid var(--rope-strong);
    background: var(--pier);
    color: var(--mist);
    border-radius: 6px;
    padding: 4px 8px;
    font-size: 11px;
    cursor: pointer;
  }
  .seg-btn.active {
    border-color: var(--compass);
    background: var(--compass-wash);
    color: var(--compass-text);
    font-weight: 600;
  }
  .swatches {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    align-items: center;
  }
  .sw-clear {
    border: 1px solid var(--rope-strong);
    background: var(--pier);
    border-radius: 6px;
    padding: 2px 7px;
    font-size: 11px;
    cursor: pointer;
    color: var(--mist);
  }
  .sw-dot {
    width: 20px;
    height: 20px;
    border-radius: 999px;
    border: 1px solid var(--rope-strong);
    cursor: pointer;
  }
  .sw-clear.selected,
  .sw-dot.selected {
    outline: 2px solid var(--foam);
    outline-offset: 2px;
  }
  .form-col {
    padding: 18px;
    overflow: auto;
    display: flex;
    flex-direction: column;
    gap: 16px;
  }
  .f-sec {
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding-bottom: 14px;
    border-bottom: 1px solid var(--rope);
  }
  .f-sec h4 {
    margin: 0;
    font-size: 13px;
    color: var(--compass-text);
  }
  .row-2 {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(190px, 1fr));
    gap: 10px;
  }
  .f {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 12px;
    color: var(--mist);
  }
  .hint,
  .warn-hint {
    margin: 0;
    font-size: 12px;
    color: var(--haze);
  }
  .warn-hint {
    color: var(--signal);
    background: rgba(245, 196, 81, 0.12);
    padding: 8px 10px;
    border-radius: 8px;
  }
  .check-row {
    display: flex;
    flex-wrap: wrap;
    gap: 14px;
    font-size: 12px;
  }
  .check-single {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 12px;
  }
  .secret-box {
    background: var(--well);
    border: 1px solid var(--rope-strong);
    border-radius: 10px;
    padding: 10px 12px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .secret-modes {
    display: flex;
    flex-wrap: wrap;
    gap: 12px;
    font-size: 12px;
  }
  .adv-details {
    font-size: 12px;
    color: var(--mist);
  }
  .adv-details summary {
    cursor: pointer;
    color: var(--haze);
  }
  .adv-grid {
    margin-top: 10px;
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
    gap: 10px;
  }
  .err-box {
    background: var(--adrift-wash);
    color: var(--adrift-text);
    padding: 8px 12px;
    border-radius: 8px;
    font-size: 12px;
  }
  .tabs-builder {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 10px;
    border-radius: 10px;
    border: 1px solid var(--rope-strong);
    background: var(--well);
  }
  .tab-item-row {
    display: grid;
    grid-template-columns: 1fr 1fr 1.2fr auto;
    gap: 6px;
    align-items: center;
  }
  .studio-foot {
    display: flex;
    justify-content: space-between;
    align-items: center;
    padding-top: 4px;
  }
  @media (max-width: 820px) {
    .studio-split {
      grid-template-columns: 1fr;
    }
    .preview-col {
      border-right: none;
      border-bottom: 1px solid var(--rope-strong);
    }
  }
</style>
