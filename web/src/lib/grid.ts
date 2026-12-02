import type { GroupConfig, ItemConfig } from "./api";

export function cloneGroups(groups: GroupConfig[]): GroupConfig[] {
  return JSON.parse(JSON.stringify(groups || []));
}

export function clampSpan(v: number | undefined, fallback = 3): number {
  const n = v && v > 0 ? v : fallback;
  return Math.max(1, Math.min(12, n));
}

export class GridTransaction {
  private undoStack: GroupConfig[][] = [];
  private redoStack: GroupConfig[][] = [];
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

  moveItem(fromGroup: number, fromIdx: number, toGroup: number, toIdx: number): GroupConfig[] {
    if (!this.groups[fromGroup] || !this.groups[toGroup]) return this.groups;
    const items = this.groups[fromGroup].items;
    if (fromIdx < 0 || fromIdx >= items.length) return this.groups;
    this.snapshot();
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
    it.h = Math.max(1, Math.min(6, (it.h || 1) + dh));
    return this.groups;
  }

  addItem(groupIdx: number, item: ItemConfig): GroupConfig[] {
    if (!this.groups[groupIdx]) {
      this.snapshot();
      this.groups.push({ name: "Services", items: [item] });
      return this.groups;
    }
    this.snapshot();
    this.groups[groupIdx].items.push(item);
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
    this.groups.push({ name: name.trim() || "New Group", items: [] });
    return this.groups;
  }
}
