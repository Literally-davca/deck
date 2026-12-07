// Run: node --test web/tests/health.test.mjs   (Node 22.18+ strips the TypeScript types)
import test from "node:test";
import assert from "node:assert/strict";
import { assessTile, describeError } from "../src/lib/health.ts";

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
