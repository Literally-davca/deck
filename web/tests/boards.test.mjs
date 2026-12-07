// Run: node --test web/tests/boards.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { newBoardLevel, slugify, withTabIds } from "../src/lib/access.ts";

test("a new board is not public by default where sign-in is required", () => {
  assert.equal(newBoardLevel("required", ["authenticated"]), "authenticated");
  assert.equal(newBoardLevel("required", ["public"]), "authenticated");
  assert.equal(newBoardLevel("required"), "authenticated");
  assert.equal(newBoardLevel("edit-only", ["role:admin"]), "admin");
  assert.equal(newBoardLevel("edit-only", ["group:family"]), "admin");
  assert.equal(newBoardLevel("edit-only", ["public"]), "public");
  assert.equal(newBoardLevel("none", []), "public");
});

// No component test runner here: guard the key that rebuilds the editor for another board.
test("the editor is rebuilt when the board changes", () => {
  const app = readFileSync(new URL("../src/App.svelte", import.meta.url), "utf8");
  assert.match(app, /\{#key board\.slug\}\s*<EditModeComp/);
});

// Browsers compile pattern= with the v flag, where an unescaped "-" ends the check with a console error.
test("the new board address pattern compiles and checks", () => {
  const src = readFileSync(new URL("../src/components/EditModeOverlay.svelte", import.meta.url), "utf8");
  const re = new RegExp(`^(?:${src.match(/pattern="([^"]+)"/)[1]})$`, "v");
  assert.ok(re.test("family-2"));
  assert.ok(!re.test("Family room"));
});

test("the board address follows the title", () => {
  assert.equal(slugify("Rodina & Média!"), "rodina-media");
  assert.equal(slugify("  Kiosk 2 "), "kiosk-2");
  assert.equal(slugify(""), "");
});

test("a tab keeps its id when an earlier tab is removed", () => {
  const tabs = withTabIds([{ label: "A" }, { label: "B" }, { id: "tx1", label: "C" }]);
  assert.deepEqual(tabs.map((t) => t.id), ["0", "1", "tx1"]);
  assert.deepEqual(withTabIds(tabs.slice(1)).map((t) => t.id), ["1", "tx1"]);
});
