<script lang="ts">
  import { onMount, untrack } from "svelte";
  import { flip } from "svelte/animate";
  import { api, type BoardPayload, type ContainerStatus, type GroupConfig, type ItemConfig, type WidgetConfig } from "../lib/api";
  import { GridTransaction, clampSpan, groupColumns, measureRows, rowMetrics, rowTrack, sizeOptions } from "../lib/grid";
  import { newBoardLevel, slugify } from "../lib/access";
  import { dismiss } from "../lib/dismiss";
  import { sampleDataForWidget, sizeBoundsForItem } from "../lib/templates";
  import {
    MAX_ITEMS_LIMIT,
    SHOW_OPTIONS_BY_TYPE,
    defaultShowKeys,
    isShowOptionEnabled,
    normalizeShowKey,
    resolveShowSet,
    type ShowOptionDef,
  } from "../lib/tileOptions";
  import WidgetCard from "./WidgetCard.svelte";
  import ShareDialog from "./ShareDialog.svelte";
  import WidgetStudioModal from "./WidgetStudioModal.svelte";

  interface Props {
    board: BoardPayload;
    containers?: Record<string, ContainerStatus>;
    lowPower?: boolean;
    autoOpenAdd?: boolean;
    autoEditItem?: string;
    authMode?: string;
    isAdmin?: boolean;
    onSaved: () => void;
    onBoardCreated?: (slug: string) => void;
    onMetaUpdated?: (meta: {
      revision: string;
      title: string;
      cols: number;
      max_width: string;
      row_height_px: number;
      kiosk: boolean;
      view_access?: string[];
      edit_access?: string[];
    }) => void;
    onCancel: () => void;
  }

  let {
    board,
    containers = {},
    lowPower = false,
    autoOpenAdd = false,
    autoEditItem = "",
    authMode = "edit-only",
    isAdmin = false,
    onSaved,
    onBoardCreated,
    onMetaUpdated,
    onCancel,
  }: Props = $props();

  function normalizeInitial(srcItems: ItemConfig[], srcGroups: GroupConfig[]): { items: ItemConfig[]; groups: GroupConfig[] } {
    const seenG = new Set<string>();
    const seenI = new Set<string>();
    const normItem = (it: ItemConfig, prefix: string, ii: number): ItemConfig => {
      let iid = (it.id || it.name || `${prefix}-${ii}`).toLowerCase().replace(/[^a-z0-9-]+/g, "-") || `${prefix}-${ii}`;
      while (seenI.has(iid)) iid += `-${ii}`;
      seenI.add(iid);
      return { ...it, id: iid };
    };
    const items = (srcItems || []).map((it, ii) => normItem(it, "item", ii));
    const groups = (srcGroups || []).map((g, gi) => {
      let gid = (g.id || g.name || `group-${gi}`).toLowerCase().replace(/[^a-z0-9-]+/g, "-") || `group-${gi}`;
      while (seenG.has(gid)) gid += `-${gi}`;
      seenG.add(gid);
      const gItems = (g.items || []).map((it, ii) => normItem(it, `g${gi}`, ii));
      return { ...g, id: gid, items: gItems };
    });
    return { items, groups };
  }

  const initData = untrack(() => normalizeInitial(board.items || [], board.groups || []));
  const tx = new GridTransaction(initData.groups, initData.items);

  let items = $state<ItemConfig[]>(tx.items);
  let groups = $state<GroupConfig[]>(tx.groups);
  let boardCols = $state<number>(untrack(() => board.cols || 12));
  let boardMaxWidth = $state<string>(untrack(() => board.max_width || ""));
  let boardRowHeightPx = $state<number>(untrack(() => board.row_height_px || 0));
  let activeRevision = $state<string>(untrack(() => board.revision));

  // Save is offered only when something differs from what was loaded (covers inline group renames too).
  let baseline = $state(JSON.stringify({ items: tx.items, groups: tx.groups }));
  const dirty = $derived(JSON.stringify({ items, groups }) !== baseline);

  let selectedID = $state("");
  // The panel floats (pushing the board would re-flow it), on the side away from the picked tile.
  let inspectorLeft = $state(false);
  $effect(() => {
    if (!selectedID) return;
    const r = document.querySelector(".edit-tile.selected")?.getBoundingClientRect();
    if (r) inspectorLeft = r.left + r.width / 2 > window.innerWidth / 2;
  });
  let shareOpen = $state(false);
  let viewAccess = $state(untrack(() => board.view_access));
  let editAccess = $state(untrack(() => board.edit_access));
  let toast = $state("");
  let toastTimer: ReturnType<typeof setTimeout> | undefined;

  function showToast(msg: string) {
    toast = msg;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => (toast = ""), 6000);
  }

  let canUndo = $state(false);
  let canRedo = $state(false);
  let saving = $state(false);
  let showStandaloneCanvas = $state(false);

  onMount(() => {
    if (autoOpenAdd) {
      openAddStudio(groups.length > 0 ? 0 : -1);
    } else if (autoEditItem) {
      // same normalisation as normalizeInitial
      const loc = findItemLoc(autoEditItem.toLowerCase().replace(/[^a-z0-9-]+/g, "-"));
      if (loc) {
        selectedID = (loc.g < 0 ? tx.items[loc.i] : tx.groups[loc.g].items[loc.i]).id;
        openEditStudio(loc.g, loc.i);
      }
    }
  });
  let errorMsg = $state("");
  let liveAnnouncement = $state("");

  // Drag & Resize state
  let draggingItemID = $state<string | null>(null);
  let draggingGroupID = $state<string | null>(null);
  let dropTargetGroupIdx = $state<number | null>(null);
  let resizingItemID = $state<string | null>(null);
  let lastSwapAt = 0;

  let grabbedKey = $state<{ g: number; i: number } | null>(null);
  let lastTouchedName = $state("");

  let yamlOpen = $state(false);
  let YamlDrawerComp = $state<typeof import("./YamlDrawer.svelte").default | null>(null);

  // Widget Studio state
  let studioOpen = $state(false);
  let studioInitialGroup = $state(0);
  let studioEditLoc = $state<{ g: number; i: number } | null>(null);

  // Add Board modal state
  let newBoardOpen = $state(false);
  let newBoardSlug = $state("");
  let newBoardTitle = $state("");
  let newBoardCols = $state(12);
  let newBoardMaxWidth = $state("1280px");
  let newBoardRowHeight = $state(0);
  let newBoardKiosk = $state(false);
  let newBoardView = $state("public");
  let creatingBoard = $state(false);
  let newBoardErr = $state("");

  // Board Settings modal state
  let boardSettingsOpen = $state(false);
  let editTitle = $state(untrack(() => board.title || ""));
  let editCols = $state(untrack(() => board.cols || 12));
  let editMaxWidth = $state(untrack(() => board.max_width || ""));
  let editRowHeight = $state(untrack(() => board.row_height_px || 0));
  let editKiosk = $state(untrack(() => Boolean(board.kiosk)));
  let savingMeta = $state(false);
  let metaErr = $state("");

  const prefersReduced =
    typeof window !== "undefined" && window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
  // Animating every pointer step of a resize makes the tiles wobble.
  const flipDuration = $derived(lowPower || prefersReduced || resizingItemID ? 0 : 210);
  let fitSpans = $state<Record<string, number>>({});
  let lastSwapTarget = "";

  function renameGroup(gIdx: number, name: string) {
    if (!tx.groups[gIdx]) return;
    tx.groups[gIdx].name = name;
    groups = [...tx.groups];
  }

  function patchSelected(patch: Partial<ItemConfig>) {
    if (!selected) return;
    tx.updateItem(selected.g, selected.i, selected.g, { ...txItem(selected.g, selected.i), ...patch });
    syncState(`Updated ${patch.name || selected.item.name}`);
  }

  const LIST_DEFAULT_ROWS: Record<string, number> = {
    rss: 4,
    releases: 5,
    beszel: 5,
    moorage: 6,
    tailscale: 5,
    "docker-containers": 5,
    calendar: 5,
    truenas: 5,
    "proxmox-backup-server": 4,
    pbs: 4,
    syncthing: 5,
    crowdsec: 4,
    "certificate-expiry": 6,
    "status-matrix": 12,
  };

  function isListCapableWidget(w?: WidgetConfig | null): boolean {
    if (!w) return false;
    if (w.type === "beszel") {
      return typeof w.options?.system !== "string" || w.options.system.trim() === "";
    }
    return w.type in LIST_DEFAULT_ROWS;
  }

  function defaultRowsForWidget(wType: string): number {
    return LIST_DEFAULT_ROWS[wType] ?? 5;
  }

  function canonicalSampleType(wType: string): string {
    switch (wType) {
      case "pbs":
        return "proxmox-backup-server";
      case "nginx-proxy-manager":
        return "npm";
      case "forgejo":
        return "gitea";
      case "jellyseerr":
        return "overseerr";
      default:
        return wType;
    }
  }

  function showOptionsForWidget(item: ItemConfig, w?: WidgetConfig | null): ShowOptionDef[] {
    if (!w) return [];
    const fixed = SHOW_OPTIONS_BY_TYPE[w.type];
    if (fixed) return fixed;
    if (w.type === "tailscale") return [];

    const out: ShowOptionDef[] = [];
    const seen = new Set<string>();
    const addOpt = (key: string, label: string) => {
      if (!key || seen.has(key)) return;
      seen.add(key);
      out.push({ key, label });
    };

    const sample = sampleDataForWidget({
      ...item,
      widget: { ...w, type: canonicalSampleType(w.type) },
    });
    if (sample && Array.isArray(sample.metrics)) {
      for (const m of sample.metrics) {
        if (m && typeof m === "object" && "label" in m) {
          const lbl = String((m as { label?: unknown }).label || "").trim();
          const key = normalizeShowKey(lbl);
          if (key) addOpt(key, lbl);
        }
      }
    }

    if (Array.isArray(w.options?.show)) {
      for (const raw of w.options.show) {
        if (typeof raw !== "string") continue;
        const trimmed = raw.trim();
        const key = normalizeShowKey(trimmed);
        if (key) addOpt(key, trimmed);
      }
    }

    return out;
  }

  function mutateActiveWidgetOptions(
    mutator: (opts: Record<string, unknown>, targetWidget: WidgetConfig) => void,
    announce: string
  ) {
    if (!selected || selected.item.discovered) return;
    const cur = txItem(selected.g, selected.i);
    if (!cur.widget) return;
    const nextItem: ItemConfig = JSON.parse(JSON.stringify(cur));
    if (!nextItem.widget) return;

    let target: WidgetConfig | undefined;
    if (nextItem.widget.type === "tabs" && Array.isArray(nextItem.widget.tabs) && nextItem.widget.tabs.length > 0) {
      const tIdx = Math.max(0, Math.min(inspectorTabIdx, nextItem.widget.tabs.length - 1));
      target = nextItem.widget.tabs[tIdx]?.widget;
    } else {
      target = nextItem.widget;
    }
    if (!target) return;

    const nextOpts: Record<string, unknown> = { ...(target.options || {}) };
    mutator(nextOpts, target);
    if (Object.keys(nextOpts).length === 0) {
      delete target.options;
    } else {
      target.options = nextOpts;
    }

    tx.updateItem(selected.g, selected.i, selected.g, nextItem);
    syncState(announce);
  }

  function setMaxItems(rawVal: number) {
    if (!Number.isFinite(rawVal)) return;
    const clamped = Math.max(0, Math.min(MAX_ITEMS_LIMIT, Math.trunc(rawVal)));
    mutateActiveWidgetOptions((opts) => {
      opts.max_items = clamped;
    }, `Rows shown: ${clamped}`);
  }

  function resetMaxItems() {
    mutateActiveWidgetOptions((opts) => {
      delete opts.max_items;
    }, "Rows shown reset to default");
  }

  function toggleShowOption(key: string) {
    if (!selectedActiveWidget || selectedShowOptions.length === 0) return;
    const wType = selectedActiveWidget.type;
    const showSet = resolveShowSet(selectedActiveWidget, wType);
    const currentKeys =
      showSet !== null
        ? selectedShowOptions.filter((o) => showSet.has(o.key)).map((o) => o.key)
        : selectedShowOptions.filter((o) => o.defaultOn !== false).map((o) => o.key);

    let nextKeys: string[];
    if (currentKeys.includes(key)) {
      nextKeys = currentKeys.filter((k) => k !== key);
      if (nextKeys.length === 0) return;
    } else {
      const nextSet = new Set([...currentKeys, key]);
      nextKeys = selectedShowOptions.filter((o) => nextSet.has(o.key)).map((o) => o.key);
    }

    const fixedDefaults = SHOW_OPTIONS_BY_TYPE[wType] ? defaultShowKeys(wType) : null;
    const matchesDefault = fixedDefaults
      ? nextKeys.length === fixedDefaults.length && fixedDefaults.every((k, idx) => nextKeys[idx] === k)
      : nextKeys.length === selectedShowOptions.length;

    mutateActiveWidgetOptions((opts) => {
      if (matchesDefault) {
        delete opts.show;
      } else {
        opts.show = nextKeys;
      }
    }, "Updated visible metrics");
  }

  function resetShowOptions() {
    mutateActiveWidgetOptions((opts) => {
      delete opts.show;
    }, "Visible metrics reset to default");
  }

  function txItem(g: number, i: number): ItemConfig {
    return g < 0 ? tx.items[i] : tx.groups[g].items[i];
  }

  function syncState(announce = "") {
    items = [...tx.items];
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

  function findItemLoc(itemID: string): { g: number; i: number } | null {
    const sIdx = tx.items.findIndex((it) => it.id === itemID);
    if (sIdx !== -1) return { g: -1, i: sIdx };
    for (let g = 0; g < tx.groups.length; g++) {
      const idx = tx.groups[g].items.findIndex((it) => it.id === itemID);
      if (idx !== -1) return { g, i: idx };
    }
    return null;
  }

  function findGroupLoc(groupID: string): number {
    return tx.groups.findIndex((g) => g.id === groupID);
  }

  function onTileDragStart(ev: DragEvent, item: ItemConfig) {
    if (resizingItemID) {
      ev.preventDefault();
      return;
    }
    ev.stopPropagation();
    draggingGroupID = null;
    draggingItemID = item.id;
    lastTouchedName = item.name;
    tx.beginDrag();
    if (ev.dataTransfer) {
      ev.dataTransfer.effectAllowed = "move";
      ev.dataTransfer.setData("text/plain", item.id);
    }
  }

  function onTileDragOver(ev: DragEvent, targetGroupIdx: number, targetItem: ItemConfig) {
    if (!draggingItemID) return;
    if (draggingItemID === targetItem.id) {
      lastSwapTarget = "";
      return;
    }
    ev.preventDefault();
    ev.stopPropagation();
    // A tile still sliding, or the one just swapped with, would swap straight back.
    if (targetItem.id === lastSwapTarget || (ev.currentTarget as HTMLElement).getAnimations().length) return;
    const now = Date.now();
    if (now - lastSwapAt < 130) return;
    const from = findItemLoc(draggingItemID);
    const to = findItemLoc(targetItem.id);
    if (!from || !to) return;
    lastSwapAt = now;
    lastSwapTarget = targetItem.id;
    dropTargetGroupIdx = targetGroupIdx;
    tx.moveItem(from.g, from.i, to.g, to.i, false);
    items = [...tx.items];
    groups = [...tx.groups];
  }

  function onContainerDragOver(ev: DragEvent, targetGroupIdx: number) {
    if (draggingItemID) {
      ev.preventDefault();
      dropTargetGroupIdx = targetGroupIdx;
      return;
    }
    if (draggingGroupID && targetGroupIdx >= 0) {
      const targetGID = tx.groups[targetGroupIdx]?.id;
      if (!targetGID || targetGID === draggingGroupID) {
        lastSwapTarget = "";
        return;
      }
      ev.preventDefault();
      if (targetGID === lastSwapTarget || (ev.currentTarget as HTMLElement).getAnimations().length) return;
      const now = Date.now();
      if (now - lastSwapAt < 160) return;
      const fromG = findGroupLoc(draggingGroupID);
      if (fromG !== -1 && fromG !== targetGroupIdx) {
        lastSwapAt = now;
        lastSwapTarget = targetGID;
        tx.moveGroup(fromG, targetGroupIdx, false);
        groups = [...tx.groups];
      }
    }
  }

  function onContainerDrop(ev: DragEvent, targetGroupIdx: number) {
    ev.preventDefault();
    if (draggingItemID) {
      const from = findItemLoc(draggingItemID);
      if (from && from.g !== targetGroupIdx) {
        const destLen = targetGroupIdx < 0 ? tx.items.length : tx.groups[targetGroupIdx]?.items.length || 0;
        tx.moveItem(from.g, from.i, targetGroupIdx, destLen, false);
      }
      finishDrag("Moved tile");
      return;
    }
    if (draggingGroupID) {
      finishDrag("Reordered group");
    }
  }

  function onGroupHandleDragStart(ev: DragEvent, group: GroupConfig) {
    ev.stopPropagation();
    draggingItemID = null;
    draggingGroupID = group.id || group.name;
    tx.beginDrag();
    if (ev.dataTransfer) {
      ev.dataTransfer.effectAllowed = "move";
      ev.dataTransfer.setData("text/plain", draggingGroupID);
    }
  }

  function finishDrag(msg = "") {
    lastSwapTarget = "";
    if (draggingItemID || draggingGroupID) {
      tx.commitDrag();
      draggingItemID = null;
      draggingGroupID = null;
      dropTargetGroupIdx = null;
      syncState(msg);
    }
  }

  function cancelActiveDrag() {
    if (!draggingItemID && !draggingGroupID) return;
    tx.cancelDrag();
    draggingItemID = null;
    draggingGroupID = null;
    dropTargetGroupIdx = null;
    syncState("Drag cancelled");
  }

  function startResizeDrag(ev: PointerEvent, gIdx: number, iIdx: number, item: ItemConfig, colsInContainer: number) {
    ev.preventDefault();
    ev.stopPropagation();
    const handle = ev.currentTarget as HTMLElement;
    const gridEl = handle.closest(".edit-grid") as HTMLElement | null;
    if (!gridEl) return;

    const cs = getComputedStyle(gridEl);
    const colGap = parseFloat(cs.columnGap) || 0;
    const inner = gridEl.clientWidth - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight);
    const colStep = (inner - colGap * Math.max(0, colsInContainer - 1)) / colsInContainer + colGap;
    const { row, gap } = rowMetrics(gridEl);
    const startX = ev.clientX;
    const startY = ev.clientY;
    const startW = clampSpan(item.w, 3, colsInContainer);
    const startH = item.fit ? fitSpans[item.id] || 1 : clampSpan(item.h, 1, 12);
    const bounds = sizeBoundsForItem(item, colsInContainer);

    resizingItemID = item.id;
    tx.beginDrag();

    const onMove = (me: PointerEvent) => {
      const dw = Math.round((me.clientX - startX) / colStep);
      const dh = Math.round((me.clientY - startY) / (row + gap));
      const it = txItem(gIdx, iIdx);
      // Dragging the height by hand turns auto height off; width alone keeps it.
      if (it.fit && dh !== 0) delete it.fit;
      tx.setItemSize(gIdx, iIdx, startW + dw, it.fit ? clampSpan(it.h, 1, 12) : startH + dh, bounds, false);
      items = [...tx.items];
      groups = [...tx.groups];
    };

    const onUp = () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onUp);
      window.removeEventListener("pointercancel", onUp);
      resizingItemID = null;
      tx.commitDrag();
      syncState(`Resized ${item.name}`);
    };

    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onUp);
    window.addEventListener("pointercancel", onUp);
  }

  function onWindowKey(ev: KeyboardEvent) {
    if (ev.key === "Escape" && (draggingItemID || draggingGroupID)) {
      cancelActiveDrag();
    }
  }

  function getListForGroup(g: number): ItemConfig[] {
    return g < 0 ? items : groups[g]?.items || [];
  }

  function onTileKeyDown(ev: KeyboardEvent, g: number, i: number) {
    const list = getListForGroup(g);
    const maxCols = g < 0 ? boardCols : groupColumns(groups[g], boardCols);
    if (ev.key === "Enter" && !(grabbedKey && grabbedKey.g === g && grabbedKey.i === i)) {
      ev.preventDefault();
      selectedID = list[i]?.id || "";
      return;
    }
    if (ev.key === " " || ev.key === "Enter") {
      ev.preventDefault();
      if (grabbedKey && grabbedKey.g === g && grabbedKey.i === i) {
        grabbedKey = null;
        liveAnnouncement = "Dropped tile";
      } else {
        grabbedKey = { g, i };
        lastTouchedName = list[i]?.name || "";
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
    const curItem = list[i];
    if (ev.shiftKey && curItem) {
      const bounds = sizeBoundsForItem(curItem, maxCols);
      if (ev.key === "ArrowRight") {
        ev.preventDefault();
        tx.resizeItem(g, i, 1, 0, bounds);
        syncState("Width increased");
      } else if (ev.key === "ArrowLeft") {
        ev.preventDefault();
        tx.resizeItem(g, i, -1, 0, bounds);
        syncState("Width decreased");
      }
      return;
    }
    if (ev.key === "ArrowRight" || ev.key === "ArrowDown") {
      ev.preventDefault();
      const next = Math.min(list.length - 1, i + 1);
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

  function openAddStudio(gIdx = 0) {
    studioEditLoc = null;
    studioInitialGroup = gIdx;
    studioOpen = true;
  }

  function openEditStudio(gIdx: number, iIdx: number) {
    studioEditLoc = { g: gIdx, i: iIdx };
    studioInitialGroup = gIdx;
    studioOpen = true;
  }

  function handleStudioSave(targetG: number, item: ItemConfig) {
    if (studioEditLoc) {
      tx.updateItem(studioEditLoc.g, studioEditLoc.i, targetG, item);
      syncState(`Updated ${item.name}`);
      showToast(`“${item.name}” updated. Save to make it live`);
    } else {
      tx.addItem(targetG, item);
      syncState(`Added ${item.name}`);
      showToast(`“${item.name}” added. Save to make it live`);
    }
    lastTouchedName = item.name;
    studioOpen = false;
    studioEditLoc = null;
  }

  function removeTile(g: number, i: number) {
    const name = getListForGroup(g)[i]?.name || "Tile";
    tx.removeItem(g, i);
    selectedID = "";
    syncState("Removed tile");
    showToast(`“${name}” removed`);
  }

  function duplicateTile(g: number, i: number) {
    const copy = tx.duplicateItem(g, i);
    if (!copy) return;
    selectedID = copy.id;
    lastTouchedName = copy.name;
    syncState(`Added ${copy.name}`);
    showToast(`“${copy.name}” added. Save to make it live`);
  }

  function handleStudioDelete() {
    if (!studioEditLoc) return;
    removeTile(studioEditLoc.g, studioEditLoc.i);
    studioOpen = false;
    studioEditLoc = null;
  }

  function undo() {
    tx.undo();
    toast = "";
    syncState("Undone");
  }

  function handleRemoveGroup(gIdx: number) {
    const g = groups[gIdx];
    tx.removeGroup(gIdx);
    selectedID = "";
    syncState("Removed group");
    showToast(`Group “${g?.name}” and ${g?.items.length ?? 0} tile(s) removed`);
  }

  function openBoardSettings() {
    editTitle = board.title || "";
    editCols = boardCols;
    editMaxWidth = boardMaxWidth || "1280px";
    editRowHeight = boardRowHeightPx;
    editKiosk = Boolean(board.kiosk);
    metaErr = "";
    boardSettingsOpen = true;
  }

  async function submitBoardSettings(ev: Event) {
    ev.preventDefault();
    savingMeta = true;
    metaErr = "";
    try {
      const payload: Record<string, unknown> = {
        revision: activeRevision,
        title: editTitle.trim(),
        cols: editCols,
        max_width: editMaxWidth === "1280px" ? "" : editMaxWidth,
        row_height_px: editRowHeight,
        kiosk: editKiosk,
      };
      const res = await api<{ revision: string }>(`/api/boards/${encodeURIComponent(board.slug)}`, {
        method: "PUT",
        body: JSON.stringify(payload),
      });
      activeRevision = res.revision;
      boardCols = editCols;
      boardMaxWidth = editMaxWidth === "1280px" ? "" : editMaxWidth;
      boardRowHeightPx = editRowHeight;
      boardSettingsOpen = false;
      liveAnnouncement = "Board settings updated";
      onMetaUpdated?.({
        revision: res.revision,
        title: editTitle.trim(),
        cols: editCols,
        max_width: boardMaxWidth,
        row_height_px: editRowHeight,
        kiosk: editKiosk,
      });
    } catch (e) {
      metaErr = e instanceof Error ? e.message : "Failed to save board settings";
    } finally {
      savingMeta = false;
    }
  }

  async function submitNewBoard(ev: Event) {
    ev.preventDefault();
    creatingBoard = true;
    newBoardErr = "";
    try {
      const viewRule =
        newBoardView === "authenticated"
          ? ["authenticated"]
          : newBoardView === "admin"
            ? ["role:admin"]
            : ["public"];
      const res = await api<{ slug: string; revision: string }>("/api/boards", {
        method: "POST",
        body: JSON.stringify({
          revision: activeRevision,
          slug: newBoardSlug.trim().toLowerCase(),
          title: newBoardTitle.trim() || newBoardSlug.trim(),
          cols: newBoardCols,
          max_width: newBoardMaxWidth === "1280px" ? "" : newBoardMaxWidth,
          row_height_px: newBoardRowHeight,
          kiosk: newBoardKiosk,
          view_access: viewRule,
        }),
      });
      newBoardOpen = false;
      newBoardSlug = "";
      newBoardTitle = "";
      if (onBoardCreated) {
        onBoardCreated(res.slug);
      } else {
        onSaved();
      }
    } catch (e) {
      newBoardErr = e instanceof Error ? e.message : "Failed to create board";
    } finally {
      creatingBoard = false;
    }
  }

  async function commitSave() {
    saving = true;
    errorMsg = "";
    try {
      const saveItems = items.filter((it) => !it.discovered);
      const saveGroups: GroupConfig[] = [];
      for (const g of groups) {
        const hadDiscovered = (g.items || []).some((it) => it.discovered);
        const kept = (g.items || []).filter((it) => !it.discovered);
        if (kept.length === 0 && hadDiscovered) {
          continue;
        }
        saveGroups.push({ ...g, items: kept });
      }
      await api(`/api/boards/${encodeURIComponent(board.slug)}/layout`, {
        method: "PUT",
        body: JSON.stringify({ revision: activeRevision, items: saveItems, groups: saveGroups }),
      });
      onSaved();
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : "Failed to save layout";
    } finally {
      saving = false;
    }
  }

  const containerMaxCSS = $derived(
    boardMaxWidth === "full" || boardMaxWidth === "100%"
      ? "100%"
      : boardMaxWidth
        ? boardMaxWidth
        : "var(--container-max)"
  );
  const autoRowsCSS = $derived(rowTrack(boardRowHeightPx));
  const selected = $derived.by(() => {
    if (!selectedID) return null;
    const s = items.findIndex((it) => it.id === selectedID);
    if (s !== -1) return { g: -1, i: s, item: items[s], cols: boardCols };
    for (let g = 0; g < groups.length; g++) {
      const i = groups[g].items.findIndex((it) => it.id === selectedID);
      if (i !== -1) return { g, i, item: groups[g].items[i], cols: groupColumns(groups[g], boardCols) };
    }
    return null;
  });
  const selectedBounds = $derived(selected ? sizeBoundsForItem(selected.item, selected.cols) : null);

  let inspectorTabIdx = $state(0);
  $effect(() => {
    void selectedID;
    inspectorTabIdx = 0;
  });
  const selectedTabCount = $derived(
    selected?.item.widget?.type === "tabs" && Array.isArray(selected.item.widget.tabs)
      ? selected.item.widget.tabs.length
      : 0
  );
  const safeInspectorTabIdx = $derived(
    selectedTabCount > 0 ? Math.max(0, Math.min(inspectorTabIdx, selectedTabCount - 1)) : 0
  );
  const selectedActiveWidget = $derived.by((): WidgetConfig | null => {
    const w = selected?.item.widget;
    if (!w) return null;
    if (w.type === "tabs" && Array.isArray(w.tabs) && w.tabs.length > 0) {
      return w.tabs[safeInspectorTabIdx]?.widget ?? null;
    }
    return w;
  });
  const selectedShowOptions = $derived(
    selected && !selected.item.discovered && selectedActiveWidget
      ? showOptionsForWidget(selected.item, selectedActiveWidget)
      : []
  );

  const editStudioItem = $derived.by(() => {
    if (!studioEditLoc) return null;
    if (studioEditLoc.g < 0) return items[studioEditLoc.i] ?? null;
    return groups[studioEditLoc.g]?.items[studioEditLoc.i] ?? null;
  });
</script>

<svelte:window onkeydown={onWindowKey} />

{#snippet editTileInner(item: ItemConfig, gIdx: number, iIdx: number, colsInContainer: number)}
  {@const bounds = sizeBoundsForItem(item, colsInContainer)}
  <div
    class="et-select"
    role="button"
    tabindex="0"
    aria-pressed={selectedID === item.id}
    aria-label={`${item.name}: Enter to edit, Space to move`}
    onclick={() => (selectedID = item.id)}
    onkeydown={(ev) => onTileKeyDown(ev, gIdx, iIdx)}
  ></div>

  <div class="et-preview" aria-hidden="true">
    <WidgetCard
      boardSlug={board.slug}
      {item}
      groupCols={colsInContainer}
      containerStatus={item.container ? containers[item.container] || null : null}
      inEditWrapper={true}
      canEdit={true}
    />
  </div>

  <button
    type="button"
    class="et-resize-handle"
    title={`Drag corner to resize (min ${bounds.minW}×${bounds.minH}, max ${bounds.maxW}×${bounds.maxH})`}
    aria-label={`Resize ${item.name}`}
    onpointerdown={(ev) => startResizeDrag(ev, gIdx, iIdx, item, colsInContainer)}
  >◢</button>
{/snippet}

<div class="edit-shell" class:inspecting={Boolean(selected)}>
<div class="edit-wrap" style={`max-width:${containerMaxCSS};`}>
  <div class="edit-banner">
    <strong>Editing “{board.title}”</strong>
    <span>Drag to move · click a tile to change it · layout changes go live when you save</span>
  </div>

  {#if errorMsg}
    <div class="err-banner">{errorMsg}</div>
  {/if}

  <div class="sr-only" aria-live="polite">{liveAnnouncement}</div>

  <!-- Standalone ungrouped canvas (shown when populated, dragging, or explicitly opened) -->
  {#if items.length > 0 || draggingItemID || showStandaloneCanvas}
  <section
    class="card edit-standalone"
    class:drop-hover={dropTargetGroupIdx === -1}
    aria-label="Standalone tiles (ungrouped)"
    ondragover={(ev) => onContainerDragOver(ev, -1)}
    ondrop={(ev) => onContainerDrop(ev, -1)}
    ondragend={() => finishDrag()}
  >
    <div class="eg-head">
      <strong>Standalone Canvas (Ungrouped)</strong>
      <span class="mono" style="font-size:11px;color:var(--haze);">{items.length} tiles · {boardCols} cols</span>
      <div class="eg-actions" style="margin-left:auto;">
        <button type="button" class="btn btn-ghost eg-btn" onclick={() => openAddStudio(-1)}>+ Tile</button>
        {#if items.length === 0}
          <button type="button" class="btn btn-ghost eg-btn" onclick={() => (showStandaloneCanvas = false)}>Hide</button>
        {/if}
      </div>
    </div>
    <div
      class="edit-grid"
      style={`grid-template-columns: repeat(${boardCols}, minmax(0, 1fr)); grid-auto-rows: ${autoRowsCSS};`}
      role="list"
    >
      {#each items as item, iIdx (item.id)}
        {@const spanW = clampSpan(item.w, 3, boardCols)}
        {@const spanH = item.fit ? fitSpans[item.id] || 1 : clampSpan(item.h, 1, 12)}
        {@const isPinned = Boolean((item.x && item.x > 0) || (item.y && item.y > 0))}
        <div
          class="edit-tile"
          class:pinned-tile={isPinned}
          class:grabbed={grabbedKey?.g === -1 && grabbedKey?.i === iIdx}
          class:lifted={draggingItemID === item.id}
          class:resizing={resizingItemID === item.id}
          class:selected={selectedID === item.id}
          class:fit={item.fit}
          use:measureRows={item.fit ? (rows) => (fitSpans[item.id] = rows) : null}
          style={isPinned
            ? `grid-column: ${Math.max(1, item.x || 1)} / span ${spanW}; grid-row: ${Math.max(1, item.y || 1)} / span ${spanH};`
            : `grid-column: span ${spanW}; grid-row: span ${spanH};`}
          draggable="true"
          role="listitem"
          animate:flip={{ duration: flipDuration }}
          ondragstart={(ev) => onTileDragStart(ev, item)}
          ondragover={(ev) => onTileDragOver(ev, -1, item)}
          ondrop={(ev) => { ev.preventDefault(); ev.stopPropagation(); finishDrag(`Moved ${lastTouchedName}`); }}
          ondragend={() => finishDrag()}
          ondblclick={() => openEditStudio(-1, iIdx)}
        >
          {@render editTileInner(item, -1, iIdx, boardCols)}
        </div>
      {/each}
      {#if items.length === 0 || draggingItemID}
        <div class="group-drop-hint" class:active={Boolean(draggingItemID)}>
          {items.length === 0 ? "Drop tiles here or click + Tile to place widgets directly on the board without a group" : "+ Drop onto standalone canvas"}
        </div>
      {/if}
    </div>
  </section>
  {/if}

  <!-- Group sections -->
  <div class="edit-board-grid" style={`grid-template-columns: repeat(${boardCols}, minmax(0, 1fr));`}>
    {#each groups as group, gIdx (group.id || group.name)}
      {@const gCols = groupColumns(group, boardCols)}
      {@const gW = clampSpan(group.w, boardCols, boardCols)}
      {@const gH = Math.max(0, Math.min(12, group.h || 0))}
      <div
        class="card edit-group"
        class:drop-hover={dropTargetGroupIdx === gIdx}
        class:dragging-group={draggingGroupID === (group.id || group.name)}
        style={`grid-column: span ${gW};${gH > 0 ? ` min-height: ${gH * 150}px;` : ""}`}
        role="region"
        aria-label={`Group ${group.name}`}
        animate:flip={{ duration: flipDuration }}
        ondragover={(ev) => onContainerDragOver(ev, gIdx)}
        ondrop={(ev) => onContainerDrop(ev, gIdx)}
        ondragend={() => finishDrag()}
      >
        <div class="eg-head">
          <button
            type="button"
            class="eg-handle"
            draggable="true"
            ondragstart={(ev) => onGroupHandleDragStart(ev, group)}
            title="Drag group to reorder"
            aria-label={`Reorder group ${group.name}`}
          >⋮⋮</button>
          <input class="input eg-name" value={group.name} oninput={(e) => renameGroup(gIdx, e.currentTarget.value)} aria-label="Group name" />

          <div class="eg-size">
            <select
              class="input"
              aria-label={`Width of group ${group.name}`}
              value={gW}
              onchange={(e) => { tx.resizeGroup(gIdx, Number(e.currentTarget.value), gH); syncState("Group width changed"); }}
            >
              {#each sizeOptions(boardCols) as o}
                <option value={o.w}>{o.label} width</option>
              {/each}
              {#if !sizeOptions(boardCols).some((o) => o.w === gW)}
                <option value={gW}>{gW} columns</option>
              {/if}
            </select>
            <select
              class="input"
              aria-label={`Minimum height of group ${group.name}`}
              value={gH}
              onchange={(e) => { tx.resizeGroup(gIdx, gW, Number(e.currentTarget.value)); syncState("Group height changed"); }}
            >
              <option value={0}>Fit height</option>
              {#each Array.from({ length: 12 }, (_, n) => n + 1) as n}
                <option value={n}>{n} rows high</option>
              {/each}
            </select>
          </div>

          <div class="eg-actions">
            {#if group.items.length > 0}
              {@const allFit = group.items.every((it) => it.fit)}
              <button
                type="button"
                class="btn btn-ghost eg-btn"
                aria-pressed={allFit}
                title="Let every tile in this group be as tall as its content"
                onclick={() => { tx.setFit(!allFit, gIdx); syncState(allFit ? "Fixed heights" : "Heights follow content"); }}
              >{allFit ? "Auto height ✓" : "Auto height"}</button>
            {/if}
            <button type="button" class="btn btn-ghost eg-btn" onclick={() => openAddStudio(gIdx)}>+ Tile</button>
            <button type="button" class="btn btn-danger eg-btn" onclick={() => handleRemoveGroup(gIdx)} aria-label="Remove group">×</button>
          </div>
        </div>

        <div
          class="edit-grid"
          style={`grid-template-columns: repeat(${gCols}, minmax(0, 1fr)); grid-auto-rows: ${autoRowsCSS};`}
          role="list"
        >
          {#each group.items as item, iIdx (item.id)}
            {@const spanW = clampSpan(item.w, 3, gCols)}
            {@const spanH = item.fit ? fitSpans[item.id] || 1 : clampSpan(item.h, 1, 12)}
            {@const isPinned = Boolean((item.x && item.x > 0) || (item.y && item.y > 0))}
            <div
              class="edit-tile"
              class:pinned-tile={isPinned}
              class:grabbed={grabbedKey?.g === gIdx && grabbedKey?.i === iIdx}
              class:lifted={draggingItemID === item.id}
              class:resizing={resizingItemID === item.id}
          class:selected={selectedID === item.id}
              class:fit={item.fit}
              use:measureRows={item.fit ? (rows) => (fitSpans[item.id] = rows) : null}
              style={isPinned
                ? `grid-column: ${Math.max(1, item.x || 1)} / span ${spanW}; grid-row: ${Math.max(1, item.y || 1)} / span ${spanH};`
                : `grid-column: span ${spanW}; grid-row: span ${spanH};`}
              draggable="true"
              role="listitem"
              animate:flip={{ duration: flipDuration }}
              ondragstart={(ev) => onTileDragStart(ev, item)}
              ondragover={(ev) => onTileDragOver(ev, gIdx, item)}
              ondrop={(ev) => { ev.preventDefault(); ev.stopPropagation(); finishDrag(`Moved ${lastTouchedName}`); }}
              ondragend={() => finishDrag()}
              ondblclick={() => openEditStudio(gIdx, iIdx)}
            >
              {@render editTileInner(item, gIdx, iIdx, gCols)}
            </div>
          {/each}

          <div class="group-drop-hint" class:active={Boolean(draggingItemID)}>
            {group.items.length === 0 ? `Drop widgets into "${group.name}"` : "+ Drop here"}
          </div>
        </div>
      </div>
    {/each}
  </div>
</div>

{#if selected && selectedBounds}
  {@const it = selected.item}
  {@const isPinned = Boolean((it.x && it.x > 0) || (it.y && it.y > 0))}
  <aside class="card inspector" class:left={inspectorLeft} aria-label={`Settings for ${it.name}`} use:dismiss={{ close: () => (selectedID = ""), escOnly: true }}>
    <div class="ins-head">
      <h3>{it.name}</h3>
      <button type="button" class="btn btn-secondary" onclick={() => (selectedID = "")}>Done</button>
    </div>
    {#if it.discovered}
      <p class="hint">Found from container labels. Change it in your Docker or Kubernetes setup.</p>
    {:else}
      <label class="f">
        <span>Name</span>
        <input class="input" value={it.name} onchange={(e) => patchSelected({ name: e.currentTarget.value.trim() || it.name })} />
      </label>
      <label class="f">
        <span>Link when clicked</span>
        <input class="input" value={it.href || ""} placeholder="https://service.lan" onchange={(e) => patchSelected({ href: e.currentTarget.value.trim() || undefined })} />
      </label>
      {#if it.widget?.url !== undefined && it.widget.url !== ""}
        <label class="f">
          <span>Service address</span>
          <input class="input" value={it.widget.url} onchange={(e) => it.widget && patchSelected({ widget: { ...it.widget, url: e.currentTarget.value.trim() } })} />
        </label>
      {/if}
    {/if}

    <div class="f">
      <span>Width</span>
      <div class="sizes">
        {#each sizeOptions(selected.cols).filter((o) => o.w >= selectedBounds.minW && o.w <= selectedBounds.maxW) as o}
          <button
            type="button"
            aria-pressed={clampSpan(it.w, 3, selected.cols) === o.w}
            onclick={() => { tx.setItemSize(selected.g, selected.i, o.w, clampSpan(it.h, 1, 12), selectedBounds); syncState(`Width: ${o.label}`); }}
          >
            <i style={`width:${Math.round((o.w / selected.cols) * 44) + 6}px`}></i>{o.label}
          </button>
        {/each}
      </div>
    </div>
    <label class="f">
      <span>Height</span>
      <select
        class="input"
        value={it.fit ? 0 : clampSpan(it.h, 1, 12)}
        onchange={(e) => {
          const rows = Number(e.currentTarget.value);
          if (rows === 0) patchSelected({ fit: true });
          else {
            patchSelected({ fit: undefined, h: rows });
          }
        }}
      >
        <option value={0}>Fit content</option>
        {#each Array.from({ length: selectedBounds.maxH - selectedBounds.minH + 1 }, (_, n) => n + selectedBounds.minH) as n}
          <option value={n}>{n === 1 ? "1 row" : `${n} rows`}</option>
        {/each}
      </select>
    </label>

    {#if !it.discovered && selectedActiveWidget}
      {@const showMaxItems = isListCapableWidget(selectedActiveWidget)}
      {@const hasTabPicker = it.widget?.type === "tabs" && (it.widget.tabs?.length ?? 0) > 0}
      {#if hasTabPicker || showMaxItems || selectedShowOptions.length > 0}
        {#if hasTabPicker && it.widget?.tabs}
          <div class="f">
            <span>Tab options</span>
            <div class="ins-tabs" role="tablist" aria-label="Select tab to configure">
              {#each it.widget.tabs as tab, tIdx}
                <button
                  type="button"
                  role="tab"
                  class="ins-tab-btn"
                  aria-selected={safeInspectorTabIdx === tIdx}
                  onclick={() => (inspectorTabIdx = tIdx)}
                >
                  {tab.label || `Tab ${tIdx + 1}`}
                </button>
              {/each}
            </div>
          </div>
        {/if}

        {#if showMaxItems}
          {@const rawMax = selectedActiveWidget.options?.max_items}
          {@const hasCustomMax = typeof rawMax === "number" && Number.isFinite(rawMax)}
          {@const currentMax = hasCustomMax ? Math.max(0, Math.min(MAX_ITEMS_LIMIT, Math.trunc(rawMax))) : null}
          {@const defaultMax = defaultRowsForWidget(selectedActiveWidget.type)}
          <div class="f">
            <div class="ins-label-row">
              <span>Rows shown</span>
              {#if hasCustomMax}
                <button type="button" class="ins-reset" onclick={resetMaxItems}>Default</button>
              {/if}
            </div>
            <div class="ins-stepper">
              <button
                type="button"
                class="btn btn-secondary ins-step-btn"
                aria-label="Decrease rows shown"
                disabled={(currentMax ?? defaultMax) <= 0}
                onclick={() => setMaxItems((currentMax ?? defaultMax) - 1)}
              >−</button>
              <input
                class="input mono ins-step-input"
                type="number"
                min="0"
                max={MAX_ITEMS_LIMIT}
                value={currentMax ?? ""}
                placeholder={`Default (${defaultMax})`}
                aria-label="Rows shown"
                onchange={(e) => {
                  const raw = e.currentTarget.value.trim();
                  if (raw === "") {
                    e.currentTarget.value = "";
                    resetMaxItems();
                  } else {
                    const n = Number(raw);
                    if (Number.isFinite(n)) {
                      const clamped = Math.max(0, Math.min(MAX_ITEMS_LIMIT, Math.trunc(n)));
                      e.currentTarget.value = String(clamped);
                      setMaxItems(clamped);
                    } else {
                      e.currentTarget.value = currentMax !== null ? String(currentMax) : "";
                    }
                  }
                }}
              />
              <button
                type="button"
                class="btn btn-secondary ins-step-btn"
                aria-label="Increase rows shown"
                disabled={(currentMax ?? defaultMax) >= MAX_ITEMS_LIMIT}
                onclick={() => setMaxItems((currentMax ?? defaultMax) + 1)}
              >+</button>
            </div>
            {#if currentMax === 0}
              <span class="hint">0 hides list rows (summary only).</span>
            {/if}
          </div>
        {/if}

        {#if selectedShowOptions.length > 0}
          {@const showSet = resolveShowSet(selectedActiveWidget, selectedActiveWidget.type)}
          {@const enabledCount = selectedShowOptions.filter((o) => isShowOptionEnabled(selectedActiveWidget.type, o.key, showSet)).length}
          {@const hasCustomShow = Array.isArray(selectedActiveWidget.options?.show) && selectedActiveWidget.options.show.length > 0}
          <div class="f">
            <div class="ins-label-row">
              <span>Visible metrics</span>
              {#if hasCustomShow}
                <button type="button" class="ins-reset" onclick={resetShowOptions}>Default</button>
              {/if}
            </div>
            <div class="ins-checks" role="group" aria-label="Visible metrics">
              {#each selectedShowOptions as opt (opt.key)}
                {@const checked = isShowOptionEnabled(selectedActiveWidget.type, opt.key, showSet)}
                {@const lastRemaining = checked && enabledCount <= 1}
                <label class="ins-check" class:checked class:disabled={lastRemaining} title={lastRemaining ? "At least one metric must stay visible" : undefined}>
                  <input
                    type="checkbox"
                    {checked}
                    disabled={lastRemaining}
                    onchange={() => toggleShowOption(opt.key)}
                  />
                  <span>{opt.label}</span>
                </label>
              {/each}
            </div>
          </div>
        {/if}
      {/if}
    {/if}

    <details class="f">
      <summary>Fixed position</summary>
      <button
        type="button"
        class="btn btn-secondary"
        onclick={() => { tx.togglePinItem(selected.g, selected.i, it.x || 1, it.y || 1); syncState(isPinned ? "Unpinned tile" : "Pinned tile"); }}
      >{isPinned ? "Let it flow again" : "Pin to a grid cell"}</button>
      {#if isPinned}
        <div class="row-2">
          <label class="f">
            <span>Column</span>
            <input class="input mono" type="number" min="1" max={selected.cols} value={it.x || 1} onchange={(e) => { tx.setItemCoords(selected.g, selected.i, Number(e.currentTarget.value), it.y || 1); syncState(); }} />
          </label>
          <label class="f">
            <span>Row</span>
            <input class="input mono" type="number" min="1" max="32" value={it.y || 1} onchange={(e) => { tx.setItemCoords(selected.g, selected.i, it.x || 1, Number(e.currentTarget.value)); syncState(); }} />
          </label>
        </div>
      {/if}
    </details>

    {#if !it.discovered}
      {#if it.widget?.has_secrets}
        <p class="hint">A credential is saved on the server. It is never sent to the browser.</p>
      {/if}
      <button type="button" class="btn btn-secondary" onclick={() => openEditStudio(selected.g, selected.i)}>Connection, icon and more…</button>
      <button type="button" class="btn btn-secondary" onclick={() => duplicateTile(selected.g, selected.i)}>Duplicate tile</button>
      <button type="button" class="btn btn-danger" onclick={() => removeTile(selected.g, selected.i)}>Remove tile</button>
    {/if}
  </aside>
{/if}
</div>

<div class="dock" class:inspecting={Boolean(selected)} role="toolbar" aria-label="Edit actions">
  <button type="button" class="btn btn-primary" onclick={() => openAddStudio(groups.length > 0 ? 0 : -1)}>+ Add</button>
  <span class="sep"></span>
  <button type="button" class="btn btn-ghost" disabled={!canUndo} onclick={undo} aria-label="Undo" title="Undo">↶</button>
  <button type="button" class="btn btn-ghost" disabled={!canRedo} onclick={() => { tx.redo(); syncState("Redone"); }} aria-label="Redo" title="Redo">↷</button>
  <button type="button" class="btn btn-ghost" popovertarget="edit-more" aria-label="More actions" title="More actions">⋯</button>
  <span class="sep"></span>
  <button type="button" class="btn btn-ghost" onclick={onCancel}>{dirty ? "Discard" : "Close"}</button>
  <button type="button" class="btn btn-primary" disabled={saving || !dirty} onclick={commitSave}>
    {saving ? "Saving…" : "Save"}
  </button>
</div>

<div id="edit-more" class="more-menu card" popover>
  <button type="button" popovertarget="edit-more" popovertargetaction="hide" onclick={() => { tx.addGroup("New Group", boardCols); syncState("Added group"); }}>New group</button>
  <button type="button" popovertarget="edit-more" popovertargetaction="hide" onclick={() => { showStandaloneCanvas = true; openAddStudio(-1); }}>Tile outside a group</button>
  <button type="button" popovertarget="edit-more" popovertargetaction="hide" onclick={() => { newBoardView = newBoardLevel(authMode, board.view_access); newBoardOpen = true; }}>New board</button>
  {#if isAdmin && authMode !== "none"}
    <button type="button" popovertarget="edit-more" popovertargetaction="hide" onclick={() => (shareOpen = true)}>Who can see this board</button>
  {/if}
  <button type="button" popovertarget="edit-more" popovertargetaction="hide" onclick={openBoardSettings}>Board layout</button>
  <button type="button" popovertarget="edit-more" popovertargetaction="hide" onclick={() => { tx.setFit(true); syncState("All heights follow content"); showToast("Every tile now follows its content"); }}>Auto height for all tiles</button>
  <button type="button" popovertarget="edit-more" popovertargetaction="hide" onclick={toggleYAML}>{yamlOpen ? "Hide YAML" : "Edit as YAML"}</button>
</div>

{#if toast}
  <div class="toast" role="status">
    <span>{toast}</span>
    <button type="button" disabled={!canUndo} onclick={undo}>Undo</button>
  </div>
{/if}

{#if shareOpen}
  <ShareDialog
    slug={board.slug}
    title={board.title}
    revision={activeRevision}
    {viewAccess}
    {editAccess}
    onChanged={(p) => {
      activeRevision = p.revision;
      viewAccess = p.view_access ?? viewAccess;
      editAccess = p.edit_access ?? editAccess;
      onMetaUpdated?.({
        revision: p.revision,
        title: board.title,
        cols: boardCols,
        max_width: boardMaxWidth,
        row_height_px: boardRowHeightPx,
        kiosk: Boolean(board.kiosk),
        view_access: p.view_access,
        edit_access: p.edit_access,
      });
    }}
    onClose={() => (shareOpen = false)}
  />
{/if}

{#if yamlOpen && YamlDrawerComp}
  <YamlDrawerComp
    boardSlug={board.slug}
    revision={activeRevision}
    highlightName={lastTouchedName}
    onSaved={async (newRev) => {
      activeRevision = newRev;
      if (!canUndo) {
        try {
          const fresh = await api<BoardPayload>(`/api/boards/${encodeURIComponent(board.slug)}`);
          const n = normalizeInitial(fresh.items || [], fresh.groups || []);
          tx.items = n.items;
          tx.groups = n.groups;
          baseline = JSON.stringify(n);
          syncState("YAML saved & synced");
        } catch {
          liveAnnouncement = "YAML saved";
        }
      } else {
        liveAnnouncement = "YAML saved (pending canvas changes preserved)";
      }
    }}
    onClose={() => (yamlOpen = false)}
  />
{/if}

{#if studioOpen}
  <WidgetStudioModal
    {groups}
    {boardCols}
    boardSlug={board.slug}
    isPublicBoard={Boolean(viewAccess?.includes("public"))}
    initialGroupIdx={studioInitialGroup}
    editGroupIdx={studioEditLoc?.g ?? null}
    editItemIdx={studioEditLoc?.i ?? null}
    existingItem={editStudioItem}
    onSave={handleStudioSave}
    onDelete={studioEditLoc ? handleStudioDelete : undefined}
    onClose={() => { studioOpen = false; studioEditLoc = null; }}
  />
{/if}

{#if boardSettingsOpen}
  <div class="modal-backdrop" role="dialog" aria-modal="true" aria-label="Board Settings" use:dismiss={{ close: () => (boardSettingsOpen = false), guard: true }}>
    <form class="card modal-card" onsubmit={submitBoardSettings}>
      <h3>Board layout · <span class="mono">/b/{board.slug}</span></h3>
      <label class="f">
        <span>Board Title</span>
        <input class="input" bind:value={editTitle} required />
      </label>
      <div class="row-2">
        <label class="f">
          <span>Grid Columns</span>
          <select class="input" bind:value={editCols}>
            <option value={12}>12 columns (Standard)</option>
            <option value={16}>16 columns (Dense)</option>
            <option value={24}>24 columns (Fine / Pro)</option>
          </select>
        </label>
        <label class="f">
          <span>Max Width</span>
          <select class="input" bind:value={editMaxWidth}>
            <option value="1280px">1280px (Default)</option>
            <option value="1440px">1440px (Wide)</option>
            <option value="full">100% (Ultrawide / Full)</option>
          </select>
        </label>
      </div>
      <div class="row-2">
        <label class="f">
          <span>Row Height</span>
          <select class="input" bind:value={editRowHeight}>
            <option value={0}>Auto (fit widget content)</option>
            <option value={88}>Compact (88px)</option>
            <option value={110}>Standard (110px)</option>
            <option value={136}>Tall (136px)</option>
          </select>
        </label>
      </div>
      {#if isAdmin || authMode === "none"}
        <label class="kiosk-check">
          <input type="checkbox" bind:checked={editKiosk} /> Kiosk mode (hides the top bar and controls for everyone)
        </label>
      {/if}
      {#if metaErr}
        <div class="err-banner">{metaErr}</div>
      {/if}
      <div style="display:flex;justify-content:flex-end;gap:8px;margin-top:6px;">
        <button type="button" class="btn btn-ghost" onclick={() => (boardSettingsOpen = false)}>Cancel</button>
        <button type="submit" class="btn btn-primary" disabled={savingMeta}>
          {savingMeta ? "Saving..." : "Apply"}
        </button>
      </div>
    </form>
  </div>
{/if}

{#if newBoardOpen}
  <div class="modal-backdrop" role="dialog" aria-modal="true" aria-label="Create new board" use:dismiss={{ close: () => (newBoardOpen = false), guard: true }}>
    <form class="card modal-card" onsubmit={submitNewBoard}>
      <h3>Create New Board</h3>
      <p class="hint">Adds a board tab (<code class="mono">/b/&lt;slug&gt;</code>) to <code class="mono">deck.yaml</code>.</p>
      <label class="f">
        <span>Title</span>
        <!-- The address follows the title until it is edited by hand. -->
        <input
          class="input"
          bind:value={() => newBoardTitle, (v) => {
            if (newBoardSlug === slugify(newBoardTitle)) newBoardSlug = slugify(v);
            newBoardTitle = v;
          }}
          placeholder="e.g. Family, Media, Kiosk"
          required
        />
      </label>
      <label class="f">
        <span>URL Slug (<code class="mono">a-z, 0-9, -</code>)</span>
        <input
          class="input mono"
          bind:value={newBoardSlug}
          placeholder="family"
          pattern="[a-z0-9\-]+"
          required
        />
      </label>
      <div class="row-2">
        <label class="f">
          <span>Columns</span>
          <select class="input" bind:value={newBoardCols}>
            <option value={12}>12 cols</option>
            <option value={16}>16 cols</option>
            <option value={24}>24 cols</option>
          </select>
        </label>
        <label class="f">
          <span>Max Width</span>
          <select class="input" bind:value={newBoardMaxWidth}>
            <option value="1280px">1280px</option>
            <option value="1440px">1440px</option>
            <option value="full">100% Full</option>
          </select>
        </label>
      </div>
      <div class="row-2">
        <label class="f">
          <span>Row Height</span>
          <select class="input" bind:value={newBoardRowHeight}>
            <option value={0}>Auto</option>
            <option value={88}>Compact (88px)</option>
            <option value={110}>Standard (110px)</option>
            <option value={136}>Tall (136px)</option>
          </select>
        </label>
        <label class="f">
          <span>Who can see it</span>
          <select class="input" bind:value={newBoardView}>
            <option value="public">Anyone, without sign-in</option>
            <option value="authenticated">Signed-in people</option>
            <option value="admin">Admins only</option>
          </select>
        </label>
      </div>
      {#if isAdmin || authMode === "none"}
        <label class="kiosk-check">
          <input type="checkbox" bind:checked={newBoardKiosk} /> Enable Kiosk mode by default
        </label>
      {/if}
      {#if newBoardErr}
        <div class="err-banner">{newBoardErr}</div>
      {/if}
      <div style="display:flex;justify-content:flex-end;gap:8px;margin-top:6px;">
        <button type="button" class="btn btn-ghost" onclick={() => (newBoardOpen = false)}>Cancel</button>
        <button type="submit" class="btn btn-primary" disabled={creatingBoard}>
          {creatingBoard ? "Creating..." : "Create Board"}
        </button>
      </div>
    </form>
  </div>
{/if}

<style>
  .edit-shell {
    display: flex;
    align-items: flex-start;
    justify-content: center;
  }
  .edit-wrap {
    flex: 1;
    min-width: 0;
    margin: 0 auto;
    padding: 20px 20px 96px;
    display: flex;
    flex-direction: column;
    gap: 18px;
  }
  .edit-banner {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 12px;
    align-items: baseline;
    padding: 8px 14px;
    border-radius: var(--radius-btn);
    background: var(--compass-wash);
    font-size: 13px;
    color: var(--compass-text);
  }
  .edit-banner span {
    color: var(--mist);
    font-size: 12px;
  }
  .inspector {
    position: fixed;
    top: 12px;
    right: 12px;
    z-index: 45;
    width: 300px;
    background: var(--pier-raised);
    box-shadow: 0 8px 32px rgba(0, 0, 0, 0.45);
    max-height: calc(100vh - 100px);
    overflow: auto;
    padding: 16px;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .inspector.left {
    right: auto;
    left: 12px;
  }
  .ins-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
  }
  .ins-head h3 {
    margin: 0;
    font-size: 16px;
    overflow-wrap: anywhere;
  }
  .inspector .btn {
    flex-shrink: 0;
  }
  .inspector details summary {
    cursor: pointer;
    color: var(--mist);
  }
  .inspector details[open] summary {
    margin-bottom: 8px;
  }
  .inspector details > .btn {
    width: 100%;
    margin-bottom: 8px;
  }
  .sizes {
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    gap: 6px;
  }
  .sizes button {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 6px;
    padding: 8px 2px;
    background: transparent;
    border: 1px solid var(--rope-strong);
    border-radius: var(--radius-btn);
    color: var(--mist);
    font-size: 11px;
    cursor: pointer;
  }
  .sizes i {
    height: 14px;
    border-radius: 3px;
    background: var(--rope-stronger);
  }
  .sizes button[aria-pressed="true"] {
    border-color: var(--compass);
    background: var(--compass-wash);
    color: var(--compass-text);
  }
  .sizes button[aria-pressed="true"] i {
    background: var(--compass);
  }
  .ins-label-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }
  .ins-reset {
    border: none;
    background: transparent;
    padding: 0;
    color: var(--compass-text);
    font-size: 11px;
    cursor: pointer;
    text-decoration: underline;
  }
  .ins-tabs {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
  }
  .ins-tab-btn {
    border: 1px solid var(--rope-strong);
    background: transparent;
    color: var(--mist);
    border-radius: 999px;
    padding: 3px 9px;
    font-size: 11px;
    cursor: pointer;
  }
  .ins-tab-btn[aria-selected="true"] {
    border-color: var(--compass);
    background: var(--compass-wash);
    color: var(--compass-text);
  }
  .ins-stepper {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .ins-step-btn {
    min-width: 32px;
    height: 32px;
    padding: 0 8px;
    font-size: 15px;
    line-height: 1;
  }
  .ins-step-input {
    flex: 1;
    min-width: 0;
    text-align: center;
  }
  .ins-checks {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 6px;
  }
  .ins-check {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 5px 8px;
    border: 1px solid var(--rope-strong);
    border-radius: var(--radius-btn);
    background: var(--well);
    color: var(--mist);
    font-size: 12px;
    cursor: pointer;
    min-width: 0;
  }
  .ins-check.checked {
    border-color: var(--compass);
    background: var(--compass-wash);
    color: var(--foam);
  }
  .ins-check.disabled {
    opacity: 0.65;
    cursor: not-allowed;
  }
  .ins-check span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .dock {
    position: fixed;
    left: 50%;
    bottom: 12px;
    translate: -50% 0;
    z-index: 40;
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 6px;
    width: max-content;
    max-width: calc(100vw - 16px);
    background: var(--pier-raised);
    border-radius: var(--radius-card);
    box-shadow: 0 0 0 1px var(--rope-strong), 0 12px 32px rgba(0, 0, 0, 0.35);
  }
  .dock .sep {
    width: 1px;
    height: 20px;
    background: var(--rope-strong);
    margin: 0 4px;
  }
  .more-menu {
    position: fixed;
    inset: auto 0 72px 0;
    margin: 0 auto;
    width: 240px;
    padding: 4px;
    border: none;
    background: var(--pier-raised);
    color: var(--foam);
  }
  .more-menu:popover-open {
    display: flex;
    flex-direction: column;
  }
  .more-menu button {
    text-align: left;
    background: transparent;
    border: none;
    border-radius: 6px;
    padding: 8px 10px;
    min-height: 36px;
    font-size: 13px;
    cursor: pointer;
  }
  .more-menu button:hover {
    background: var(--rope);
  }
  .toast {
    position: fixed;
    left: 50%;
    bottom: 74px;
    translate: -50% 0;
    z-index: 41;
    display: flex;
    align-items: center;
    gap: 12px;
    width: max-content;
    max-width: calc(100vw - 16px);
    padding: 6px 6px 6px 14px;
    border-radius: 10px;
    background: var(--foam);
    color: var(--deep-water);
    font-size: 13px;
  }
  .toast button {
    border: none;
    background: transparent;
    color: inherit;
    font-weight: 600;
    padding: 6px 10px;
    cursor: pointer;
    text-decoration: underline;
  }
  .err-banner {
    padding: 10px 14px;
    border-radius: 8px;
    background: var(--adrift-wash);
    color: var(--adrift-text);
    font-size: 13px;
  }
  .edit-standalone {
    padding: 12px;
    display: flex;
    flex-direction: column;
    gap: 10px;
    border: 1px dashed var(--rope-strong);
  }
  .edit-board-grid {
    display: grid;
    grid-auto-flow: dense;
    gap: 16px;
    align-items: start;
  }
  .edit-group {
    padding: 12px;
    display: flex;
    flex-direction: column;
    gap: 10px;
    border: 1px dashed var(--rope-strong);
    transition: border-color 140ms ease, background-color 140ms ease;
  }
  .edit-standalone.drop-hover,
  .edit-group.drop-hover {
    border-color: var(--compass);
    background: color-mix(in srgb, var(--compass) 7%, var(--card-bg));
  }
  .edit-group.dragging-group {
    opacity: 0.65;
  }
  .eg-head {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .eg-handle {
    border: 1px solid var(--rope-strong);
    background: var(--well);
    color: var(--haze);
    border-radius: 6px;
    padding: 4px 7px;
    cursor: grab;
    font-size: 13px;
    line-height: 1;
  }
  .eg-name {
    max-width: 190px;
  }
  .eg-size {
    display: flex;
    gap: 6px;
    margin-left: auto;
  }
  .eg-size .input {
    width: auto;
  }
  .eg-actions {
    display: flex;
    gap: 4px;
  }
  .eg-btn {
    height: 28px;
    padding: 0 8px;
    font-size: 12px;
  }
  .edit-grid {
    display: grid;
    gap: var(--grid-gap);
    padding: 10px;
    border-radius: 10px;
    background: var(--well);
    flex: 1;
    align-content: start;
  }
  .edit-tile {
    position: relative;
    cursor: grab;
    display: flex;
    flex-direction: column;
    min-height: 92px;
    border-radius: 12px;
    outline: 1px solid var(--rope-strong);
    transition: transform 140ms ease, box-shadow 140ms ease, opacity 140ms ease;
  }
  .edit-tile.pinned-tile {
    outline: 1.5px solid var(--compass);
  }
  .edit-tile.lifted {
    opacity: 0.45;
    box-shadow: 0 0 0 2px var(--compass);
  }
  .edit-tile.resizing {
    outline: 2px solid var(--compass);
    z-index: 4;
  }
  .edit-tile.grabbed {
    box-shadow: 0 0 0 2px var(--compass), 0 0 0 6px var(--compass-wash);
  }
  .et-select {
    position: absolute;
    inset: 0;
    z-index: 2;
    border-radius: 12px;
    cursor: grab;
  }
  .edit-tile.selected {
    outline: 2px solid var(--compass);
    box-shadow: 0 0 0 5px var(--compass-wash);
  }
  .et-preview {
    pointer-events: none;
    flex: 1;
    display: flex;
    min-height: 0;
  }
  .et-resize-handle {
    position: absolute;
    right: 2px;
    bottom: 2px;
    z-index: 3;
    border: none;
    background: transparent;
    color: var(--haze);
    cursor: nwse-resize;
    font-size: 14px;
    line-height: 1;
    min-width: 28px;
    min-height: 28px;
    display: grid;
    place-items: end;
    padding: 4px;
    touch-action: none;
  }
  .edit-tile.fit {
    align-self: start;
  }
  .et-resize-handle:hover {
    color: var(--compass-text);
  }
  @media (pointer: coarse), (max-width: 639px) {
    .et-resize-handle,
    .ins-reset,
    .ins-step-btn {
      min-width: 36px;
      min-height: 36px;
    }
    .ins-check,
    .ins-tab-btn,
    .inspector details summary {
      min-height: 36px;
    }
    .inspector details summary {
      line-height: 36px;
    }
  }
  .group-drop-hint {
    grid-column: 1 / -1;
    border: 1px dashed var(--rope-strong);
    border-radius: 8px;
    padding: 10px;
    text-align: center;
    font-size: 12px;
    color: var(--haze);
    transition: border-color 140ms ease, color 140ms ease, background-color 140ms ease;
  }
  .group-drop-hint.active {
    border-color: var(--compass);
    color: var(--compass-text);
    background: var(--compass-wash);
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
    max-width: 460px;
    padding: 20px;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .modal-card h3 {
    margin: 0;
  }
  .row-2 {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 10px;
  }
  .f {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 13px;
  }
  .hint {
    margin: 0;
    font-size: 12px;
    color: var(--haze);
  }
  @media (max-width: 1023px) {
    .edit-board-grid {
      grid-template-columns: repeat(6, minmax(0, 1fr)) !important;
    }
    .edit-grid {
      grid-template-columns: repeat(6, minmax(0, 1fr)) !important;
      grid-auto-rows: auto !important;
    }
    .edit-group {
      grid-column: 1 / -1 !important;
      min-height: 0 !important;
    }
    .edit-tile {
      grid-column: span 6 !important;
      grid-row: span 1 !important;
    }
  }
  @media (max-width: 1023px) {
    /* the side panel becomes a bottom sheet */
    .inspector,
    .inspector.left {
      position: fixed;
      left: 0;
      right: 0;
      bottom: 0;
      top: auto;
      width: auto;
      max-height: 65vh;
      margin: 0;
      z-index: 45;
      border-radius: 16px 16px 0 0;
      background: var(--pier-raised);
      box-shadow: 0 -8px 32px rgba(0, 0, 0, 0.45);
    }
    .dock.inspecting {
      display: none;
    }
    .edit-shell.inspecting .edit-wrap {
      padding-bottom: 70vh;
    }
  }
  @media (max-width: 639px) {
    .eg-btn,
    .eg-handle,
    .dock .btn {
      min-width: 40px;
      min-height: 44px;
    }
    .dock {
      gap: 2px;
    }
    .dock .btn {
      padding: 0 10px;
    }
    .dock .sep,
    .edit-banner span {
      display: none;
    }
    .eg-size {
      margin-left: 0;
    }
    .edit-board-grid,
    .edit-grid {
      grid-template-columns: minmax(0, 1fr) !important;
    }
    .edit-tile {
      grid-column: span 1 !important;
    }
  }
  .kiosk-check {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 13px;
  }
  @media (pointer: coarse), (max-width: 639px) {
    .kiosk-check {
      min-height: 36px;
    }
  }
</style>
