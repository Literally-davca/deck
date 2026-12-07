// Plain-language names for board access rules (deck.yaml `access.view` / `access.edit`).

export type ViewLevel = "public" | "authenticated" | "admin" | "custom";
export type EditLevel = "editors" | "admin" | "custom";

function asList(v?: string[] | string): string[] {
  return Array.isArray(v) ? v : v ? [v] : [];
}

export function viewLevel(rules?: string[] | string): ViewLevel {
  const r = asList(rules);
  if (r.length === 0 || r.includes("public")) return "public";
  if (r.length === 1 && r[0] === "authenticated") return "authenticated";
  if (r.length === 1 && r[0] === "role:admin") return "admin";
  return "custom";
}

export function editLevel(rules?: string[] | string): EditLevel {
  const r = asList(rules).slice().sort().join(",");
  if (r === "" || r === "role:admin") return "admin";
  if (r === "role:admin,role:editor" || r === "role:editor") return "editors";
  return "custom";
}

export const VIEW_BADGE: Record<ViewLevel, string> = {
  public: "everyone",
  authenticated: "signed-in",
  admin: "admins",
  custom: "custom",
};

export const VIEW_RULES: Record<Exclude<ViewLevel, "custom">, string[]> = {
  public: ["public"],
  authenticated: ["authenticated"],
  admin: ["role:admin"],
};

export const EDIT_RULES: Record<Exclude<EditLevel, "custom">, string[]> = {
  editors: ["role:admin", "role:editor"],
  admin: ["role:admin"],
};

// Preselected visibility of a new board: never more open than the board it is created from,
// and never public when Deck requires sign-in.
export function newBoardLevel(authMode: string, current?: string[] | string): Exclude<ViewLevel, "custom"> {
  const level = viewLevel(current);
  if (authMode === "none" || (authMode !== "required" && level === "public")) return "public";
  return level === "admin" || level === "custom" ? "admin" : "authenticated";
}

export function slugify(title: string): string {
  return title
    .normalize("NFD")
    .replace(/[\u0300-\u036f]/g, "")
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
}

// Tabs without an id get their position, which is the key their notes already use.
export function withTabIds<T extends { id?: string }>(tabs: T[]): T[] {
  return tabs.map((t, i) => (t.id ? t : { ...t, id: String(i) }));
}
