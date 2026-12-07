// Turns raw widget results into plain-language problems. Pure, tested by web/tests/health.test.mjs.

export type HealthState = "pending" | "ok" | "warn" | "bad";

export interface Problem {
  state: "warn" | "bad";
  title: string;
  hint: string;
  /** true when changing the tile's settings is the likely fix */
  fixable: boolean;
}

export interface ErrorText {
  title: string;
  hint: string;
  fixable: boolean;
}

// Order matters: the first matching rule wins.
const ERROR_RULES: Array<[RegExp, ErrorText]> = [
  [
    /rate limit/i,
    { title: "GitHub rate limit reached", hint: "Add a token in the tile settings, or refresh less often.", fixable: true },
  ],
  [
    /unsupported widget type/i,
    { title: "This widget type isn't supported", hint: "Pick another type in the tile settings.", fixable: true },
  ],
  [
    /x509|certificate|tls:/i,
    { title: "Certificate problem", hint: "The service's TLS certificate isn't trusted.", fixable: true },
  ],
  [
    /\b40[13]\b|unauthori[sz]ed|forbidden|(invalid|bad|wrong).{0,20}(token|key|password|credential)|auth(entication)? failed|login failed/i,
    { title: "Sign-in was rejected", hint: "Check the API key or password.", fixable: true },
  ],
  [
    /connection refused|no such host|lookup failed|no route to host|unreachable|timeout|timed out|deadline exceeded|dial |EOF|connection reset|failed to fetch/i,
    { title: "Can't reach the service", hint: "Check that it's running and that Deck can reach its address.", fixable: true },
  ],
  [
    /\b404\b/,
    { title: "Wrong address", hint: "The server answered, but there's no API at this path.", fixable: true },
  ],
  [
    /HTTP 5\d\d/i,
    { title: "The service returned an error", hint: "It's reachable but failing. Check its logs.", fixable: false },
  ],
  [
    /required|missing|not configured|no .{0,20}(url|token|key) /i,
    { title: "Setup isn't finished", hint: "A required setting is missing.", fixable: true },
  ],
];

export function describeError(raw: string): ErrorText {
  for (const [re, text] of ERROR_RULES) {
    if (re.test(raw)) return text;
  }
  return { title: "Couldn't load data", hint: "See the technical details.", fixable: false };
}

// Widgets with no upstream that could be "down".
const UNMONITORED = new Set(["clock", "calendar", "notes", "search", "iframe", "action"]);

export function isMonitored(widgetType: string | undefined): boolean {
  return Boolean(widgetType) && !UNMONITORED.has(widgetType as string);
}

export interface HealthInput {
  name: string;
  widgetType?: string;
  data: Record<string, any> | null;
  error: string;
  stale: boolean;
  container?: { name: string; state: string } | null;
}

// Moorage reports "down" for anything not up; monitorStatus tells a real failure from paused etc.
export function failingChecks(checks: unknown): Array<Record<string, any>> {
  if (!Array.isArray(checks)) return [];
  return checks.filter((c) => String(c.monitorStatus || c.status || "").toLowerCase() === "down");
}

