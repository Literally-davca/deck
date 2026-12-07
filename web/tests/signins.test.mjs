// Run: node --test web/tests/signins.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import { keyToWrite, similarSignIns } from "../src/lib/signins.ts";

test("a new password never lands in a secret another tile reads", () => {
  const taken = ["beszel_pass", "beszel_password"];
  assert.equal(keyToWrite("${secret:beszel_pass}", [], "beszel_password", taken), "beszel_pass");
  assert.equal(keyToWrite("${secret:beszel_pass}", ["${secret:beszel_pass}"], "beszel_password", taken), "beszel_password_2");
  assert.equal(keyToWrite("", [], "beszel-2_password", taken), "beszel_2_password");
});

test("other tiles of the same type are offered once each", () => {
  const all = [
    { board: "main", item: "a", name: "A", type: "beszel", secret: "${secret:p}" },
    { board: "main", item: "b", name: "B", type: "beszel", secret: "${secret:p}" },
    { board: "main", item: "me", name: "Me", type: "beszel", secret: "${secret:q}" },
    { board: "main", item: "c", name: "C", type: "pihole", secret: "${secret:r}" },
  ];
  assert.deepEqual(similarSignIns(all, "beszel", "main", "me").map((s) => s.name), ["A"]);
});
