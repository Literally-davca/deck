// Run: node --test web/tests/health.test.mjs   (Node 22.18+ strips the TypeScript types)
import test from "node:test";
import assert from "node:assert/strict";
import { assessTile, describeError, isMonitored, keepWhileChecking } from "../src/lib/health.ts";

const base = { name: "Paperless", widgetType: "paperless", data: null, error: "", stale: false };

test("errors read as plain language", () => {
  assert.equal(describeError("upstream returned HTTP 401").title, "Sign-in was rejected");
  assert.equal(describeError('Get "http://x": dial tcp 10.0.0.1:80: connect: connection refused').title, "Can't reach the service");
  assert.equal(describeError("x509: certificate signed by unknown authority").title, "Certificate problem");
  assert.equal(describeError("Proxmox HTTP 502").title, "The service returned an error");
  assert.equal(describeError('unsupported widget type "foo"').title, "This widget type isn't supported");
  assert.equal(describeError("something odd").fixable, false);
});

test("tile state", () => {
  assert.equal(assessTile(base).state, "pending");
  assert.equal(assessTile({ ...base, data: { metrics: [] } }).state, "ok");
  assert.equal(assessTile({ ...base, error: "HTTP 403" }).problems[0].title, "Paperless: sign-in was rejected");
  assert.equal(assessTile({ ...base, data: { metrics: [] }, stale: true }).state, "warn");
  const fleet = assessTile({ ...base, name: "Fleet", widgetType: "beszel", data: { systems: [{ name: "nas", status: "up" }, { name: "edge", status: "down" }, { name: "off", status: "paused" }] } });
  assert.deepEqual(fleet.problems.map((p) => p.title), ["Server “edge” is down"]);
  const tabs = assessTile({ ...base, widgetType: "tabs", data: { tab_type: "ping", tab_data: { up: false } } });
  assert.equal(tabs.state, "bad");
  // a sleeping Wake-on-LAN target and a calendar are not problems
  assert.equal(assessTile({ ...base, widgetType: "action", data: { online: false } }).problems.length, 0);
  assert.equal(assessTile({ ...base, widgetType: undefined, container: { name: "gitea", state: "exited" } }).state, "bad");
});

test("a paused Moorage check is not a failure", () => {
  const checks = [
    { name: "web", status: "down", monitorStatus: "down" },
    { name: "old", status: "down", monitorStatus: "paused" },
    { name: "legacy", status: "down" },
  ];
  const res = assessTile({ ...base, widgetType: "moorage", data: { hosts: [], checks } });
  assert.deepEqual(res.problems.map((p) => p.title), ["Check “web” is failing", "Check “legacy” is failing"]);
});

test("a warning stays while the tile checks again and goes when the answer is fine", () => {
  const map = new Map();
  const store = { getItem: (k) => map.get(k) ?? null, setItem: (k, v) => map.set(k, v), removeItem: (k) => map.delete(k) };
  const warn = assessTile({ ...base, error: "upstream returned HTTP 401" });
  const checking = assessTile(base);
  keepWhileChecking("main/a", warn, store);
  assert.equal(keepWhileChecking("main/a", checking, store).problems[0].title, warn.problems[0].title);
  keepWhileChecking("main/a", assessTile({ ...base, data: {} }), store);
  assert.equal(keepWhileChecking("main/a", checking, store).state, "pending");
});