export function assessTile(input: HealthInput): { state: HealthState; problems: Problem[] } {
  const { name, data, error, stale, container } = input;
  const problems: Problem[] = [];
  let widgetType = input.widgetType;
  let body = data;
  let err = error;

  if (container && container.state !== "running") {
    problems.push({ state: "bad", title: `${name} is stopped`, hint: `Container “${container.name}” is ${container.state}.`, fixable: false });
  }

  if (widgetType === "tabs" && data) {
    widgetType = String(data.tab_type || "");
    body = (data.tab_data as Record<string, any>) || null;
    if (data.tab_error) {
      err = String(data.tab_error);
      body = null;
    }
  }

  const monitored = isMonitored(input.widgetType);
  if (monitored) {
    if (err && !body) {
      const e = describeError(err);
      problems.push({ state: "warn", title: `${name}: ${e.title.charAt(0).toLowerCase()}${e.title.slice(1)}`, hint: e.hint, fixable: e.fixable });
    } else if (stale) {
      problems.push({ state: "warn", title: `${name} isn't responding`, hint: "Showing the last data Deck received.", fixable: false });
    }
    if (widgetType === "ping" && body?.up === false) {
      problems.push({ state: "bad", title: `${name} is down`, hint: "It didn't answer the ping.", fixable: false });
    }
    if (widgetType === "beszel" && Array.isArray(body?.systems)) {
      for (const sys of body.systems) {
        if (sys.status === "down") problems.push({ state: "bad", title: `Server “${sys.name}” is down`, hint: `Reported by ${name}.`, fixable: false });
      }
    }
    if (widgetType === "moorage") {
      const hosts = Array.isArray(body?.hosts) ? body.hosts : [];
      for (const h of hosts) {
        if (!h.online) problems.push({ state: "bad", title: `Host “${h.name || h.id}” is offline`, hint: `Reported by ${name}.`, fixable: false });
      }
      for (const c of failingChecks(body?.checks)) {
        problems.push({ state: "bad", title: `Check “${c.name || "check"}” is failing`, hint: `Reported by ${name}.`, fixable: false });
      }
      const stacks = Array.isArray(body?.stacks) ? body.stacks : [];
      const distinctHosts = new Set(
        stacks
          .map((s: Record<string, any>) => String(s?.hostName || "").trim())
          .filter(Boolean),
      );
      const multiHost = hosts.length > 1 || distinctHosts.size > 1;
      for (const st of stacks) {
        const low = String(st?.state || "").trim().toLowerCase();
        if (low === "partial" || low === "degraded" || low === "error") {
          const stackName = String(st?.name || "stack").trim() || "stack";
          const hostName = String(st?.hostName || "").trim();
          const label = multiHost && hostName ? `${hostName}/${stackName}` : stackName;
          problems.push({
            state: low === "partial" ? "warn" : "bad",
            title: `Stack “${label}” is ${low}`,
            hint: `Reported by ${name}.`,
            fixable: false,
          });
        }
      }
    }
    if (widgetType === "certificate-expiry" && body) {
      const warnDays = typeof body.warn_days === "number" ? body.warn_days : 30;
      const critDays = typeof body.crit_days === "number" ? body.crit_days : 7;
      for (const t of Array.isArray(body.targets) ? body.targets : []) {
        const label = String(t?.label || t?.host || "certificate");
        const days = typeof t?.days_left === "number" ? t.days_left : Number(t?.days_left);
        if (!t?.ok) {
          const expired = !t?.error && Number.isFinite(days) && days <= 0;
          problems.push({
            state: "bad",
            title: expired ? `Certificate “${label}” has expired` : `Certificate “${label}” check failed`,
            hint: t?.error ? String(t.error) : `Reported by ${name}.`,
            fixable: false,
          });
        } else if (Number.isFinite(days) && days <= critDays) {
          problems.push({
            state: "bad",
            title: days <= 0 ? `Certificate “${label}” has expired` : `Certificate “${label}” expires in ${days}d`,
            hint: `Critical threshold is ${critDays} days. Reported by ${name}.`,
            fixable: false,
          });
        } else if (Number.isFinite(days) && days <= warnDays) {
          problems.push({
            state: "warn",
            title: `Certificate “${label}” expires in ${days}d`,
            hint: `Warning threshold is ${warnDays} days. Reported by ${name}.`,
            fixable: false,
          });
        }
      }
    }
    if (widgetType === "ups-nut" && body) {
      const upsName = String(body.ups || name);
      const flags = new Set(
        String(body.status || "")
          .trim()
          .toUpperCase()
          .split(/\s+/)
          .filter(Boolean),
      );
      const hasBadFlag = flags.has("LB") || flags.has("FSD") || flags.has("RB");
      if (hasBadFlag) {
        const reason = flags.has("FSD")
          ? "forced shutdown"
          : flags.has("LB")
            ? "low battery"
            : "replace battery";
        problems.push({
          state: "bad",
          title: `UPS “${upsName}” reports ${reason}`,
          hint: `Status: ${body.status_label || body.status}. Reported by ${name}.`,
          fixable: false,
        });
      } else if (flags.has("OB")) {
        problems.push({
          state: "warn",
          title: `UPS “${upsName}” is on battery`,
          hint: `Running on battery power. Reported by ${name}.`,
          fixable: false,
        });
      }
      const warnBattery = typeof body.warn_battery === "number" ? body.warn_battery : 20;
      if (
        !hasBadFlag &&
        typeof body.battery_charge === "number" &&
        Number.isFinite(body.battery_charge) &&
        body.battery_charge <= warnBattery
      ) {
        problems.push({
          state: "warn",
          title: `UPS “${upsName}” battery is at ${body.battery_charge}%`,
          hint: `Battery charge is at or below ${warnBattery}%. Reported by ${name}.`,
          fixable: false,
        });
      }
    }
    if (widgetType === "truenas" && body) {
      const pools = Array.isArray(body.pools) ? body.pools : [];
      for (const pool of pools) {
        const poolName = String(pool?.name || "pool");
        const poolStatus = String(pool?.status || "").trim().toUpperCase();
        if ((poolStatus && poolStatus !== "ONLINE") || pool?.healthy === false) {
          problems.push({
            state: "bad",
            title: `Pool “${poolName}” is ${poolStatus || "unhealthy"}`,
            hint: `Reported by ${name}.`,
            fixable: false,
          });
        } else if (typeof pool?.usage_pct === "number" && pool.usage_pct >= 90) {
          problems.push({
            state: "warn",
            title: `Pool “${poolName}” is ${pool.usage_pct}% full`,
            hint: `Pool capacity is at or above 90%. Reported by ${name}.`,
            fixable: false,
          });
        }
      }
      if (pools.length === 0 && typeof body.unhealthy_pools === "number" && body.unhealthy_pools > 0) {
        problems.push({
          state: "bad",
          title: `${body.unhealthy_pools} TrueNAS pool${body.unhealthy_pools === 1 ? "" : "s"} unhealthy`,
          hint: `Reported by ${name}.`,
          fixable: false,
        });
      }
      const alerts = Array.isArray(body.alerts) ? body.alerts : [];
      for (const alert of alerts) {
        const lvl = String(alert?.level || "").trim().toUpperCase();
        if (lvl === "CRITICAL" || lvl === "ALERT" || lvl === "EMERGENCY") {
          problems.push({
            state: "bad",
            title: `TrueNAS ${lvl.toLowerCase()} alert`,
            hint: String(alert?.message || `Reported by ${name}.`),
            fixable: false,
          });
        } else if (lvl === "WARNING") {
          problems.push({
            state: "warn",
            title: "TrueNAS warning alert",
            hint: String(alert?.message || `Reported by ${name}.`),
            fixable: false,
          });
        }
      }
      if (alerts.length === 0 && typeof body.critical_alerts === "number" && body.critical_alerts > 0) {
        problems.push({
          state: "bad",
          title: `${body.critical_alerts} critical TrueNAS alert${body.critical_alerts === 1 ? "" : "s"}`,
          hint: `Reported by ${name}.`,
          fixable: false,
        });
      } else if (alerts.length === 0 && typeof body.warning_alerts === "number" && body.warning_alerts > 0) {
        problems.push({
          state: "warn",
          title: `${body.warning_alerts} TrueNAS warning alert${body.warning_alerts === 1 ? "" : "s"}`,
          hint: `Reported by ${name}.`,
          fixable: false,
        });
      }
    }
    if ((widgetType === "proxmox-backup-server" || widgetType === "pbs") && body) {
      if (typeof body.failed_tasks_24h === "number" && body.failed_tasks_24h > 0) {
        problems.push({
          state: "bad",
          title: `${body.failed_tasks_24h} failed PBS task${body.failed_tasks_24h === 1 ? "" : "s"} in 24h`,
          hint: `Reported by ${name}.`,
          fixable: false,
        });
      }
      const datastores = Array.isArray(body.datastores) ? body.datastores : [];
      let sawThreshold = false;
      for (const ds of datastores) {
        const dsName = String(ds?.name || "datastore");
        const pct = typeof ds?.usage_pct === "number" ? ds.usage_pct : NaN;
        if (!Number.isFinite(pct)) continue;
        if (pct >= 95) {
          sawThreshold = true;
          problems.push({
            state: "bad",
            title: `Datastore “${dsName}” is ${pct}% full`,
            hint: `Datastore usage is at or above 95%. Reported by ${name}.`,
            fixable: false,
          });
        } else if (pct >= 85) {
          sawThreshold = true;
          problems.push({
            state: "warn",
            title: `Datastore “${dsName}” is ${pct}% full`,
            hint: `Datastore usage is at or above 85%. Reported by ${name}.`,
            fixable: false,
          });
        }
      }
      if (!sawThreshold && typeof body.max_usage_pct === "number" && Number.isFinite(body.max_usage_pct)) {
        if (body.max_usage_pct >= 95) {
          problems.push({
            state: "bad",
            title: `PBS datastore is ${body.max_usage_pct}% full`,
            hint: `Datastore usage is at or above 95%. Reported by ${name}.`,
            fixable: false,
          });
        } else if (body.max_usage_pct >= 85) {
          problems.push({
            state: "warn",
            title: `PBS datastore is ${body.max_usage_pct}% full`,
            hint: `Datastore usage is at or above 85%. Reported by ${name}.`,
            fixable: false,
          });
        }
      }
    }
    if (widgetType === "syncthing" && body) {
      const folders = Array.isArray(body.folders) ? body.folders : [];
      let sawError = false;
      let sawOutOfSync = false;
      for (const f of folders) {
        const st = String(f?.state || "").trim().toLowerCase();
        const label = String(f?.label || f?.id || "folder");
        if (st === "error") {
          sawError = true;
          problems.push({
            state: "bad",
            title: `Folder “${label}” has sync error`,
            hint: f?.error ? String(f.error) : `Reported by ${name}.`,
            fixable: false,
          });
        } else if (st === "out-of-sync") {
          sawOutOfSync = true;
          problems.push({
            state: "warn",
            title: `Folder “${label}” is out of sync`,
            hint: `Reported by ${name}.`,
            fixable: false,
          });
        }
      }
      if (!sawError && typeof body.folders_error === "number" && body.folders_error > 0) {
        problems.push({
          state: "bad",
          title: `${body.folders_error} Syncthing folder error${body.folders_error === 1 ? "" : "s"}`,
          hint: `Reported by ${name}.`,
          fixable: false,
        });
      }
      if (!sawOutOfSync && typeof body.folders_out_of_sync === "number" && body.folders_out_of_sync > 0) {
        problems.push({
          state: "warn",
          title: `${body.folders_out_of_sync} Syncthing folder${body.folders_out_of_sync === 1 ? "" : "s"} out of sync`,
          hint: `Reported by ${name}.`,
          fixable: false,
        });
      }
    }
    if (widgetType === "crowdsec" && body) {
      const threshold = typeof body.warn_threshold === "number" ? body.warn_threshold : 0;
      const activeBans = typeof body.active_bans === "number" ? body.active_bans : 0;
      const alerts24h = typeof body.alerts_24h === "number" ? body.alerts_24h : 0;
      if (threshold > 0 && (activeBans > threshold || alerts24h > threshold)) {
        problems.push({
          state: "warn",
          title: `${name}: security activity above threshold`,
          hint: `${activeBans} active bans, ${alerts24h} alerts in 24h (threshold ${threshold}).`,
          fixable: false,
        });
      }
    }
    if (widgetType === "status-matrix" && body) {
      for (const t of Array.isArray(body.targets) ? body.targets : []) {
        if (!t?.up) {
          const targetName = String(t?.name || t?.url || "target");
          problems.push({
            state: "bad",
            title: `Target “${targetName}” is down`,
            hint: t?.error ? String(t.error) : `Reported by ${name}.`,
            fixable: false,
          });
        }
      }
    }
    if (widgetType === "authentik" && body) {
      for (const op of Array.isArray(body.outposts) ? body.outposts : []) {
        if (op?.healthy === false) {
          const opName = String(op?.name || "outpost");
          problems.push({
            state: "bad",
            title: `Outpost “${opName}” is unhealthy`,
            hint: `Reported by ${name}.`,
            fixable: false,
          });
        }
      }
      const warnFailed = typeof body.warn_failed_logins === "number" ? body.warn_failed_logins : 0;
      const failedLogins = typeof body.failed_logins_24h === "number" ? body.failed_logins_24h : 0;
      if (warnFailed > 0 && failedLogins > warnFailed) {
        problems.push({
          state: "warn",
          title: `${failedLogins} failed logins in 24h`,
          hint: `Exceeds warning threshold of ${warnFailed}. Reported by ${name}.`,
          fixable: false,
        });
      }
    }
  }

  if (problems.some((p) => p.state === "bad")) return { state: "bad", problems };
  if (problems.length) return { state: "warn", problems };
  return { state: monitored && !data ? "pending" : "ok", problems };
}

// A tile that is still checking keeps its last warning (also across a page reload) until a new
// answer replaces it. Only warnings are kept: a remembered "ok" would claim something unchecked.
export function keepWhileChecking(
  key: string,
  health: ReturnType<typeof assessTile>,
  store: Pick<Storage, "getItem" | "setItem" | "removeItem"> | undefined = globalThis.sessionStorage,
): ReturnType<typeof assessTile> {
  const k = `deck.health.${key}`;
  try {
    if (health.state === "pending") return JSON.parse(store?.getItem(k) || "null") || health;
    if (health.problems.length) store?.setItem(k, JSON.stringify(health));
    else store?.removeItem(k);
  } catch {
    // storage blocked or full: show what we know now
  }
  return health;
}
