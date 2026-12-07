import type { GroupConfig, ItemConfig } from "./api";

export function cloneGroups(groups: GroupConfig[]): GroupConfig[] {
  return JSON.parse(JSON.stringify(groups || []));
}

export function cloneItems(items: ItemConfig[]): ItemConfig[] {
  return JSON.parse(JSON.stringify(items || []));
}

export function clampSpan(v: number | undefined, fallback = 3, max = 24): number {
  const n = v && v > 0 ? v : fallback;
  return Math.max(1, Math.min(max, n));
}

export const ROW_UNIT_PX = 72;

// "auto" rows made a tile's height setting invisible; give every row a floor.
export function rowTrack(rowHeightPx: number | undefined): string {
  return rowHeightPx && rowHeightPx > 0 ? `${rowHeightPx}px` : `minmax(${ROW_UNIT_PX}px, auto)`;
}

// Row height and gap of the grid an element sits in.
export function rowMetrics(grid: Element): { row: number; gap: number } {
  const cs = getComputedStyle(grid);
  const row = Number(/([\d.]+)px/.exec(cs.gridAutoRows)?.[1]) || ROW_UNIT_PX;
  return { row, gap: parseFloat(cs.rowGap) || 0 };
}

// Svelte action for auto-height tiles: reports how many rows the content needs.
// The element must not stretch (align-self: start), or it would measure its own span.
export function measureRows(node: HTMLElement, report: ((rows: number) => void) | null) {
  let cb = report;
  const measure = () => {
    if (!cb || !node.parentElement) return;
    const { row, gap } = rowMetrics(node.parentElement);
    cb(Math.max(1, Math.ceil((node.offsetHeight + gap) / (row + gap))));
  };
  // Reporting inside the callback resizes the tile again in the same frame ("ResizeObserver loop" error).
  const observer = new ResizeObserver(() => requestAnimationFrame(measure));
  observer.observe(node);
  return {
    update(next: ((rows: number) => void) | null) {
      cb = next;
      measure();
    },
    destroy: () => observer.disconnect(),
  };
}

// Named widths instead of raw column counts.
export function sizeOptions(cols: number): Array<{ label: string; w: number }> {
  const all = [
    { label: "Small", w: Math.max(1, Math.round(cols / 4)) },
    { label: "Medium", w: Math.round(cols / 3) },
    { label: "Wide", w: Math.round(cols / 2) },
    { label: "Full row", w: cols },
  ];
  return all.filter((o, i) => all.findIndex((x) => x.w === o.w) === i);
}

export function groupColumns(g: Pick<GroupConfig, "w" | "cols"> | undefined, boardCols = 12): number {
  const maxC = clampSpan(boardCols, 12, 24);
  if (!g) return maxC;
  if (g.cols && g.cols > 0) return clampSpan(g.cols, maxC, maxC);
  return clampSpan(g.w, maxC, maxC);
}

interface TransactionSnapshot {
  items: ItemConfig[];
  groups: GroupConfig[];
}

export interface SizeBounds {
  minW: number;
  maxW: number;
  minH: number;
  maxH: number;
}

export class GridTransaction {
  private undoStack: TransactionSnapshot[] = [];
  private redoStack: TransactionSnapshot[] = [];
  private dragPendingSnapshot: TransactionSnapshot | null = null;
  public items: ItemConfig[];
  public groups: GroupConfig[];

  constructor(initialGroups: GroupConfig[], initialItems: ItemConfig[] = []) {
    this.groups = cloneGroups(initialGroups);
    this.items = cloneItems(initialItems);
  }

  private capture(): TransactionSnapshot {
    return { items: cloneItems(this.items), groups: cloneGroups(this.groups) };
  }

  private snapshot() {
    this.undoStack.push(this.capture());
    if (this.undoStack.length > 40) this.undoStack.shift();
    this.redoStack = [];
  }

  get canUndo(): boolean {
    return this.undoStack.length > 0;
  }

