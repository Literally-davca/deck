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
const UNMONITORED = new Set(["clock", "calendar", "search", "iframe", "action"]);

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
      for (const h of Array.isArray(body?.hosts) ? body.hosts : []) {
        if (!h.online) problems.push({ state: "bad", title: `Host “${h.name || h.id}” is offline`, hint: `Reported by ${name}.`, fixable: false });
      }
      for (const c of Array.isArray(body?.checks) ? body.checks : []) {
        if (String(c.status || "").toLowerCase() === "down") {
          problems.push({ state: "bad", title: `Check “${c.name || "check"}” is failing`, hint: `Reported by ${name}.`, fixable: false });
        }
      }
    }
  }

  if (problems.some((p) => p.state === "bad")) return { state: "bad", problems };
  if (problems.length) return { state: "warn", problems };
  return { state: monitored && !data ? "pending" : "ok", problems };
}
