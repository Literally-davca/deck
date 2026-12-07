// Run: node --test web/tests/grid.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import { measureRows } from "../src/lib/grid.ts";

test("auto height reports in the next frame, not inside the resize callback", () => {
  let fire;
  const frames = [];
  globalThis.ResizeObserver = class {
    constructor(cb) { fire = cb; }
    observe() {}
    disconnect() {}
  };
  globalThis.requestAnimationFrame = (f) => frames.push(f);
  globalThis.getComputedStyle = () => ({ gridAutoRows: "40px", rowGap: "10px" });
  const seen = [];
  measureRows({ offsetHeight: 90, parentElement: {} }, (rows) => seen.push(rows));
  fire();
  assert.deepEqual(seen, []);
  frames.forEach((f) => f());
  assert.deepEqual(seen, [2]);
});
