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

export interface PinnedLink {
  id: string;
  title: string;
  href: string;
  icon?: string;
}

export interface BootstrapResponse {
  initialized: boolean;
  needs_setup_token?: boolean;
  version: string;
  actor?: Actor;
  auth_mode?: string;
  oidc_enabled?: boolean;
  oidc_display_name?: string;
  oidc_auto_redirect?: boolean;
  oidc_hide_local?: boolean;
  passkeys_enabled?: boolean;
  theme?: ThemeConfig;
  revision?: string;
  read_only?: boolean;
  pinned_links?: PinnedLink[];
  ha_configured?: boolean;
  config_error?: { file: string; line?: number; column?: number; message: string };
}

export interface TabWidgetConfig {
  label: string;
  widget: WidgetConfig;
}

export interface WidgetConfig {
  type: string;
  url?: string;
  socket?: string;
  api_key?: string;
  username?: string;
  password?: string;
  token?: string;
  method?: string;
  refresh?: string;
  cadence?: string;
  source?: string;
  subreddits?: string[];
  allow_nsfw?: boolean;
  allow_viewers?: boolean;
  confirm?: boolean;
  confirm_text?: string;
  clear_secrets?: string[];
  options?: Record<string, unknown>;
  tabs?: TabWidgetConfig[];
  has_secrets?: boolean;
}

export interface ItemConfig {
  id: string;
  name: string;
  href?: string;
  icon?: string;
  icon_color?: string;
  style?: "card" | "button" | string;
  color?: string;
  description?: string;
  container?: string;
  ping?: string;
  hide_on_mobile?: boolean;
  min_w?: number;
  max_w?: number;
  min_h?: number;
  max_h?: number;
  w?: number;
  h?: number;
  x?: number;
  y?: number;
  discovered?: boolean;
  widget?: WidgetConfig;
}

export interface ContainerStatus {
  id: string;
  name: string;
  image?: string;
  state: string;
  status: string;
  source?: string;
  cpu_percent?: number;
  ram_mb?: number;
}

export interface GroupConfig {
  id?: string;
  name: string;
  collapsed?: boolean;
  w?: number;
  h?: number;
  cols?: number;
  items: ItemConfig[];
}

export interface CustomIconInfo {
  name: string;
  url: string;
  size: number;
  custom: boolean;
}

export interface OIDCSettingsPayload {
  revision: string;
  enabled: boolean;
  display_name: string;
  issuer: string;
  client_id: string;
  client_secret_ref: string;
  has_client_secret: boolean;
  redirect_url: string;
  groups_claim: string;
  allowed_groups: string[];
  admin_groups: string[];
  editor_groups: string[];
  ca_bundle: string;
  auto_redirect: boolean;
  hide_local: boolean;
}

export interface HASettingsPayload {
  revision: string;
  url: string;
  token_ref: string;
  has_token: boolean;
  ca_bundle: string;
}

export interface HAEntityOption {
  entity_id: string;
  name: string;
  state: string;
  domain: string;
  unit?: string;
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
  cols?: number;
  max_width?: string;
  row_height_px?: number;
  rows?: number;
  items?: ItemConfig[];
  groups: GroupConfig[];
  can_edit: boolean;
  kiosk: boolean;
  view_access?: string;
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
