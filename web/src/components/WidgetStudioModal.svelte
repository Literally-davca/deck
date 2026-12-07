<script lang="ts">
  import { onMount, untrack } from "svelte";
  import {
    api,
    type CalendarFeedOption,
    type ClockZoneOption,
    type GroupConfig,
    type HAEntityOption,
    type HARoomEntityOption,
    type ItemConfig,
    type StatusTargetOption,
    type TabWidgetConfig,
    type WidgetConfig,
    type WidgetFieldSpec,
  } from "../lib/api";
  import {
    COLOR_SWATCHES,
    CREDENTIAL_HELP,
    HTTP_JSON_RECIPES,
    recipeURL,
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
  import { freeKey, keyToWrite, similarSignIns, type SignIn } from "../lib/signins";
  import {
    MAX_ITEMS_LIMIT,
    SHOW_OPTIONS_BY_TYPE,
    defaultShowKeys,
    normalizeShowKey,
    resolveShowSet,
    type ShowOptionDef,
  } from "../lib/tileOptions";
  import { dismiss } from "../lib/dismiss";
  import { withTabIds } from "../lib/access";
  import IconPicker from "./IconPicker.svelte";
  import WidgetCard from "./WidgetCard.svelte";

  interface Props {
    groups: GroupConfig[];
    boardCols?: number;
    boardSlug?: string;
    isPublicBoard?: boolean;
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
    boardSlug = "",
    isPublicBoard = false,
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

  // "192.168.1.5:8090" is what people type; the server needs a scheme (except raw host/port widgets).
  const serviceURL = () => {
    const u = widgetURL.trim();
    if (!u || u.includes("://") || u.startsWith("/") || u.startsWith("${")) return u;
    if (widgetType === "ups-nut" || widgetType === "certificate-expiry") return u;
    return `http://${u}`;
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
  let beszelSparklines = $state(
    initOpts.sparklines !== undefined ? Boolean(initOpts.sparklines) : Boolean(String(initOpts.system || "").trim())
  );
  let beszelSparklinesTouched = $state(initOpts.sparklines !== undefined);
  let beszelHistory = $state<"1h" | "6h" | "24h">(
    initOpts.history === "6h" || initOpts.history === "24h" ? initOpts.history : "1h"
  );
  let proxmoxInsecureTLS = $state(Boolean(initOpts.insecure_tls));
  let tailscaleTailnet = $state(String(initOpts.tailnet || "-"));
  let unifiSite = $state(String(initOpts.site || "default"));
  let tabsList = $state<TabWidgetConfig[]>(
    untrack(() =>
      withTabIds<TabWidgetConfig>(
        initIt?.widget?.tabs && initIt.widget.tabs.length > 0
          ? clonePlain(initIt.widget.tabs)
          : [
              { label: "Host", widget: { type: "server-stats" } },
              { label: "Containers", widget: { type: "docker-containers" } },
            ]
      )
    )
  );

  let promQuery = $state(String(initOpts.query || "up"));
  let weatherLoc = $state(String(initOpts.location || "Prague"));
  let weatherLat = $state(String(initOpts.lat || "50.0755"));
  let weatherLon = $state(String(initOpts.lon || "14.4378"));
  const repoLines = (o: Record<string, unknown>) => [o.repos || o.repo || []].flat().join("\n");
  let releasesRepos = $state(repoLines(initOpts));
  let releasesMax = $state(Number(initOpts.max_items) || 8);
  const releasesList = () => releasesRepos.split(/[\s,]+/).filter(Boolean);
  let searchEngine = $state(String(initOpts.engine || "https://duckduckgo.com/?q="));
  let searchPlaceholder = $state(String(initOpts.placeholder || "Search..."));

  // Calendar options & feeds
  interface CalFeedDraft {
    id: string;
    name: string;
    url: string;
    color: string;
    has_url: boolean;
    clear_url: boolean;
    saveAsSecret: boolean;
  }
  function makeCalFeedID(seed = "", idx = 0): string {
    const slug = seed.toLowerCase().replace(/[^a-z0-9]+/g, "_").replace(/^_+|_+$/g, "");
    const rand = Math.random().toString(36).slice(2, 6);
    return slug ? `feed_${slug}_${rand}` : `feed_${Date.now().toString(36)}_${idx}_${rand}`;
  }
  function parseCalFeeds(raw: unknown): CalFeedDraft[] {
    if (!Array.isArray(raw)) return [];
    return raw.slice(0, 4).map((entry, idx) => {
      const f = (entry && typeof entry === "object" ? entry : {}) as CalendarFeedOption;
      const urlVal = String(f.url || "");
      return {
        id: String(f.id || "") || makeCalFeedID(String(f.name || ""), idx),
        name: String(f.name || ""),
        url: urlVal,
        color: String(f.color || COLOR_SWATCHES[idx % COLOR_SWATCHES.length]),
        has_url: Boolean(f.has_url || urlVal),
        clear_url: Boolean(f.clear_url),
        saveAsSecret: !urlVal || !urlVal.trim().startsWith("${"),
      };
    });
  }
  let calLabel = $state(String(initOpts.label || "Today"));
  let calDays = $state(
    typeof initOpts.days === "number" && Number.isFinite(initOpts.days)
      ? Math.max(1, Math.min(60, Math.trunc(initOpts.days)))
      : 14
  );
  let calFeeds = $state<CalFeedDraft[]>(untrack(() => parseCalFeeds(initOpts.feeds)));
  let hasSavedCalURL = $state(untrack(() => Boolean(initIt?.widget?.has_url)));
  let calClearMainURL = $state(false);
  let calSaveMainURLAsSecret = $state(
    untrack(() => !initIt?.widget?.url || !initIt.widget.url.trim().startsWith("${"))
  );

  // Certificate Expiry & Status Matrix targets
  function parseCertTargets(raw: unknown, fallbackURL = ""): Array<{ label: string; host: string }> {
    if (Array.isArray(raw) && raw.length > 0) {
      return raw.slice(0, 12).map((item) => {
        if (typeof item === "string") return { label: "", host: item };
        const obj = (item && typeof item === "object" ? item : {}) as StatusTargetOption;
        return { label: String(obj.label || obj.name || ""), host: String(obj.host || obj.url || "") };
      });
    }
    if (fallbackURL.trim()) return [{ label: "", host: fallbackURL.trim() }];
    return [{ label: "Deck", host: "deck.lan" }];
  }
  function parseMatrixTargets(raw: unknown): Array<{ name: string; url: string }> {
    if (Array.isArray(raw) && raw.length > 0) {
      return raw.slice(0, 12).map((item) => {
        if (typeof item === "string") return { name: "", url: item };
        const obj = (item && typeof item === "object" ? item : {}) as StatusTargetOption;
        return { name: String(obj.name || obj.label || ""), url: String(obj.url || obj.host || "") };
      });
    }
    return [
      { name: "Router", url: "https://router.lan" },
      { name: "NAS", url: "tcp://nas.lan:445" },
    ];
  }
  let certTargets = $state<Array<{ label: string; host: string }>>(
    untrack(() => parseCertTargets(initOpts.targets, initIt?.widget?.type === "certificate-expiry" ? initIt?.widget?.url || "" : ""))
  );
  let certWarnDays = $state(
    typeof initOpts.warn_days === "number" && Number.isFinite(initOpts.warn_days) ? Math.trunc(initOpts.warn_days) : 30
  );
  let certCritDays = $state(
    typeof initOpts.crit_days === "number" && Number.isFinite(initOpts.crit_days) ? Math.trunc(initOpts.crit_days) : 7
  );
  let matrixTargets = $state<Array<{ name: string; url: string }>>(
    untrack(() => parseMatrixTargets(initOpts.targets))
  );
  let matrixAccept4xx = $state(Boolean(initOpts.accept_4xx));

  // UPS NUT options
  let nutUPS = $state(String(initOpts.ups || ""));
  let nutWarnBattery = $state(
    typeof initOpts.warn_battery === "number" && Number.isFinite(initOpts.warn_battery)
      ? Math.max(0, Math.min(100, Math.trunc(initOpts.warn_battery)))
      : 20
  );

  // CrowdSec & Authentik options
  let crowdsecWarnThreshold = $state(
    typeof initOpts.warn_threshold === "number" && Number.isFinite(initOpts.warn_threshold)
      ? Math.max(0, Math.trunc(initOpts.warn_threshold))
      : 0
  );
  let crowdsecIncludeCAPI = $state(Boolean(initOpts.include_capi));
  let authentikWarnFailedLogins = $state(
    typeof initOpts.warn_failed_logins === "number" && Number.isFinite(initOpts.warn_failed_logins)
      ? Math.max(0, Math.trunc(initOpts.warn_failed_logins))
      : 0
  );

  // Home Assistant Room entities
  interface HARoomEntityDraft {
    entity_id: string;
    label: string;
    kind: "" | "sensor" | "toggle";
    icon: string;
  }
  function parseHARoomEntities(raw: unknown): HARoomEntityDraft[] {
    if (Array.isArray(raw) && raw.length > 0) {
      return raw.slice(0, 6).map((item) => {
        if (typeof item === "string") return { entity_id: item, label: "", kind: "", icon: "" };
        const e = (item && typeof item === "object" ? item : {}) as HARoomEntityOption;
        const k = e.kind === "sensor" || e.kind === "toggle" ? e.kind : "";
        return {
          entity_id: String(e.entity_id || ""),
          label: String(e.label || ""),
          kind: k,
          icon: String(e.icon || ""),
        };
      });
    }
    return [
      { entity_id: "sensor.living_room_temperature", label: "Temp", kind: "sensor", icon: "" },
      { entity_id: "light.living_room", label: "Lights", kind: "toggle", icon: "" },
    ];
  }
  let haRoomEntities = $state<HARoomEntityDraft[]>(untrack(() => parseHARoomEntities(initOpts.entities)));

  // World Clock & Countdown options
  const COMMON_IANA_ZONES = [
    "UTC",
    "Europe/Prague",
    "Europe/London",
    "Europe/Berlin",
    "Europe/Warsaw",
    "America/New_York",
    "America/Chicago",
    "America/Los_Angeles",
    "Asia/Tokyo",
    "Australia/Sydney",
  ];
  function parseClockZones(raw: unknown): ClockZoneOption[] {
    if (!Array.isArray(raw)) return [];
    return raw.slice(0, 6).map((item) => {
      const z = (item && typeof item === "object" ? item : {}) as Partial<ClockZoneOption>;
      return { label: String(z.label || ""), tz: String(z.tz || "") };
    });
  }
  const initCountdown = untrack(() =>
    initOpts.countdown && typeof initOpts.countdown === "object"
      ? (initOpts.countdown as { label?: unknown; target?: unknown })
      : null
  );
  let clockFormat = $state<"24h" | "12h">(String(initOpts.format || "24h") === "12h" ? "12h" : "24h");
  let clockShowSeconds = $state(Boolean(initOpts.show_seconds));
  let clockZones = $state<ClockZoneOption[]>(untrack(() => parseClockZones(initOpts.zones)));
  let clockCountdownLabel = $state(String(initCountdown?.label || ""));
  let clockCountdownTarget = $state(String(initCountdown?.target || ""));

  // Electricity Spot Price options
  const ENERGY_BIDDING_ZONES = [
    "CZ", "SK", "DE-LU", "AT", "PL", "HU", "FR", "BE", "NL", "GB", "ES", "PT", "CH",
    "DK1", "DK2", "SE1", "SE2", "SE3", "SE4", "NO1", "NO2", "NO3", "NO4", "NO5", "FI",
    "EE", "LT", "LV", "HR", "SI", "RO", "BG", "GR", "RS",
    "IT-North", "IT-Centre-North", "IT-Centre-South", "IT-South", "IT-Sicily", "IT-Sardinia",
  ];
  let energySource = $state<"api" | "ha">(
    String(initOpts.source || initIt?.widget?.source || "api").toLowerCase() === "ha" ? "ha" : "api"
  );
  let energyZone = $state(String(initOpts.zone || "CZ"));
  let energyEntityID = $state(String(initOpts.entity_id || ""));
  let energyUnit = $state<"kwh" | "mwh">(String(initOpts.unit || "kwh").toLowerCase() === "mwh" ? "mwh" : "kwh");
  let energyCurrency = $state(String(initOpts.currency || "EUR"));
  let energyFxRate = $state(
    typeof initOpts.fx_rate === "number" && Number.isFinite(initOpts.fx_rate) && initOpts.fx_rate > 0
      ? initOpts.fx_rate
      : 1
  );
  let energyWindowHours = $state(
    typeof initOpts.window_hours === "number" && Number.isFinite(initOpts.window_hours)
      ? Math.max(1, Math.min(6, Math.trunc(initOpts.window_hours)))
      : 2
  );

  // Tile Row Picker (max_items & show)
  const MAX_ITEMS_WIDGET_TYPES = new Set([
    "moorage",
    "beszel",
    "tailscale",
    "docker-containers",
    "rss",
    "releases",
    "calendar",
    "certificate-expiry",
    "status-matrix",
    "truenas",
    "proxmox-backup-server",
    "pbs",
    "syncthing",
    "crowdsec",
  ]);
  let maxItemsOpt = $state<number | null>(
    untrack(() =>
      typeof initOpts.max_items === "number" && Number.isFinite(initOpts.max_items)
        ? Math.max(0, Math.min(MAX_ITEMS_LIMIT, Math.trunc(initOpts.max_items)))
        : null
    )
  );
  let showSelection = $state<string[] | null>(
    untrack(() => {
      if (!initIt?.widget?.type) return null;
      const set = resolveShowSet(initIt.widget, initIt.widget.type);
      return set ? Array.from(set) : null;
    })
  );

  function showOptionDefsFor(
    wType: string,
    data?: Record<string, unknown> | null,
    existingShow?: unknown
  ): ShowOptionDef[] {
    if (!wType || wType === "tabs") return [];
    if (SHOW_OPTIONS_BY_TYPE[wType]) {
      return SHOW_OPTIONS_BY_TYPE[wType];
    }
    const metricsRaw = Array.isArray(data?.metrics) ? data.metrics : null;
    if (metricsRaw && metricsRaw.length > 0) {
      const seen = new Set<string>();
      const defs: ShowOptionDef[] = [];
      for (const m of metricsRaw) {
        if (!m || typeof m !== "object") continue;
        const label = String((m as { label?: unknown }).label || "").trim();
        const key = normalizeShowKey(label);
        if (!key || seen.has(key)) continue;
        seen.add(key);
        defs.push({ key, label, defaultOn: true });
      }
      if (defs.length > 0) return defs;
    }
    if (Array.isArray(existingShow) && existingShow.length > 0) {
      const defs: ShowOptionDef[] = [];
      for (const s of existingShow) {
        if (typeof s !== "string") continue;
        const key = normalizeShowKey(s);
        if (key && !defs.some((d) => d.key === key)) {
          defs.push({ key, label: s, defaultOn: true });
        }
      }
      return defs;
    }
    return [];
  }

  function effectiveShowKeys(defs: ShowOptionDef[], sel: string[] | null): string[] {
    if (sel !== null && sel.length > 0) {
      const valid = sel.filter((k) => defs.some((d) => d.key === k));
      if (valid.length > 0) return valid;
    }
    return defs.filter((d) => d.defaultOn !== false).map((d) => d.key);
  }

  function toggleMainShowKey(key: string, defs: ShowOptionDef[]) {
    const cur = effectiveShowKeys(defs, showSelection);
    if (cur.includes(key)) {
      if (cur.length <= 1) return;
      showSelection = cur.filter((k) => k !== key);
    } else {
      showSelection = [...cur, key];
    }
  }

  function getTabMaxItems(tb: TabWidgetConfig): string {
    const v = tb.widget.options?.max_items;
    return typeof v === "number" && Number.isFinite(v) ? String(Math.max(0, Math.min(MAX_ITEMS_LIMIT, Math.trunc(v)))) : "";
  }

  function setTabMaxItems(tIdx: number, raw: string) {
    const tb = tabsList[tIdx];
    if (!tb) return;
    const nextOpts = { ...(tb.widget.options || {}) };
    if (raw.trim() === "") {
      delete nextOpts.max_items;
    } else {
      const n = Number(raw);
      if (Number.isFinite(n)) {
        nextOpts.max_items = Math.max(0, Math.min(MAX_ITEMS_LIMIT, Math.trunc(n)));
      }
    }
    tb.widget.options = Object.keys(nextOpts).length > 0 ? nextOpts : undefined;
    tabsList = [...tabsList];
  }

  function getTabShowKeys(tb: TabWidgetConfig, defs: ShowOptionDef[]): string[] {
    const set = resolveShowSet(tb.widget, tb.widget.type);
    return effectiveShowKeys(defs, set ? Array.from(set) : null);
  }

  function toggleTabShowKey(tIdx: number, key: string, defs: ShowOptionDef[]) {
    const tb = tabsList[tIdx];
    if (!tb) return;
    const cur = getTabShowKeys(tb, defs);
    let next: string[];
    if (cur.includes(key)) {
      if (cur.length <= 1) return;
      next = cur.filter((k) => k !== key);
    } else {
      next = [...cur, key];
    }
    tb.widget.options = { ...(tb.widget.options || {}), show: next };
    tabsList = [...tabsList];
  }

  function resetTabShow(tIdx: number) {
    const tb = tabsList[tIdx];
    if (!tb || !tb.widget.options) return;
    const nextOpts = { ...tb.widget.options };
    delete nextOpts.show;
    tb.widget.options = Object.keys(nextOpts).length > 0 ? nextOpts : undefined;
    tabsList = [...tabsList];
  }

  function tabShowDefs(tb: TabWidgetConfig): ShowOptionDef[] {
    const sample = sampleDataForWidget({ id: "", name: tb.label || tb.widget.type, widget: tb.widget });
    return showOptionDefsFor(tb.widget.type, sample, tb.widget.options?.show);
  }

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
    widgetURL = recipeURL(widgetURL, rec);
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
  // A tile added but not yet saved to the board still carries its ${secret:…} references.
  const CRED_FIELDS = ["api_key", "username", "password", "token"] as const;
  let secretKeys = $state<string[]>([]);
  let secretMode = $state<"keep" | "existing" | "new" | "none">(
    initIt?.widget?.has_secrets || CRED_FIELDS.some((k) => initIt?.widget?.[k]) ? "keep" : "none"
  );
  // Full ${secret:…} references picked for the password/token and the login.
  let selectedSecretRef = $state("");
  let userSecretRef = $state("");
  let signIns = $state<SignIn[]>([]);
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

  const hasSavedSecret = Boolean(initIt?.widget?.has_secrets) || CRED_FIELDS.some((k) => initIt?.widget?.[k]);
  const hasSavedUsername = Boolean(initIt?.widget?.has_username || initIt?.widget?.username);

  const calendarHasFeed = $derived(
    Boolean(widgetURL.trim()) ||
      (hasSavedCalURL && !calClearMainURL) ||
      calFeeds.some((f) => Boolean(f.url.trim()) || (f.has_url && !f.clear_url))
  );

  const secretTargetField = $derived.by(() => {
    switch (widgetType) {
      case "adguard":
      case "beszel":
      case "npm":
      case "unifi":
      case "opnsense":
      case "wg-easy":
      case "qbittorrent":
      case "calendar":
        return "password";
      case "jellyfin":
      case "plex":
      case "moorage":
      case "prometheus":
      case "releases":
      case "action":
      case "http-json":
      case "proxmox":
      case "proxmox-backup-server":
      case "pbs":
      case "tailscale":
      case "speedtest-tracker":
      case "paperless":
      case "nextcloud":
      case "gitea":
      case "traefik":
      case "authentik":
      case "ha-room":
      case "energy-spot":
        return "token";
      case "truenas":
      case "syncthing":
      case "crowdsec":
      default:
        return "api_key";
    }
  });

  const needsUsernameUI = $derived(
    ["adguard", "beszel", "nextcloud", "traefik", "npm", "unifi", "opnsense", "qbittorrent", "calendar"].includes(widgetType)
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
      "proxmox-backup-server",
      "pbs",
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
      "truenas",
      "syncthing",
      "crowdsec",
      "authentik",
      "ha-room",
    ].includes(widgetType) ||
      (widgetType === "action" && actionMode === "webhook") ||
      (widgetType === "calendar" && (calendarHasFeed || hasSavedSecret)) ||
      (widgetType === "energy-spot" && (energySource === "ha" || Boolean(widgetURL.trim()) || hasSavedSecret))
  );

  async function loadSecretsList() {
    try {
      const res = await api<{ keys: string[] }>("/api/admin/secrets");
      secretKeys = res.keys || [];
    } catch {
      secretKeys = [];
    }
  }

  async function loadSignIns() {
    try {
      signIns = (await api<{ sign_ins: SignIn[] }>("/api/admin/credentials")).sign_ins || [];
    } catch {
      signIns = [];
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

  // Typing a credential stores a new one; leaving it empty keeps what is saved.
  function syncSecretMode() {
    secretMode = selectedSecretRef ? "existing" : newSecretValue.trim() || basicUsername.trim() || userSecretRef ? "new" : hasSavedSecret ? "keep" : "none";
  }

  const reusable = $derived(similarSignIns(signIns, widgetType, boardSlug, itemID));
  const reusedIdx = $derived(reusable.findIndex((s) => (s.secret || "") === selectedSecretRef && (s.username || "") === userSecretRef));

  function useSignIn(s?: SignIn) {
    selectedSecretRef = s?.secret || "";
    userSecretRef = s?.username || "";
    newSecretValue = "";
    basicUsername = "";
    syncSecretMode();
  }

  // The secret to (over)write for a typed value, see keyToWrite.
  function writeKey(field: (typeof CRED_FIELDS)[number], slugID: string): string {
    const mine = (s: SignIn) => s.board === boardSlug && s.item === itemID;
    const stored = signIns.find(mine);
    // A duplicate shares its source's secrets, so it never overwrites them.
    const own =
      isEditing && !initIt?.copy_from
        ? initIt?.widget?.[field] || (field === "username" ? stored?.username : stored?.field === field ? stored?.secret : "") || ""
        : "";
    const elsewhere = [
      ...signIns.filter((s) => !mine(s)).flatMap((s) => [s.secret, s.username]),
      ...groups.flatMap((g) => g.items || []).filter((it) => it.id !== itemID).flatMap((it) => CRED_FIELDS.map((k) => it.widget?.[k])),
    ].filter((r): r is string => Boolean(r));
    return keyToWrite(own, elsewhere, `${slugID}_${field === "username" ? "login" : field}`, secretKeys);
  }

  const canTest = $derived(
    Boolean(widgetType) &&
      !["server-stats", "docker-containers", "search", "iframe", "clock", "notes"].includes(widgetType) &&
      !(widgetType === "calendar" && !calendarHasFeed) &&
      !(widgetType === "action" && actionMode === "webhook")
  );

  onMount(() => {
    if (!isEditing) loadSuggestions();
    loadSecretsList();
    loadSignIns();
    if (widgetType === "home-assistant" || widgetType === "ha-room" || (widgetType === "energy-spot" && energySource === "ha")) {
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
    newSecretKeyName = "";
    secretMode = "none";
    newSecretValue = "";
    basicUsername = "";
    selectedSecretRef = "";
    userSecretRef = "";

    const opts = tpl.defaultOptions || {};
    confirmAction = false;
    allowViewers = false;
    confirmText = "";
    proxmoxInsecureTLS = Boolean(opts.insecure_tls);
    maxItemsOpt =
      typeof opts.max_items === "number" && Number.isFinite(opts.max_items)
        ? Math.max(0, Math.min(MAX_ITEMS_LIMIT, Math.trunc(opts.max_items)))
        : null;
    showSelection = Array.isArray(opts.show) && opts.show.length > 0 ? opts.show.map(String) : null;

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
      beszelSparklines = opts.sparklines !== undefined ? Boolean(opts.sparklines) : Boolean(beszelSystem.trim());
      beszelSparklinesTouched = opts.sparklines !== undefined;
      beszelHistory = opts.history === "6h" || opts.history === "24h" ? opts.history : "1h";
    } else if (tpl.widgetType === "proxmox" || tpl.widgetType === "unifi" || tpl.widgetType === "opnsense") {
      if (tpl.widgetType === "unifi") {
        unifiSite = String(opts.site || "default");
      }
    } else if (tpl.widgetType === "tailscale") {
      tailscaleTailnet = String(opts.tailnet || "-");
    } else if (tpl.widgetType === "tabs") {
      tabsList = withTabIds<TabWidgetConfig>([
        { label: "Host", widget: { type: "server-stats" } },
        { label: "Containers", widget: { type: "docker-containers" } },
      ]);
    } else if (tpl.widgetType === "weather") {
      weatherLoc = String(opts.location || "Prague");
      weatherLat = String(opts.lat || "50.0755");
      weatherLon = String(opts.lon || "14.4378");
    } else if (tpl.widgetType === "prometheus") {
      promQuery = String(opts.query || "up");
    } else if (tpl.widgetType === "releases") {
      releasesRepos = repoLines(opts);
      releasesMax = Number(opts.max_items) || 8;
    } else if (tpl.widgetType === "search") {
      searchEngine = String(opts.engine || "https://duckduckgo.com/?q=");
      searchPlaceholder = String(opts.placeholder || "Search...");
    } else if (tpl.widgetType === "calendar") {
      calLabel = String(opts.label || "Today");
      calDays = typeof opts.days === "number" ? Math.max(1, Math.min(60, Math.trunc(opts.days))) : 14;
      calFeeds = parseCalFeeds(opts.feeds);
      hasSavedCalURL = false;
      calClearMainURL = false;
      calSaveMainURLAsSecret = true;
    } else if (tpl.widgetType === "certificate-expiry") {
      certTargets = parseCertTargets(opts.targets);
      certWarnDays = typeof opts.warn_days === "number" ? opts.warn_days : 30;
      certCritDays = typeof opts.crit_days === "number" ? opts.crit_days : 7;
    } else if (tpl.widgetType === "status-matrix") {
      matrixTargets = parseMatrixTargets(opts.targets);
      matrixAccept4xx = Boolean(opts.accept_4xx);
    } else if (tpl.widgetType === "ups-nut") {
      nutUPS = String(opts.ups || "");
      nutWarnBattery = typeof opts.warn_battery === "number" ? opts.warn_battery : 20;
    } else if (tpl.widgetType === "crowdsec") {
      crowdsecWarnThreshold = typeof opts.warn_threshold === "number" ? opts.warn_threshold : 0;
      crowdsecIncludeCAPI = Boolean(opts.include_capi);
    } else if (tpl.widgetType === "authentik") {
      authentikWarnFailedLogins = typeof opts.warn_failed_logins === "number" ? opts.warn_failed_logins : 0;
    } else if (tpl.widgetType === "ha-room") {
      haRoomEntities = parseHARoomEntities(opts.entities);
      loadHAEntities();
    } else if (tpl.widgetType === "clock") {
      clockFormat = String(opts.format || "24h") === "12h" ? "12h" : "24h";
      clockShowSeconds = Boolean(opts.show_seconds);
      clockZones = parseClockZones(opts.zones);
      clockCountdownLabel = "";
      clockCountdownTarget = "";
    } else if (tpl.widgetType === "energy-spot") {
      energySource = String(opts.source || "api") === "ha" ? "ha" : "api";
      energyZone = String(opts.zone || "CZ");
      energyEntityID = String(opts.entity_id || "");
      energyUnit = String(opts.unit || "kwh") === "mwh" ? "mwh" : "kwh";
      energyCurrency = String(opts.currency || "EUR");
      energyFxRate = typeof opts.fx_rate === "number" && opts.fx_rate > 0 ? opts.fx_rate : 1;
      energyWindowHours = typeof opts.window_hours === "number" ? Math.max(1, Math.min(6, Math.trunc(opts.window_hours))) : 2;
      if (energySource === "ha") loadHAEntities();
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
        options.sparklines = beszelSparklines;
        options.history = beszelHistory;
      } else if (
        widgetType === "proxmox" ||
        widgetType === "opnsense" ||
        widgetType === "truenas" ||
        widgetType === "proxmox-backup-server" ||
        widgetType === "pbs" ||
        widgetType === "syncthing"
      ) {
        if (proxmoxInsecureTLS) options.insecure_tls = true;
        else delete options.insecure_tls;
      } else if (widgetType === "crowdsec") {
        if (proxmoxInsecureTLS) options.insecure_tls = true;
        else delete options.insecure_tls;
        options.warn_threshold = Math.max(0, Math.trunc(crowdsecWarnThreshold || 0));
        options.include_capi = Boolean(crowdsecIncludeCAPI);
      } else if (widgetType === "authentik") {
        if (proxmoxInsecureTLS) options.insecure_tls = true;
        else delete options.insecure_tls;
        options.warn_failed_logins = Math.max(0, Math.trunc(authentikWarnFailedLogins || 0));
      } else if (widgetType === "certificate-expiry") {
        const cleaned = certTargets
          .map((t) => ({
            ...(t.label.trim() ? { label: t.label.trim() } : {}),
            host: t.host.trim(),
          }))
          .filter((t) => t.host);
        if (cleaned.length > 0) options.targets = cleaned;
        else delete options.targets;
        options.warn_days = Math.max(1, Math.min(3650, Math.trunc(certWarnDays || 30)));
        options.crit_days = Math.max(0, Math.min(3650, Math.trunc(certCritDays ?? 7)));
        if (proxmoxInsecureTLS) options.insecure_tls = true;
        else delete options.insecure_tls;
      } else if (widgetType === "status-matrix") {
        const cleaned = matrixTargets
          .map((t) => ({
            ...(t.name.trim() ? { name: t.name.trim() } : {}),
            url: t.url.trim(),
          }))
          .filter((t) => t.url);
        if (cleaned.length > 0) options.targets = cleaned;
        else delete options.targets;
        if (matrixAccept4xx) options.accept_4xx = true;
        else delete options.accept_4xx;
        if (proxmoxInsecureTLS) options.insecure_tls = true;
        else delete options.insecure_tls;
      } else if (widgetType === "ups-nut") {
        if (nutUPS.trim()) options.ups = nutUPS.trim();
        else delete options.ups;
        options.warn_battery = Math.max(0, Math.min(100, Math.trunc(nutWarnBattery ?? 20)));
        if (widgetURL.trim()) {
          delete options.host;
          delete options.port;
        }
      } else if (widgetType === "ha-room") {
        const cleaned = haRoomEntities
          .map((e) => ({
            entity_id: e.entity_id.trim(),
            ...(e.label.trim() ? { label: e.label.trim() } : {}),
            ...(e.kind === "sensor" || e.kind === "toggle" ? { kind: e.kind } : {}),
            ...(e.icon.trim() ? { icon: e.icon.trim() } : {}),
          }))
          .filter((e) => e.entity_id);
        options.entities = cleaned;
      } else if (widgetType === "clock") {
        options.format = clockFormat;
        options.show_seconds = clockShowSeconds;
        const cleanedZones = clockZones
          .map((z, idx) => ({
            label: z.label.trim() || z.tz.trim() || `Zone ${idx + 1}`,
            tz: z.tz.trim(),
          }))
          .filter((z) => z.tz);
        if (cleanedZones.length > 0) options.zones = cleanedZones;
        else delete options.zones;
        if (clockCountdownTarget.trim()) {
          options.countdown = {
            label: clockCountdownLabel.trim() || "Countdown",
            target: clockCountdownTarget.trim(),
          };
        } else {
          delete options.countdown;
        }
      } else if (widgetType === "energy-spot") {
        options.source = energySource;
        if (energySource === "ha") {
          options.entity_id = energyEntityID.trim();
          delete options.zone;
        } else {
          options.zone = energyZone;
          delete options.entity_id;
        }
        options.unit = energyUnit;
        options.currency = energyCurrency.trim() || "EUR";
        options.fx_rate = energyFxRate > 0 ? energyFxRate : 1;
        options.window_hours = Math.max(1, Math.min(6, Math.trunc(energyWindowHours || 2)));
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
        options.repos = releasesList();
        options.max_items = Math.min(30, Math.max(1, Math.trunc(releasesMax || 8)));
        delete options.repo;
      } else if (widgetType === "search") {
        options.engine = searchEngine.trim() || "https://duckduckgo.com/?q=";
        options.placeholder = searchPlaceholder.trim() || "Search...";
      } else if (widgetType === "calendar") {
        options.label = calLabel.trim() || "Today";
        options.days = Math.max(1, Math.min(60, Math.trunc(calDays || 14)));
        if (calFeeds.length > 0) {
          options.feeds = calFeeds.slice(0, 4).map((f, idx) => ({
            id: f.id || makeCalFeedID(f.name, idx),
            name: f.name.trim() || `Calendar ${idx + 1}`,
            ...(f.color ? { color: f.color } : {}),
            ...(f.url.trim() ? { url: f.url.trim() } : {}),
            ...(f.has_url && !f.clear_url ? { has_url: true } : {}),
            ...(f.clear_url ? { clear_url: true } : {}),
          }));
        } else {
          delete options.feeds;
        }
      } else if (widgetType === "iframe") {
        options.height_px = iframeHeight || 260;
      } else if (widgetType === "meme") {
        if (memePreset) options.preset = memePreset;
        else delete options.preset;
      }

      // Apply universal Tile Row Picker options (max_items & show)
      if (widgetType !== "releases" && widgetType !== "tabs") {
        if (MAX_ITEMS_WIDGET_TYPES.has(widgetType) && maxItemsOpt !== null) {
          options.max_items = Math.max(0, Math.min(MAX_ITEMS_LIMIT, Math.trunc(maxItemsOpt)));
        } else {
          delete options.max_items;
        }
      }
      if (widgetType !== "tabs") {
        if (showSelection !== null && showSelection.length > 0) {
          options.show = [...showSelection];
        } else {
          delete options.show;
        }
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
        url: widgetType === "calendar" && calClearMainURL ? undefined : (serviceURL() || undefined),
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
                  if (trimmedURL && !["server-stats", "docker-containers", "notes", "clock"].includes(sub.type)) {
                    sub.url = trimmedURL;
                  } else {
                    delete sub.url;
                  }
                  if (sub.options && Object.keys(sub.options).length === 0) {
                    delete sub.options;
                  }
                  return {
                    id: t.id,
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
        ...(widgetType === "action" || widgetType === "home-assistant" || widgetType === "ha-room"
          ? {
              allow_viewers: allowViewers,
              confirm: confirmAction,
              confirm_text: confirmText.trim() || undefined,
            }
          : {}),
        options: Object.keys(options).length > 0 ? options : undefined,
      };

      if (needsSecretUI && secretMode !== "none" && widgetType === initIt?.widget?.type) {
        for (const k of CRED_FIELDS) if (initIt?.widget?.[k]) widget[k] = initIt.widget[k];
      }

      if (includeNewSecretRef && needsSecretUI) {
        if (secretMode === "none") {
          if (isEditing) widget.clear_secrets = [secretTargetField, "username", "password", "token", "api_key"];
        } else {
          if (selectedSecretRef) (widget as unknown as Record<string, string>)[secretTargetField] = selectedSecretRef;
          if (needsUsernameUI && userSecretRef) widget.username = userSecretRef;
        }
      }

      if (includeNewSecretRef && isEditing && widgetType === "calendar" && calClearMainURL) {
        const prevCleared = widget.clear_secrets || [];
        if (!prevCleared.includes("url")) {
          widget.clear_secrets = [...prevCleared, "url"];
        }
        (widget as unknown as Record<string, unknown>).clear_url = true;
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
      copy_from: initIt?.copy_from,
      widget,
    };
  }

  function hasValidPreviewTarget(): boolean {
    if (!widgetType) return false;
    if (["clock", "notes"].includes(widgetType)) return false;
    if (["server-stats", "docker-containers", "weather", "calendar", "search", "action"].includes(widgetType)) {
      return true;
    }
    if (widgetType === "tabs") return tabsList.length > 0;
    if (widgetType === "moorage") return Boolean(widgetSocket.trim()) || /^https?:\/\/[^/\s]+/.test(serviceURL());
    if (widgetType === "tailscale") return secretMode !== "none";
    if (widgetType === "home-assistant") return haEntityID.trim().length > 2;
    if (widgetType === "ha-room") return haRoomEntities.some((e) => e.entity_id.trim().length > 2);
    if (widgetType === "certificate-expiry") {
      return certTargets.some((t) => t.host.trim() !== "") || Boolean(widgetURL.trim());
    }
    if (widgetType === "status-matrix") return matrixTargets.some((t) => t.url.trim() !== "");
    if (widgetType === "ups-nut") return Boolean(widgetURL.trim()) || Boolean(String(initOpts.host || "").trim());
    if (widgetType === "energy-spot") {
      return energySource === "api" || (energySource === "ha" && /^[a-z0-9_]+\.[a-z0-9_]+$/.test(energyEntityID.trim()));
    }
    if (widgetType === "releases") return releasesList().length > 0 && releasesList().every((r) => r.includes("/"));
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
      if (draft.widget && needsSecretUI && secretMode !== "none") {
        if (selectedSecretRef) {
          (draft.widget as unknown as Record<string, string>)[secretTargetField] = selectedSecretRef;
        } else if (newSecretValue.trim()) {
          ephemeral._preview_key = newSecretValue.trim();
          (draft.widget as unknown as Record<string, string>)[secretTargetField] = "${secret:_preview_key}";
        }
        if (needsUsernameUI) {
          if (userSecretRef) {
            draft.widget.username = userSecretRef;
          } else if (basicUsername.trim()) {
            ephemeral._preview_user = basicUsername.trim();
            draft.widget.username = "${secret:_preview_user}";
          }
        }
      }
      const keepBoardCreds =
        isEditing &&
        (secretMode !== "none" ||
          (widgetType === "calendar" && (hasSavedCalURL || calFeeds.some((f) => f.has_url))));
      const res = await api<{ data?: Record<string, unknown>; error?: string }>("/api/admin/widgets/preview", {
        method: "POST",
        signal: abortCtrl.signal,
        body: JSON.stringify({ item: draft, ephemeral_secrets: ephemeral, board: keepBoardCreds ? boardSlug : "" }),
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
      weatherLoc, weatherLat, weatherLon, releasesRepos, releasesMax, memeSource, memeCadence,
      memeSubreddits, memeAllowNSFW, secretMode, selectedSecretRef, userSecretRef, newSecretValue,
      basicUsername, actionMode, actionLabel, wolStatusHost, wolStatusPort,
      beszelSystem, beszelSparklines, beszelHistory, proxmoxInsecureTLS, tailscaleTailnet, unifiSite, widgetSocket,
      httpMethod, httpBody, JSON.stringify(httpHeaders), JSON.stringify(httpFields), JSON.stringify($state.snapshot(tabsList)),
      searchEngine, searchPlaceholder, calLabel, calDays, calClearMainURL, JSON.stringify($state.snapshot(calFeeds)),
      JSON.stringify($state.snapshot(certTargets)), certWarnDays, certCritDays,
      JSON.stringify($state.snapshot(matrixTargets)), matrixAccept4xx,
      nutUPS, nutWarnBattery, crowdsecWarnThreshold, crowdsecIncludeCAPI, authentikWarnFailedLogins,
      JSON.stringify($state.snapshot(haRoomEntities)),
      clockFormat, clockShowSeconds, JSON.stringify($state.snapshot(clockZones)), clockCountdownLabel, clockCountdownTarget,
      energySource, energyZone, energyEntityID, energyUnit, energyCurrency, energyFxRate, energyWindowHours,
      maxItemsOpt, JSON.stringify(showSelection), iframeHeight,
    ];
    void _deps;
    const timer = setTimeout(() => {
      if (widgetType === "action" && actionMode === "webhook") {
        previewData = sampleDataForWidget(untrack(() => buildDraftItem(false)));
        previewStatus = "not-executed";
        previewError = "";
      } else if (widgetType === "clock") {
        const draft = untrack(() => buildDraftItem(false));
        const opts = (draft.widget?.options || {}) as Record<string, unknown>;
        previewData = {
          kind: "clock",
          format: opts.format || "24h",
          show_seconds: Boolean(opts.show_seconds),
          zones: Array.isArray(opts.zones) ? opts.zones : [],
          ...(opts.countdown ? { countdown: opts.countdown } : {}),
        };
        previewStatus = "sample";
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
    if (widgetType === "certificate-expiry") {
      const valid = certTargets.filter((t) => t.host.trim() !== "");
      if (valid.length === 0 && !widgetURL.trim()) {
        formError = "Add at least one HTTPS target";
        return;
      }
      if (valid.length > 12) {
        formError = "TLS Certificate Expiry supports at most 12 targets";
        return;
      }
    } else if (widgetType === "status-matrix") {
      const valid = matrixTargets.filter((t) => t.url.trim() !== "");
      if (valid.length === 0) {
        formError = "Add at least one HTTP(S) or TCP target";
        return;
      }
      if (valid.length > 12) {
        formError = "Status Matrix supports at most 12 targets";
        return;
      }
    } else if (widgetType === "ups-nut") {
      if (!widgetURL.trim() && !String(initOpts.host || "").trim()) {
        formError = "NUT server host or URL is required";
        return;
      }
    } else if (widgetType === "ha-room") {
      const valid = haRoomEntities.filter((e) => e.entity_id.trim() !== "");
      if (valid.length === 0) {
        formError = "Add at least one Home Assistant entity";
        return;
      }
      if (valid.length > 6) {
        formError = "Home Assistant Room supports at most 6 entities";
        return;
      }
      if (valid.some((e) => !/^[a-z0-9_]+\.[a-z0-9_]+$/.test(e.entity_id.trim()))) {
        formError = "Entity IDs must use domain.entity format (e.g. light.living_room)";
        return;
      }
    } else if (widgetType === "energy-spot" && energySource === "ha") {
      if (!/^[a-z0-9_]+\.[a-z0-9_]+$/.test(energyEntityID.trim())) {
        formError = "Valid Home Assistant entity_id is required (e.g. sensor.spot_price)";
        return;
      }
    } else if (widgetType === "calendar" && calFeeds.length > 4) {
      formError = "Calendar supports at most 4 feeds";
      return;
    } else if (widgetType === "clock" && clockZones.length > 6) {
      formError = "World Clock supports at most 6 timezones";
      return;
    }
    saving = true;
    formError = "";
    try {
      const slugID = itemID || name.trim().toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/(^-|-$)/g, "");
      const storeSecret = async (key: string, value: string) => {
        await api("/api/admin/secrets", { method: "POST", body: JSON.stringify({ key, value }) });
        secretKeys = [...secretKeys, key];
        return "${secret:" + key + "}";
      };
      if (widgetType === "calendar") {
        for (let i = 0; i < calFeeds.length; i++) {
          const f = calFeeds[i];
          const rawURL = f.url.trim();
          if (rawURL && !rawURL.startsWith("${") && f.saveAsSecret) {
            const key = freeKey(`${slugID}_${f.id || `feed_${i + 1}`}_url`, secretKeys);
            f.url = await storeSecret(key, rawURL);
            f.has_url = true;
            f.clear_url = false;
          }
        }
        if (calFeeds.length === 0 && !calClearMainURL) {
          const rawMain = widgetURL.trim();
          if (rawMain && !rawMain.startsWith("${") && calSaveMainURLAsSecret) {
            const key = freeKey(`${slugID}_ics_url`, secretKeys);
            widgetURL = await storeSecret(key, rawMain);
            hasSavedCalURL = true;
          }
        }
      }
      if (needsSecretUI && secretMode !== "none") {
        const custom = newSecretKeyName.trim().replace(/[^a-z0-9_]/gi, "_");
        if (!selectedSecretRef && newSecretValue.trim()) {
          selectedSecretRef = await storeSecret(custom || writeKey(secretTargetField, slugID), newSecretValue.trim());
          newSecretValue = "";
        }
        if (needsUsernameUI && !userSecretRef && basicUsername.trim()) {
          userSecretRef = await storeSecret(custom ? `${custom}_user` : writeKey("username", slugID), basicUsername.trim());
          basicUsername = "";
        }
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
              {#if widgetType && !["clock", "notes"].includes(widgetType)}
                <button type="button" class="btn btn-ghost refresh-btn" disabled={!hasValidPreviewTarget()} onclick={runLivePreview} title="Refresh live preview">↻</button>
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
              <datalist id="ha-entity-list">
                {#each haEntities as ent}
                  <option value={ent.entity_id}>{ent.name || ent.entity_id} ({ent.state}{ent.unit ? ` ${ent.unit}` : ""})</option>
                {/each}
              </datalist>
              <datalist id="clock-tz-list">
                {#each COMMON_IANA_ZONES as tz}
                  <option value={tz}></option>
                {/each}
              </datalist>

              {#if widgetType === "server-stats" || widgetType === "docker-containers"}
                <p class="hint">
                  {#if widgetType === "server-stats"}
                    Reads local CPU, RAM, and disk metrics directly from the Deck host. No URL or API key required.
                  {:else}
                    Lists containers discovered from the read-only Docker socket mounted into Deck.
                  {/if}
                </p>
              {:else if widgetType === "notes"}
                <p class="hint">
                  Per-user private markdown notes and interactive checklists are stored per signed-in user in View Mode (up to 16 KiB). No URL or secrets required.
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
                <label class="f"><span>GitHub repositories, one per line (up to 12)</span><textarea class="input mono" style="height:96px;padding:8px;" bind:value={releasesRepos} placeholder={"owner/repo\nhttps://github.com/owner/other"} required></textarea></label>
                <label class="f"><span>Commits shown (1–30)</span><input class="input" type="number" min="1" max="30" bind:value={releasesMax} /></label>
              {:else if widgetType === "search"}
                <label class="f"><span>Search Engine URL Prefix</span><input class="input" bind:value={searchEngine} placeholder="https://duckduckgo.com/?q=" /></label>
                <label class="f"><span>Input Placeholder</span><input class="input" bind:value={searchPlaceholder} /></label>
              {:else if widgetType === "calendar"}
                {#if isPublicBoard}
                  <div class="warn-hint">
                    This board is public: anyone who can view this board will see calendar event titles and times from configured ICS feeds.
                  </div>
                {/if}
                <div class="row-2">
                  <label class="f"><span>Card Label</span><input class="input" bind:value={calLabel} placeholder="Today" /></label>
                  <label class="f"><span>Look-ahead Days (1–60)</span><input class="input mono" type="number" min="1" max="60" bind:value={calDays} /></label>
                </div>
                <div class="tabs-builder">
                  <div style="display:flex;justify-content:space-between;align-items:center;">
                    <span class="lbl-caps">ICS Calendar Feeds (up to 4)</span>
                    <button
                      type="button"
                      class="btn btn-secondary"
                      disabled={calFeeds.length >= 4}
                      onclick={() =>
                        (calFeeds = [
                          ...calFeeds,
                          {
                            id: makeCalFeedID("", calFeeds.length),
                            name: `Calendar ${calFeeds.length + 1}`,
                            url: "",
                            color: COLOR_SWATCHES[calFeeds.length % COLOR_SWATCHES.length],
                            has_url: false,
                            clear_url: false,
                            saveAsSecret: true,
                          },
                        ])}
                    >
                      + Add Feed
                    </button>
                  </div>
                  {#each calFeeds as feed, fIdx (feed.id)}
                    <div class="sub-card">
                      <div class="feed-row">
                        <input class="input" bind:value={feed.name} placeholder="Calendar name" aria-label="Calendar feed name" />
                        <input class="color-input" type="color" bind:value={feed.color} title="Feed dot color" aria-label="Feed color" />
                        <input
                          class="input mono"
                          bind:value={feed.url}
                          oninput={() => { if (feed.url.trim()) feed.clear_url = false; }}
                          placeholder={feed.has_url && !feed.clear_url ? "Saved private URL (leave empty to keep)" : "https://.../calendar.ics or ${secret:...}"}
                          aria-label="Calendar ICS URL"
                        />
                        <button
                          type="button"
                          class="btn btn-ghost"
                          onclick={() => (calFeeds = calFeeds.filter((_, i) => i !== fIdx))}
                          title="Remove feed"
                        >
                          ×
                        </button>
                      </div>
                      <div class="sub-meta-row">
                        {#if feed.url.trim() && !feed.url.trim().startsWith("${")}
                          <label class="check-single">
                            <input type="checkbox" bind:checked={feed.saveAsSecret} />
                            Store private URL in secrets.yaml
                          </label>
                        {:else if feed.has_url && !feed.clear_url}
                          <span class="hint">URL is stored securely on the server.</span>
                          <button
                            type="button"
                            class="btn btn-ghost btn-xs"
                            onclick={() => { feed.clear_url = true; feed.has_url = false; feed.url = ""; }}
                          >
                            Clear saved URL
                          </button>
                        {:else if feed.clear_url}
                          <span class="hint">Saved URL will be removed on save.</span>
                          <button
                            type="button"
                            class="btn btn-ghost btn-xs"
                            onclick={() => { feed.clear_url = false; feed.has_url = true; }}
                          >
                            Undo
                          </button>
                        {/if}
                      </div>
                    </div>
                  {:else}
                    <p class="hint">Leave feeds empty for a minimal date-only card, or add up to 4 ICS feeds (or a single feed URL below).</p>
                  {/each}
                </div>
                {#if calFeeds.length === 0}
                  <div class="f">
                    <label for="ws-cal-url">Single ICS Feed URL (optional)</label>
                    <div style="display:flex;gap:6px;align-items:center;">
                      <input
                        id="ws-cal-url"
                        class="input mono"
                        bind:value={widgetURL}
                        oninput={() => { if (widgetURL.trim()) calClearMainURL = false; }}
                        placeholder={hasSavedCalURL && !calClearMainURL ? "Saved private URL on server (leave empty to keep)" : "https://.../calendar.ics or ${secret:...}"}
                      />
                      {#if hasSavedCalURL && !calClearMainURL}
                        <button
                          type="button"
                          class="btn btn-ghost btn-xs"
                          onclick={() => { calClearMainURL = true; widgetURL = ""; }}
                        >
                          Clear saved URL
                        </button>
                      {:else if calClearMainURL}
                        <button
                          type="button"
                          class="btn btn-ghost btn-xs"
                          onclick={() => { calClearMainURL = false; }}
                        >
                          Undo
                        </button>
                      {/if}
                    </div>
                    {#if widgetURL.trim() && !widgetURL.trim().startsWith("${")}
                      <label class="check-single" style="margin-top:4px;">
                        <input type="checkbox" bind:checked={calSaveMainURLAsSecret} />
                        Store private URL in secrets.yaml as <code>${`{secret:...}`}</code>
                      </label>
                    {:else if calClearMainURL}
                      <span class="hint">Saved URL will be cleared on save.</span>
                    {/if}
                  </div>
                {/if}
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
                    <input
                      class="input"
                      bind:value={beszelSystem}
                      oninput={() => {
                        if (!beszelSparklinesTouched) {
                          beszelSparklines = Boolean(beszelSystem.trim());
                        }
                      }}
                      placeholder="e.g. proxmox-host"
                    />
                  </label>
                </div>
                <div class="row-2">
                  <label class="check-single" style="align-self:end;padding-bottom:6px;">
                    <input
                      type="checkbox"
                      bind:checked={beszelSparklines}
                      onchange={() => (beszelSparklinesTouched = true)}
                    />
                    Show CPU & RAM history sparklines
                  </label>
                  <label class="f">
                    <span>Sparkline History Window</span>
                    <select class="input" bind:value={beszelHistory} disabled={!beszelSparklines}>
                      <option value="1h">1 hour (1m buckets)</option>
                      <option value="6h">6 hours (10m buckets)</option>
                      <option value="24h">24 hours (20m buckets)</option>
                    </select>
                  </label>
                </div>
              {:else if widgetType === "certificate-expiry"}
                <div class="tabs-builder">
                  <div style="display:flex;justify-content:space-between;align-items:center;">
                    <span class="lbl-caps">HTTPS Targets (1–12)</span>
                    <button
                      type="button"
                      class="btn btn-secondary"
                      disabled={certTargets.length >= 12}
                      onclick={() => (certTargets = [...certTargets, { label: "", host: "" }])}
                    >
                      + Add Target
                    </button>
                  </div>
                  {#each certTargets as ct, cIdx}
                    <div class="target-row">
                      <input class="input" bind:value={ct.label} placeholder="Label (optional)" />
                      <input class="input mono" bind:value={ct.host} placeholder="host[:port] or https://host" />
                      <button
                        type="button"
                        class="btn btn-ghost"
                        disabled={certTargets.length <= 1}
                        onclick={() => (certTargets = certTargets.filter((_, i) => i !== cIdx))}
                        title="Remove target"
                      >
                        ×
                      </button>
                    </div>
                  {/each}
                </div>
                <div class="row-2">
                  <label class="f">
                    <span>Warn Threshold (days)</span>
                    <input class="input mono" type="number" min="1" max="3650" bind:value={certWarnDays} />
                  </label>
                  <label class="f">
                    <span>Critical Threshold (days)</span>
                    <input class="input mono" type="number" min="0" max="3650" bind:value={certCritDays} />
                  </label>
                </div>
                <label class="check-single">
                  <input type="checkbox" bind:checked={proxmoxInsecureTLS} />
                  Allow self-signed / untrusted TLS certificates (marks rows unverified)
                </label>
              {:else if widgetType === "status-matrix"}
                <div class="tabs-builder">
                  <div style="display:flex;justify-content:space-between;align-items:center;">
                    <span class="lbl-caps">HTTP(S) / TCP Targets (1–12)</span>
                    <button
                      type="button"
                      class="btn btn-secondary"
                      disabled={matrixTargets.length >= 12}
                      onclick={() => (matrixTargets = [...matrixTargets, { name: "", url: "" }])}
                    >
                      + Add Target
                    </button>
                  </div>
                  {#each matrixTargets as mt, mIdx}
                    <div class="target-row">
                      <input class="input" bind:value={mt.name} placeholder="Label (e.g. NAS)" />
                      <input class="input mono" bind:value={mt.url} placeholder="https://host or tcp://host:port" />
                      <button
                        type="button"
                        class="btn btn-ghost"
                        disabled={matrixTargets.length <= 1}
                        onclick={() => (matrixTargets = matrixTargets.filter((_, i) => i !== mIdx))}
                        title="Remove target"
                      >
                        ×
                      </button>
                    </div>
                  {/each}
                </div>
                <div class="check-row">
                  <label><input type="checkbox" bind:checked={matrixAccept4xx} /> Treat HTTP 4xx (401/403) as Up</label>
                  <label><input type="checkbox" bind:checked={proxmoxInsecureTLS} /> Allow self-signed TLS</label>
                </div>
              {:else if widgetType === "ups-nut"}
                <label class="f">
                  <span>NUT Server Target (host[:port], nut://, or tcp://)</span>
                  <input class="input mono" bind:value={widgetURL} placeholder="nut://ups.lan:3493 or 192.168.1.10" required />
                </label>
                <div class="row-2">
                  <label class="f">
                    <span>UPS Name (optional — auto-detects first UPS if empty)</span>
                    <input class="input mono" bind:value={nutUPS} placeholder="ups" />
                  </label>
                  <label class="f">
                    <span>Low-Battery Warning (% threshold)</span>
                    <input class="input mono" type="number" min="0" max="100" bind:value={nutWarnBattery} />
                  </label>
                </div>
              {:else if widgetType === "ha-room"}
                {#if haEntitiesErr}
                  <div class="warn-hint">{haEntitiesErr}. Configure URL & token in Settings → Integrations → Home Assistant (or override below).</div>
                {/if}
                <div class="tabs-builder">
                  <div style="display:flex;justify-content:space-between;align-items:center;">
                    <span class="lbl-caps">Room Entities (1–6)</span>
                    <button
                      type="button"
                      class="btn btn-secondary"
                      disabled={haRoomEntities.length >= 6}
                      onclick={() => (haRoomEntities = [...haRoomEntities, { entity_id: "", label: "", kind: "", icon: "" }])}
                    >
                      + Add Entity
                    </button>
                  </div>
                  {#each haRoomEntities as ent, eIdx}
                    <div class="haroom-row">
                      <input class="input mono" list="ha-entity-list" bind:value={ent.entity_id} placeholder="light.living_room" />
                      <input class="input" bind:value={ent.label} placeholder="Label" />
                      <select class="input" bind:value={ent.kind}>
                        <option value="">Auto</option>
                        <option value="sensor">Sensor</option>
                        <option value="toggle">Toggle</option>
                      </select>
                      <input class="input mono" bind:value={ent.icon} placeholder="Icon (optional)" />
                      <button
                        type="button"
                        class="btn btn-ghost"
                        disabled={haRoomEntities.length <= 1}
                        onclick={() => (haRoomEntities = haRoomEntities.filter((_, i) => i !== eIdx))}
                        title="Remove entity"
                      >
                        ×
                      </button>
                    </div>
                  {/each}
                </div>
                <label class="f">
                  <span>Home Assistant URL override (optional — uses Settings → Integrations if empty)</span>
                  <input class="input" bind:value={widgetURL} placeholder="http://homeassistant.local:8123" />
                </label>
                <div class="check-row">
                  <label><input type="checkbox" bind:checked={allowViewers} /> Allow non-editor viewers to toggle</label>
                  <label><input type="checkbox" bind:checked={confirmAction} /> Ask confirmation first</label>
                </div>
                {#if confirmAction}
                  <label class="f">
                    <span>Confirmation prompt text</span>
                    <input class="input" bind:value={confirmText} placeholder="Toggle this entity?" />
                  </label>
                {/if}
              {:else if widgetType === "clock"}
                <div class="row-2">
                  <label class="f">
                    <span>Time Format</span>
                    <select class="input" bind:value={clockFormat}>
                      <option value="24h">24-hour</option>
                      <option value="12h">12-hour (AM/PM)</option>
                    </select>
                  </label>
                  <label class="check-single" style="align-self:end;padding-bottom:6px;">
                    <input type="checkbox" bind:checked={clockShowSeconds} />
                    Show seconds
                  </label>
                </div>
                <div class="tabs-builder">
                  <div style="display:flex;justify-content:space-between;align-items:center;">
                    <span class="lbl-caps">World Timezones (0–6 — empty shows local clock)</span>
                    <button
                      type="button"
                      class="btn btn-secondary"
                      disabled={clockZones.length >= 6}
                      onclick={() => (clockZones = [...clockZones, { label: "", tz: "UTC" }])}
                    >
                      + Add Zone
                    </button>
                  </div>
                  {#each clockZones as cz, zIdx}
                    <div class="target-row">
                      <input class="input" bind:value={cz.label} placeholder="Label (e.g. Prague)" />
                      <input class="input mono" list="clock-tz-list" bind:value={cz.tz} placeholder="IANA timezone (e.g. Europe/Prague)" />
                      <button
                        type="button"
                        class="btn btn-ghost"
                        onclick={() => (clockZones = clockZones.filter((_, i) => i !== zIdx))}
                        title="Remove zone"
                      >
                        ×
                      </button>
                    </div>
                  {:else}
                    <p class="hint">No extra zones configured — renders your browser's local time and date.</p>
                  {/each}
                </div>
                <div class="row-2">
                  <label class="f">
                    <span>Countdown Label (optional)</span>
                    <input class="input" bind:value={clockCountdownLabel} placeholder="e.g. Cert renewal" />
                  </label>
                  <label class="f">
                    <span>Countdown Target (ISO date/time)</span>
                    <input class="input mono" bind:value={clockCountdownTarget} placeholder="2026-12-31T23:59:00Z" />
                  </label>
                </div>
              {:else if widgetType === "energy-spot"}
                <div class="row-2">
                  <label class="f">
                    <span>Data Source</span>
                    <select
                      class="input"
                      bind:value={energySource}
                      onchange={() => {
                        if (energySource === "ha" && haEntities.length === 0) loadHAEntities();
                      }}
                    >
                      <option value="api">Open energy-charts.info API (no key)</option>
                      <option value="ha">Home Assistant Sensor</option>
                    </select>
                  </label>
                  {#if energySource === "api"}
                    <label class="f">
                      <span>Bidding Zone</span>
                      <select class="input mono" bind:value={energyZone}>
                        {#each ENERGY_BIDDING_ZONES as bz}
                          <option value={bz}>{bz}</option>
                        {/each}
                        {#if energyZone && !ENERGY_BIDDING_ZONES.includes(energyZone)}
                          <option value={energyZone}>{energyZone}</option>
                        {/if}
                      </select>
                    </label>
                  {:else}
                    <label class="f">
                      <span>HA Price Sensor Entity ID</span>
                      <input class="input mono" list="ha-entity-list" bind:value={energyEntityID} placeholder="sensor.spot_electricity_price" required />
                    </label>
                  {/if}
                </div>
                {#if energySource === "ha"}
                  {#if haEntitiesErr}
                    <div class="warn-hint">{haEntitiesErr}. Configure URL & token in Settings → Integrations → Home Assistant (or override below).</div>
                  {/if}
                  <label class="f">
                    <span>Home Assistant URL override (optional)</span>
                    <input class="input" bind:value={widgetURL} placeholder="http://homeassistant.local:8123" />
                  </label>
                {/if}
                <div class="row-2">
                  <label class="f">
                    <span>Unit</span>
                    <select class="input" bind:value={energyUnit}>
                      <option value="kwh">per kWh</option>
                      <option value="mwh">per MWh</option>
                    </select>
                  </label>
                  <label class="f">
                    <span>Currency Label</span>
                    <input class="input mono" bind:value={energyCurrency} placeholder="EUR" />
                  </label>
                </div>
                <div class="row-2">
                  <label class="f">
                    <span>Conversion Factor (fx_rate)</span>
                    <input class="input mono" type="number" step="any" min="0.0001" bind:value={energyFxRate} />
                  </label>
                  <label class="f">
                    <span>Cheapest Window (1–6 hours)</span>
                    <input class="input mono" type="number" min="1" max="6" bind:value={energyWindowHours} />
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
                      onclick={() => (tabsList = [...tabsList, { id: `t${Date.now().toString(36)}`, label: `Tab ${tabsList.length + 1}`, widget: { type: "ping", url: "" } }])}
                    >
                      + Add Tab
                    </button>
                  </div>
                  {#each tabsList as tb, tIdx}
                    {@const tbShowDefs = tabShowDefs(tb)}
                    {@const tbShowKeys = getTabShowKeys(tb, tbShowDefs)}
                    <div class="sub-card">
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
                          <option value="ha-room">HA Room</option>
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
                          <option value="calendar">Calendar</option>
                          <option value="notes">Quick Notes</option>
                          <option value="clock">World Clock</option>
                          <option value="energy-spot">Electricity Spot</option>
                          <option value="certificate-expiry">TLS Certificate Expiry</option>
                          <option value="status-matrix">Status Matrix</option>
                          <option value="ups-nut">UPS / NUT</option>
                          <option value="truenas">TrueNAS</option>
                          <option value="proxmox-backup-server">Proxmox Backup Server</option>
                          <option value="syncthing">Syncthing</option>
                          <option value="crowdsec">CrowdSec</option>
                          <option value="authentik">Authentik</option>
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
                          {#if tb.widget.type && !["server-stats","docker-containers","ping","beszel","proxmox","tailscale","speedtest-tracker","pihole","adguard","prometheus","home-assistant","ha-room","action","moorage","sonarr","radarr","jellyfin","plex","uptimekuma","rss","releases","weather","calendar","notes","clock","energy-spot","certificate-expiry","status-matrix","ups-nut","truenas","proxmox-backup-server","pbs","syncthing","crowdsec","authentik","immich","paperless","nextcloud","gitea","forgejo","traefik","npm","nginx-proxy-manager","unifi","opnsense","wg-easy","prowlarr","bazarr","overseerr","jellyseerr","tautulli","qbittorrent","sabnzbd","http-json"].includes(tb.widget.type)}
                            <option value={tb.widget.type}>{tb.widget.type}</option>
                          {/if}
                        </select>
                        {#if !["server-stats", "docker-containers", "notes", "clock"].includes(tb.widget.type)}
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
                      {#if MAX_ITEMS_WIDGET_TYPES.has(tb.widget.type) || tbShowDefs.length > 0}
                        <div class="tab-picker-row">
                          {#if MAX_ITEMS_WIDGET_TYPES.has(tb.widget.type)}
                            <div class="picker-inline">
                              <span class="hint">Rows shown</span>
                              <input
                                class="input mono picker-num"
                                type="number"
                                min="0"
                                max="30"
                                placeholder="Default"
                                value={getTabMaxItems(tb)}
                                oninput={(e) => setTabMaxItems(tIdx, e.currentTarget.value)}
                              />
                              <button
                                type="button"
                                class="btn btn-ghost btn-xs"
                                disabled={getTabMaxItems(tb) === ""}
                                onclick={() => setTabMaxItems(tIdx, "")}
                              >
                                Default
                              </button>
                            </div>
                          {/if}
                          {#if tbShowDefs.length > 0}
                            <div class="picker-inline">
                              <span class="hint">Visible metrics</span>
                              <div class="show-checks">
                                {#each tbShowDefs as def}
                                  {@const checked = tbShowKeys.includes(def.key)}
                                  <label class="check-chip">
                                    <input
                                      type="checkbox"
                                      {checked}
                                      disabled={checked && tbShowKeys.length <= 1}
                                      onchange={() => toggleTabShowKey(tIdx, def.key, tbShowDefs)}
                                    />
                                    {def.label}
                                  </label>
                                {/each}
                              </div>
                              <button
                                type="button"
                                class="btn btn-ghost btn-xs"
                                disabled={!tb.widget.options?.show}
                                onclick={() => resetTabShow(tIdx)}
                              >
                                Default
                              </button>
                            </div>
                          {/if}
                        </div>
                      {/if}
                    </div>
                  {/each}
                </div>
              {:else}
                <!-- Declarative homelab widgets -->
                <label class="f">
                  <span>{widgetType === "moorage" ? "Moorage HTTP URL (optional when using socket)" : "Service API Base URL"}</span>
                  <input
                    class="input"
                    bind:value={widgetURL}
                    placeholder={widgetType === "proxmox-backup-server" || widgetType === "pbs"
                      ? "https://pbs.lan:8007"
                      : widgetType === "truenas"
                        ? "https://truenas.lan"
                        : widgetType === "syncthing"
                          ? "http://syncthing:8384"
                          : widgetType === "crowdsec"
                            ? "http://crowdsec:8080"
                            : widgetType === "authentik"
                              ? "https://auth.lan"
                              : "http://10.0.0.2:8080"}
                    required={widgetType !== "moorage"}
                  />
                </label>
                {#if widgetType === "moorage"}
                  <label class="f">
                    <span>Read-Only Widget Socket Path (optional — uses MOORAGE_WIDGET_SOCKET if empty)</span>
                    <input class="input mono" bind:value={widgetSocket} placeholder="/run/moorage/widget.sock" />
                  </label>
                  <p class="hint">Use Moorage's dedicated read-only <code class="mono">MOORAGE_WIDGET_SOCKET</code> (never the admin CLI <code class="mono">moorage.sock</code>), or HTTP URL + widget token.</p>
                {:else if widgetType === "truenas" || widgetType === "syncthing"}
                  <label class="check-single">
                    <input type="checkbox" bind:checked={proxmoxInsecureTLS} />
                    Allow self-signed TLS certificate
                  </label>
                {:else if widgetType === "proxmox-backup-server" || widgetType === "pbs"}
                  <label class="check-single">
                    <input type="checkbox" bind:checked={proxmoxInsecureTLS} />
                    Allow self-signed PBS TLS certificate
                  </label>
                  <p class="hint">Enter API Token as <code>user@realm!tokenid:secret</code> (or <code>PBSAPIToken=...</code>) below.</p>
                {:else if widgetType === "crowdsec"}
                  <div class="row-2">
                    <label class="f">
                      <span>Needs Attention Warn Threshold (0 = disabled)</span>
                      <input class="input mono" type="number" min="0" bind:value={crowdsecWarnThreshold} />
                    </label>
                    <label class="check-single" style="align-self:end;padding-bottom:6px;">
                      <input type="checkbox" bind:checked={crowdsecIncludeCAPI} />
                      Include CAPI community decisions
                    </label>
                  </div>
                  <label class="check-single">
                    <input type="checkbox" bind:checked={proxmoxInsecureTLS} />
                    Allow self-signed TLS certificate
                  </label>
                {:else if widgetType === "authentik"}
                  <div class="row-2">
                    <label class="f">
                      <span>Warn if 24h failed logins exceed (0 = disabled)</span>
                      <input class="input mono" type="number" min="0" bind:value={authentikWarnFailedLogins} />
                    </label>
                    <label class="check-single" style="align-self:end;padding-bottom:6px;">
                      <input type="checkbox" bind:checked={proxmoxInsecureTLS} />
                      Allow self-signed TLS certificate
                    </label>
                  </div>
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

              {#if widgetType !== "tabs"}
                {@const activeShowDefs = showOptionDefsFor(widgetType, previewData ?? sampleDataForWidget(previewItem), initOpts.show)}
                {@const showMaxRowsPicker = MAX_ITEMS_WIDGET_TYPES.has(widgetType) && widgetType !== "releases"}
                {#if showMaxRowsPicker || activeShowDefs.length > 0}
                  <div class="picker-box">
                    <span class="lbl-caps">Tile Display Options</span>
                    {#if showMaxRowsPicker}
                      <div class="picker-inline">
                        <label class="hint" for="ws-max-items">Rows shown (0–30)</label>
                        <input
                          id="ws-max-items"
                          class="input mono picker-num"
                          type="number"
                          min="0"
                          max="30"
                          placeholder="Default"
                          value={maxItemsOpt === null ? "" : String(maxItemsOpt)}
                          oninput={(e) => {
                            const raw = e.currentTarget.value.trim();
                            if (raw === "") {
                              maxItemsOpt = null;
                            } else {
                              const n = Number(raw);
                              if (Number.isFinite(n)) {
                                maxItemsOpt = Math.max(0, Math.min(MAX_ITEMS_LIMIT, Math.trunc(n)));
                              }
                            }
                          }}
                        />
                        <button
                          type="button"
                          class="btn btn-ghost btn-xs"
                          disabled={maxItemsOpt === null}
                          onclick={() => (maxItemsOpt = null)}
                        >
                          Default
                        </button>
                      </div>
                    {/if}
                    {#if activeShowDefs.length > 0}
                      {@const curShowKeys = effectiveShowKeys(activeShowDefs, showSelection)}
                      <div class="picker-inline">
                        <span class="hint">Visible metrics</span>
                        <div class="show-checks">
                          {#each activeShowDefs as def}
                            {@const checked = curShowKeys.includes(def.key)}
                            <label class="check-chip">
                              <input
                                type="checkbox"
                                {checked}
                                disabled={checked && curShowKeys.length <= 1}
                                onchange={() => toggleMainShowKey(def.key, activeShowDefs)}
                              />
                              {def.label}
                            </label>
                          {/each}
                        </div>
                        <button
                          type="button"
                          class="btn btn-ghost btn-xs"
                          disabled={showSelection === null}
                          onclick={() => (showSelection = null)}
                        >
                          Default
                        </button>
                      </div>
                    {/if}
                  </div>
                {/if}
              {/if}

              {#if needsSecretUI}
                <div class="secret-box">
                  {#snippet secretPick(value: string, label: string, pick: (v: string) => void)}
                    {#if secretKeys.length > 0 || value}
                      <select class="input mono" aria-label={label} {value} onchange={(e) => pick(e.currentTarget.value)}>
                        <option value="">…or pick a saved secret</option>
                        {#each secretKeys as sk (sk)}
                          <option value={"${secret:" + sk + "}"}>{sk}</option>
                        {/each}
                        {#if value && !secretKeys.some((sk) => value === "${secret:" + sk + "}")}
                          <option {value}>{value}</option>
                        {/if}
                      </select>
                    {/if}
                  {/snippet}
                  {#if reusable.length > 0}
                    <label class="f">
                      <span>Sign-in</span>
                      <select class="input" value={String(reusedIdx)} onchange={(e) => useSignIn(reusable[Number(e.currentTarget.value)])}>
                        <option value="-1">Enter details below</option>
                        {#each reusable as s, i (i)}
                          <option value={String(i)}>Same as {s.name}{s.board !== boardSlug ? ` (${s.board})` : ""}</option>
                        {/each}
                      </select>
                    </label>
                  {/if}
                  <div class="row-2">
                    {#if needsUsernameUI}
                      <div class="f">
                        <label for="ws-login">{widgetType === "beszel" || widgetType === "npm" ? "Login email" : widgetType === "opnsense" ? "API key" : "Username (not needed with a token)"}</label>
                        <input id="ws-login" class="input" bind:value={basicUsername} oninput={syncSecretMode} disabled={Boolean(userSecretRef)} autocomplete="off" placeholder={userSecretRef ? "From the saved secret" : hasSavedUsername ? "Saved. Leave empty to keep it" : ""} />
                        {@render secretPick(userSecretRef, "Saved secret for the login", (v) => { userSecretRef = v; basicUsername = ""; syncSecretMode(); })}
                      </div>
                    {/if}
                    <div class="f">
                      <label for="ws-secret">{secretTargetField === "password" ? (widgetType === "opnsense" ? "API secret" : "Password") : "API key or token"}</label>
                      <input id="ws-secret" class="input" type="password" bind:value={newSecretValue} oninput={syncSecretMode} disabled={Boolean(selectedSecretRef)} autocomplete="new-password" placeholder={selectedSecretRef ? "From the saved secret" : hasSavedSecret ? "Saved. Leave empty to keep it" : "Paste it here"} />
                      {@render secretPick(selectedSecretRef, "Saved secret for the password or token", (v) => { selectedSecretRef = v; newSecretValue = ""; syncSecretMode(); })}
                    </div>
                  </div>
                  <p class="hint">{CREDENTIAL_HELP[widgetType] ? `${CREDENTIAL_HELP[widgetType]} ` : ""}Stored on the server in secrets.yaml, never sent to the browser.</p>
                  {#if hasSavedSecret}
                    <label class="check-single">
                      <input type="checkbox" checked={secretMode === "none"} onchange={(e) => (e.currentTarget.checked ? (secretMode = "none") : syncSecretMode())} />
                      Remove the stored credential
                    </label>
                  {/if}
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
  .sub-card {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 8px;
    border-radius: 8px;
    border: 1px solid var(--rope);
    background: var(--pier);
  }
  .feed-row {
    display: grid;
    grid-template-columns: minmax(100px, 0.9fr) 36px minmax(140px, 1.5fr) auto;
    gap: 6px;
    align-items: center;
  }
  .target-row {
    display: grid;
    grid-template-columns: 0.9fr 1.4fr auto;
    gap: 6px;
    align-items: center;
  }
  .haroom-row {
    display: grid;
    grid-template-columns: 1.4fr 1fr 0.8fr 0.9fr auto;
    gap: 6px;
    align-items: center;
  }
  .color-input {
    width: 34px;
    height: 30px;
    padding: 2px;
    border: 1px solid var(--rope-strong);
    border-radius: 6px;
    background: var(--well);
    cursor: pointer;
  }
  .sub-meta-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }
  .picker-box {
    background: var(--well);
    border: 1px solid var(--rope-strong);
    border-radius: 10px;
    padding: 10px 12px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .tab-picker-row {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding-top: 4px;
    border-top: 1px dashed var(--rope);
  }
  .picker-inline {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }
  .picker-num {
    width: 84px;
  }
  .show-checks {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    flex: 1;
  }
  .check-chip {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 12px;
    color: var(--mist);
    padding: 2px 7px;
    border-radius: 6px;
    border: 1px solid var(--rope-strong);
    background: var(--pier);
    cursor: pointer;
  }
  .btn-xs {
    height: 24px;
    padding: 0 8px;
    font-size: 11px;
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
  @media (pointer: coarse), (max-width: 639px) {
    .seg-btn,
    .sw-clear,
    .sw-dot,
    .refresh-btn,
    .btn-xs,
    .color-input,
    .feed-row .btn,
    .check-single {
      min-width: 36px;
      min-height: 36px;
    }
  }
</style>
