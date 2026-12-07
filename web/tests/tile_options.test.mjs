// Run: node --test tests/tile_options.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import {
  MAX_ITEMS_LIMIT,
  SHOW_OPTIONS_BY_TYPE,
  isShowOptionEnabled,
  metricMatchesShow,
  resolveMaxItems,
  resolveShowSet,
} from "../src/lib/tileOptions.ts";

test("MAX_ITEMS_LIMIT and SHOW_OPTIONS_BY_TYPE defaults match contract", () => {
  assert.equal(MAX_ITEMS_LIMIT, 30);

  const moorage = SHOW_OPTIONS_BY_TYPE.moorage;
  assert.ok(Array.isArray(moorage));
  assert.deepEqual(
    moorage.map((o) => o.key),
    ["summary", "problems", "updates", "hosts", "cpu", "ram", "disk"],
  );
  for (const opt of moorage) {
    if (opt.key === "disk") {
      assert.equal(opt.defaultOn, false);
    } else {
      assert.equal(opt.defaultOn, true);
    }
  }

  const beszel = SHOW_OPTIONS_BY_TYPE.beszel;
  assert.ok(Array.isArray(beszel));
  assert.deepEqual(
    beszel.map((o) => o.key),
    ["status", "cpu", "ram", "disk", "temp"],
  );
  for (const opt of beszel) {
    assert.equal(opt.defaultOn, true);
  }
});

test("resolveMaxItems clamps 0..30 and returns fallback when omitted or non-number", () => {
  assert.equal(resolveMaxItems(undefined, 6), 6);
  assert.equal(resolveMaxItems({ type: "rss" }, 8), 8);
  assert.equal(resolveMaxItems({ type: "rss", options: {} }, 8), 8);
  assert.equal(resolveMaxItems({ type: "rss", options: { max_items: Number.NaN } }, 8), 8);
  assert.equal(resolveMaxItems({ type: "rss", options: { max_items: Number.POSITIVE_INFINITY } }, 8), 8);
  assert.equal(resolveMaxItems({ type: "rss", options: { max_items: "10" } }, 8), 8);
  assert.equal(resolveMaxItems({ type: "rss", options: { max_items: null } }, 8), 8);
  assert.equal(resolveMaxItems({ type: "rss", options: { max_items: false } }, 8), 8);

  // Explicit 0 must be preserved (hides detail rows while keeping header/summary)
  assert.equal(resolveMaxItems({ type: "moorage", options: { max_items: 0 } }, 6), 0);
  assert.equal(resolveMaxItems({ type: "moorage", options: { max_items: -5 } }, 6), 0);
  assert.equal(resolveMaxItems({ type: "moorage", options: { max_items: 12 } }, 6), 12);
  assert.equal(resolveMaxItems({ type: "moorage", options: { max_items: 4.9 } }, 6), 4);
  assert.equal(resolveMaxItems({ type: "moorage", options: { max_items: 30 } }, 6), 30);
  assert.equal(resolveMaxItems({ type: "moorage", options: { max_items: 999 } }, 6), 30);
});

test("resolveShowSet validates known types and falls back to null on empty or unknown-only arrays", () => {
  assert.equal(resolveShowSet(undefined, "moorage"), null);
  assert.equal(resolveShowSet({ type: "moorage" }, "moorage"), null);
  assert.equal(resolveShowSet({ type: "moorage", options: { show: [] } }, "moorage"), null);
  assert.equal(
    resolveShowSet({ type: "moorage", options: { show: ["unknown_a", "unknown_b"] } }, "moorage"),
    null,
  );
  assert.equal(
    resolveShowSet({ type: "moorage", options: { show: [123, null] } }, "moorage"),
    null,
  );

  const moorageCustom = resolveShowSet(
    { type: "moorage", options: { show: ["Summary", "disk", "bogus"] } },
    "moorage",
  );
  assert.ok(moorageCustom instanceof Set);
  assert.deepEqual([...moorageCustom].sort(), ["disk", "summary"]);

  const beszelCustom = resolveShowSet(
    { type: "beszel", options: { show: ["CPU", "Temp"] } },
    "beszel",
  );
  assert.ok(beszelCustom instanceof Set);
  assert.deepEqual([...beszelCustom].sort(), ["cpu", "temp"]);
});

test("resolveShowSet normalizes keys for generic metrics-row widget types", () => {
  const s = resolveShowSet(
    { type: "http-json", options: { show: ["Queue Size", "Disk (%)"] } },
    "http-json",
  );
  assert.ok(s instanceof Set);
  assert.deepEqual([...s].sort(), ["disk", "queue_size"]);

  assert.equal(
    resolveShowSet({ type: "http-json", options: { show: ["!!!", "   "] } }, "http-json"),
    null,
  );
});

test("isShowOptionEnabled respects defaultOn when showSet is null and explicit selections otherwise", () => {
  assert.equal(isShowOptionEnabled("moorage", "summary", null), true);
  assert.equal(isShowOptionEnabled("moorage", "cpu", null), true);
  assert.equal(isShowOptionEnabled("moorage", "disk", null), false);
  assert.equal(isShowOptionEnabled("beszel", "temp", null), true);

  const onlyDisk = new Set(["summary", "disk"]);
  assert.equal(isShowOptionEnabled("moorage", "disk", onlyDisk), true);
  assert.equal(isShowOptionEnabled("moorage", "cpu", onlyDisk), false);
});

test("metricMatchesShow matches null, raw lowercase, and normalized underscore labels", () => {
  assert.equal(metricMatchesShow("Anything Here", null), true);

  const showSet = new Set(["queue_size", "cpu", "ram (%)", "status_"]);
  assert.equal(metricMatchesShow("Queue Size", showSet), true);
  assert.equal(metricMatchesShow("  queue-size ", showSet), true);
  assert.equal(metricMatchesShow("CPU (%)", showSet), true);
  assert.equal(metricMatchesShow("RAM (%)", showSet), true);
  assert.equal(metricMatchesShow("Status!", showSet), true);
  assert.equal(metricMatchesShow("Latency", showSet), false);
  assert.equal(metricMatchesShow("", showSet), false);
});
