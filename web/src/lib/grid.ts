import type { GroupConfig, ItemConfig } from "./api";

export function cloneGroups(groups: GroupConfig[]): GroupConfig[] {
  return JSON.parse(JSON.stringify(groups || []));
}

export function clampSpan(v: number | undefined, fallback = 3, max = 12): number {
  const n = v && v > 0 ? v : fallback;
  return Math.max(1, Math.min(max, n));
}

export function groupColumns(g: Pick<GroupConfig, "w" | "cols"> | undefined): number {
  if (!g) return 12;
  if (g.cols && g.cols > 0) return clampSpan(g.cols, 12, 12);
  return clampSpan(g.w, 12, 12);
}

export class GridTransaction {
  private undoStack: GroupConfig[][] = [];
  private redoStack: GroupConfig[][] = [];
  private dragPendingSnapshot: GroupConfig[] | null = null;
  public groups: GroupConfig[];

  constructor(initial: GroupConfig[]) {
    this.groups = cloneGroups(initial);
  }

  private snapshot() {
    this.undoStack.push(cloneGroups(this.groups));
    if (this.undoStack.length > 40) this.undoStack.shift();
    this.redoStack = [];
  }

  get canUndo(): boolean {
    return this.undoStack.length > 0;
  }

  get canRedo(): boolean {
    return this.redoStack.length > 0;
  }

  undo(): GroupConfig[] {
    const prev = this.undoStack.pop();
    if (!prev) return this.groups;
    this.redoStack.push(cloneGroups(this.groups));
    this.groups = prev;
    return this.groups;
  }

  redo(): GroupConfig[] {
    const next = this.redoStack.pop();
    if (!next) return this.groups;
    this.undoStack.push(cloneGroups(this.groups));
    this.groups = next;
    return this.groups;
  }

  beginDrag() {
    this.dragPendingSnapshot = cloneGroups(this.groups);
  }

  commitDrag() {
    if (!this.dragPendingSnapshot) return;
    if (JSON.stringify(this.dragPendingSnapshot) !== JSON.stringify(this.groups)) {
      this.undoStack.push(this.dragPendingSnapshot);
      if (this.undoStack.length > 40) this.undoStack.shift();
      this.redoStack = [];
    }
    this.dragPendingSnapshot = null;
  }

  cancelDrag(): GroupConfig[] {
    if (this.dragPendingSnapshot) {
      this.groups = this.dragPendingSnapshot;
      this.dragPendingSnapshot = null;
    }
    return this.groups;
  }

  moveItem(fromGroup: number, fromIdx: number, toGroup: number, toIdx: number, recordUndo = true): GroupConfig[] {
    if (!this.groups[fromGroup] || !this.groups[toGroup]) return this.groups;
    const items = this.groups[fromGroup].items;
    if (fromIdx < 0 || fromIdx >= items.length) return this.groups;
    if (fromGroup === toGroup && fromIdx === toIdx) return this.groups;
    if (recordUndo) this.snapshot();
    const [moved] = items.splice(fromIdx, 1);
    const dest = this.groups[toGroup].items;
    const bounded = Math.max(0, Math.min(dest.length, toIdx));
    dest.splice(bounded, 0, moved);
    return this.groups;
  }

  resizeItem(groupIdx: number, itemIdx: number, dw: number, dh: number): GroupConfig[] {
    const it = this.groups[groupIdx]?.items[itemIdx];
    if (!it) return this.groups;
    this.snapshot();
    it.w = clampSpan((it.w || 3) + dw, 3);
    it.h = clampSpan((it.h || 1) + dh, 1, 6);
    return this.groups;
  }

  addItem(groupIdx: number, item: ItemConfig): GroupConfig[] {
    if (!this.groups[groupIdx]) {
      this.snapshot();
      this.groups.push({ name: "Services", w: 12, h: 1, items: [item] });
      return this.groups;
    }
    this.snapshot();
    this.groups[groupIdx].items.push(item);
    return this.groups;
  }

  updateItem(fromGroup: number, fromIdx: number, toGroup: number, item: ItemConfig): GroupConfig[] {
    if (!this.groups[fromGroup]?.items[fromIdx]) return this.groups;
    this.snapshot();
    if (fromGroup === toGroup) {
      this.groups[fromGroup].items[fromIdx] = item;
      return this.groups;
    }
    this.groups[fromGroup].items.splice(fromIdx, 1);
    if (!this.groups[toGroup]) {
      this.groups.push({ name: "Services", w: 12, h: 1, items: [item] });
    } else {
      this.groups[toGroup].items.push(item);
    }
    return this.groups;
  }

  removeItem(groupIdx: number, itemIdx: number): GroupConfig[] {
    if (!this.groups[groupIdx]?.items[itemIdx]) return this.groups;
    this.snapshot();
    this.groups[groupIdx].items.splice(itemIdx, 1);
    return this.groups;
  }

  addGroup(name: string): GroupConfig[] {
    this.snapshot();
    this.groups.push({ name: name.trim() || "New Group", w: 12, h: 1, items: [] });
    return this.groups;
  }

  moveGroup(fromIdx: number, toIdx: number, recordUndo = true): GroupConfig[] {
    if (fromIdx < 0 || fromIdx >= this.groups.length || toIdx < 0 || toIdx >= this.groups.length || fromIdx === toIdx) {
      return this.groups;
    }
    if (recordUndo) this.snapshot();
    const [moved] = this.groups.splice(fromIdx, 1);
    this.groups.splice(toIdx, 0, moved);
    return this.groups;
  }

  resizeGroup(groupIdx: number, w: number, h: number): GroupConfig[] {
    const g = this.groups[groupIdx];
    if (!g) return this.groups;
    this.snapshot();
    g.w = clampSpan(w, 12, 12);
    g.h = clampSpan(h, 1, 6);
    g.cols = g.w;
    return this.groups;
  }

  removeGroup(groupIdx: number): GroupConfig[] {
    if (!this.groups[groupIdx]) return this.groups;
    this.snapshot();
    this.groups.splice(groupIdx, 1);
    return this.groups;
  }
}
