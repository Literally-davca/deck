<script lang="ts">
  import { onMount, untrack } from "svelte";
  import {
    api,
    type GroupConfig,
    type HAEntityOption,
    type ItemConfig,
    type TabWidgetConfig,
    type WidgetConfig,
    type WidgetFieldSpec,
  } from "../lib/api";
  import {
    COLOR_SWATCHES,
    CREDENTIAL_HELP,
    HTTP_JSON_RECIPES,
    MEME_PRESETS,
    TEMPLATE_CATEGORIES,
    WIDGET_TEMPLATES,
    WIDGET_UI_DOCS_BASE,
    sampleDataForWidget,
    templateIdForImage,
    widgetDocURL,
    type TemplateCategory,
    type WidgetTemplate,
  } from "../lib/templates";
  import { describeError } from "../lib/health";
  import { sizeOptions } from "../lib/grid";
  import { dismiss } from "../lib/dismiss";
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
  let failedTplIcons = $state<Record<string, boolean>>({});

  function tplInitials(label: string): string {
    const words = label.trim().split(/[\s/\-()]+/).filter(Boolean);
    if (words.length >= 2) return (words[0][0] + words[1][0]).toUpperCase();
    return label.slice(0, 2).toUpperCase() || "?";
  }

  // Safe deep clone that works on Svelte 5 $state/$props reactive Proxies without DataCloneError.
  function clonePlain<T>(val: T): T {
    if (val === undefined || val === null) return val;
    return JSON.parse(JSON.stringify($state.snapshot(val as never))) as T;
  }

  // Item form state
  const initIt = untrack(() => (existingItem ? clonePlain(existingItem) : null));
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
  let fit = $state(Boolean(initIt?.fit));

  // "192.168.1.5:8090" is what people type; the server needs a scheme.
  const serviceURL = () => {
    const u = widgetURL.trim();
    return !u || u.includes("://") || u.startsWith("/") || u.startsWith("${") ? u : `http://${u}`;
  };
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
  let widgetSocket = $state(initIt?.widget?.socket || "");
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
  let unifiSite = $state(String(initOpts.site || "default"));
  let tabsList = $state<TabWidgetConfig[]>(
    untrack(() =>
      initIt?.widget?.tabs && initIt.widget.tabs.length > 0
        ? clonePlain(initIt.widget.tabs)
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
  let httpFields = $state<WidgetFieldSpec[]>(
    untrack(() => (initIt?.widget?.fields ? clonePlain(initIt.widget.fields) : []))
  );
  let httpMethod = $state<"GET" | "POST">(
    untrack(() => (initIt?.widget?.method?.toUpperCase() === "POST" ? "POST" : "GET"))
  );
  let httpBody = $state(untrack(() => initIt?.widget?.body || ""));
  let httpHeaders = $state<Array<{ key: string; value: string }>>([]);
  let httpRecipe = $state("");

  function applyHTTPJSONRecipe(recipeId: string) {
    httpRecipe = recipeId;
    const rec = HTTP_JSON_RECIPES.find((r) => r.id === recipeId);
    if (!rec) return;
    if (!name.trim()) name = rec.label;
    if (!widgetURL.trim() || widgetURL === "https://api.example.lan/status") {
      widgetURL = rec.urlPlaceholder;
    }
    httpMethod = rec.method;
    httpBody = rec.body || "";
    httpHeaders = rec.headers ? clonePlain(rec.headers) : [];
    httpFields = clonePlain(rec.fields);
    previewData = sampleDataForWidget(buildDraftItem(false));
    previewStatus = "sample";
    previewError = "";
  }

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
  let previewLatencyMs = $state<number | null>(null);
  let previewStatus = $state<"sample" | "loading" | "live" | "offline" | "not-executed">("sample");

  const secretTargetField = $derived.by(() => {
    switch (widgetType) {
      case "adguard":
      case "beszel":
      case "npm":
      case "unifi":
      case "opnsense":
      case "wg-easy":
      case "qbittorrent":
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
      case "paperless":
      case "nextcloud":
      case "gitea":
      case "traefik":
        return "token";
      default:
        return "api_key";
    }
  });

  const needsUsernameUI = $derived(
    ["adguard", "beszel", "nextcloud", "traefik", "npm", "unifi", "opnsense", "qbittorrent"].includes(widgetType)
  );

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
      "immich",
      "paperless",
      "nextcloud",
      "gitea",
      "traefik",
      "npm",
      "unifi",
      "opnsense",
      "wg-easy",
      "prowlarr",
      "bazarr",
      "overseerr",
      "tautulli",
      "qbittorrent",
      "sabnzbd",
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

  // Running containers that match a template and aren't on the board yet.
  type Suggestion = { name: string; port?: number; tpl: WidgetTemplate };
  let suggestions = $state<Suggestion[]>([]);

  async function loadSuggestions() {
    try {
      const list = await api<Array<{ name: string; image: string; port?: number }>>("/api/admin/discovery/containers");
      const items = groups.flatMap((g) => g.items || []);
      const usedContainers = new Set(items.map((it) => it.container).filter(Boolean));
      const usedTypes = new Set(items.map((it) => it.widget?.type).filter(Boolean));
      suggestions = list
        .flatMap((c) => {
          const tpl = WIDGET_TEMPLATES.find((t) => t.id === templateIdForImage(c.image));
          return tpl && !usedContainers.has(c.name) && !usedTypes.has(tpl.widgetType) ? [{ name: c.name, port: c.port, tpl }] : [];
        })
        .slice(0, 4);
    } catch {
      suggestions = [];
    }
  }

  function applySuggestion(s: Suggestion) {
    applyTemplate(s.tpl);
    containerName = s.name;
    if (s.port) {
      const url = `http://${window.location.hostname}:${s.port}`;
      widgetURL = url;
      href = url;
    }
  }

  const hasSavedSecret = Boolean(initIt?.widget?.has_secrets);
  // Typing a credential stores a new one; leaving it empty keeps what is saved.
  function syncSecretMode() {
    secretMode = newSecretValue.trim() || basicUsername.trim() ? "new" : hasSavedSecret ? "keep" : "none";
  }

  const canTest = $derived(
    Boolean(widgetType) &&
      !["server-stats", "docker-containers", "calendar", "search", "iframe"].includes(widgetType) &&
      !(widgetType === "action" && actionMode === "webhook")
  );

  onMount(() => {
    if (!isEditing) loadSuggestions();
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
    confirmAction = false;
    if (tpl.widgetType === "home-assistant") {
      haEntityID = String(opts.entity_id || "light.living_room");
      haTapAction = String(opts.tap_action || "toggle");
      loadHAEntities();
    } else if (tpl.widgetType === "action") {
      actionMode = String(opts.mode || "webhook") === "wol" ? "wol" : "webhook";
      actionLabel = String(opts.label || "Trigger");
      actionMethod = String(opts.method || "POST");
      confirmAction = actionMode === "webhook";
      wolMAC = String(opts.mac || "");
      wolBroadcast = String(opts.broadcast || "255.255.255.255");
      wolPort = Number(opts.port || 9);
      wolStatusHost = String(opts.status_host || "");
      wolStatusPort = Number(opts.status_port || 0);
    } else if (tpl.widgetType === "beszel") {
      beszelSystem = String(opts.system || "");
    } else if (tpl.widgetType === "proxmox" || tpl.widgetType === "unifi" || tpl.widgetType === "opnsense") {
      proxmoxInsecureTLS = Boolean(opts.insecure_tls);
      if (tpl.widgetType === "unifi") {
        unifiSite = String(opts.site || "default");
      }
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
    } else if (tpl.widgetType === "http-json") {
      httpMethod = "GET";
      httpBody = "";
      httpHeaders = [];
      httpRecipe = "";
      httpFields = [
        { label: "Status", path: "status", unit: "" },
        { label: "Version", path: "version", unit: "" },
      ];
    } else {
      httpFields = [];
    }

    previewData = tpl.sampleData ? clonePlain(tpl.sampleData) : null;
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
      const options: Record<string, unknown> =
        widgetType === initIt?.widget?.type ? clonePlain(initOpts) : {};
      if (widgetType === "home-assistant") {
        options.entity_id = haEntityID.trim();
        options.tap_action = haTapAction;
        if (haSecAttr.trim()) options.secondary_attribute = haSecAttr.trim();
        else delete options.secondary_attribute;
      } else if (widgetType === "action") {
        options.mode = actionMode;
        options.label = actionLabel.trim() || "Trigger";
        if (actionMode === "webhook") {
          options.method = actionMethod;
          if (actionBody.trim()) options.body = actionBody.trim();
          else delete options.body;
        } else {
          options.mac = wolMAC.trim();
          options.broadcast = wolBroadcast.trim() || "255.255.255.255";
          options.port = wolPort || 9;
          if (wolStatusHost.trim()) options.status_host = wolStatusHost.trim();
          else delete options.status_host;
          if (wolStatusPort > 0) options.status_port = wolStatusPort;
          else delete options.status_port;
        }
      } else if (widgetType === "beszel") {
        if (beszelSystem.trim()) options.system = beszelSystem.trim();
        else delete options.system;
      } else if (widgetType === "proxmox" || widgetType === "opnsense") {
        if (proxmoxInsecureTLS) options.insecure_tls = true;
        else delete options.insecure_tls;
      } else if (widgetType === "unifi") {
        options.site = unifiSite.trim() || "default";
        if (proxmoxInsecureTLS) options.insecure_tls = true;
        else delete options.insecure_tls;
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
      } else if (widgetType === "meme") {
        if (memePreset) options.preset = memePreset;
        else delete options.preset;
      }

      const cleanedFields = httpFields
        .map((f) => ({
          label: f.label.trim(),
          path: f.path.trim(),
          ...(f.unit?.trim() ? { unit: f.unit.trim() } : {}),
          ...(f.format?.trim() ? { format: f.format.trim() } : {}),
        }))
        .filter((f) => f.label && f.path);

      const cleanedHeaders: Record<string, string> = {};
      if (widgetType === "http-json") {
        for (const h of httpHeaders) {
          if (h.key.trim() && h.value.trim()) {
            cleanedHeaders[h.key.trim()] = h.value.trim();
          }
        }
      }

      widget = {
        type: widgetType,
        url: serviceURL() || undefined,
        socket: widgetType === "moorage" ? (widgetSocket.trim() || undefined) : (widgetType === initIt?.widget?.type ? initIt?.widget?.socket : undefined),
        refresh: widgetRefresh.trim() || undefined,
        ...(widgetType === "action" ? { method: actionMethod } : {}),
        ...(widgetType === "http-json"
          ? {
              method: httpMethod !== "GET" ? httpMethod : undefined,
              body: httpMethod === "POST" && httpBody.trim() ? httpBody.trim() : undefined,
              headers: Object.keys(cleanedHeaders).length > 0 ? cleanedHeaders : undefined,
            }
          : {}),
        ...(widgetType === "http-json" && cleanedFields.length > 0
          ? { fields: cleanedFields }
          : widgetType !== "http-json" && widgetType === initIt?.widget?.type && initIt?.widget?.fields?.length
            ? { fields: initIt.widget.fields }
            : {}),
        ...(widgetType === "tabs"
          ? {
              tabs: tabsList
                .filter((t) => t.widget?.type)
                .map((t) => {
                  const sub = clonePlain(t.widget);
                  const trimmedURL = sub.url?.trim();
                  if (trimmedURL) sub.url = trimmedURL;
                  else delete sub.url;
                  return {
                    label: t.label.trim() || sub.type,
                    widget: sub,
                  };
                }),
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
        if (needsUsernameUI && basicUsername.trim()) {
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
      fit: fit || undefined,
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
    if (widgetType === "moorage") return Boolean(widgetSocket.trim()) || /^https?:\/\/[^/\s]+/.test(serviceURL());
    if (widgetType === "tailscale") return secretMode !== "none";
    if (widgetType === "home-assistant") return haEntityID.trim().length > 2;
    if (widgetType === "releases") return releasesRepo.trim().includes("/");
    if (widgetType === "meme") {
      if (memeSource === "rss" || memeSource === "json" || memeSource === "lemmy") {
        return /^https?:\/\/.+/.test(serviceURL());
      }
      return true;
    }
    return /^https?:\/\/[^/\s]+/.test(serviceURL());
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
        if (needsUsernameUI && basicUsername.trim()) {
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
        previewStatus = widgetType === "action" && actionMode === "webhook" ? "not-executed" : "live";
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
      beszelSystem, proxmoxInsecureTLS, tailscaleTailnet, unifiSite, widgetSocket,
      httpMethod, httpBody, httpHeaders, httpFields, tabsList,
      searchEngine, searchPlaceholder, calLabel, iframeHeight,
    ];
    void _deps;
    const timer = setTimeout(() => {
      if (widgetType === "action" && actionMode === "webhook") {
        previewData = sampleDataForWidget(untrack(() => buildDraftItem(false)));
        previewStatus = "not-executed";
        previewError = "";
      } else if (hasValidPreviewTarget()) {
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
      if (needsSecretUI && needsUsernameUI && basicUsername.trim()) {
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

{#snippet tplIcon(tpl: WidgetTemplate)}
  <span class="tpl-ic" style={failedTplIcons[tpl.id] && tpl.iconColor ? `color:${tpl.iconColor};` : ""}>
    {#if failedTplIcons[tpl.id]}
      <span class="tpl-ic-fallback mono">{tplInitials(tpl.name)}</span>
    {:else}
      <img src={`/api/icons/${encodeURIComponent(tpl.icon)}`} alt="" width="24" height="24" loading="lazy" onerror={() => (failedTplIcons[tpl.id] = true)} />
    {/if}
  </span>
{/snippet}

<div class="studio-backdrop" use:dismiss={{ close: onClose, guard: true }} role="dialog" aria-modal="true" aria-label={isEditing ? "Edit Widget" : "Add Widget"}>
  <div class="card studio-shell" class:gallery-size={step === "gallery"}>
    <header class="studio-head">
      <div style="display:flex;align-items:center;gap:10px;">
        {#if step === "configure"}
          <button type="button" class="btn btn-ghost" onclick={() => (step = "gallery")}>‹ Back</button>
        {/if}
        <div>
          <h3>
            {#if step === "gallery"}
              Add to board
            {:else if isEditing}
              Edit Tile · {name || existingItem?.name}
            {:else}
              Connect {name || widgetType || "a link"}
            {/if}
          </h3>
        </div>
      </div>
      <div style="display:flex;align-items:center;gap:8px;">
        <a
          class="btn btn-ghost"
          href={step === "configure" ? widgetDocURL(widgetType) : WIDGET_UI_DOCS_BASE}
          target="_blank"
          rel="noopener noreferrer"
          title={step === "configure" ? "Open documentation for this widget on GitHub" : "Open full Widget Studio documentation on GitHub"}
        >
          Docs ↗
        </a>
        <button type="button" class="btn btn-ghost" onclick={onClose}>Close</button>
      </div>
    </header>

    {#if step === "gallery"}
      <div class="gallery-body">
        <div class="gallery-filters">
          <!-- svelte-ignore a11y_autofocus -->
          <input class="input g-search" bind:value={searchQuery} data-no-guard autofocus placeholder="What do you want to add? e.g. sonarr, dns, photos" aria-label="Find a service or widget" />
          {#if suggestions.length > 0 && !searchQuery.trim()}
            <div class="found">
              <h4>Found on your network</h4>
              {#each suggestions as s}
                <button type="button" class="tpl-row" onclick={() => applySuggestion(s)}>
                  {@render tplIcon(s.tpl)}
                  <span class="tpl-text"><strong>{s.tpl.name}</strong><small>Container “{s.name}”{s.port ? ` · port ${s.port}` : ""}</small></span>
                  <span class="tpl-add">Add</span>
                </button>
              {/each}
            </div>
          {/if}
          <div class="cat-pills">
            {#each TEMPLATE_CATEGORIES as cat}
              <button
                type="button"
                class="btn btn-ghost"
                class:active={catFilter === cat.id}
                aria-pressed={catFilter === cat.id}
                onclick={() => (catFilter = cat.id)}
              >{cat.label}</button>
            {/each}
          </div>
        </div>

        <div class="tpl-grid">
          {#each filteredTemplates as tpl}
            <button type="button" class="tpl-row" onclick={() => applyTemplate(tpl)}>
              {@render tplIcon(tpl)}
              <span class="tpl-text"><strong>{tpl.name}</strong><small>{tpl.description}</small></span>
            </button>
          {:else}
            <p class="hint">Nothing matches. “Custom JSON / API Widget” works with any service that has an API.</p>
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
                {:else if previewStatus === "not-executed"}
                  Not executed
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
              <span class="lbl-caps">Width</span>
              <div class="seg-row">
                {#each sizeOptions(boardCols) as o}
                  <button type="button" class="seg-btn" class:active={w === o.w} aria-pressed={w === o.w} onclick={() => (w = o.w)}>{o.label}</button>
                {/each}
              </div>
            </div>

            <div class="ctrl-group">
              <span class="lbl-caps">Height & style</span>
              <div class="seg-row">
                {#each [1, 2, 3] as hv}
                  <button type="button" class="seg-btn" class:active={!fit && h === hv} aria-pressed={!fit && h === hv} onclick={() => { h = hv; fit = false; }}>{hv === 1 ? "1 row" : `${hv} rows`}</button>
                {/each}
                <button type="button" class="seg-btn" class:active={fit} aria-pressed={fit} title="As tall as the content" onclick={() => (fit = true)}>Auto</button>
                <button type="button" class="seg-btn" class:active={styleMode === "card"} onclick={() => (styleMode = "card")}>Card</button>
                <button type="button" class="seg-btn" class:active={styleMode === "button"} onclick={() => (styleMode = "button")}>Button</button>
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
                <p class="hint">When enabled, viewers with read access can trigger this entity; otherwise only editors/admins can run actions. Confirmation shows a prompt first.</p>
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
                <p class="hint">Allow viewers lets read-only users (or anonymous visitors in edit-only mode) trigger this button. Confirmation prompts before sending.</p>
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
                <div class="row-2">
                  <label class="f">
                    <span>Meme Source</span>
                    <select
                      class="input"
                      value={memePreset || MEME_PRESETS.find((p) => p.source === memeSource)?.id || ""}
                      onchange={(e) => applyMemePreset((e.currentTarget as HTMLSelectElement).value)}
                    >
                      {#each MEME_PRESETS as mp}
                        <option value={mp.id}>{mp.label}</option>
                      {/each}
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
                {#if memePreset}
                  <p class="hint">{MEME_PRESETS.find((p) => p.id === memePreset)?.description}</p>
                {/if}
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
                        <option value="action">Action (Webhook / WoL)</option>
                        <option value="moorage">Moorage</option>
                        <option value="sonarr">Sonarr</option>
                        <option value="radarr">Radarr</option>
                        <option value="jellyfin">Jellyfin</option>
                        <option value="plex">Plex</option>
                        <option value="uptimekuma">Uptime Kuma</option>
                        <option value="rss">RSS</option>
                        <option value="releases">Releases</option>
                        <option value="weather">Weather</option>
                        <option value="immich">Immich</option>
                        <option value="paperless">Paperless-ngx</option>
                        <option value="nextcloud">Nextcloud</option>
                        <option value="gitea">Gitea / Forgejo</option>
                        <option value="traefik">Traefik</option>
                        <option value="npm">Nginx Proxy Manager</option>
                        <option value="unifi">UniFi Network</option>
                        <option value="opnsense">OPNsense</option>
                        <option value="wg-easy">WireGuard (wg-easy)</option>
                        <option value="prowlarr">Prowlarr</option>
                        <option value="bazarr">Bazarr</option>
                        <option value="overseerr">Overseerr / Jellyseerr</option>
                        <option value="tautulli">Tautulli</option>
                        <option value="qbittorrent">qBittorrent</option>
                        <option value="sabnzbd">SABnzbd</option>
                        <option value="http-json">HTTP JSON</option>
                        {#if tb.widget.type && !["server-stats","docker-containers","ping","beszel","proxmox","tailscale","speedtest-tracker","pihole","adguard","prometheus","home-assistant","action","moorage","sonarr","radarr","jellyfin","plex","uptimekuma","rss","releases","weather","immich","paperless","nextcloud","gitea","forgejo","traefik","npm","nginx-proxy-manager","unifi","opnsense","wg-easy","prowlarr","bazarr","overseerr","jellyseerr","tautulli","qbittorrent","sabnzbd","http-json"].includes(tb.widget.type)}
                          <option value={tb.widget.type}>{tb.widget.type}</option>
                        {/if}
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
                <!-- Declarative homelab widgets -->
                <label class="f">
                  <span>{widgetType === "moorage" ? "Moorage HTTP URL (optional when using socket)" : "Service API Base URL"}</span>
                  <input class="input" bind:value={widgetURL} placeholder="http://10.0.0.2:8080" required={widgetType !== "moorage"} />
                </label>
                {#if widgetType === "moorage"}
                  <label class="f">
                    <span>Read-Only Widget Socket Path (optional — uses MOORAGE_WIDGET_SOCKET if empty)</span>
                    <input class="input mono" bind:value={widgetSocket} placeholder="/run/moorage/widget.sock" />
                  </label>
                  <p class="hint">Use Moorage's dedicated read-only <code class="mono">MOORAGE_WIDGET_SOCKET</code> (never the admin CLI <code class="mono">moorage.sock</code>), or HTTP URL + widget token.</p>
                {:else if widgetType === "prometheus"}
                  <label class="f">
                    <span>PromQL Query</span>
                    <input class="input mono" bind:value={promQuery} placeholder="up" />
                  </label>
                {:else if widgetType === "unifi"}
                  <label class="f">
                    <span>UniFi Site</span>
                    <input class="input mono" bind:value={unifiSite} placeholder="default" />
                  </label>
                  <label class="check-single">
                    <input type="checkbox" bind:checked={proxmoxInsecureTLS} />
                    Allow self-signed UniFi TLS certificate
                  </label>
                {:else if widgetType === "opnsense"}
                  <label class="check-single">
                    <input type="checkbox" bind:checked={proxmoxInsecureTLS} />
                    Allow self-signed OPNsense TLS certificate
                  </label>
                  <p class="hint">Enter OPNsense API Key as Username and API Secret as Password below.</p>
                {:else if widgetType === "http-json"}
                  <div class="row-2">
                    <label class="f">
                      <span>Curated Recipe (optional)</span>
                      <select class="input" value={httpRecipe} onchange={(e) => applyHTTPJSONRecipe((e.currentTarget as HTMLSelectElement).value)}>
                        <option value="">Custom HTTP JSON</option>
                        {#each HTTP_JSON_RECIPES as rec}
                          <option value={rec.id}>{rec.label}</option>
                        {/each}
                      </select>
                    </label>
                    <label class="f">
                      <span>HTTP Method</span>
                      <select class="input" bind:value={httpMethod}>
                        <option value="GET">GET</option>
                        <option value="POST">POST</option>
                      </select>
                    </label>
                  </div>
                  {#if httpRecipe}
                    <p class="hint">{HTTP_JSON_RECIPES.find((r) => r.id === httpRecipe)?.description}</p>
                  {/if}
                  {#if httpMethod === "POST"}
                    <label class="f">
                      <span>JSON Request Body (supports ${`{secret:key}`} / ${`{ENV}`})</span>
                      <textarea class="input mono" style="height:64px;padding:8px;" bind:value={httpBody} placeholder={`{"query": "..."}`}></textarea>
                    </label>
                  {/if}
                  <div class="tabs-builder">
                    <div style="display:flex;justify-content:space-between;align-items:center;">
                      <span class="lbl-caps">Custom Request Headers (use ${`{secret:key}`} for credentials)</span>
                      <button
                        type="button"
                        class="btn btn-secondary"
                        onclick={() => (httpHeaders = [...httpHeaders, { key: "", value: "" }])}
                      >
                        + Add Header
                      </button>
                    </div>
                    {#each httpHeaders as hh, hIdx}
                      <div class="tab-item-row">
                        <input class="input mono" bind:value={hh.key} placeholder="Header (e.g. X-Api-Key)" />
                        <input class="input mono" bind:value={hh.value} placeholder="${`{secret:my_key}`} or value" />
                        <button
                          type="button"
                          class="btn btn-ghost"
                          onclick={() => (httpHeaders = httpHeaders.filter((_, i) => i !== hIdx))}
                          title="Remove header"
                        >
                          ×
                        </button>
                      </div>
                    {/each}
                  </div>
                  <div class="tabs-builder">
                    <div style="display:flex;justify-content:space-between;align-items:center;">
                      <span class="lbl-caps">Visual GJSON Field Mapper</span>
                      <button
                        type="button"
                        class="btn btn-secondary"
                        onclick={() => (httpFields = [...httpFields, { label: "", path: "", unit: "", format: "" }])}
                      >
                        + Add Field
                      </button>
                    </div>
                    {#each httpFields as hf, fIdx}
                      <div class="tab-item-row">
                        <input class="input" bind:value={hf.label} placeholder="Label (e.g. Queue)" />
                        <input class="input mono" bind:value={hf.path} placeholder="GJSON path (e.g. data.count)" />
                        <input class="input mono" style="max-width:68px;" bind:value={hf.unit} placeholder="Unit" />
                        <select class="input" style="max-width:96px;" bind:value={hf.format}>
                          <option value="">Raw</option>
                          <option value="bytes">Bytes</option>
                          <option value="percent">Percent</option>
                          <option value="number">Number</option>
                        </select>
                        <button
                          type="button"
                          class="btn btn-ghost"
                          onclick={() => (httpFields = httpFields.filter((_, i) => i !== fIdx))}
                          title="Remove field"
                        >
                          ×
                        </button>
                      </div>
                    {:else}
                      <p class="hint">Add JSON path fields to display values cleanly, or pick a recipe above.</p>
                    {/each}
                  </div>
                {/if}
              {/if}

              {#if needsSecretUI}
                <div class="secret-box">
                  <div class="row-2">
                    {#if needsUsernameUI}
                      <label class="f">
                        <span>{widgetType === "beszel" || widgetType === "npm" ? "Login email" : widgetType === "opnsense" ? "API key" : "Username (not needed with a token)"}</span>
                        <input class="input" bind:value={basicUsername} oninput={syncSecretMode} autocomplete="off" />
                      </label>
                    {/if}
                    <label class="f">
                      <span>{secretTargetField === "password" ? (widgetType === "opnsense" ? "API secret" : "Password") : "API key or token"}</span>
                      <input class="input" type="password" bind:value={newSecretValue} oninput={syncSecretMode} autocomplete="new-password" placeholder={hasSavedSecret ? "Saved. Leave empty to keep it" : "Paste it here"} />
                    </label>
                  </div>
                  <p class="hint">{CREDENTIAL_HELP[widgetType] ? `${CREDENTIAL_HELP[widgetType]} ` : ""}Stored on the server in secrets.yaml, never sent to the browser.</p>
                  <details class="secret-more">
                    <summary>Use a saved secret{hasSavedSecret ? " or remove the credential" : ""}</summary>
                    <select
                      class="input mono"
                      aria-label="Saved secret"
                      value={secretMode === "existing" ? selectedSecretKey : ""}
                      onchange={(e) => {
                        selectedSecretKey = e.currentTarget.value;
                        if (selectedSecretKey) secretMode = "existing";
                        else syncSecretMode();
                      }}
                    >
                      <option value="">Don't use a saved secret</option>
                      {#each secretKeys as sk}
                        <option value={sk}>${`{secret:${sk}}`}</option>
                      {/each}
                    </select>
                    {#if hasSavedSecret}
                      <label class="check-single">
                        <input type="checkbox" checked={secretMode === "none"} onchange={(e) => (e.currentTarget.checked ? (secretMode = "none") : syncSecretMode())} />
                        Remove the stored credential
                      </label>
                    {/if}
                  </details>
                </div>
              {/if}

              {#if canTest}
                <div class="test-row" aria-live="polite">
                  <button type="button" class="btn btn-secondary" disabled={previewLoading || !hasValidPreviewTarget()} onclick={runLivePreview}>
                    {previewLoading ? "Testing…" : "Test connection"}
                  </button>
                  {#if previewStatus === "live"}
                    <span class="test-ok">Connected. The preview shows live data.</span>
                  {:else if previewStatus === "offline"}
                    {@const e = describeError(previewError)}
                    <div class="test-bad">
                      <strong>{e.title}</strong>
                      <span>
                        {secretMode === "keep" && (e.title === "Sign-in was rejected" || e.title === "Setup isn't finished")
                          ? "The test only uses what you type here. Type the credential again to test it."
                          : /\/\/(localhost|127\.0\.0\.1)([:/]|$)/.test(serviceURL()) && e.title === "Can't reach the service"
                            ? "If Deck runs in Docker, localhost means the Deck container. Use the server's IP address."
                            : e.hint}
                      </span>
                      <details><summary>Technical details</summary><code class="mono">{previewError}</code></details>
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
                <button type="button" class="btn btn-danger" onclick={onDelete}>Remove tile</button>
              {/if}
            </div>
            <div style="display:flex;gap:8px;">
              <button type="button" class="btn btn-ghost" onclick={onClose}>Cancel</button>
              <button type="submit" class="btn btn-primary" disabled={saving}>
                {saving ? "Saving..." : isEditing ? "Apply" : "Add to board"}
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
    grid-template-columns: repeat(auto-fill, minmax(250px, 1fr));
    gap: 4px;
  }
  .tpl-row {
    display: flex;
    align-items: center;
    gap: 10px;
    width: 100%;
    min-width: 0;
    padding: 8px;
    background: transparent;
    border: none;
    border-radius: var(--radius-btn);
    text-align: left;
    cursor: pointer;
  }
  .tpl-row:hover {
    background: var(--rope);
  }
  .tpl-text {
    min-width: 0;
    flex: 1;
  }
  .tpl-text strong {
    display: block;
    font-weight: 500;
    font-size: 13px;
  }
  .tpl-text small {
    display: block;
    color: var(--haze);
    font-size: 12px;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .tpl-add {
    font-size: 12px;
    color: var(--compass-text);
  }
  .found {
    border: 1px solid var(--rope-strong);
    border-radius: 10px;
    padding: 6px;
  }
  .found h4 {
    margin: 2px 8px;
    font-size: 12px;
    color: var(--haze);
  }
  .tpl-ic {
    flex-shrink: 0;
    width: 32px;
    height: 32px;
    border-radius: 8px;
    background: var(--pier-raised);
    display: grid;
    place-items: center;
  }
  .tpl-ic-fallback {
    font-size: 11px;
    font-weight: 700;
    letter-spacing: 0.03em;
    color: inherit;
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
  .secret-more {
    font-size: 12px;
  }
  .secret-more summary {
    cursor: pointer;
    color: var(--haze);
  }
  .secret-more select {
    margin: 8px 0;
  }
  .test-row {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-start;
    gap: 10px;
    font-size: 12px;
  }
  .test-ok {
    color: var(--afloat);
    align-self: center;
  }
  .test-bad {
    flex: 1;
    min-width: 200px;
    display: flex;
    flex-direction: column;
    gap: 2px;
    color: var(--mist);
  }
  .test-bad strong {
    color: var(--adrift-text);
    font-size: 13px;
  }
  .test-bad code {
    overflow-wrap: anywhere;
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