  get canRedo(): boolean {
    return this.redoStack.length > 0;
  }

  undo(): void {
    const prev = this.undoStack.pop();
    if (!prev) return;
    this.redoStack.push(this.capture());
    this.items = prev.items;
    this.groups = prev.groups;
  }

  redo(): void {
    const next = this.redoStack.pop();
    if (!next) return;
    this.undoStack.push(this.capture());
    this.items = next.items;
    this.groups = next.groups;
  }

  beginDrag() {
    this.dragPendingSnapshot = this.capture();
  }

  commitDrag() {
    if (!this.dragPendingSnapshot) return;
    if (JSON.stringify(this.dragPendingSnapshot) !== JSON.stringify(this.capture())) {
      this.undoStack.push(this.dragPendingSnapshot);
      if (this.undoStack.length > 40) this.undoStack.shift();
      this.redoStack = [];
    }
    this.dragPendingSnapshot = null;
  }

  cancelDrag() {
    if (this.dragPendingSnapshot) {
      this.items = this.dragPendingSnapshot.items;
      this.groups = this.dragPendingSnapshot.groups;
      this.dragPendingSnapshot = null;
    }
  }

  private listFor(groupIdx: number): ItemConfig[] | undefined {
    if (groupIdx === -1) return this.items;
    return this.groups[groupIdx]?.items;
  }

  // groupIdx === -1 targets standalone board items outside any group.
  moveItem(fromGroup: number, fromIdx: number, toGroup: number, toIdx: number, recordUndo = true): void {
    const src = this.listFor(fromGroup);
    const dst = this.listFor(toGroup);
    if (!src || !dst) return;
    if (fromIdx < 0 || fromIdx >= src.length) return;
    if (fromGroup === toGroup && fromIdx === toIdx) return;
    if (recordUndo) this.snapshot();
    const [moved] = src.splice(fromIdx, 1);
    const bounded = Math.max(0, Math.min(dst.length, toIdx));
    dst.splice(bounded, 0, moved);
  }

  resizeItem(groupIdx: number, itemIdx: number, dw: number, dh: number, bounds?: SizeBounds): void {
    const list = this.listFor(groupIdx);
    const it = list?.[itemIdx];
    if (!it) return;
    const minW = bounds?.minW ?? 1;
    const maxW = bounds?.maxW ?? 24;
    const minH = bounds?.minH ?? 1;
    const maxH = bounds?.maxH ?? 12;
    this.snapshot();
    it.w = Math.max(minW, Math.min(maxW, (it.w || 3) + dw));
    it.h = Math.max(minH, Math.min(maxH, (it.h || 1) + dh));
  }

  setItemSize(groupIdx: number, itemIdx: number, w: number, h: number, bounds?: SizeBounds, recordUndo = true): void {
    const list = this.listFor(groupIdx);
    const it = list?.[itemIdx];
    if (!it) return;
    const minW = bounds?.minW ?? 1;
    const maxW = bounds?.maxW ?? 24;
    const minH = bounds?.minH ?? 1;
    const maxH = bounds?.maxH ?? 12;
    const nextW = Math.max(minW, Math.min(maxW, Math.round(w)));
    const nextH = Math.max(minH, Math.min(maxH, Math.round(h)));
    if ((it.w || 3) === nextW && (it.h || 1) === nextH) return;
    if (recordUndo) this.snapshot();
    it.w = nextW;
    it.h = nextH;
  }

  // groupIdx undefined = every tile on the board.
  setFit(fit: boolean, groupIdx?: number): void {
    this.snapshot();
    const lists = groupIdx === undefined ? [this.items, ...this.groups.map((g) => g.items || [])] : [this.listFor(groupIdx) || []];
    for (const it of lists.flat()) {
      if (fit) it.fit = true;
      else delete it.fit;
    }
  }

