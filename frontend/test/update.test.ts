// SPDX-License-Identifier: AGPL-3.0-only

import { test } from "node:test";
import assert from "node:assert/strict";
import type { UpdateStatus } from "@bindings/models";
import { updateView } from "@/lib/update";

const now = new Date(2026, 11, 9, 15, 0);
const app = { kind: "app", name: "Downloaded app", selfUpdate: true };
const apt = { kind: "apt", name: "apt (.deb)", selfUpdate: false, command: "sudo apt update && sudo apt install --only-upgrade myna" };
const st = (s: Partial<UpdateStatus>): UpdateStatus => ({ current: "0.1.0", state: "idle", text: "Myna checks once a day and updates itself.", install: app, ...s });

test("a copy that updates itself offers a check, then a restart", () => {
  const idle = updateView(st({}), now);
  assert.equal(idle.title, "Updates");
  assert.equal(idle.action, "check");
  assert.equal(idle.label, "Check for updates");
  assert.equal(idle.checked, "Not yet");
  const up = updateView(st({ state: "up-to-date", text: "You have the latest version.", checkedAt: new Date(2026, 11, 9, 14, 55).toISOString() }), now);
  assert.equal(up.title, "Up to date");
  assert.equal(up.checked, "5 minutes ago");
  const getting = updateView(st({ state: "downloading", latest: "0.1.1", progress: 0.42 }), now);
  assert.equal(getting.title, "Getting Myna 0.1.1");
  assert.equal(getting.desc, "42% downloaded");
  assert.ok(getting.busy);
  const ready = updateView(st({ state: "ready", latest: "0.1.1", text: "Myna 0.1.1 is ready. Restart to update." }), now);
  assert.equal(ready.title, "Myna 0.1.1 is ready");
  assert.equal(ready.action, "restart");
  assert.equal(ready.label, "Restart");
});

test("a restart that waits says why and offers nothing to click", () => {
  const v = updateView(st({ state: "waiting", latest: "0.1.1", text: "Myna restarts into 0.1.1 when the upload under way finishes." }), now);
  assert.equal(v.action, null);
  assert.equal(v.desc, "Myna restarts into 0.1.1 when the upload under way finishes.");
});

test("a failure is one sentence and can be tried again", () => {
  const bad = updateView(st({ state: "error", latest: "0.1.1", error: "Myna 0.1.1 did not pass its signature check, so Myna kept this version." }), now);
  assert.equal(bad.title, "Update not installed");
  assert.equal(bad.desc, "Myna 0.1.1 did not pass its signature check, so Myna kept this version.");
  assert.equal(bad.label, "Try again");
  const offline = updateView(st({ state: "error", error: "Myna could not check for updates. Check the connection and try again." }), now);
  assert.equal(offline.title, "Could not check");
});

test("a package manager's copy shows its command", () => {
  const idle = updateView(st({ install: apt, text: "Myna checks once a day for a new version." }), now);
  assert.equal(idle.command, apt.command);
  const out = updateView(st({ install: apt, state: "available", latest: "0.1.1", text: "Myna 0.1.1 is out. Update it with: " + apt.command }), now);
  assert.equal(out.title, "Myna 0.1.1 is out");
  assert.equal(out.command, apt.command);
  assert.equal(out.desc, "Update it with the command below.");
});

test("a restart that failed says so and can be tried again", () => {
  const v = updateView(st({ state: "ready", latest: "0.1.1", text: "Myna 0.1.1 is ready. Restart to update.", error: "Myna could not restart into 0.1.1, so it kept this version. Try again." }), now);
  assert.equal(v.desc, "Myna could not restart into 0.1.1, so it kept this version. Try again.");
  assert.equal(v.action, "restart");
});

test("a copy that cannot write its folder says why", () => {
  const portable = { kind: "portable", name: "Portable copy", selfUpdate: false, command: "", note: "Myna cannot write to D:\\Tools, so it cannot update itself. Keep it in a folder of yours, or use the installer." };
  const v = updateView(st({ install: portable, state: "available", latest: "0.1.1", text: "Myna 0.1.1 is out. " + portable.note }), now);
  assert.equal(v.desc, portable.note);
  assert.equal(v.command, "");
});

test("nothing loaded yet shows a busy row", () => {
  assert.ok(updateView(null, now).busy);
});