test("moorage problem stacks, multi-host disambiguation, and ignored states", () => {
  const singleHost = assessTile({
    name: "Moorage",
    widgetType: "moorage",
    data: {
      hosts: [{ id: "h1", name: "nas", online: true }],
      checks: [],
      stacks: [
        { hostName: "nas", name: "media", state: "Partial", updateAvailable: false },
        { hostName: "nas", name: "auth", state: "DEGRADED", updateAvailable: true },
        { hostName: "nas", name: "backup", state: "error", updateAvailable: false },
        { hostName: "nas", name: "archive", state: "stopped", updateAvailable: true },
        { hostName: "nas", name: "proxy", state: "running", updateAvailable: true },
      ],
    },
    error: "",
    stale: false,
  });
  assert.equal(singleHost.state, "bad");
  assert.deepEqual(
    singleHost.problems.map((p) => ({ state: p.state, title: p.title, hint: p.hint })),
    [
      { state: "warn", title: "Stack “media” is partial", hint: "Reported by Moorage." },
      { state: "bad", title: "Stack “auth” is degraded", hint: "Reported by Moorage." },
      { state: "bad", title: "Stack “backup” is error", hint: "Reported by Moorage." },
    ],
  );

  // Multiple hosts in body.hosts triggers hostName/name prefixing
  const multiHost = assessTile({
    name: "Moorage",
    widgetType: "moorage",
    data: {
      hosts: [
        { id: "h1", name: "nas", online: true },
        { id: "h2", name: "vps", online: true },
      ],
      checks: [],
      stacks: [{ hostName: "vps", name: "caddy", state: "partial", updateAvailable: false }],
    },
    error: "",
    stale: false,
  });
  assert.equal(multiHost.state, "warn");
  assert.deepEqual(multiHost.problems.map((p) => p.title), ["Stack “vps/caddy” is partial"]);

  // Multiple distinct hostName values in stacks triggers disambiguation even if hosts array is empty
  const multiStackHosts = assessTile({
    name: "Moorage",
    widgetType: "moorage",
    data: {
      hosts: [],
      checks: [],
      stacks: [
        { hostName: "node-a", name: "web", state: "running", updateAvailable: false },
        { hostName: "node-b", name: "db", state: "degraded", updateAvailable: false },
      ],
    },
    error: "",
    stale: false,
  });
  assert.equal(multiStackHosts.state, "bad");
  assert.deepEqual(multiStackHosts.problems.map((p) => p.title), ["Stack “node-b/db” is degraded"]);

  // Stopped & updateAvailable alone do not trigger Needs attention
  const benign = assessTile({
    name: "Moorage",
    widgetType: "moorage",
    data: {
      hosts: [{ id: "h1", name: "nas", online: true }],
      checks: [],
      stacks: [
        { hostName: "nas", name: "old", state: "stopped", updateAvailable: false },
        { hostName: "nas", name: "plex", state: "running", updateAvailable: true },
      ],
    },
    error: "",
    stale: false,
  });
  assert.equal(benign.state, "ok");
  assert.equal(benign.problems.length, 0);
});

test("certificate-expiry thresholds and TLS failures", () => {
  const okRes = assessTile({
    name: "Certs",
    widgetType: "certificate-expiry",
    data: { warn_days: 30, crit_days: 7, targets: [{ label: "Web", host: "web.lan", ok: true, days_left: 45 }] },
    error: "",
    stale: false,
  });
  assert.equal(okRes.state, "ok");

  const warnRes = assessTile({
    name: "Certs",
    widgetType: "certificate-expiry",
    data: { warn_days: 30, crit_days: 7, targets: [{ label: "Vault", host: "vault.lan", ok: true, days_left: 20 }] },
    error: "",
    stale: false,
  });
  assert.equal(warnRes.state, "warn");
  assert.equal(warnRes.problems[0].title, "Certificate “Vault” expires in 20d");

  const critRes = assessTile({
    name: "Certs",
    widgetType: "certificate-expiry",
    data: {
      warn_days: 30,
      crit_days: 7,
      targets: [
        { label: "Soon", host: "soon.lan", ok: true, days_left: 5 },
        { label: "Expired", host: "exp.lan", ok: false, days_left: -2 },
        { label: "Broken", host: "bad.lan", ok: false, days_left: 0, error: "certificate signed by unknown authority" },
      ],
    },
    error: "",
    stale: false,
  });
  assert.equal(critRes.state, "bad");
  assert.equal(critRes.problems.length, 3);
  assert.ok(critRes.problems.every((p) => p.state === "bad"));
});

