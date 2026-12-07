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
