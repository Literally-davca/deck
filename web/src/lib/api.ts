export interface Actor {
  subject: string;
  display_name?: string;
  role: string;
  groups?: string[];
  authenticated: boolean;
  auth_source?: string;
  kiosk_board?: string;
}

export interface ThemeConfig {
  preset?: "calm" | "dense" | "backdrop" | "";
  mode?: "dark" | "light" | "system" | "";
  pack?: string;
  accent?: string;
  radius?: string;
  backdrop?: string;
  low_power?: boolean;
  max_width?: string;
  tokens?: Record<string, string>;
}

export interface BootstrapResponse {
  initialized: boolean;
  needs_setup_token?: boolean;
  version: string;
  actor?: Actor;
  auth_mode?: string;
  oidc_enabled?: boolean;
  passkeys_enabled?: boolean;
  theme?: ThemeConfig;
  revision?: string;
  read_only?: boolean;
  config_error?: { file: string; line?: number; column?: number; message: string };
}

export interface WidgetConfig {
  type: string;
  url?: string;
  socket?: string;
  refresh?: string;
  cadence?: string;
  source?: string;
  subreddits?: string[];
  allow_nsfw?: boolean;
  options?: Record<string, unknown>;
  has_secrets?: boolean;
}

export interface ItemConfig {
  id: string;
  name: string;
  href?: string;
  icon?: string;
  description?: string;
  container?: string;
  ping?: string;
  w?: number;
  h?: number;
  x?: number;
  y?: number;
  discovered?: boolean;
  widget?: WidgetConfig;
}

export interface GroupConfig {
  id?: string;
  name: string;
  collapsed?: boolean;
  items: ItemConfig[];
}

export interface BoardSummary {
  slug: string;
  title: string;
  can_edit: boolean;
  kiosk?: boolean;
}

export interface BoardPayload {
  slug: string;
  title: string;
  groups: GroupConfig[];
  can_edit: boolean;
  kiosk: boolean;
  revision: string;
  read_only: boolean;
  source_file?: string;
  discovery_warning?: string;
}

export interface PersonalBookmark {
  id: string;
  title: string;
  href: string;
  icon?: string;
}

function getCSRFCookie(): string {
  const m = document.cookie.match(/(?:^|;\s*)deck_csrf=([^;]+)/);
  return m ? decodeURIComponent(m[1]) : "1";
}

export async function api<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  const method = (init.method || "GET").toUpperCase();
  if (method !== "GET" && method !== "HEAD") {
    headers.set("X-Deck-CSRF", getCSRFCookie());
    if (!(init.body instanceof FormData) && !headers.has("Content-Type")) {
      headers.set("Content-Type", "application/json");
    }
  }
  const res = await fetch(path, { ...init, headers, credentials: "same-origin" });
  if (res.status === 204) {
    return undefined as T;
  }
  const text = await res.text();
  let data: unknown = text;
  try {
    data = text ? JSON.parse(text) : {};
  } catch {
    // keep raw text
  }
  if (!res.ok) {
    const errMsg = typeof data === "object" && data && "error" in data ? String((data as { error: string }).error) : res.statusText;
    const err = new Error(errMsg || `HTTP ${res.status}`) as Error & { status?: number };
    err.status = res.status;
    throw err;
  }
  return data as T;
}
