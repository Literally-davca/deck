import type { HealthState, Problem } from "./health";

export interface TileHealth {
  board: string;
  id: string;
  state: HealthState;
  problems: Problem[];
}

// Written by WidgetCard, read by WatchStrip. No extra requests: it reuses what the cards already load.
export const tileHealth = $state<Record<string, TileHealth>>({});