test("ups-nut flags and low battery thresholds", () => {
  assert.equal(
    assessTile({
      name: "Rack UPS",
      widgetType: "ups-nut",
      data: { ups: "apc", status: "OL", battery_charge: 100, warn_battery: 20 },
      error: "",
      stale: false,
    }).state,
    "ok",
  );

  const onBatt = assessTile({
    name: "Rack UPS",
    widgetType: "ups-nut",
    data: { ups: "apc", status: "OB DISCHRG", battery_charge: 85, warn_battery: 20 },
    error: "",
    stale: false,
  });
  assert.equal(onBatt.state, "warn");

  const lowCharge = assessTile({
    name: "Rack UPS",
    widgetType: "ups-nut",
    data: { ups: "apc", status: "OL", battery_charge: 15, warn_battery: 20 },
    error: "",
    stale: false,
  });
  assert.equal(lowCharge.state, "warn");

  for (const flag of ["OB LB", "FSD", "OL RB"]) {
    const badRes = assessTile({
      name: "Rack UPS",
      widgetType: "ups-nut",
      data: { ups: "apc", status: flag, battery_charge: 5, warn_battery: 20 },
      error: "",
      stale: false,
    });
    assert.equal(badRes.state, "bad", `expected bad for status ${flag}`);
    assert.equal(badRes.problems.length, 1);
  }
});

test("truenas pool health, capacity, and alert levels", () => {
  assert.equal(
    assessTile({
      name: "TrueNAS",
      widgetType: "truenas",
      data: {
        pools: [{ name: "tank", status: "ONLINE", healthy: true, usage_pct: 60 }],
        alerts: [{ level: "INFO", message: "Scrub completed" }],
      },
      error: "",
      stale: false,
    }).state,
    "ok",
  );

  const warnRes = assessTile({
    name: "TrueNAS",
    widgetType: "truenas",
    data: {
      pools: [{ name: "tank", status: "ONLINE", healthy: true, usage_pct: 91 }],
      alerts: [{ level: "WARNING", message: "SMART temp high" }],
    },
    error: "",
    stale: false,
  });
  assert.equal(warnRes.state, "warn");
  assert.equal(warnRes.problems.length, 2);

  const badPool = assessTile({
    name: "TrueNAS",
    widgetType: "truenas",
    data: {
      pools: [{ name: "tank", status: "DEGRADED", healthy: false, usage_pct: 50 }],
      alerts: [],
    },
    error: "",
    stale: false,
  });
  assert.equal(badPool.state, "bad");

  for (const lvl of ["CRITICAL", "ALERT", "EMERGENCY"]) {
    const badAlert = assessTile({
      name: "TrueNAS",
      widgetType: "truenas",
      data: {
        pools: [{ name: "tank", status: "ONLINE", healthy: true, usage_pct: 40 }],
        alerts: [{ level: lvl, message: "Disk faulted" }],
      },
      error: "",
      stale: false,
    });
    assert.equal(badAlert.state, "bad", `expected bad for alert ${lvl}`);
  }
});

test("proxmox-backup-server and pbs alias thresholds", () => {
  assert.equal(
    assessTile({
      name: "PBS",
      widgetType: "proxmox-backup-server",
      data: { datastores: [{ name: "store1", usage_pct: 70 }], max_usage_pct: 70, failed_tasks_24h: 0 },
      error: "",
      stale: false,
    }).state,
    "ok",
  );

  const warnRes = assessTile({
    name: "PBS",
    widgetType: "pbs",
    data: { datastores: [{ name: "store1", usage_pct: 87 }], max_usage_pct: 87, failed_tasks_24h: 0 },
    error: "",
    stale: false,
  });
  assert.equal(warnRes.state, "warn");

  const critFull = assessTile({
    name: "PBS",
    widgetType: "proxmox-backup-server",
    data: { datastores: [{ name: "store1", usage_pct: 96 }], max_usage_pct: 96, failed_tasks_24h: 0 },
    error: "",
    stale: false,
  });
  assert.equal(critFull.state, "bad");

  const failedTasks = assessTile({
    name: "PBS",
    widgetType: "pbs",
    data: { datastores: [{ name: "store1", usage_pct: 40 }], max_usage_pct: 40, failed_tasks_24h: 2 },
    error: "",
    stale: false,
  });
  assert.equal(failedTasks.state, "bad");
});

