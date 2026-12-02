import type { ItemConfig } from "./api";

export type TemplateCategory =
  | "all"
  | "link"
  | "homelab"
  | "ha-actions"
  | "system"
  | "feeds"
  | "fun";

export interface WidgetTemplate {
  id: string;
  name: string;
  category: Exclude<TemplateCategory, "all">;
  description: string;
  icon: string;
  iconColor?: string;
  style?: "card" | "button";
  w: number;
  h: number;
  widgetType: string; // "" for plain link
  defaultHref?: string;
  defaultWidgetURL?: string;
  defaultSecretHint?: string;
  defaultRefresh?: string;
  defaultOptions?: Record<string, unknown>;
  sampleData?: Record<string, unknown>;
}

export interface MemePreset {
  id: string;
  label: string;
  description: string;
  source: "xkcd" | "meme-api" | "lemmy" | "rss" | "json" | "local";
  url?: string;
  subreddits?: string[];
}

export const MEME_PRESETS: MemePreset[] = [
  {
    id: "xkcd",
    label: "XKCD (Verified SFW)",
    description: "Official xkcd.com JSON feed — geek & tech webcomics.",
    source: "xkcd",
  },
  {
    id: "meme-api-programmer",
    label: "Meme-API · r/ProgrammerHumor",
    description: "Popular developer humor via meme-api.com.",
    source: "meme-api",
    subreddits: ["ProgrammerHumor", "codinghumor"],
  },
  {
    id: "meme-api-homelab",
    label: "Meme-API · r/homelab & Linux",
    description: "Self-hosting, server racks & Linux memes.",
    source: "meme-api",
    subreddits: ["homelabmemes", "linuxmemes"],
  },
  {
    id: "meme-api-wholesome",
    label: "Meme-API · r/wholesomememes",
    description: "Light, SFW-friendly daily memes.",
    source: "meme-api",
    subreddits: ["wholesomememes", "memes"],
  },
  {
    id: "lemmy-prog",
    label: "Lemmy · programming.dev",
    description: "Federated community c/programmer_humor.",
    source: "lemmy",
    url: "https://programming.dev/c/programmer_humor",
  },
  {
    id: "lemmy-memes",
    label: "Lemmy · lemmy.world/c/memes",
    description: "Federated c/memes community feed.",
    source: "lemmy",
    url: "https://lemmy.world/c/memes",
  },
  {
    id: "commitstrip",
    label: "CommitStrip RSS",
    description: "Classic software engineering comic strip RSS feed.",
    source: "rss",
    url: "https://www.commitstrip.com/en/feed/",
  },
  {
    id: "custom-rss",
    label: "Custom RSS Image Feed",
    description: "Any RSS/Atom feed with <enclosure> or media images.",
    source: "rss",
    url: "",
  },
  {
    id: "custom-json",
    label: "Custom JSON API",
    description: "JSON endpoint returning { title, url / image }.",
    source: "json",
    url: "",
  },
  {
    id: "local",
    label: "Local Folder (/data/memes/)",
    description: "100% offline shuffle of images placed in /data/memes/.",
    source: "local",
  },
];

export const TEMPLATE_CATEGORIES: Array<{ id: TemplateCategory; label: string }> = [
  { id: "all", label: "All" },
  { id: "link", label: "Links" },
  { id: "ha-actions", label: "HA & Actions" },
  { id: "homelab", label: "Homelab & *arr" },
  { id: "system", label: "System & Docker" },
  { id: "feeds", label: "Feeds & Weather" },
  { id: "fun", label: "Fun & Addons" },
];

