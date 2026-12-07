import type { WidgetConfig } from "./api";

export const MAX_ITEMS_LIMIT = 30;

export interface ShowOptionDef {
  key: string;
  label: string;
  defaultOn?: boolean;
}

export const SHOW_OPTIONS_BY_TYPE: Record<string, ShowOptionDef[]> = {
  moorage: [
    { key: "summary", label: "Summary", defaultOn: true },
    { key: "problems", label: "Problem stacks", defaultOn: true },
    { key: "updates", label: "Updates", defaultOn: true },
    { key: "hosts", label: "Hosts", defaultOn: true },
    { key: "cpu", label: "CPU", defaultOn: true },
    { key: "ram", label: "RAM", defaultOn: true },
    { key: "disk", label: "Disk", defaultOn: false },
  ],
  beszel: [
    { key: "status", label: "Status", defaultOn: true },
    { key: "cpu", label: "CPU", defaultOn: true },
    { key: "ram", label: "RAM", defaultOn: true },
    { key: "disk", label: "Disk", defaultOn: true },
    { key: "temp", label: "Temp", defaultOn: true },
  ],
  "server-stats": [
    { key: "cpu", label: "CPU", defaultOn: true },
    { key: "ram", label: "RAM", defaultOn: true },
    { key: "disk", label: "Disk", defaultOn: true },
  ],
};

export function normalizeShowKey(label: string): string {
  return label
    .toLowerCase()
    .trim()
    .replace(/[^a-z0-9]+/g, "_")
    .replace(/^_+|_+$/g, "");
}

export function resolveMaxItems(widget: WidgetConfig | undefined, fallback: number): number {
  const raw = widget?.options?.max_items;
  if (typeof raw !== "number" || !Number.isFinite(raw)) {
    return fallback;
  }
  return Math.max(0, Math.min(MAX_ITEMS_LIMIT, Math.trunc(raw)));
}

export function defaultShowKeys(widgetType: string): string[] {
  const defs = SHOW_OPTIONS_BY_TYPE[widgetType];
  if (!defs) return [];
  return defs.filter((d) => d.defaultOn !== false).map((d) => d.key);
}

export function resolveShowSet(widget: WidgetConfig | undefined, widgetType: string): Set<string> | null {
  const raw = widget?.options?.show;
  if (!Array.isArray(raw) || raw.length === 0) {
    return null;
  }
  const knownDefs = SHOW_OPTIONS_BY_TYPE[widgetType];
  const knownSet = knownDefs ? new Set(knownDefs.map((d) => d.key)) : null;

  const result = new Set<string>();
  for (const item of raw) {
    if (typeof item !== "string") continue;
    const norm = normalizeShowKey(item);
    if (!norm) continue;
    if (knownSet) {
      if (knownSet.has(norm)) {
        result.add(norm);
      }
    } else {
      result.add(norm);
    }
  }
  return result.size > 0 ? result : null;
}

export function isShowOptionEnabled(
  widgetType: string,
  key: string,
  showSet: Set<string> | null,
): boolean {
  const norm = normalizeShowKey(key);
  if (showSet !== null) {
    return showSet.has(norm) || showSet.has(key.toLowerCase().trim());
  }
  const defs = SHOW_OPTIONS_BY_TYPE[widgetType];
  if (!defs) return true;
  const found = defs.find((d) => d.key === norm || d.key === key);
  return found ? found.defaultOn !== false : true;
}

export function metricMatchesShow(label: string, showSet: Set<string> | null): boolean {
  if (showSet === null) return true;
  const raw = label.toLowerCase().trim();
  if (!raw) return false;
  if (showSet.has(raw)) return true;
  const underscored = raw.replace(/[^a-z0-9]+/g, "_");
  if (underscored && showSet.has(underscored)) return true;
  const trimmed = underscored.replace(/^_+|_+$/g, "");
  return Boolean(trimmed && showSet.has(trimmed));
}