test("syncthing folder states and aggregate counters", () => {
  assert.equal(
    assessTile({
      name: "Syncthing",
      widgetType: "syncthing",
      data: {
        folders: [
          { id: "a", label: "Docs", state: "up-to-date" },
          { id: "b", label: "Media", state: "syncing" },
        ],
        folders_error: 0,
        folders_out_of_sync: 0,
      },
      error: "",
      stale: false,
    }).state,
    "ok",
  );

  assert.equal(
    assessTile({
      name: "Syncthing",
      widgetType: "syncthing",
      data: { folders: [{ id: "a", label: "Docs", state: "out-of-sync" }], folders_out_of_sync: 1 },
      error: "",
      stale: false,
    }).state,
    "warn",
  );

  assert.equal(
    assessTile({
      name: "Syncthing",
      widgetType: "syncthing",
      data: { folders: [{ id: "a", label: "Docs", state: "error", error: "permission denied" }], folders_error: 1 },
      error: "",
      stale: false,
    }).state,
    "bad",
  );

  // max_items: 0 truncated folders list still uses folders_error / folders_out_of_sync
  assert.equal(
    assessTile({
      name: "Syncthing",
      widgetType: "syncthing",
      data: { folders: [], folders_error: 1, folders_out_of_sync: 0 },
      error: "",
      stale: false,
    }).state,
    "bad",
  );
});

test("crowdsec warn_threshold", () => {
  assert.equal(
    assessTile({
      name: "CrowdSec",
      widgetType: "crowdsec",
      data: { active_bans: 50, alerts_24h: 100, warn_threshold: 0 },
      error: "",
      stale: false,
    }).state,
    "ok",
  );

  assert.equal(
    assessTile({
      name: "CrowdSec",
      widgetType: "crowdsec",
      data: { active_bans: 5, warn_threshold: 5 },
      error: "",
      stale: false,
    }).state,
    "ok",
  );

  assert.equal(
    assessTile({
      name: "CrowdSec",
      widgetType: "crowdsec",
      data: { active_bans: 6, warn_threshold: 5 },
      error: "",
      stale: false,
    }).state,
    "warn",
  );

  assert.equal(
    assessTile({
      name: "CrowdSec",
      widgetType: "crowdsec",
      data: { active_bans: 2, alerts_24h: 12, warn_threshold: 10 },
      error: "",
      stale: false,
    }).state,
    "warn",
  );
});

test("status-matrix down targets", () => {
  assert.equal(
    assessTile({
      name: "Matrix",
      widgetType: "status-matrix",
      data: { targets: [{ name: "NAS", up: true }, { name: "DNS", up: true }] },
      error: "",
      stale: false,
    }).state,
    "ok",
  );

  const down = assessTile({
    name: "Matrix",
    widgetType: "status-matrix",
    data: {
      targets: [
        { name: "NAS", up: false, error: "connection refused" },
        { name: "DNS", up: true },
        { name: "VPN", up: false, error: "timeout" },
      ],
    },
    error: "",
    stale: false,
  });
  assert.equal(down.state, "bad");
  assert.deepEqual(down.problems.map((p) => p.title), ["Target “NAS” is down", "Target “VPN” is down"]);
});

test("authentik outposts and failed logins threshold", () => {
  assert.equal(
    assessTile({
      name: "Authentik",
      widgetType: "authentik",
      data: {
        active_users: 10,
        failed_logins_24h: 25,
        warn_failed_logins: 0,
        outposts: [{ name: "Embedded", healthy: true }],
      },
      error: "",
      stale: false,
    }).state,
    "ok",
  );

  const failedWarn = assessTile({
    name: "Authentik",
    widgetType: "authentik",
    data: {
      active_users: 10,
      failed_logins_24h: 11,
      warn_failed_logins: 10,
      outposts: [{ name: "Embedded", healthy: true }],
    },
    error: "",
    stale: false,
  });
  assert.equal(failedWarn.state, "warn");

  const badOutpost = assessTile({
    name: "Authentik",
    widgetType: "authentik",
    data: {
      active_users: 10,
      failed_logins_24h: 0,
      warn_failed_logins: 10,
      outposts: [
        { name: "Embedded", healthy: true },
        { name: "Proxy", healthy: false },
      ],
    },
    error: "",
    stale: false,
  });
  assert.equal(badOutpost.state, "bad");
  assert.deepEqual(badOutpost.problems.map((p) => p.title), ["Outpost “Proxy” is unhealthy"]);
});

test("notes is unmonitored", () => {
  assert.equal(isMonitored("notes"), false);
  assert.equal(isMonitored("clock"), false);
  assert.equal(isMonitored("calendar"), false);
  const res = assessTile({ name: "My Notes", widgetType: "notes", data: null, error: "ignored", stale: true });
  assert.equal(res.state, "ok");
  assert.equal(res.problems.length, 0);
});