export const WIDGET_TEMPLATES: WidgetTemplate[] = [
  {
    id: "link",
    name: "Service Link",
    category: "link",
    description: "Clean bookmark tile with custom icon and subtitle.",
    icon: "homepage",
    w: 3,
    h: 1,
    widgetType: "",
    defaultHref: "https://example.lan",
  },
  {
    id: "home-assistant",
    name: "Home Assistant Entity",
    category: "ha-actions",
    description: "Live HA sensor, switch, light, or scene with 1-click toggle.",
    icon: "mdi:home-assistant",
    iconColor: "#41BDF5",
    style: "button",
    w: 3,
    h: 1,
    widgetType: "home-assistant",
    defaultRefresh: "10s",
    defaultOptions: { entity_id: "light.living_room", tap_action: "toggle" },
    sampleData: { entity_id: "light.living_room", state: "on", active: true, friendly_name: "Living Room", tap_action: "toggle" },
  },
  {
    id: "action-webhook",
    name: "Webhook Action Button",
    category: "ha-actions",
    description: "1-click HTTP POST/GET button for scripts, n8n, or Home Assistant webhooks.",
    icon: "mdi:webhook",
    iconColor: "#2CC5C0",
    style: "button",
    w: 3,
    h: 1,
    widgetType: "action",
    defaultWidgetURL: "https://n8n.lan/webhook/deploy",
    defaultSecretHint: "webhook_token",
    defaultOptions: { mode: "webhook", method: "POST", label: "Trigger" },
    sampleData: { mode: "webhook", label: "Trigger" },
  },
  {
    id: "action-wol",
    name: "Wake-on-LAN Button",
    category: "ha-actions",
    description: "Wake up a PC or NAS over LAN using a UDP magic packet.",
    icon: "mdi:power",
    iconColor: "#4CC38A",
    style: "button",
    w: 3,
    h: 1,
    widgetType: "action",
    defaultOptions: { mode: "wol", mac: "AA:BB:CC:DD:EE:FF", broadcast: "255.255.255.255", port: 9, label: "Wake PC" },
    sampleData: { mode: "wol", label: "Wake PC" },
  },
  {
    id: "pihole",
    name: "Pi-hole DNS",
    category: "homelab",
    description: "Queries, blocked count, and block percentage.",
    icon: "pi-hole",
    w: 4,
    h: 2,
    widgetType: "pihole",
    defaultHref: "http://pi.hole/admin",
    defaultWidgetURL: "http://10.0.0.2",
    defaultSecretHint: "pihole_key",
    sampleData: { metrics: [{ label: "Queries", value: "14,820" }, { label: "Blocked", value: "3,412" }, { label: "Percent", value: "23.0", unit: "%" }] },
  },
  {
    id: "adguard",
    name: "AdGuard Home",
    category: "homelab",
    description: "DNS queries, blocked filtering & latency.",
    icon: "adguard-home",
    w: 4,
    h: 2,
    widgetType: "adguard",
    defaultHref: "http://adguard.lan",
    defaultWidgetURL: "http://10.0.0.3",
    defaultSecretHint: "adguard_pass",
    sampleData: { metrics: [{ label: "Queries", value: "9,410" }, { label: "Blocked", value: "1,850" }, { label: "Latency", value: "0.012", unit: "s" }] },
  },
  {
    id: "uptimekuma",
    name: "Uptime Kuma",
    category: "homelab",
    description: "Active monitor count from public status page.",
    icon: "uptime-kuma",
    w: 4,
    h: 1,
    widgetType: "uptimekuma",
    defaultHref: "https://status.lan",
    defaultWidgetURL: "http://uptime-kuma:3001",
    sampleData: { metrics: [{ label: "Monitors", value: "18" }] },
  },
  {
    id: "sonarr",
    name: "Sonarr",
    category: "homelab",
    description: "Queue count, warnings, and errors.",
    icon: "sonarr",
    w: 4,
    h: 2,
    widgetType: "sonarr",
    defaultHref: "http://sonarr.lan",
    defaultWidgetURL: "http://sonarr:8989",
    defaultSecretHint: "sonarr_key",
    sampleData: { metrics: [{ label: "Queue", value: "2" }, { label: "Warnings", value: "0" }, { label: "Errors", value: "0" }] },
  },
  {
    id: "radarr",
    name: "Radarr",
    category: "homelab",
    description: "Movie queue count, warnings, and errors.",
    icon: "radarr",
    w: 4,
    h: 2,
    widgetType: "radarr",
    defaultHref: "http://radarr.lan",
    defaultWidgetURL: "http://radarr:7878",
    defaultSecretHint: "radarr_key",
    sampleData: { metrics: [{ label: "Queue", value: "1" }, { label: "Warnings", value: "0" }, { label: "Errors", value: "0" }] },
  },
  {
    id: "jellyfin",
    name: "Jellyfin",
    category: "homelab",
    description: "Media server name & running version.",
    icon: "jellyfin",
    w: 4,
    h: 2,
    widgetType: "jellyfin",
    defaultHref: "http://jellyfin.lan",
    defaultWidgetURL: "http://jellyfin:8096",
    defaultSecretHint: "jellyfin_token",
    sampleData: { metrics: [{ label: "Server", value: "HomeMedia" }, { label: "Version", value: "10.10.3" }] },
  },
  {
    id: "plex",
    name: "Plex Media Server",
    category: "homelab",
    description: "Live active Plex streams count.",
    icon: "plex",
    w: 4,
    h: 1,
    widgetType: "plex",
    defaultHref: "http://plex.lan:32400",
    defaultWidgetURL: "http://plex:32400",
    defaultSecretHint: "plex_token",
    sampleData: { metrics: [{ label: "Streams", value: "2" }] },
  },
  {
    id: "moorage",
    name: "Moorage Summary",
    category: "system",
    description: "Hosts online, running stacks & pending updates.",
    icon: "docker",
    w: 4,
    h: 2,
    widgetType: "moorage",
    defaultHref: "http://moorage.lan",
    defaultWidgetURL: "http://moorage:8080",
    defaultSecretHint: "moorage_token",
    sampleData: { summary: { hostsOnline: 3, hostsTotal: 3, stacksRunning: 14, stacksTotal: 14, updatesAvailable: 1 } },
  },
  {
    id: "server-stats",
    name: "Host Server Stats",
    category: "system",
    description: "Local host CPU, RAM, and disk utilization.",
    icon: "mdi:server",
    iconColor: "#2CC5C0",
    w: 4,
    h: 2,
    widgetType: "server-stats",
    defaultRefresh: "15s",
    sampleData: { cpu_percent: 14, ram_percent: 42, disk_percent: 58 },
  },
  {
    id: "docker-containers",
    name: "Docker Containers",
    category: "system",
    description: "Live container list from read-only Docker socket.",
    icon: "docker",
    w: 6,
    h: 2,
    widgetType: "docker-containers",
    sampleData: {
      items: [
        { name: "deck", state: "running" },
        { name: "traefik", state: "running" },
        { name: "adguard", state: "running" },
      ],
    },
  },
  {
    id: "ping",
    name: "HTTP Ping Check",
    category: "system",
    description: "Endpoint Up/Down health dot with latency ms.",
    icon: "mdi:pulse",
    iconColor: "#4CC38A",
    w: 3,
    h: 1,
    widgetType: "ping",
    defaultHref: "https://example.lan",
    defaultWidgetURL: "https://example.lan",
    sampleData: { up: true, latency_ms: 18, status: 200 },
  },
  {
    id: "prometheus",
    name: "Prometheus Query",
    category: "system",
    description: "Evaluate a PromQL instant query safely server-side.",
    icon: "prometheus",
    w: 4,
    h: 2,
    widgetType: "prometheus",
    defaultWidgetURL: "http://prometheus:9090",
    defaultOptions: { query: "up" },
    sampleData: { metrics: [{ label: "Status", value: "success" }, { label: "Value", value: "1" }] },
  },
  {
    id: "http-json",
    name: "Custom JSON API",
    category: "system",
    description: "Extract custom GJSON metrics from any REST endpoint.",
    icon: "mdi:code-json",
    w: 4,
    h: 2,
    widgetType: "http-json",
    defaultWidgetURL: "https://api.example.lan/status",
    sampleData: { metrics: [{ label: "Status", value: "OK" }, { label: "Latency", value: "12", unit: "ms" }] },
  },
  {
    id: "weather",
    name: "Weather Forecast",
    category: "feeds",
    description: "Current temperature & wind via Open-Meteo (no key needed).",
    icon: "mdi:weather-partly-cloudy",
    iconColor: "#F5C451",
    w: 3,
    h: 1,
    widgetType: "weather",
    defaultOptions: { location: "Prague", lat: "50.0755", lon: "14.4378" },
    sampleData: { location: "Prague", current: { temperature_2m: 19, wind_speed_10m: 11 } },
  },
  {
    id: "rss",
    name: "RSS / Atom Reader",
    category: "feeds",
    description: "Latest entries with ETag caching.",
    icon: "mdi:rss",
    iconColor: "#FF7A45",
    w: 4,
    h: 2,
    widgetType: "rss",
    defaultWidgetURL: "https://hnrss.org/frontpage",
    sampleData: {
      items: [
        { title: "Self-hosting on Raspberry Pi 5", link: "#" },
        { title: "Deck dashboard release notes", link: "#" },
      ],
    },
  },
  {
    id: "releases",
    name: "GitHub Releases",
    category: "feeds",
    description: "Track latest release tags for any owner/repo.",
    icon: "github",
    w: 4,
    h: 2,
    widgetType: "releases",
    defaultOptions: { repo: "Literally-davca/deck" },
    sampleData: { releases: [{ tag_name: "v0.1.0", html_url: "#" }] },
  },
  {
    id: "search",
    name: "Quick Web Search",
    category: "feeds",
    description: "Inline search box opening DuckDuckGo, SearXNG, or Google.",
    icon: "searxng",
    w: 6,
    h: 1,
    widgetType: "search",
    defaultOptions: { engine: "https://duckduckgo.com/?q=", placeholder: "Search the web..." },
    sampleData: { engine: "https://duckduckgo.com/?q=", placeholder: "Search the web..." },
  },
  {
    id: "calendar",
    name: "Today / Calendar",
    category: "feeds",
    description: "Minimal date badge card.",
    icon: "mdi:calendar-today",
    w: 3,
    h: 1,
    widgetType: "calendar",
    defaultOptions: { label: "Today" },
    sampleData: { today: new Date().toISOString().slice(0, 10), note: "Today" },
  },
  {
    id: "meme",
    name: "Meme a Day / Hour",
    category: "fun",
    description: "Verified XKCD, Meme-API, Lemmy, RSS, or offline local memes.",
    icon: "mdi:emoticon-cool-outline",
    iconColor: "#F5C451",
    w: 4,
    h: 2,
    widgetType: "meme",
    defaultOptions: { preset: "xkcd" },
    sampleData: { title: "XKCD / Tech Meme Preview", source: "xkcd", image_url: "" },
  },
  {
    id: "iframe",
    name: "Iframe / Addon Panel",
    category: "fun",
    description: "Embed Grafana, local tools, or HA addon UIs directly in a tile.",
    icon: "mdi:application-brackets-outline",
    iconColor: "#4DA3FF",
    w: 6,
    h: 3,
    widgetType: "iframe",
    defaultWidgetURL: "https://grafana.lan/d/homelab",
    defaultOptions: { height_px: 260 },
    sampleData: { url: "https://grafana.lan/d/homelab", height_px: 220 },
  },
];

