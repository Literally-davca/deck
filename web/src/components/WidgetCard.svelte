<script lang="ts">
  import { dismiss } from "../lib/dismiss";
  import { measureRows } from "../lib/grid";
  import { untrack } from "svelte";
  import {
    api,
    appendKioskToken,
    safeHref,
    type ContainerStatus,
    type ItemConfig,
    type UserNotePayload,
    type WidgetConfig,
  } from "../lib/api";
  import { assessTile, describeError, failingChecks, isMonitored, keepWhileChecking } from "../lib/health";
  import { tileHealth } from "../lib/health.svelte";
  import {
    isShowOptionEnabled,
    metricMatchesShow,
    resolveMaxItems,
    resolveShowSet,
  } from "../lib/tileOptions";
  import {
    parseMarkdownBlocks,
    safeMarkdownHref,
    toggleTaskLine,
    utf8ByteLength,
    type MarkdownInlineToken,
  } from "../lib/notesMarkdown";
  import { formatClockZone, formatCountdown } from "../lib/clock";
  import RepoCommits from "./RepoCommits.svelte";

  interface Props {
    boardSlug: string;
    item: ItemConfig;
    kiosk?: boolean;
    canEdit?: boolean;
    authenticated?: boolean;
    authMode?: string;
    groupCols?: number;
    containerStatus?: ContainerStatus | null;
    inEditWrapper?: boolean;
    previewMode?: boolean;
    previewData?: Record<string, unknown> | null;
    previewLoading?: boolean;
    previewError?: string;
    /** opens this tile's settings; only passed to people who may edit it */
    onFix?: (itemID: string) => void;
  }

  let {
    boardSlug,
    item,
    kiosk = false,
    canEdit = false,
    authenticated = false,
    authMode = "",
    groupCols = 12,
    containerStatus = null,
    inEditWrapper = false,
    previewMode = false,
    previewData = null,
    previewLoading = false,
    previewError = "",
    onFix,
  }: Props = $props();

  let loading = $state(false);
  let stale = $state(false);
  let errorMsg = $state("");
  let data = $state<Record<string, unknown> | null>(null);
  let activeTab = $state(0);
  let lightboxOpen = $state(false);
  let lightboxPanelEl = $state<HTMLDivElement | null>(null);
  let iframeLightbox = $state(false);

  $effect(() => {
    if (lightboxOpen && lightboxPanelEl) {
      const opener = document.activeElement as HTMLElement | null;
      lightboxPanelEl.focus();
      return () => opener?.focus();
    }
  });
  let memeCooldown = $state(false);
  let searchQuery = $state("");
  let lastUpdatedAt = $state(0);
  let nowTick = $state(Date.now());

  let actionBusy = $state(false);
  let actionFeedback = $state<{ ok: boolean; msg: string } | null>(null);
  let confirmOpen = $state(false);
  let pendingActionEntityID = $state<string | null>(null);

  const NOTE_MAX_BYTES = 16384;
  let noteContent = $state("");
  let noteLoading = $state(false);
  let noteSaving = $state(false);
  let noteSavedAt = $state(0);
  let noteError = $state("");
  let noteEditing = $state(false);
  let noteSaveTimer: number | null = null;
  let noteSeq = 0;

  let clockNow = $state(new Date());

  const effectiveData = $derived((previewMode ? previewData : data) as Record<string, any> | null);
  const effectiveLoading = $derived(previewMode ? previewLoading : loading);
  const effectiveError = $derived(previewMode ? previewError : errorMsg);

  async function loadWidget(refresh = false, tabOverride?: number) {
    if (previewMode || !item.widget) return;
    if (item.widget.type === "clock" || item.widget.type === "notes") return;
    loading = true;
    try {
      const params = new URLSearchParams();
      if (refresh) params.set("refresh", "1");
      if (item.widget.type === "tabs") {
        params.set("tab", String(tabOverride ?? activeTab));
      }
      const qs = params.toString();
      const q = qs ? `?${qs}` : "";
      const res = await api<{ data?: Record<string, unknown>; stale?: boolean; error?: string; fetched_at?: string }>(
        `/api/boards/${encodeURIComponent(boardSlug)}/widgets/${encodeURIComponent(item.id)}${q}`
      );
      if (res.data) {
        data = res.data;
        lastUpdatedAt = (res.fetched_at && Date.parse(res.fetched_at)) || Date.now();
        nowTick = Date.now();
      }
      stale = Boolean(res.stale);
      errorMsg = res.error && !res.data ? res.error : "";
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

  const activeChildWidget = $derived(
    item.widget?.type === "tabs" && item.widget.tabs?.length
      ? item.widget.tabs[activeTab]?.widget ?? item.widget.tabs[0]?.widget
      : item.widget
  );

  function requestTriggerAction(entityID?: string) {
    if (kiosk || actionBusy || inEditWrapper || !canInvokeWidgetAction) return;
    pendingActionEntityID = entityID ?? null;
    if (activeChildWidget?.confirm || item.widget?.confirm) {
      confirmOpen = true;
      return;
    }
    void executeAction(pendingActionEntityID ?? undefined);
  }

  async function executeAction(entityIDOverride?: string) {
    const targetEntityID = entityIDOverride ?? pendingActionEntityID ?? undefined;
    confirmOpen = false;
    pendingActionEntityID = null;
    if (previewMode) {
      actionFeedback = { ok: true, msg: "Preview action simulated" };
      setTimeout(() => (actionFeedback = null), 2000);
      return;
    }
    actionBusy = true;
    actionFeedback = null;
    try {
      const tabQs = item.widget?.type === "tabs" ? `?tab=${activeTab}` : "";
      const payloadBody = targetEntityID
        ? JSON.stringify({
            entity_id: targetEntityID,
            ...(item.widget?.type === "tabs" ? { tab: activeTab } : {}),
          })
        : undefined;
      const res = await api<{ ok: boolean; message?: string; action?: string; data?: Record<string, unknown> }>(
        `/api/boards/${encodeURIComponent(boardSlug)}/widgets/${encodeURIComponent(item.id)}/action${tabQs}`,
        {
          method: "POST",
          ...(payloadBody ? { body: payloadBody } : {}),
        }
      );
      if (res.data) {
        if (item.widget?.type === "tabs" && data) {
          data = { ...data, tab_data: res.data };
        } else {
          data = res.data;
        }
      }
      actionFeedback = { ok: true, msg: res.message || res.action || "Done" };
      const isWoL = activeChildWidget?.options?.mode === "wol" || res.action === "wol";
      if (isWoL && (activeChildWidget?.options?.status_host || effectiveData?.status_host)) {
        setTimeout(() => loadWidget(true), 4500);
      }
    } catch (e) {
      actionFeedback = { ok: false, msg: e instanceof Error ? e.message : "Action failed" };
      if (activeChildWidget?.type === "ha-room" || targetEntityID) {
        void loadWidget(true);
      }
    } finally {
      actionBusy = false;
      setTimeout(() => (actionFeedback = null), 3500);
    }
  }

  function parseRefreshMs(w?: WidgetConfig, hasStatusHost = false): number {
    if (!w) return 0;
    const raw = (w.refresh || "").trim();
    if (raw) {
      const m = raw.match(/^(\d+)\s*(ms|s|m|h)?$/i);
      if (m) {
        const n = Number(m[1]);
        const unit = (m[2] || "s").toLowerCase();
        const mult = unit === "ms" ? 1 : unit === "h" ? 3600_000 : unit === "m" ? 60_000 : 1000;
        const ms = n * mult;
        return ms > 0 ? Math.max(5_000, ms) : 0;
      }
    }
    switch (w.type) {
      case "ping":
      case "server-stats":
      case "docker-containers":
      case "beszel":
      case "proxmox":
      case "tailscale":
      case "moorage":
      case "traefik":
      case "npm":
      case "nginx-proxy-manager":
      case "unifi":
      case "opnsense":
      case "wg-easy":
      case "qbittorrent":
      case "sabnzbd":
      case "tautulli":
      case "ups-nut":
      case "syncthing":
      case "status-matrix":
      case "ha-room":
        return 30_000;
      case "home-assistant":
      case "http-json":
      case "speedtest":
      case "speedtest-tracker":
      case "immich":
      case "paperless":
      case "nextcloud":
      case "gitea":
      case "forgejo":
      case "prowlarr":
      case "bazarr":
      case "overseerr":
      case "jellyseerr":
      case "rss":
      case "releases":
      case "weather":
      case "tabs":
      case "truenas":
      case "proxmox-backup-server":
      case "pbs":
      case "crowdsec":
      case "authentik":
        return 60_000;
      case "energy-spot": {
        const src = String(w.options?.source || w.source || "api").trim().toLowerCase();
        return src === "ha" ? 300_000 : 1_800_000;
      }
      case "calendar": {
        const hasFeeds =
          Boolean(w.has_url) ||
          Boolean(w.url && w.url.trim() !== "") ||
          (Array.isArray(w.options?.feeds) && w.options.feeds.length > 0);
        return hasFeeds ? 1_800_000 : 0;
      }
      case "certificate-expiry":
        return 21_600_000;
      case "clock":
      case "notes":
        return 0;
      case "action":
        return hasStatusHost || Boolean(w.options?.status_host) ? 30_000 : 0;
      default:
        return 0;
    }
  }

  function formatRelativeAge(ts: number, now: number, prefix = "Updated"): string {
    if (!ts) return "";
    const sec = Math.max(0, Math.floor((now - ts) / 1000));
    if (sec < 5) return `${prefix} just now`;
    if (sec < 60) return `${prefix} ${sec}s ago`;
    const min = Math.floor(sec / 60);
    if (min < 60) return `${prefix} ${min}m ago`;
    return `${prefix} ${Math.floor(min / 60)}h ago`;
  }

  $effect(() => {
    if (previewMode || !loadKey) return;
    untrack(() => loadWidget(false));
  });

  $effect(() => {
    if (previewMode || !item.widget) return;
    const intervalMs = parseRefreshMs(item.widget, Boolean(effectiveData?.status_host));
    if (intervalMs <= 0) return;

    const onVisibility = () => {
      if (document.visibilityState === "visible" && Date.now() - lastUpdatedAt >= intervalMs) {
        void loadWidget(false);
      }
    };
    const pollId = window.setInterval(() => {
      if (document.visibilityState === "visible") {
        void loadWidget(false);
      }
    }, intervalMs);
    const tickId = window.setInterval(() => {
      if (document.visibilityState === "visible" && lastUpdatedAt > 0) {
        nowTick = Date.now();
      }
    }, 5_000);
    document.addEventListener("visibilitychange", onVisibility);

    return () => {
      window.clearInterval(pollId);
      window.clearInterval(tickId);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  });

  // Report to the "needs attention" strip.
  $effect(() => {
    if (previewMode || inEditWrapper) return;
    if (!isMonitored(item.widget?.type) && !containerStatus) return;
    const key = `${boardSlug}/${item.id}`;
    const health = assessTile({
      name: item.name,
      widgetType: item.widget?.type,
      data,
      error: errorMsg,
      stale,
      container: containerStatus,
    });
    tileHealth[key] = { board: boardSlug, id: item.id, ...keepWhileChecking(key, health) };
    return () => delete tileHealth[key];
  });

  function submitWebSearch(ev: Event) {
    ev.preventDefault();
    const engine = typeof effectiveData?.engine === "string" ? effectiveData.engine : "https://duckduckgo.com/?q=";
    if (searchQuery.trim()) {
      window.open(engine + encodeURIComponent(searchQuery.trim()), "_blank", "noopener,noreferrer");
    }
  }

  const colSpan = $derived(Math.max(1, Math.min(groupCols, item.w || 3)));
  const rowSpan = $derived(Math.max(1, Math.min(12, item.h || 1)));
  // In the editor the wrapper does the fitting.
  const autoFit = $derived(Boolean(item.fit) && !inEditWrapper && !previewMode);
  let fitSpan = $state(0);
  const loadKey = $derived(item.widget?.type && item.id ? `${item.id}|${item.widget.type}|${item.widget.options?.status_host || ""}` : "");
  const isPinned = $derived(Boolean((item.x && item.x > 0) || (item.y && item.y > 0)));
  const isButtonStyle = $derived(item.style === "button");
  const isActiveState = $derived(Boolean(effectiveData?.active));
  const tileAccent = $derived(item.color || item.icon_color || "");
  const canInvokeWidgetAction = $derived(
    !kiosk &&
      !inEditWrapper &&
      (canEdit || Boolean(activeChildWidget?.allow_viewers || item.widget?.allow_viewers)) &&
      (activeChildWidget?.type === "action" ||
        activeChildWidget?.type === "ha-room" ||
        (activeChildWidget?.type === "home-assistant" &&
          String(effectiveData?.tap_action || effectiveData?.tab_data?.tap_action || activeChildWidget?.options?.tap_action || "") !== "none" &&
          String(effectiveData?.tap_action || effectiveData?.tab_data?.tap_action || activeChildWidget?.options?.tap_action || "") !== ""))
  );

  const isNotesActive = $derived(activeChildWidget?.type === "notes");
  const canUseNotesApi = $derived(
    Boolean(isNotesActive && !inEditWrapper && !previewMode && !kiosk && authenticated)
  );
  const noteTabQuery = $derived(item.widget?.type === "tabs" ? `?tab=${activeTab}` : "");
  const noteKey = $derived(canUseNotesApi ? `${boardSlug}|${item.id}|${activeTab}|${item.widget?.tabs?.[activeTab]?.id ?? ""}` : "");

  $effect(() => {
    if (!noteKey) {
      noteLoading = false;
      return;
    }
    const seq = ++noteSeq;
    const slug = boardSlug;
    const id = item.id;
    const tabQ = noteTabQuery;
    untrack(() => {
      void loadUserNote(slug, id, tabQ, seq);
    });
    // Leaving the note (tab or board switch) must save what is still waiting, not drop it.
    return flushPendingNote;
  });

  function noteUrl(): string {
    return `/api/boards/${encodeURIComponent(boardSlug)}/widgets/${encodeURIComponent(item.id)}/note${noteTabQuery}`;
  }

  // The address is captured with the text: by the time this runs another note may be showing.
  let pendingNote: { url: string; content: string } | null = null;

  function flushPendingNote() {
    if (noteSaveTimer !== null) {
      window.clearTimeout(noteSaveTimer);
      noteSaveTimer = null;
    }
    const pending = pendingNote;
    pendingNote = null;
    if (pending) void saveUserNote(pending.content, pending.url);
  }

  async function loadUserNote(slug: string, id: string, tabQ: string, seq: number) {
    noteLoading = true;
    noteError = "";
    noteEditing = false;
    noteSavedAt = 0;
    try {
      const res = await api<UserNotePayload>(
        `/api/boards/${encodeURIComponent(slug)}/widgets/${encodeURIComponent(id)}/note${tabQ}`
      );
      if (seq !== noteSeq) return;
      noteContent = res.content || "";
      noteSavedAt = res.updated_at ? res.updated_at * 1000 : 0;
    } catch (e) {
      if (seq !== noteSeq) return;
      noteError = e instanceof Error ? e.message : "Failed to load note";
    } finally {
      if (seq === noteSeq) noteLoading = false;
    }
  }

  async function saveUserNote(nextContent: string, url = ""): Promise<boolean> {
    if (!url && !canUseNotesApi) return false;
    if (utf8ByteLength(nextContent) > NOTE_MAX_BYTES) {
      noteError = `Note exceeds ${NOTE_MAX_BYTES} byte limit`;
      return false;
    }
    noteSaving = true;
    noteError = "";
    try {
      const res = await api<UserNotePayload>(
        url || noteUrl(),
        {
          method: "PUT",
          body: JSON.stringify({ content: nextContent }),
        }
      );
      noteSavedAt = (res.updated_at && res.updated_at * 1000) || Date.now();
      return true;
    } catch (e) {
      noteError = e instanceof Error ? e.message : "Failed to save note";
      return false;
    } finally {
      noteSaving = false;
    }
  }

  function onNoteInput(ev: Event) {
    const val = (ev.currentTarget as HTMLTextAreaElement).value;
    noteContent = val;
    if (noteSaveTimer !== null) {
      window.clearTimeout(noteSaveTimer);
      noteSaveTimer = null;
    }
    pendingNote = null;
    if (utf8ByteLength(val) > NOTE_MAX_BYTES) {
      noteError = `Note exceeds ${NOTE_MAX_BYTES} byte limit`;
      return;
    }
    noteError = "";
    pendingNote = { url: noteUrl(), content: val };
    noteSaveTimer = window.setTimeout(flushPendingNote, 600);
  }

  function toggleNoteEdit() {
    if (noteEditing) flushPendingNote();
    noteEditing = !noteEditing;
  }

  async function onToggleNoteTask(lineIdx: number) {
    if (!canUseNotesApi || noteSaving) return;
    const prev = noteContent;
    const next = toggleTaskLine(prev, lineIdx);
    if (next === prev) return;
    if (noteSaveTimer !== null) {
      window.clearTimeout(noteSaveTimer);
      noteSaveTimer = null;
    }
    pendingNote = null; // the toggled text below includes anything still waiting
    noteContent = next;
    const ok = await saveUserNote(next);
    if (!ok) {
      noteContent = prev;
    }
  }

  const isClockActive = $derived(activeChildWidget?.type === "clock");
  const clockShowSeconds = $derived(
    Boolean(activeChildWidget?.options?.show_seconds ?? effectiveData?.show_seconds ?? false)
  );
  const clockFormat = $derived(
    ((activeChildWidget?.options?.format ?? effectiveData?.format) === "12h" ? "12h" : "24h") as "12h" | "24h"
  );

  $effect(() => {
    if (!isClockActive) return;
    clockNow = new Date();
    const stepMs = clockShowSeconds ? 1_000 : 10_000;
    let id: number | null = null;

    const start = () => {
      if (id !== null || document.hidden) return;
      id = window.setInterval(() => {
        if (!document.hidden) {
          clockNow = new Date();
        }
      }, stepMs);
    };
    const stop = () => {
      if (id !== null) {
        window.clearInterval(id);
        id = null;
      }
    };
    const onVis = () => {
      if (document.hidden) {
        stop();
      } else {
        clockNow = new Date();
        start();
      }
    };

    start();
    document.addEventListener("visibilitychange", onVis);
    return () => {
      stop();
      document.removeEventListener("visibilitychange", onVis);
    };
  });

  function sparklinePoints(raw: unknown, width = 100, height = 24): string {
    if (!Array.isArray(raw) || raw.length < 2) return "";
    const vals = raw
      .map((v) => (typeof v === "number" && Number.isFinite(v) ? Math.max(0, Math.min(100, v)) : null))
      .filter((v): v is number => v !== null);
    if (vals.length < 2) return "";
    const pad = 1.5;
    const innerW = width - pad * 2;
    const innerH = height - pad * 2;
    return vals
      .map((v, i) => {
        const x = pad + (i / (vals.length - 1)) * innerW;
        const y = pad + (1 - v / 100) * innerH;
        return `${x.toFixed(1)},${y.toFixed(1)}`;
      })
      .join(" ");
  }

  function sparklineAriaLabel(label: string, raw: unknown): string {
    if (!Array.isArray(raw) || raw.length < 2) return "";
    const vals = raw.filter((v): v is number => typeof v === "number" && Number.isFinite(v));
    if (vals.length < 2) return "";
    const min = Math.round(Math.min(...vals));
    const max = Math.round(Math.max(...vals));
    const cur = Math.round(vals[vals.length - 1]);
    return `${label} trend: min ${min}%, max ${max}%, current ${cur}%`;
  }

  function formatCalendarEventWhen(start: string, allDay: boolean): string {
    const raw = (start || "").trim();
    if (!raw) return "";
    if (allDay || /^\d{4}-\d{2}-\d{2}$/.test(raw)) {
      const m = raw.match(/^(\d{4})-(\d{2})-(\d{2})/);
      if (m) {
        const localDate = new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]));
        return localDate.toLocaleDateString(undefined, { month: "short", day: "numeric" });
      }
      return raw;
    }
    const d = new Date(raw);
    if (Number.isNaN(d.getTime())) return raw;
    return d.toLocaleString(undefined, {
      month: "short",
      day: "numeric",
      hour: "2-digit",
      minute: "2-digit",
    });
  }

  function formatSpotTimeRange(startIso?: string, endIso?: string): string {
    if (!startIso || !endIso) return "";
    const s = new Date(startIso);
    const e = new Date(endIso);
    if (Number.isNaN(s.getTime()) || Number.isNaN(e.getTime())) return "";
    const fmt = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit" });
    return `${fmt.format(s)}–${fmt.format(e)}`;
  }

  function formatSpotPrice(v: unknown, unit?: string): string {
    if (typeof v !== "number" || !Number.isFinite(v)) return "-";
    const isMwh = String(unit || "").toLowerCase().includes("mwh");
    const decimals = isMwh ? 1 : Math.abs(v) < 10 ? 3 : 2;
    return v.toFixed(decimals);
  }

  function spotPriceTone(cur: unknown, minV: unknown, maxV: unknown): "low" | "mid" | "high" {
    if (typeof cur !== "number" || !Number.isFinite(cur)) return "mid";
    if (cur < 0) return "low";
    if (typeof minV !== "number" || typeof maxV !== "number" || !Number.isFinite(minV) || !Number.isFinite(maxV)) {
      return "mid";
    }
    const span = maxV - minV;
    if (span <= 0) return "mid";
    const ratio = (cur - minV) / span;
    if (ratio <= 0.33) return "low";
    if (ratio >= 0.67) return "high";
    return "mid";
  }

  interface EnergyBar {
    x: number;
    y: number;
    w: number;
    h: number;
    negative: boolean;
    title: string;
  }

  function buildEnergyBars(slotsRaw: unknown, width = 180, height = 34): { bars: EnergyBar[]; zeroY: number } {
    if (!Array.isArray(slotsRaw) || slotsRaw.length < 2) return { bars: [], zeroY: height };
    const slots = slotsRaw
      .map((s) => ({
        start: typeof s?.start === "string" ? s.start : "",
        price: typeof s?.price === "number" && Number.isFinite(s.price) ? s.price : null,
      }))
      .filter((s): s is { start: string; price: number } => s.price !== null);
    if (slots.length < 2) return { bars: [], zeroY: height };

    const minP = Math.min(0, ...slots.map((s) => s.price));
    const maxP = Math.max(0, ...slots.map((s) => s.price));
    const span = maxP - minP || 1;
    const padY = 2;
    const innerH = height - padY * 2;
    const zeroY = padY + ((maxP - 0) / span) * innerH;
    const stepW = width / slots.length;
    const barW = Math.max(1.5, stepW - 1);
    const timeFmt = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit" });

    const bars: EnergyBar[] = slots.map((s, idx) => {
      const valY = padY + ((maxP - s.price) / span) * innerH;
      const y = s.price >= 0 ? valY : zeroY;
      const h = Math.max(1.5, Math.abs(valY - zeroY));
      const dt = new Date(s.start);
      const lbl = Number.isNaN(dt.getTime()) ? "" : `${timeFmt.format(dt)}: `;
      return {
        x: idx * stepW,
        y,
        w: barW,
        h,
        negative: s.price < 0,
        title: `${lbl}${s.price.toFixed(3)}`,
      };
    });
    return { bars, zeroY };
  }
  const tileStyle = $derived.by(() => {
    const parts: string[] = [];
    if (!inEditWrapper) {
      parts.push(`--col-span:${colSpan}`, `--row-span:${autoFit && fitSpan ? fitSpan : rowSpan}`);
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



<article
  class="card tile"
  class:ha-button-tile={isButtonStyle}
  class:ha-active={isButtonStyle && isActiveState}
  class:pinned={isPinned && !inEditWrapper}
  class:hide-mobile={Boolean(item.hide_on_mobile) && !inEditWrapper}
  class:in-edit={inEditWrapper}
  style={tileStyle}
  data-tile={inEditWrapper || previewMode ? undefined : item.id}
  class:fit={Boolean(item.fit)}
  use:measureRows={autoFit ? (rows) => (fitSpan = rows) : null}
  tabindex="-1"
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
        {#if safeHref(item.href)}
          <a class="tile-name" href={safeHref(item.href)} target="_blank" rel="noopener noreferrer">{item.name}</a>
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
      {#if (activeChildWidget?.type === "home-assistant" || activeChildWidget?.type === "action") && canInvokeWidgetAction && (item.widget?.type === "home-assistant" || item.widget?.type === "tabs")}
        <button
          type="button"
          class="ha-toggle-btn"
          class:active={isActiveState}
          disabled={actionBusy || inEditWrapper}
          onclick={() => requestTriggerAction()}
          title={activeChildWidget?.type === "action" ? "Trigger active tab action" : "Trigger Home Assistant action"}
        >
          {actionBusy ? "..." : activeChildWidget?.type === "action" ? String(activeChildWidget.options?.label || "Run") : isActiveState ? "ON" : "Run"}
        </button>
      {/if}
    </div>
  </div>

  {#snippet renderMarkdownTokens(tokens: MarkdownInlineToken[])}
    {#each tokens as tok}
      {#if tok.type === "bold"}
        <strong>{tok.text}</strong>
      {:else if tok.type === "italic"}
        <em>{tok.text}</em>
      {:else if tok.type === "code"}
        <code class="md-code mono">{tok.text}</code>
      {:else if tok.type === "link"}
        {@const href = safeMarkdownHref(tok.href)}
        {#if href}
          <a class="md-link" {href} target="_blank" rel="noopener noreferrer">{tok.text}</a>
        {:else}
          {tok.text}
        {/if}
      {:else}
        {tok.text}
      {/if}
    {/each}
  {/snippet}

  {#snippet widgetBody(wType: string, wData: Record<string, any>, activeWidget?: WidgetConfig)}
    {#if wType === "server-stats"}
      {@const showSet = resolveShowSet(activeWidget, "server-stats")}
      <div class="metrics-row">
        {#if isShowOptionEnabled("server-stats", "cpu", showSet)}
          <div><span class="m-lbl">CPU</span><span class="m-val mono">{wData.cpu_percent}%</span></div>
        {/if}
        {#if isShowOptionEnabled("server-stats", "ram", showSet)}
          <div><span class="m-lbl">RAM</span><span class="m-val mono">{wData.ram_percent}%</span></div>
        {/if}
        {#if isShowOptionEnabled("server-stats", "disk", showSet)}
          <div><span class="m-lbl">Disk</span><span class="m-val mono">{wData.disk_percent}%</span></div>
        {/if}
      </div>
    {:else if wType === "moorage" && wData.summary}
      {@const sum = wData.summary as Record<string, number>}
      {@const hosts = Array.isArray(wData.hosts) ? (wData.hosts as Array<Record<string, any>>) : []}
      {@const stacks = Array.isArray(wData.stacks) ? (wData.stacks as Array<Record<string, any>>) : []}
      {@const downChecks = failingChecks(wData.checks)}
      {@const showSet = resolveShowSet(activeWidget, "moorage")}
      {@const stackLimit = resolveMaxItems(activeWidget, 3)}
      {@const hostsLimit = resolveMaxItems(activeWidget, 6)}
      {@const distinctStackHosts = new Set(stacks.map((s) => String(s?.hostName || "").trim()).filter(Boolean))}
      {@const multiHost = hosts.length > 1 || distinctStackHosts.size > 1}
      {@const problemStacks = stacks
        .filter((st) => ["partial", "degraded", "error"].includes(String(st?.state || "").trim().toLowerCase()))
        .map((st) => {
          const sn = String(st?.name || "stack").trim() || "stack";
          const hn = String(st?.hostName || "").trim();
          return multiHost && hn ? `${hn}/${sn}` : sn;
        })}
      {@const updateStacks = stacks
        .filter((st) => Boolean(st?.updateAvailable))
        .map((st) => {
          const sn = String(st?.name || "stack").trim() || "stack";
          const hn = String(st?.hostName || "").trim();
          return multiHost && hn ? `${hn}/${sn}` : sn;
        })}
      {#if isShowOptionEnabled("moorage", "summary", showSet)}
        <div class="metrics-row">
          <div><span class="m-lbl">Hosts</span><span class="m-val mono">{sum.hostsOnline}/{sum.hostsTotal}</span></div>
          <div>
            <span class="m-lbl">Stacks</span>
            <span class="m-val mono">
              {sum.stacksRunning}/{sum.stacksTotal}
              {#if (sum.stacksPartial ?? 0) > 0}
                <span class="pill-mini" style="margin-left:4px;color:var(--signal);" title="Partially running stacks">+{sum.stacksPartial} partial</span>
              {/if}
            </span>
          </div>
          <div><span class="m-lbl">Updates</span><span class="m-val mono" class:accent={sum.updatesAvailable > 0}>{sum.updatesAvailable}</span></div>
          {#if (sum.checksTotal ?? 0) > 0 || (sum.checksDown ?? 0) > 0}
            <div>
              <span class="m-lbl">Checks</span>
              <span class="m-val mono" style={downChecks.length > 0 ? "color:var(--adrift-text);" : ""}>
                {downChecks.length > 0 ? `${downChecks.length} down` : `${sum.checksUp ?? 0}/${sum.checksTotal ?? 0} up`}
              </span>
            </div>
          {/if}
        </div>
      {/if}
      {#if downChecks.length > 0 && stackLimit > 0}
        <div class="list-compact" style="margin-top:6px;">
          <div class="list-row">
            <span class="m-lbl" style="color:var(--adrift-text);">Failing checks</span>
            <span class="mono m-lbl stack-inline" style="color:var(--adrift-text);" title={downChecks.map((c) => String(c.name || "check")).join(", ")}>
              {downChecks.slice(0, stackLimit).map((c) => String(c.name || "check")).join(", ")}{downChecks.length > stackLimit ? ` +${downChecks.length - stackLimit}` : ""}
            </span>
          </div>
        </div>
      {/if}
      {#if stackLimit > 0 && ((isShowOptionEnabled("moorage", "problems", showSet) && problemStacks.length > 0) || (isShowOptionEnabled("moorage", "updates", showSet) && updateStacks.length > 0))}
        <div class="list-compact" style="margin-top:6px;">
          {#if isShowOptionEnabled("moorage", "problems", showSet) && problemStacks.length > 0}
            <div class="list-row">
              <span class="m-lbl" style="color:var(--adrift-text);">Problem stacks</span>
              <span class="mono m-lbl stack-inline" style="color:var(--adrift-text);" title={problemStacks.join(", ")}>
                {problemStacks.slice(0, stackLimit).join(", ")}{problemStacks.length > stackLimit ? ` +${problemStacks.length - stackLimit}` : ""}
              </span>
            </div>
          {/if}
          {#if isShowOptionEnabled("moorage", "updates", showSet) && updateStacks.length > 0}
            <div class="list-row">
              <span class="m-lbl" style="color:var(--compass-text);">Updates available</span>
              <span class="mono m-lbl stack-inline" style="color:var(--compass-text);" title={updateStacks.join(", ")}>
                {updateStacks.slice(0, stackLimit).join(", ")}{updateStacks.length > stackLimit ? ` +${updateStacks.length - stackLimit}` : ""}
              </span>
            </div>
          {/if}
        </div>
      {/if}
      {#if hostsLimit > 0 && isShowOptionEnabled("moorage", "hosts", showSet) && hosts.length > 0}
        <div class="list-compact" style="margin-top:6px;">
          {#each hosts.slice(0, hostsLimit) as h}
            {@const hostStats = [
              isShowOptionEnabled("moorage", "cpu", showSet) ? `CPU ${Math.round(Number(h.cpuPercent ?? 0))}%` : "",
              isShowOptionEnabled("moorage", "ram", showSet) ? `RAM ${Math.round(Number(h.ramPercent ?? 0))}%` : "",
              isShowOptionEnabled("moorage", "disk", showSet) ? `Disk ${Math.round(Number(h.diskPercent ?? 0))}%` : "",
            ].filter(Boolean)}
            <div class="list-row">
              <span class="row-host">
                <span class="status-dot" class:up={Boolean(h.online)} class:down={!h.online}></span>
                <span>{String(h.name || h.id || "host")}</span>
              </span>
              {#if h.online}
                {#if hostStats.length > 0}
                  <span class="mono m-lbl">{hostStats.join(" · ")}</span>
                {/if}
              {:else}
                <span class="mono m-lbl" style="color:var(--adrift-text);">offline</span>
              {/if}
            </div>
          {/each}
          {#if hosts.length > hostsLimit}
            <div class="m-lbl more-hint">+{hosts.length - hostsLimit} more</div>
          {/if}
        </div>
      {/if}
    {:else if wType === "beszel" && wData.mode === "overview" && Array.isArray(wData.systems)}
      {@const systems = wData.systems as Array<{ name: string; status: string; cpu: string; mem: string; disk: string; cpu_history?: number[]; ram_history?: number[] }>}
      {@const limit = resolveMaxItems(activeWidget, 5)}
      {@const showSet = resolveShowSet(activeWidget, "beszel")}
      <div class="list-compact">
        <div class="list-row">
          <span class="m-lbl">Systems</span>
          <span class="pill-mini" class:up={Number(wData.online) === Number(wData.total)}>{wData.online}/{wData.total} up</span>
        </div>
        {#if limit > 0}
          {#each systems.slice(0, limit) as sys}
            {@const cpuPts = colSpan > 2 ? sparklinePoints(sys.cpu_history, 44, 14) : ""}
            {@const ramPts = colSpan > 2 ? sparklinePoints(sys.ram_history, 44, 14) : ""}
            {@const statParts = [
              isShowOptionEnabled("beszel", "cpu", showSet) ? `CPU ${sys.cpu}%` : "",
              isShowOptionEnabled("beszel", "ram", showSet) ? `RAM ${sys.mem}%` : "",
              isShowOptionEnabled("beszel", "disk", showSet) && sys.disk && sys.disk !== "-" ? `Disk ${sys.disk}%` : "",
            ].filter(Boolean)}
            <div class="list-row">
              <span class="row-host">
                <span class="status-dot" class:up={sys.status === "up"} class:down={sys.status !== "up"}></span>
                <span class="row-trunc">{sys.name}</span>
              </span>
              <span class="row-right">
                {#if sys.status === "up" && (cpuPts || ramPts)}
                  <svg class="mini-spark" viewBox="0 0 44 14" role="img" aria-label={sparklineAriaLabel(`${sys.name} CPU`, sys.cpu_history) || sparklineAriaLabel(`${sys.name} RAM`, sys.ram_history)}>
                    {#if cpuPts}
                      <polyline fill="none" stroke="var(--compass)" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" points={cpuPts} />
                    {/if}
                    {#if ramPts}
                      <polyline fill="none" stroke="var(--info)" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" points={ramPts} />
                    {/if}
                  </svg>
                {/if}
                {#if sys.status === "up"}
                  <span class="mono m-lbl">{statParts.join(" · ")}</span>
                {:else}
                  <span class="mono m-lbl" style="color:var(--adrift-text);">{sys.status || "down"}</span>
                {/if}
              </span>
            </div>
          {/each}
          {#if systems.length > limit}
            <div class="m-lbl more-hint">+{systems.length - limit} more</div>
          {/if}
        {/if}
      </div>
    {:else if wType === "beszel"}
      {@const showSet = resolveShowSet(activeWidget, "beszel")}
      {@const metricsList = Array.isArray(wData.metrics)
        ? (wData.metrics as Array<{ label: string; value: string; unit?: string }>).filter((m) => metricMatchesShow(m.label, showSet))
        : []}
      {@const cpuHist = Array.isArray(wData.cpu_history) ? wData.cpu_history : Array.isArray(wData.sparklines?.cpu) ? wData.sparklines.cpu : []}
      {@const ramHist = Array.isArray(wData.ram_history) ? wData.ram_history : Array.isArray(wData.sparklines?.ram) ? wData.sparklines.ram : []}
      {@const cpuPts = sparklinePoints(cpuHist, 100, 24)}
      {@const ramPts = sparklinePoints(ramHist, 100, 24)}
      {#if metricsList.length > 0}
        <div class="metrics-row">
          {#each metricsList as m}
            <div>
              <span class="m-lbl">{m.label}</span>
              <span class="m-val mono">{m.value}{m.unit || ""}</span>
            </div>
          {/each}
        </div>
      {/if}
      {#if colSpan > 2 && ((cpuPts && isShowOptionEnabled("beszel", "cpu", showSet)) || (ramPts && isShowOptionEnabled("beszel", "ram", showSet)))}
        <div class="sparkline-pair">
          {#if cpuPts && isShowOptionEnabled("beszel", "cpu", showSet)}
            <div class="spark-item">
              <span class="m-lbl">CPU</span>
              <svg class="spark-svg" viewBox="0 0 100 24" preserveAspectRatio="none" role="img" aria-label={sparklineAriaLabel("CPU", cpuHist)}>
                <polyline fill="none" stroke="var(--compass)" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" points={cpuPts} />
              </svg>
            </div>
          {/if}
          {#if ramPts && isShowOptionEnabled("beszel", "ram", showSet)}
            <div class="spark-item">
              <span class="m-lbl">RAM</span>
              <svg class="spark-svg" viewBox="0 0 100 24" preserveAspectRatio="none" role="img" aria-label={sparklineAriaLabel("RAM", ramHist)}>
                <polyline fill="none" stroke="var(--info)" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" points={ramPts} />
              </svg>
            </div>
          {/if}
        </div>
      {/if}
    {:else if wType === "tailscale" && Array.isArray(wData.devices)}
      {@const devices = wData.devices as Array<{ name: string; ip: string; online: boolean }>}
      {@const limit = resolveMaxItems(activeWidget, 5)}
      <div class="list-compact">
        <div class="list-row">
          <span class="m-lbl">Tailnet</span>
          <span class="pill-mini" class:up={Number(wData.online) === Number(wData.total)}>{wData.online}/{wData.total} online</span>
        </div>
        {#if limit > 0}
          {#each devices.slice(0, limit) as dev}
            <div class="list-row">
              <span class="row-host">
                <span class="status-dot" class:up={dev.online} class:down={!dev.online}></span>
                <span class="row-trunc">{dev.name}</span>
              </span>
              <span class="mono m-lbl">{dev.ip}</span>
            </div>
          {/each}
          {#if devices.length > limit}
            <div class="m-lbl more-hint">+{devices.length - limit} more</div>
          {/if}
        {/if}
      </div>
    {:else if wType === "docker-containers" && (Array.isArray(wData) || Array.isArray(wData.items))}
      {@const cList = Array.isArray(wData) ? wData : (wData.items as Array<{ name: string; state: string }>)}
      {@const limit = resolveMaxItems(activeWidget, 5)}
      <div class="list-compact">
        {#if limit === 0}
          <div class="list-row">
            <span class="m-lbl">Containers</span>
            <span class="mono m-lbl">{cList.filter((c) => c.state === "running").length}/{cList.length} running</span>
          </div>
        {:else}
          {#each cList.slice(0, limit) as c}
            <div class="list-row">
              <span class="row-trunc">{c.name}</span>
              <span class="pill-mini" class:up={c.state === "running"}>{c.state}</span>
            </div>
          {/each}
          {#if cList.length > limit}
            <div class="m-lbl more-hint">+{cList.length - limit} more</div>
          {/if}
        {/if}
      </div>
    {:else if wType === "certificate-expiry"}
      {@const targets = Array.isArray(wData.targets) ? (wData.targets as Array<Record<string, any>>) : []}
      {@const limit = resolveMaxItems(activeWidget, 6)}
      {@const warnDays = Number(wData.warn_days ?? activeWidget?.options?.warn_days ?? 30)}
      {@const critDays = Number(wData.crit_days ?? activeWidget?.options?.crit_days ?? 7)}
      <div class="list-compact">
        <div class="list-row">
          <span class="m-lbl">Certificates</span>
          <span class="pill-mini" class:up={Number(wData.ok_count ?? 0) === Number(wData.total ?? targets.length)}>
            {wData.ok_count ?? 0}/{wData.total ?? targets.length} valid
          </span>
        </div>
        {#if limit > 0}
          {#each targets.slice(0, limit) as t}
            {@const days = Number(t.days_left ?? 0)}
            {@const isBad = !t.ok || days <= critDays}
            {@const isWarn = t.ok && days > critDays && days <= warnDays}
            <div class="list-row">
              <span class="row-host">
                <span class="status-dot" class:up={!isBad && !isWarn} class:warn={isWarn} class:down={isBad}></span>
                <span class="row-trunc" title={String(t.host || t.label || "")}>{String(t.label || t.host || "target")}</span>
                {#if t.unverified || wData.insecure_tls}
                  <span class="badge-unverified" title="TLS verification skipped (insecure_tls)">unverified</span>
                {/if}
              </span>
              {#if t.error}
                <span class="mono m-lbl row-trunc" style="color:var(--adrift-text);max-width:50%;" title={String(t.error)}>{String(t.error)}</span>
              {:else if !t.ok || days <= 0}
                <span class="mono m-lbl" style="color:var(--adrift-text);">{days < 0 ? `${days}d` : "Expired"}</span>
              {:else}
                <span class="mono m-lbl" style={`color:${isBad ? "var(--adrift-text)" : isWarn ? "var(--signal)" : "var(--afloat)"};`}>
                  {days}d
                </span>
              {/if}
            </div>
          {/each}
          {#if targets.length > limit}
            <div class="m-lbl more-hint">+{targets.length - limit} more</div>
          {/if}
        {/if}
      </div>
    {:else if wType === "status-matrix"}
      {@const targets = Array.isArray(wData.targets) ? (wData.targets as Array<Record<string, any>>) : []}
      {@const limit = resolveMaxItems(activeWidget, 12)}
      <div class="list-compact">
        <div class="list-row">
          <span class="m-lbl">Status</span>
          <span class="pill-mini" class:up={Number(wData.up_count ?? 0) === Number(wData.total ?? targets.length)}>
            {wData.up_count ?? 0}/{wData.total ?? targets.length} up
          </span>
        </div>
        {#if limit > 0}
          <div class="status-matrix-grid" class:single-col={colSpan <= 2}>
            {#each targets.slice(0, limit) as t}
              <div class="matrix-cell" title={t.error ? `${t.name}: ${t.error}` : String(t.url || t.name || "")}>
                <span class="row-host">
                  <span class="status-dot" class:up={Boolean(t.up)} class:down={!t.up}></span>
                  <span class="row-trunc">{String(t.name || t.url || "target")}</span>
                </span>
                <span class="mono m-lbl" style={!t.up ? "color:var(--adrift-text);" : ""}>
                  {t.up ? `${Number(t.latency_ms ?? 0)}ms` : "down"}
                </span>
              </div>
            {/each}
          </div>
          {#if targets.length > limit}
            <div class="m-lbl more-hint">+{targets.length - limit} more</div>
          {/if}
        {/if}
      </div>
    {:else if wType === "ups-nut"}
      {@const flags = new Set(String(wData.status || "").trim().toUpperCase().split(/\s+/).filter(Boolean))}
      {@const upsTone = flags.has("FSD") || flags.has("LB") || flags.has("RB") ? "bad" : flags.has("OB") ? "warn" : "ok"}
      {@const showSet = resolveShowSet(activeWidget, "ups-nut")}
      {@const upsMetrics = Array.isArray(wData.metrics)
        ? (wData.metrics as Array<{ label: string; value: string; unit?: string }>).filter(
            (m) => m.label.toLowerCase() !== "status" && metricMatchesShow(m.label, showSet)
          )
        : []}
      <div class="ups-head">
        <span class={`status-pill ${upsTone}`}>
          <span class="mono">{String(wData.status || "OL")}</span>
          <span>{String(wData.status_label || "Online")}</span>
        </span>
        {#if wData.ups}
          <span class="m-lbl mono">{String(wData.ups)}</span>
        {/if}
      </div>
      {#if upsMetrics.length > 0}
        <div class="metrics-row">
          {#each upsMetrics as m}
            <div>
              <span class="m-lbl">{m.label}</span>
              <span class="m-val mono">{m.value}{m.unit || ""}</span>
            </div>
          {/each}
        </div>
      {/if}
    {:else if wType === "truenas"}
      {@const pools = Array.isArray(wData.pools) ? (wData.pools as Array<Record<string, any>>) : []}
      {@const alerts = Array.isArray(wData.alerts) ? (wData.alerts as Array<Record<string, any>>) : []}
      {@const limit = resolveMaxItems(activeWidget, 5)}
      <div class="metrics-row">
        <div><span class="m-lbl">Pools</span><span class="m-val mono">{wData.pools_healthy ?? 0}/{wData.pools_total ?? pools.length}</span></div>
        <div>
          <span class="m-lbl">Alerts</span>
          <span class="m-val mono" style={Number(wData.active_alerts ?? alerts.length) > 0 ? "color:var(--signal);" : ""}>
            {wData.active_alerts ?? alerts.length}
          </span>
        </div>
      </div>
      {#if limit > 0}
        <div class="list-compact">
          {#each pools.slice(0, limit) as pool}
            {@const pct = Math.max(0, Math.min(100, Number(pool.usage_pct ?? 0)))}
            {@const healthy = pool.healthy !== false && String(pool.status || "").toUpperCase() === "ONLINE"}
            <div class="pool-row">
              <div class="list-row">
                <span class="row-host">
                  <span class="status-dot" class:up={healthy} class:down={!healthy}></span>
                  <span class="row-trunc">{String(pool.name || "pool")}</span>
                  <span class="pill-mini" style={!healthy ? "color:var(--adrift-text);" : ""}>{String(pool.status || "ONLINE")}</span>
                </span>
                <span class="mono m-lbl">{pool.used}/{pool.total} ({pct}%)</span>
              </div>
              <div class="usage-bar">
                <div class="usage-fill" class:warn={pct >= 85 && pct < 95} class:bad={pct >= 95 || !healthy} style={`width:${pct}%`}></div>
              </div>
            </div>
          {:else}
            <div class="m-lbl">No pools configured</div>
          {/each}
          {#each alerts.slice(0, limit) as al}
            {@const lvl = String(al.level || "INFO").toUpperCase()}
            {@const isCrit = lvl === "CRITICAL" || lvl === "ALERT" || lvl === "EMERGENCY" || lvl === "ERROR"}
            <div class="list-row">
              <span class="row-trunc" style={`color:${isCrit ? "var(--adrift-text)" : "var(--signal)"};`} title={String(al.message || "")}>
                [{lvl}] {String(al.message || "")}
              </span>
            </div>
          {/each}
          {#if pools.length > limit}
            <div class="m-lbl more-hint">+{pools.length - limit} more pools</div>
          {/if}
        </div>
      {/if}
    {:else if wType === "proxmox-backup-server" || wType === "pbs"}
      {@const stores = Array.isArray(wData.datastores) ? (wData.datastores as Array<Record<string, any>>) : []}
      {@const failedTasks = Array.isArray(wData.failed_tasks) ? (wData.failed_tasks as Array<Record<string, any>>) : []}
      {@const limit = resolveMaxItems(activeWidget, 4)}
      <div class="metrics-row">
        <div><span class="m-lbl">Datastores</span><span class="m-val mono">{wData.datastores_total ?? stores.length}</span></div>
        <div><span class="m-lbl">Used</span><span class="m-val mono">{wData.used_pct ?? 0}%</span></div>
        {#if wData.dedup_ratio !== undefined}
          <div><span class="m-lbl">Dedup</span><span class="m-val mono">{wData.dedup_ratio}x</span></div>
        {/if}
        {#if !wData.tasks_restricted && wData.failed_tasks_24h !== undefined}
          <div>
            <span class="m-lbl">Failed 24h</span>
            <span class="m-val mono" style={Number(wData.failed_tasks_24h) > 0 ? "color:var(--adrift-text);" : ""}>
              {wData.failed_tasks_24h}
            </span>
          </div>
        {/if}
      </div>
      {#if limit > 0}
        <div class="list-compact">
          {#each stores.slice(0, limit) as ds}
            {@const pct = Math.max(0, Math.min(100, Number(ds.usage_pct ?? 0)))}
            <div class="pool-row">
              <div class="list-row">
                <span class="row-trunc">{String(ds.name || "datastore")}</span>
                <span class="mono m-lbl">
                  {ds.used}/{ds.total} ({pct}%){ds.dedup_ratio ? ` · ${ds.dedup_ratio}x` : ""}
                </span>
              </div>
              <div class="usage-bar">
                <div class="usage-fill" class:warn={pct >= 85 && pct < 95} class:bad={pct >= 95} style={`width:${pct}%`}></div>
              </div>
            </div>
          {/each}
          {#if !wData.tasks_restricted && failedTasks.length > 0}
            {#each failedTasks.slice(0, limit) as tk}
              <div class="list-row">
                <span class="row-trunc" style="color:var(--adrift-text);">{String(tk.type || "task")} {String(tk.id || "")}</span>
                <span class="mono m-lbl row-trunc" style="color:var(--adrift-text);max-width:50%;" title={String(tk.status || "")}>{String(tk.status || "failed")}</span>
              </div>
            {/each}
          {/if}
          {#if stores.length > limit}
            <div class="m-lbl more-hint">+{stores.length - limit} more</div>
          {/if}
        </div>
      {/if}
    {:else if wType === "syncthing"}
      {@const folders = Array.isArray(wData.folders) ? (wData.folders as Array<Record<string, any>>) : []}
      {@const limit = resolveMaxItems(activeWidget, 5)}
      <div class="metrics-row">
        <div><span class="m-lbl">Devices</span><span class="m-val mono">{wData.devices_connected ?? 0}/{wData.devices_total ?? 0}</span></div>
        <div><span class="m-lbl">Folders</span><span class="m-val mono">{wData.folders_synced ?? 0}/{wData.folders_total ?? folders.length}</span></div>
        <div><span class="m-lbl">Need</span><span class="m-val mono">{wData.need_items ?? 0}</span></div>
      </div>
      {#if limit > 0}
        <div class="list-compact">
          {#each folders.slice(0, limit) as f}
            {@const st = String(f.state || "up-to-date").toLowerCase()}
            <div class="list-row">
              <span class="row-host">
                <span
                  class="status-dot"
                  class:up={st === "up-to-date"}
                  class:warn={st === "out-of-sync"}
                  class:info={st === "syncing"}
                  class:down={st === "error"}
                ></span>
                <span class="row-trunc">{String(f.label || f.id || "folder")}</span>
              </span>
              <span
                class="mono m-lbl"
                style={`color:${st === "error" ? "var(--adrift-text)" : st === "out-of-sync" ? "var(--signal)" : st === "syncing" ? "var(--info-text)" : "var(--afloat)"};`}
                title={String(f.error || "")}
              >
                {st}{Number(f.need_total_items ?? 0) > 0 ? ` (${f.need_total_items})` : ""}
              </span>
            </div>
          {:else}
            <div class="m-lbl">No folders configured</div>
          {/each}
          {#if folders.length > limit}
            <div class="m-lbl more-hint">+{folders.length - limit} more</div>
          {/if}
        </div>
      {/if}
    {:else if wType === "crowdsec"}
      {@const items = Array.isArray(wData.items) ? (wData.items as Array<Record<string, any>>) : []}
      {@const limit = resolveMaxItems(activeWidget, 4)}
      <div class="metrics-row">
        <div><span class="m-lbl">Active bans</span><span class="m-val mono">{wData.active_bans ?? 0}</span></div>
        {#if !wData.alerts_restricted && wData.alerts_24h !== undefined}
          <div><span class="m-lbl">Alerts 24h</span><span class="m-val mono">{wData.alerts_24h}</span></div>
        {/if}
        {#if wData.top_scenario}
          <div style="min-width:0;flex:1;">
            <span class="m-lbl">Top scenario</span>
            <span class="m-val mono row-trunc" style="font-size:13px;" title={String(wData.top_scenario)}>{String(wData.top_scenario)}</span>
          </div>
        {/if}
      </div>
      {#if limit > 0}
        <div class="list-compact">
          {#each items.slice(0, limit) as it}
            <div class="list-row">
              <span class="row-trunc" title={String(it.scenario || "")}>{String(it.scenario || "alert")}</span>
              <span class="mono m-lbl" style="flex-shrink:0;">
                {String(it.source || "-")}{it.country ? ` (${it.country})` : ""}
              </span>
            </div>
          {:else}
            {#if Number(wData.active_bans ?? 0) === 0}
              <div class="m-lbl">No active bans</div>
            {/if}
          {/each}
          {#if items.length > limit}
            <div class="m-lbl more-hint">+{items.length - limit} more</div>
          {/if}
        </div>
      {/if}
    {:else if wType === "authentik"}
      {@const outposts = Array.isArray(wData.outposts) ? (wData.outposts as Array<{ name: string; healthy: boolean }>) : []}
      {@const limit = resolveMaxItems(activeWidget, 6)}
      <div class="metrics-row">
        {#if wData.active_users !== undefined}
          <div><span class="m-lbl">Active users</span><span class="m-val mono">{wData.active_users}</span></div>
        {/if}
        {#if wData.failed_logins_24h !== undefined}
          <div>
            <span class="m-lbl">Failed logins 24h</span>
            <span class="m-val mono" style={Number(wData.warn_failed_logins ?? 0) > 0 && Number(wData.failed_logins_24h) > Number(wData.warn_failed_logins) ? "color:var(--signal);" : ""}>
              {wData.failed_logins_24h}
            </span>
          </div>
        {/if}
        {#if wData.outposts_total !== undefined}
          <div><span class="m-lbl">Outposts</span><span class="m-val mono">{wData.outposts_healthy ?? 0}/{wData.outposts_total}</span></div>
        {/if}
      </div>
      {#if limit > 0 && outposts.length > 0}
        <div class="outpost-pills">
          {#each outposts.slice(0, limit) as op}
            <span class="outpost-pill" class:unhealthy={!op.healthy}>
              <span class="status-dot" class:up={op.healthy} class:down={!op.healthy}></span>
              <span>{op.name}</span>
            </span>
          {/each}
        </div>
      {/if}
    {:else if wType === "ha-room"}
      {@const entities = Array.isArray(wData.entities) ? (wData.entities as Array<Record<string, any>>) : []}
      {@const sensors = entities.filter((e) => e.kind !== "toggle")}
      {@const toggles = entities.filter((e) => e.kind === "toggle")}
      {#if sensors.length > 0}
        <div class="ha-sensor-strip">
          {#each sensors as s}
            <div class="ha-sensor-pill" title={s.error ? `${s.entity_id}: ${s.error}` : String(s.entity_id || "")}>
              <span class="m-lbl">{String(s.label || s.entity_id)}</span>
              <span class="mono ha-sensor-val" class:unavailable={!s.available}>
                {s.available ? `${String(s.state ?? "-")}${s.unit ? ` ${String(s.unit)}` : ""}` : String(s.state || "unavailable")}
              </span>
            </div>
          {/each}
        </div>
      {/if}
      {#if toggles.length > 0}
        <div class="ha-toggle-strip">
          {#each toggles as t}
            <button
              type="button"
              class="ha-room-toggle"
              class:active={Boolean(t.active)}
              class:unavailable={!t.available}
              aria-pressed={Boolean(t.active)}
              disabled={actionBusy || !canInvokeWidgetAction || !t.available}
              onclick={() => requestTriggerAction(String(t.entity_id || ""))}
              title={t.error ? `${t.entity_id}: ${t.error}` : String(t.entity_id || "")}
            >
              <span class="ha-room-dot" class:on={Boolean(t.active)}></span>
              <span class="row-trunc">{String(t.label || t.entity_id)}</span>
              <span class="mono ha-room-state">{t.available ? String(t.state || "") : "unavailable"}</span>
            </button>
          {/each}
        </div>
      {/if}
    {:else if wType === "notes"}
      {#if previewMode}
        {@const previewSrc = String(wData.preview_content || "# Homelab Tasks\n- [x] Verify backups\n- [ ] Rotate API tokens")}
        <div class="notes-view">
          {#each parseMarkdownBlocks(previewSrc) as block}
            {#if block.type === "heading"}
              <div class={`md-h md-h${Math.min(block.level, 3)}`}>{@render renderMarkdownTokens(block.tokens)}</div>
            {:else if block.type === "task"}
              <label class="md-task">
                <input type="checkbox" checked={block.checked} disabled />
                <span class:checked={block.checked}>{@render renderMarkdownTokens(block.tokens)}</span>
              </label>
            {:else if block.type === "bullet"}
              <div class="md-bullet">• {@render renderMarkdownTokens(block.tokens)}</div>
            {:else}
              <p class="md-p">{@render renderMarkdownTokens(block.tokens)}</p>
            {/if}
          {/each}
        </div>
      {:else if inEditWrapper || kiosk || !authenticated}
        <div class="notes-signin">
          <p class="notes-signin-msg">Sign in to keep personal notes here</p>
          {#if authMode === "none" && !kiosk && !inEditWrapper}
            <span class="m-lbl">Enable authentication to store per-user notes.</span>
          {/if}
        </div>
      {:else}
        <div class="notes-bar">
          <button type="button" class="btn btn-ghost notes-mode-btn" onclick={toggleNoteEdit}>
            {noteEditing ? "Done" : "Edit"}
          </button>
          <span class="notes-status m-lbl">
            {#if noteError}
              <span style="color:var(--adrift-text);">{noteError}</span>
            {:else if noteSaving}
              Saving...
            {:else if noteSavedAt > 0}
              Saved
            {/if}
          </span>
          <span class="mono m-lbl" style={utf8ByteLength(noteContent) > NOTE_MAX_BYTES ? "color:var(--adrift-text);" : ""}>
            {utf8ByteLength(noteContent)}/{NOTE_MAX_BYTES} B
          </span>
        </div>
        {#if noteLoading}
          <div class="skeleton-row">
            <div class="skeleton" style="height:14px;width:65%"></div>
            <div class="skeleton" style="height:14px;width:45%"></div>
          </div>
        {:else if noteEditing}
          <textarea
            class="input notes-editor"
            value={noteContent}
            oninput={onNoteInput}
            rows={5}
            placeholder="Write markdown notes or - [ ] checklist..."
            aria-label="Personal notes markdown editor"
          ></textarea>
        {:else if !noteContent.trim()}
          <button type="button" class="notes-empty" onclick={() => (noteEditing = true)}>
            Click Edit to write a note or <code>- [ ]</code> checklist...
          </button>
        {:else}
          <div class="notes-view">
            {#each parseMarkdownBlocks(noteContent) as block}
              {#if block.type === "heading"}
                <div class={`md-h md-h${Math.min(block.level, 3)}`}>{@render renderMarkdownTokens(block.tokens)}</div>
              {:else if block.type === "task"}
                <label class="md-task">
                  <input
                    type="checkbox"
                    checked={block.checked}
                    disabled={noteSaving}
                    onchange={() => onToggleNoteTask(block.line)}
                  />
                  <span class:checked={block.checked}>{@render renderMarkdownTokens(block.tokens)}</span>
                </label>
              {:else if block.type === "bullet"}
                <div class="md-bullet">• {@render renderMarkdownTokens(block.tokens)}</div>
              {:else}
                <p class="md-p">{@render renderMarkdownTokens(block.tokens)}</p>
              {/if}
            {/each}
          </div>
        {/if}
      {/if}
    {:else if wType === "clock"}
      {@const rawZones = Array.isArray(activeWidget?.options?.zones)
        ? activeWidget.options.zones
        : Array.isArray(wData.zones)
          ? wData.zones
          : []}
      {@const zones = (rawZones as Array<{ label?: string; tz?: string }>).slice(0, 6)}
      {@const countdownCfg = (activeWidget?.options?.countdown ?? wData.countdown) as { label?: string; target?: string } | undefined}
      {#if zones.length > 0}
        <div class="clock-grid">
          {#each zones as z}
            {@const fmt = formatClockZone(clockNow, z?.tz, clockFormat, clockShowSeconds)}
            <div class="clock-zone">
              <span class="m-lbl row-trunc">{String(z?.label || z?.tz || "Local")}</span>
              <span class="clock-time mono" class:invalid={fmt.invalid}>{fmt.time}</span>
              <span class="m-lbl" class:invalid={fmt.invalid}>{fmt.date}</span>
            </div>
          {/each}
        </div>
      {:else}
        {@const localFmt = formatClockZone(clockNow, undefined, clockFormat, clockShowSeconds)}
        <div class="clock-local">
          <span class="clock-time-lg mono">{localFmt.time}</span>
          <span class="m-lbl">{localFmt.date}</span>
        </div>
      {/if}
      {#if countdownCfg?.target}
        {@const cd = formatCountdown(clockNow, String(countdownCfg.target))}
        <div class="list-row clock-countdown">
          <span class="m-lbl row-trunc">{String(countdownCfg.label || "Countdown")}</span>
          <span
            class="mono m-lbl"
            style={`font-weight:600;color:${cd.invalid ? "var(--adrift-text)" : cd.past ? "var(--haze)" : "var(--compass-text)"};`}
          >
            {cd.text}
          </span>
        </div>
      {/if}
    {:else if wType === "energy-spot"}
      {@const unit = String(wData.unit || "")}
      {@const tone = spotPriceTone(wData.current_price, wData.today_min, wData.today_max)}
      {@const chart = buildEnergyBars(wData.slots, 180, 34)}
      {@const windowRange = formatSpotTimeRange(wData.cheapest_window?.start, wData.cheapest_window?.end)}
      <div class="metrics-row">
        <div>
          <span class="m-lbl">{String(wData.friendly_name || wData.zone || "Spot price")}</span>
          <span
            class="m-val mono"
            style={`color:${tone === "low" ? "var(--afloat)" : tone === "high" ? "var(--adrift-text)" : "var(--foam)"};`}
          >
            {formatSpotPrice(wData.current_price, unit)}{unit ? ` ${unit}` : ""}
          </span>
        </div>
        {#if wData.today_min !== undefined && wData.today_max !== undefined}
          <div>
            <span class="m-lbl">Min / Max</span>
            <span class="m-val mono" style="font-size:13px;">
              {formatSpotPrice(wData.today_min, unit)} / {formatSpotPrice(wData.today_max, unit)}
            </span>
          </div>
        {/if}
      </div>
      {#if windowRange}
        <div class="list-row">
          <span class="m-lbl" style="color:var(--afloat);">Cheapest {wData.window_hours || 2}h</span>
          <span class="mono m-lbl" style="color:var(--afloat);">
            {windowRange} ({formatSpotPrice(wData.cheapest_window?.avg_price, unit)})
          </span>
        </div>
      {/if}
      {#if chart.bars.length >= 2}
        <svg class="energy-svg" viewBox="0 0 180 34" preserveAspectRatio="none" role="img" aria-label="Today's hourly electricity spot prices">
          {#if chart.zeroY < 32}
            <line x1="0" y1={chart.zeroY} x2="180" y2={chart.zeroY} stroke="var(--rope-strong)" stroke-width="0.8" />
          {/if}
          {#each chart.bars as b}
            <rect
              x={b.x}
              y={b.y}
              width={b.w}
              height={b.h}
              rx="1"
              fill={b.negative ? "var(--afloat)" : "var(--compass)"}
              opacity={b.negative ? "0.95" : "0.75"}
            >
              <title>{b.title}</title>
            </rect>
          {/each}
        </svg>
      {/if}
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
          disabled={actionBusy || kiosk || inEditWrapper || (!canEdit && !activeWidget?.allow_viewers)}
          onclick={() => requestTriggerAction()}
        >
          {actionBusy ? "Running..." : String(wData.label || item.widget?.options?.label || "Trigger")}
        </button>
        {#if wData.status_host}
          <span
            class="pill-mini"
            class:up={wData.online === true}
            title={lastUpdatedAt ? formatRelativeAge(lastUpdatedAt, nowTick, "Checked") : ""}
          >
            {wData.online ? `Online (${wData.latency_ms ?? 0}ms)` : "Offline"}{lastUpdatedAt ? ` · ${formatRelativeAge(lastUpdatedAt, nowTick, "checked")}` : ""}
          </span>
        {/if}
        {#if actionFeedback}
          <span class="act-msg" class:ok={actionFeedback.ok} class:fail={!actionFeedback.ok}>{actionFeedback.msg}</span>
        {/if}
      </div>
    {:else if wType === "iframe"}
      {@const rawFrameURL = String(wData.url || item.widget?.url || "")}
      {@const frameURL = safeHref(rawFrameURL)}
      {@const frameH = Number(wData.height_px || 240)}
      <div class="iframe-wrap">
        <div class="iframe-bar">
          <span class="mono iframe-host">{frameURL}</span>
          <div style="display:flex;gap:6px;">
            <button type="button" class="btn btn-ghost iframe-btn" onclick={() => (iframeLightbox = true)}>Expand</button>
            {#if frameURL}
              <a class="btn btn-ghost iframe-btn" href={frameURL} target="_blank" rel="noopener noreferrer">Open ↗</a>
            {/if}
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
      {@const memeImg = appendKioskToken(String(wData.image_url || ""))}
      <div class="meme-box">
        {#if memeImg}
          <button class="meme-thumb-btn" onclick={() => (lightboxOpen = true)} aria-label="Open full meme in lightbox">
            <img class="meme-thumb" src={memeImg} alt={String(wData.title || "Meme")} loading="lazy" />
          </button>
        {:else}
          <div class="meme-placeholder">Meme preview ready (connect or click Refresh)</div>
        {/if}
        <div class="meme-foot">
          <span class="meme-title" title={String(wData.title || "")}>{wData.title || "Meme"}</span>
          <span class="m-lbl">{wData.source}</span>
          {#if !kiosk && !previewMode && !inEditWrapper}
            <button type="button" class="btn btn-secondary meme-next" disabled={memeCooldown} title={memeCooldown ? "Wait a few seconds" : "Load another meme"} onclick={(e) => { e.stopPropagation(); nextMeme(); }}>Next meme</button>
          {/if}
        </div>
      </div>
    {:else if wType === "rss" && Array.isArray(wData.items)}
      {@const items = wData.items as Array<{ title: string; link: string }>}
      {@const limit = resolveMaxItems(activeWidget, 4)}
      <div class="list-compact">
        {#if limit === 0}
          <div class="list-row">
            <span class="m-lbl">{String(wData.title || "Feed")}</span>
            <span class="mono m-lbl">{items.length} items</span>
          </div>
        {:else}
          {#each items.slice(0, limit) as entry}
            {@const entryHref = safeHref(entry.link)}
            {#if entryHref}
              <a class="list-link" href={entryHref} target="_blank" rel="noopener noreferrer">{entry.title}</a>
            {:else}
              <span class="list-link">{entry.title}</span>
            {/if}
          {/each}
          {#if items.length > limit}
            <div class="m-lbl more-hint">+{items.length - limit} more</div>
          {/if}
        {/if}
      </div>
    {:else if wType === "releases" && Array.isArray(wData.commits)}
      {@const commits = wData.commits as Array<Record<string, unknown>>}
      {@const limit = resolveMaxItems(activeWidget, 20)}
      <RepoCommits data={{ ...wData, commits: limit > 0 ? commits.slice(0, limit) : [] }} />
      {#if limit > 0 && commits.length > limit}
        <div class="m-lbl more-hint">+{commits.length - limit} more</div>
      {/if}
    {:else if wType === "weather" && wData.current}
      {@const cur = wData.current as Record<string, unknown>}
      <div class="metrics-row">
        <div><span class="m-lbl">{wData.location || "Weather"}</span><span class="m-val mono">{cur.temperature_2m}°C</span></div>
        <div><span class="m-lbl">Wind</span><span class="m-val mono">{cur.wind_speed_10m} km/h</span></div>
      </div>
    {:else if wType === "calendar"}
      {#if Array.isArray(wData.events) || Array.isArray(wData.feeds)}
        {@const events = Array.isArray(wData.events) ? (wData.events as Array<Record<string, any>>) : []}
        {@const feedErrors = Array.isArray(wData.feed_errors) ? (wData.feed_errors as Array<{ name: string; error: string }>) : []}
        {@const limit = resolveMaxItems(activeWidget, 5)}
        <div class="cal-head">
          <span class="m-lbl">{wData.note || "Agenda"}</span>
          <span class="mono m-lbl">{wData.today || new Date().toISOString().slice(0, 10)}</span>
        </div>
        {#if limit > 0}
          <div class="list-compact">
            {#each events.slice(0, limit) as ev}
              <div class="list-row cal-row">
                <span class="row-host">
                  <span class="cal-dot" style={ev.color ? `background:${String(ev.color)};` : ""}></span>
                  <span class="row-trunc" title={String(ev.title || "")}>{String(ev.title || "(No title)")}</span>
                </span>
                <span class="mono m-lbl cal-when" title={String(ev.feed_name || "")}>
                  {formatCalendarEventWhen(String(ev.start || ""), Boolean(ev.all_day))}
                </span>
              </div>
            {:else}
              <div class="m-lbl">No upcoming events in next {wData.days ?? 14} days</div>
            {/each}
            {#if events.length > limit}
              <div class="m-lbl more-hint">+{events.length - limit} more</div>
            {/if}
          </div>
        {/if}
        {#if feedErrors.length > 0}
          <div class="m-lbl cal-warn" title={feedErrors.map((fe) => `${fe.name}: ${fe.error}`).join("; ")}>
            {feedErrors.length} calendar{feedErrors.length === 1 ? "" : "s"} couldn't load
          </div>
        {/if}
      {:else}
        <div class="metrics-row">
          <div><span class="m-lbl">{wData.note || "Today"}</span><span class="m-val mono">{wData.today}</span></div>
        </div>
      {/if}
    {:else if wType === "search"}
      <form onsubmit={submitWebSearch} class="search-inline">
        <input class="input" bind:value={searchQuery} placeholder={String(wData.placeholder || "Web search...")} />
        <button class="btn btn-secondary" type="submit">Go</button>
      </form>
    {:else if Array.isArray(wData.metrics)}
      {@const showSet = resolveShowSet(activeWidget, wType)}
      {@const visibleMetrics = (wData.metrics as Array<{ label: string; value: string; unit?: string }>).filter((m) =>
        metricMatchesShow(m.label, showSet)
      )}
      <div class="metrics-row">
        {#each visibleMetrics as m}
          <div>
            <span class="m-lbl">{m.label}</span>
            <span class="m-val mono">{m.value}{m.unit || ""}</span>
          </div>
        {/each}
      </div>
    {/if}
  {/snippet}

  {#snippet widgetError(raw: string)}
    {@const e = describeError(raw)}
    <div class="w-error">
      <strong>{e.title}</strong>
      <span>{e.hint}</span>
      {#if !previewMode}
        <div class="w-error-acts">
          <button type="button" class="btn btn-secondary" onclick={() => loadWidget(true)}>Retry</button>
          {#if onFix && e.fixable}
            <button type="button" class="btn btn-secondary" onclick={() => onFix(item.id)}>Fix</button>
          {/if}
        </div>
      {/if}
      <details>
        <summary>Technical details</summary>
        <code class="mono">{raw}</code>
      </details>
    </div>
  {/snippet}

  {#if item.widget}
    {#if item.widget.type === "clock" || item.widget.type === "notes"}
      {@render widgetBody(item.widget.type, effectiveData ?? {}, item.widget)}
    {:else if effectiveLoading && !effectiveData}
      <div class="skeleton-row">
        <div class="skeleton" style="height:18px;width:45%"></div>
        <div class="skeleton" style="height:14px;width:70%"></div>
      </div>
    {:else if inEditWrapper && effectiveError === "Widget not found"}
      <p class="w-unsaved">Data appears after you save.</p>
    {:else if effectiveError && !effectiveData}
      {@render widgetError(effectiveError)}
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
          {@render widgetError(String(effectiveData.tab_error))}
        {:else if effectiveData.tab_data || effectiveData.tab_type === "clock" || effectiveData.tab_type === "notes"}
          {@render widgetBody(String(effectiveData.tab_type || ""), (effectiveData.tab_data as Record<string, any>) ?? {}, activeChildWidget)}
        {/if}
      {:else}
        {@render widgetBody(item.widget.type, effectiveData, item.widget)}
      {/if}
    {/if}
  {/if}

  {#if stale && lastUpdatedAt > 0 && effectiveData && !isButtonStyle}
    <div class="m-lbl stale-age">{formatRelativeAge(lastUpdatedAt, nowTick)}</div>
  {/if}

  {#if actionFeedback && item.widget?.type !== "action"}
    <div class="act-msg" class:ok={actionFeedback.ok} class:fail={!actionFeedback.ok}>{actionFeedback.msg}</div>
  {/if}
</article>

{#if confirmOpen}
  <div
    class="lightbox-backdrop"
    role="dialog"
    aria-modal="true"
    aria-label="Confirm action"
    use:dismiss={() => {
      confirmOpen = false;
      pendingActionEntityID = null;
    }}
  >
    <div class="card confirm-card">
      <h3>Confirm {item.name}</h3>
      <p>
        {activeChildWidget?.confirm_text ||
          item.widget?.confirm_text ||
          (pendingActionEntityID ? `Toggle ${pendingActionEntityID}?` : `Execute action on ${item.name}?`)}
      </p>
      <div style="display:flex;justify-content:flex-end;gap:8px;">
        <button
          type="button"
          class="btn btn-ghost"
          onclick={() => {
            confirmOpen = false;
            pendingActionEntityID = null;
          }}
        >
          Cancel
        </button>
        <button type="button" class="btn btn-primary" onclick={() => executeAction()}>Run</button>
      </div>
    </div>
  </div>
{/if}

{#if lightboxOpen && item.widget?.type === "meme" && effectiveData}
  <div class="lightbox-backdrop" role="dialog" aria-modal="true" aria-label="Meme Lightbox" use:dismiss={() => (lightboxOpen = false)}>
    <div class="card lightbox-panel" bind:this={lightboxPanelEl} tabindex="-1">
      <div class="lightbox-head">
        <div>
          <strong>{effectiveData.title || "Meme"}</strong>
          <span class="m-lbl" style="margin-left:8px;">{effectiveData.source}</span>
        </div>
        <div style="display:flex;gap:8px;align-items:center;">
          {#if safeHref(String(effectiveData.post_url || ""))}
            <a class="btn btn-secondary" href={safeHref(String(effectiveData.post_url || ""))} target="_blank" rel="noopener noreferrer">Source</a>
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
        <img src={appendKioskToken(String(effectiveData.image_url || ""))} alt={String(effectiveData.title || "Meme")} />
      </div>
    </div>
  </div>
{/if}

{#if iframeLightbox && item.widget?.type === "iframe"}
  {@const frameURL = safeHref(String(effectiveData?.url || item.widget.url || ""))}
  <div class="lightbox-backdrop" role="dialog" aria-modal="true" aria-label={item.name} use:dismiss={() => (iframeLightbox = false)}>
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
  .tile.fit {
    align-self: start;
  }
  .tile.in-edit.fit {
    height: auto;
    min-height: 0;
  }
  .tile.fit .meme-box {
    flex: none;
  }
  .tile.fit .meme-thumb-btn {
    flex: none;
    height: auto;
    min-height: 0;
  }
  .tile.fit .meme-thumb {
    position: static;
    height: auto;
    max-height: 70vh;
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
    flex-shrink: 0;
  }
  .status-dot.up {
    background: var(--afloat);
  }
  .status-dot.warn {
    background: var(--signal);
  }
  .status-dot.info {
    background: var(--info);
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
  .w-unsaved {
    margin: 0;
    font-size: 12px;
    color: var(--haze);
  }
  .w-error {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 12px;
    color: var(--mist);
  }
  .w-error strong {
    color: var(--adrift-text);
    font-size: 13px;
    font-weight: 500;
  }
  .w-error-acts {
    display: flex;
    gap: 6px;
    margin-top: 4px;
  }
  .w-error details {
    color: var(--haze);
  }
  .w-error summary {
    cursor: pointer;
  }
  .w-error code {
    display: block;
    overflow-wrap: anywhere;
  }
  .stale-age {
    margin-top: auto;
    text-align: right;
    color: var(--signal);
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
    align-items: center;
    gap: 8px;
    min-width: 0;
    color: var(--mist);
  }
  .row-trunc {
    min-width: 0;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .stack-inline {
    min-width: 0;
    max-width: 65%;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    text-align: right;
  }
  .row-right {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    flex-shrink: 0;
  }
  .more-hint {
    color: var(--haze);
    text-align: right;
  }
  .mini-spark {
    width: 44px;
    height: 14px;
    flex-shrink: 0;
    display: block;
  }
  .sparkline-pair {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 10px;
    margin-top: 4px;
  }
  .spark-item {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
  .spark-svg {
    width: 100%;
    height: 24px;
    display: block;
    background: var(--well);
    border-radius: 5px;
    border: 1px solid var(--rope);
  }
  .badge-unverified {
    font-size: 10px;
    padding: 0 5px;
    border-radius: 999px;
    background: rgba(245, 196, 81, 0.16);
    color: var(--signal);
    flex-shrink: 0;
  }
  .status-matrix-grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 6px 10px;
  }
  .status-matrix-grid.single-col {
    grid-template-columns: 1fr;
  }
  .matrix-cell {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 6px;
    min-width: 0;
    padding: 4px 7px;
    border-radius: 6px;
    background: var(--well);
    border: 1px solid var(--rope);
  }
  .ups-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
  }
  .status-pill {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 2px 8px;
    border-radius: 999px;
    font-size: 11px;
    font-weight: 600;
  }
  .status-pill.ok {
    background: rgba(76, 195, 138, 0.14);
    color: var(--afloat);
  }
  .status-pill.warn {
    background: rgba(245, 196, 81, 0.16);
    color: var(--signal);
  }
  .status-pill.bad {
    background: var(--adrift-wash);
    color: var(--adrift-text);
  }
  .pool-row {
    display: flex;
    flex-direction: column;
    gap: 3px;
  }
  /* The size text moves to its own line before it squeezes the pool name away. */
  .pool-row .list-row {
    flex-wrap: wrap;
    row-gap: 0;
  }
  .usage-bar {
    height: 4px;
    border-radius: 999px;
    background: var(--well);
    overflow: hidden;
  }
  .usage-fill {
    height: 100%;
    border-radius: 999px;
    background: var(--compass);
  }
  .usage-fill.warn {
    background: var(--signal);
  }
  .usage-fill.bad {
    background: var(--adrift);
  }
  .outpost-pills {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .outpost-pill {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    padding: 2px 8px;
    border-radius: 999px;
    font-size: 11px;
    background: var(--well);
    border: 1px solid var(--rope);
    color: var(--mist);
  }
  .outpost-pill.unhealthy {
    border-color: var(--adrift-wash);
    color: var(--adrift-text);
  }
  .ha-sensor-strip {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .ha-sensor-pill {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 3px 8px;
    border-radius: 8px;
    background: var(--well);
    border: 1px solid var(--rope);
  }
  .ha-sensor-val {
    font-size: 12px;
    font-weight: 600;
    color: var(--foam);
  }
  .ha-sensor-val.unavailable {
    color: var(--haze);
    font-weight: 400;
  }
  .ha-toggle-strip {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .ha-room-toggle {
    min-height: 36px;
    min-width: 36px;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 6px 10px;
    border-radius: 9px;
    border: 1px solid var(--rope-strong);
    background: var(--pier-raised);
    color: var(--mist);
    font-size: 12px;
    cursor: pointer;
    max-width: 100%;
  }
  .ha-room-toggle:hover:not(:disabled) {
    border-color: var(--compass);
    color: var(--foam);
  }
  .ha-room-toggle.active {
    background: var(--compass-wash);
    border-color: var(--compass);
    color: var(--compass-text);
  }
  .ha-room-toggle.unavailable,
  .ha-room-toggle:disabled {
    opacity: 0.6;
    cursor: not-allowed;
  }
  .ha-room-dot {
    width: 7px;
    height: 7px;
    border-radius: 999px;
    background: var(--becalmed);
    flex-shrink: 0;
  }
  .ha-room-dot.on {
    background: var(--compass);
  }
  .ha-room-state {
    font-size: 11px;
    opacity: 0.85;
    flex-shrink: 0;
  }
  .notes-bar {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .notes-mode-btn {
    height: 24px;
    padding: 0 8px;
    font-size: 11px;
  }
  .notes-status {
    flex: 1;
    min-width: 0;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .notes-editor {
    height: auto;
    min-height: 96px;
    padding: 8px 10px;
    resize: vertical;
    font-family: var(--font-mono);
    font-size: 12px;
    line-height: 1.45;
  }
  .notes-empty {
    border: 1px dashed var(--rope-strong);
    background: var(--well);
    color: var(--haze);
    border-radius: 8px;
    padding: 12px;
    text-align: left;
    font-size: 12px;
    cursor: pointer;
  }
  .notes-empty:hover {
    color: var(--mist);
    border-color: var(--compass);
  }
  .notes-view {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 12.5px;
    line-height: 1.45;
    color: var(--mist);
    overflow-y: auto;
    min-height: 0;
    overflow-wrap: anywhere;
  }
  .notes-signin {
    padding: 10px 12px;
    border-radius: 8px;
    background: var(--well);
    border: 1px dashed var(--rope-strong);
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .notes-signin-msg {
    margin: 0;
    font-size: 12px;
    color: var(--haze);
  }
  .md-h {
    font-weight: 600;
    color: var(--foam);
    margin: 2px 0;
  }
  .md-h1 {
    font-size: 14px;
  }
  .md-h2 {
    font-size: 13px;
  }
  .md-h3 {
    font-size: 12.5px;
  }
  .md-p {
    margin: 0;
  }
  .md-bullet {
    padding-left: 4px;
  }
  .md-task {
    display: flex;
    align-items: flex-start;
    gap: 7px;
    cursor: pointer;
  }
  .md-task input {
    margin-top: 2px;
    accent-color: var(--compass);
    flex-shrink: 0;
  }
  .md-task span.checked {
    text-decoration: line-through;
    color: var(--haze);
  }
  .md-code {
    background: var(--well);
    border: 1px solid var(--rope);
    border-radius: 4px;
    padding: 0 4px;
    font-size: 11.5px;
  }
  .md-link {
    color: var(--compass-text);
    text-decoration: underline;
  }
  .clock-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(90px, 1fr));
    gap: 8px 12px;
  }
  .clock-zone {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .clock-time {
    font-size: 17px;
    font-weight: 600;
    color: var(--foam);
    line-height: 1.25;
  }
  .clock-local {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 10px;
  }
  .clock-time-lg {
    font-size: 22px;
    font-weight: 600;
    color: var(--foam);
    line-height: 1.2;
  }
  .clock-zone .invalid {
    color: var(--adrift-text);
  }
  .clock-countdown {
    padding-top: 4px;
    border-top: 1px solid var(--rope);
  }
  .energy-svg {
    width: 100%;
    height: 34px;
    display: block;
    background: var(--well);
    border-radius: 6px;
    border: 1px solid var(--rope);
  }
  .cal-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
  }
  .cal-row {
    gap: 8px;
  }
  .cal-dot {
    width: 7px;
    height: 7px;
    border-radius: 999px;
    background: var(--compass);
    flex-shrink: 0;
  }
  .cal-when {
    flex-shrink: 0;
  }
  .cal-warn {
    color: var(--signal);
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
    flex: 1;
  }
  .meme-thumb-btn {
    padding: 0;
    border: none;
    background: var(--well);
    border-radius: 8px;
    overflow: hidden;
    cursor: zoom-in;
    position: relative;
    flex: 1;
    min-height: 150px;
  }
  .meme-thumb {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    object-fit: contain;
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
  .meme-next {
    flex: none;
    padding: 3px 9px;
    font-size: 12px;
  }
  .meme-title {
    flex: 1;
    min-width: 0;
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
    .mini-spark {
      display: none;
    }
    .status-matrix-grid {
      grid-template-columns: 1fr;
    }
  }
  /* Finger-sized targets on phones and touch screens. */
  @media (pointer: coarse), (max-width: 639px) {
    .tab-pill,
    .md-task {
      min-height: 36px;
      min-width: 36px;
    }
    .md-task {
      align-items: center;
    }
    .w-error summary {
      min-height: 36px;
      line-height: 36px;
    }
  }
</style>
