export interface ThemePack {
  id: string;
  name: string;
  description: string;
  mode: "dark" | "light";
  accent: string;
  tokens: Record<string, string>;
}

export const THEME_PACKS: ThemePack[] = [
  {
    id: "compass-teal",
    name: "Compass Teal (Default)",
    description: "Moorage-sibling deep-water slate with crisp compass teal accent.",
    mode: "dark",
    accent: "#2CC5C0",
    tokens: {
      "--deep-water": "#0F1A1F",
      "--pier": "#16242A",
      "--pier-raised": "#1C2D34",
      "--compass": "#2CC5C0",
      "--compass-ink": "#062424",
    },
  },
  {
    id: "moorage-buoy",
    name: "Moorage Harbor",
    description: "Matches Moorage's signature warm buoy orange accent.",
    mode: "dark",
    accent: "#FF7A45",
    tokens: {
      "--deep-water": "#0F1A1F",
      "--pier": "#16242A",
      "--compass": "#FF7A45",
      "--compass-ink": "#2A1206",
      "--compass-wash": "rgba(255, 122, 69, 0.14)",
      "--compass-text": "#FF9A6E",
    },
  },
  {
    id: "nordic-slate",
    name: "Nordic Slate",
    description: "Cool neutral graphite surfaces with ice-blue focus accents.",
    mode: "dark",
    accent: "#60A5FA",
    tokens: {
      "--deep-water": "#111318",
      "--pier": "#191D24",
      "--pier-raised": "#212630",
      "--compass": "#60A5FA",
      "--compass-ink": "#07182E",
      "--compass-wash": "rgba(96, 165, 250, 0.14)",
    },
  },
  {
    id: "warm-sailcloth",
    name: "Warm Sailcloth",
    description: "Paper-warm light mode for bright daytime desks.",
    mode: "light",
    accent: "#0D7A76",
    tokens: {
      "--deep-water": "#F6F3EE",
      "--pier": "#FFFFFF",
      "--compass": "#2CC5C0",
      "--compass-ink": "#062424",
    },
  },
  {
    id: "high-contrast",
    name: "High Contrast",
    description: "Pure black canvas and crisp borders for maximum legibility.",
    mode: "dark",
    accent: "#38BDF8",
    tokens: {
      "--deep-water": "#000000",
      "--pier": "#0B0E11",
      "--rope": "rgba(255, 255, 255, 0.22)",
      "--compass": "#38BDF8",
      "--compass-ink": "#001420",
    },
  },
];