export const CURATED_DASHBOARD_ICONS = [
  "home-assistant", "pi-hole", "adguard-home", "docker", "portainer", "traefik", "nginx",
  "jellyfin", "plex", "emby", "sonarr", "radarr", "lidarr", "prowlarr", "bazarr", "overseerr",
  "qbittorrent", "sabnzbd", "grafana", "prometheus", "uptime-kuma", "authentik", "authelia",
  "keycloak", "pocket-id", "nextcloud", "immich", "paperless-ngx", "vaultwarden", "tailscale",
  "wireguard", "proxmox", "truenas", "synology", "unraid", "gitea", "github", "gitlab",
  "n8n", "node-red", "zigbee2mqtt", "frigate", "esphome", "searxng", "homepage",
];

export const CURATED_MDI_ICONS = [
  "mdi:home-assistant", "mdi:lightbulb", "mdi:lightbulb-group", "mdi:lamp", "mdi:power",
  "mdi:power-plug", "mdi:toggle-switch", "mdi:thermometer", "mdi:water-percent",
  "mdi:weather-partly-cloudy", "mdi:weather-sunny", "mdi:fan", "mdi:air-conditioner",
  "mdi:garage", "mdi:lock", "mdi:lock-open", "mdi:cctv", "mdi:motion-sensor",
  "mdi:speaker", "mdi:television", "mdi:play", "mdi:pause", "mdi:music",
  "mdi:server", "mdi:server-network", "mdi:nas", "mdi:cpu-64-bit", "mdi:memory",
  "mdi:harddisk", "mdi:lan", "mdi:wifi", "mdi:shield-check", "mdi:webhook",
  "mdi:script-text", "mdi:robot", "mdi:cog", "mdi:wrench", "mdi:pulse",
  "mdi:chart-line", "mdi:rss", "mdi:calendar-today", "mdi:magnify",
  "mdi:application-brackets-outline", "mdi:code-json", "mdi:emoticon-cool-outline",
  "mdi:bookmark", "mdi:star", "mdi:rocket-launch",
];

export const COMMON_EMOJIS = [
  "🏠", "💡", "🌡️", "🔌", "⚡", "🖥️", "🐳", "🛡️", "🎬", "🎵",
  "📷", "🔒", "🔑", "📡", "☁️", "📰", "🚀", "😂", "🤖", "🔧",
  "📊", "🌐", "📦", "🔥",
];

export const COLOR_SWATCHES = [
  "#2CC5C0", "#41BDF5", "#4CC38A", "#F5C451", "#FF7A45", "#F2555A", "#A78BFA", "#EC4899",
];

export function sampleDataForWidget(item: ItemConfig): Record<string, unknown> | null {
  if (!item.widget) return null;
  const tpl = WIDGET_TEMPLATES.find((t) => t.widgetType === item.widget?.type);
  return tpl?.sampleData ? structuredClone(tpl.sampleData) : { metrics: [{ label: "Status", value: "Ready" }] };
}
