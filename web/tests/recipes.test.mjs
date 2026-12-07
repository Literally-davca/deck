// Run: node --test web/tests/recipes.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import { HTTP_JSON_RECIPES, recipeURL } from "../src/lib/templates.ts";

test("switching recipes replaces a prefilled address and keeps a typed one", () => {
  const [a, b] = HTTP_JSON_RECIPES;
  assert.equal(recipeURL("", a), a.urlPlaceholder);
  assert.equal(recipeURL(a.urlPlaceholder, b), b.urlPlaceholder);
  assert.equal(recipeURL("http://10.0.0.5/api", b), "http://10.0.0.5/api");
});