  togglePinItem(groupIdx: number, itemIdx: number, defaultX = 0, defaultY = 0): void {
    const list = this.listFor(groupIdx);
    const it = list?.[itemIdx];
    if (!it) return;
    this.snapshot();
    if (it.x !== undefined && it.x !== null && it.y !== undefined && it.y !== null) {
      delete it.x;
      delete it.y;
    } else {
      it.x = Math.max(0, defaultX);
      it.y = Math.max(0, defaultY);
    }
  }

  setItemCoords(groupIdx: number, itemIdx: number, x: number, y: number): void {
    const list = this.listFor(groupIdx);
    const it = list?.[itemIdx];
    if (!it) return;
    this.snapshot();
    it.x = Math.max(0, Math.round(x));
    it.y = Math.max(0, Math.round(y));
  }

  private freeID(base: string): string {
    const taken = new Set([...this.items, ...this.groups.flatMap((g) => g.items || [])].map((it) => it.id));
    let id = base;
    for (let n = 2; taken.has(id); n++) id = `${base}-${n}`;
    return id;
  }

  duplicateItem(groupIdx: number, itemIdx: number): ItemConfig | null {
    const list = this.listFor(groupIdx);
    const src = list?.[itemIdx];
    if (!list || !src) return null;
    this.snapshot();
    const copy: ItemConfig = JSON.parse(JSON.stringify(src));
    copy.id = this.freeID(`${src.id}-copy`);
    copy.name = `${src.name} copy`;
    copy.copy_from = src.copy_from || src.id;
    delete copy.x;
    delete copy.y;
    delete copy.discovered;
    list.splice(itemIdx + 1, 0, copy);
    return copy;
  }

  addItem(groupIdx: number, item: ItemConfig): void {
    this.snapshot();
    // Two tiles with the same name would otherwise share one id.
    item.id = this.freeID(item.id);
    if (groupIdx === -1) {
      this.items.push(item);
      return;
    }
    if (!this.groups[groupIdx]) {
      this.groups.push({ name: "Services", w: 12, h: 0, items: [item] });
      return;
    }
    this.groups[groupIdx].items.push(item);
  }

  updateItem(fromGroup: number, fromIdx: number, toGroup: number, item: ItemConfig): void {
    const src = this.listFor(fromGroup);
    if (!src?.[fromIdx]) return;
    this.snapshot();
    if (fromGroup === toGroup) {
      src[fromIdx] = item;
      return;
    }
    src.splice(fromIdx, 1);
    const dst = this.listFor(toGroup);
    if (dst) {
      dst.push(item);
    } else {
      this.groups.push({ name: "Services", w: 12, h: 0, items: [item] });
    }
  }

  removeItem(groupIdx: number, itemIdx: number): void {
    const list = this.listFor(groupIdx);
    if (!list?.[itemIdx]) return;
    this.snapshot();
    list.splice(itemIdx, 1);
  }

  addGroup(name: string, boardCols = 12): void {
    this.snapshot();
    // h: 0 means auto-size to fit widgets inside cleanly
    this.groups.push({ id: `group-${Date.now().toString(36)}`, name: name.trim() || "New Group", w: boardCols, h: 0, items: [] });
  }

  moveGroup(fromIdx: number, toIdx: number, recordUndo = true): void {
    if (fromIdx < 0 || fromIdx >= this.groups.length || toIdx < 0 || toIdx >= this.groups.length || fromIdx === toIdx) {
      return;
    }
    if (recordUndo) this.snapshot();
    const [moved] = this.groups.splice(fromIdx, 1);
    this.groups.splice(toIdx, 0, moved);
  }

  resizeGroup(groupIdx: number, w: number, h: number): void {
    const g = this.groups[groupIdx];
    if (!g) return;
    this.snapshot();
    g.w = clampSpan(w, 12, 24);
    g.h = h <= 0 ? 0 : clampSpan(h, 0, 12);
    g.cols = g.w;
  }

  removeGroup(groupIdx: number): void {
    if (!this.groups[groupIdx]) return;
    this.snapshot();
    this.groups.splice(groupIdx, 1);
  }
}
