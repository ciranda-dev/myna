// SPDX-License-Identifier: AGPL-3.0-only

import { test } from "node:test";
import assert from "node:assert/strict";
import { countdown, groupDigits, networkName, shortKey, systemName } from "@/lib/format";
import { deviceTag, deviceTitle, digitsReady, lastSync, inviteProgress, joinProgress, joinSteps, networkView, seen } from "@/screens/devices/state";

process.env.TZ = "America/New_York";

const step = (s: string, more: object = {}) => ({ step: s, text: "", ...more });
const request = { id: "7", label: "Mac · k7q2d9", name: "Studio", askedAt: "2026-12-02T10:00:00Z" };

test("the joining device moves through every step", () => {
  assert.equal(joinProgress(null).index, 0);
  assert.equal(joinProgress(step("looking")).index, 0);
  assert.equal(joinProgress(step("found")).index, 1);
  const waiting = joinProgress(step("waiting", { digits: "123456789012", deadline: "2026-12-02T10:05:00Z" }));
  assert.equal(waiting.index, 2);
  assert.equal(waiting.digits, "123456789012");
  assert.equal(waiting.deadline?.toISOString(), "2026-12-02T10:05:00.000Z");
  assert.equal(joinProgress(step("approved")).index, 3);
  assert.equal(joinProgress(step("receiving")).index, 3);
  assert.equal(joinProgress(step("done")).index, joinSteps.length);
  assert.equal(joinProgress(step("receiving")).digits, "");
});

test("the approving device says what it waits for", () => {
  assert.deepEqual(inviteProgress(null, []), { text: "Waiting for the new device", asking: false, done: false });
  assert.deepEqual(inviteProgress(step("request"), [request]), { text: "Waiting for you to accept here", asking: true, done: false });
  assert.deepEqual(inviteProgress(step("approved"), []), { text: "Sending your account", asking: false, done: false });
  assert.deepEqual(inviteProgress(step("joined"), [], "Mac · k7q2d9"), { text: "Added Mac · k7q2d9", asking: false, done: true });
});

test("the network is never an error", () => {
  assert.deepEqual(networkView({ network: "online", account: "ready", peers: 1, waiting: 0, devices: 2, text: "" }), { label: "Online", tone: "ok" });
  assert.equal(networkView({ network: "reconnecting", account: "ready", peers: 0, waiting: 2, devices: 2, text: "" }).tone, "wait");
  assert.equal(networkView({ network: "offline", account: "ready", peers: 0, waiting: 0, devices: 1, text: "" }).label, "Offline, Myna keeps trying");
  assert.equal(networkView(null).label, "Connecting");
});

test("a device says when it was last seen", () => {
  const now = new Date(2026, 2, 8, 12, 0);
  assert.equal(seen({ this: true, online: true, lastSync: null }, now).text, "Open now");
  assert.equal(seen({ this: false, online: true, lastSync: null }, now).text, "Open now");
  assert.equal(seen({ this: false, online: false, lastSync: null }, now).text, "Not synced yet");
  assert.equal(seen({ this: false, online: false, lastSync: new Date(2026, 2, 8, 11, 59, 40).toISOString() }, now).text, "Last synced just now");
  assert.equal(seen({ this: false, online: false, lastSync: new Date(2026, 2, 8, 1, 30).toISOString() }, now).text, "Last synced 10 hours ago");
  const midnight = new Date(2026, 11, 3, 0, 5);
  assert.equal(seen({ this: false, online: false, lastSync: new Date(2026, 11, 2, 23, 50).toISOString() }, midnight).text, "Last synced 15 minutes ago");
  assert.equal(seen({ this: false, online: false, lastSync: new Date(2026, 10, 27, 9, 4).toISOString() }, midnight).text, "Last synced Fri, Nov 27 at 09:04");
});

test("the last sync of the other devices", () => {
  const now = new Date(2026, 11, 2, 14, 0);
  assert.equal(lastSync([], now), "Not yet");
  assert.equal(lastSync([{ online: true, lastSync: null }], now), "Now");
  assert.equal(lastSync([{ online: false, lastSync: new Date(2026, 11, 2, 13, 0).toISOString() }, { online: false, lastSync: new Date(2026, 11, 1, 9, 0).toISOString() }], now), "1 hour ago");
  assert.equal(lastSync([{ online: false, lastSync: new Date(2026, 11, 1, 9, 0).toISOString() }], now), "Yesterday, 09:00");
});

test("names, tags and digits", () => {
  assert.equal(deviceTitle({ name: "", kind: "Mac" }), "Mac");
  assert.equal(deviceTitle({ name: "Studio", kind: "Mac" }), "Studio");
  assert.equal(deviceTag("Linux · k9d2xm"), "k9d2xm");
  assert.ok(digitsReady("1234 5678 9012"));
  assert.ok(!digitsReady("1234 5678 901"));
});

test("a countdown reads as minutes and seconds", () => {
  assert.equal(countdown(0), "0:00");
  assert.equal(countdown(-4), "0:00");
  assert.equal(countdown(1), "0:01");
  assert.equal(countdown(58.2), "0:59");
  assert.equal(countdown(600), "10:00");
});

test("digits come in groups of four", () => {
  assert.equal(groupDigits("123456789012"), "1234 5678 9012");
  assert.equal(groupDigits("1234 56-78"), "1234 5678");
  assert.equal(groupDigits("1234"), "1234");
  assert.equal(groupDigits(""), "");
});

test("a long key is shortened, a short one only grouped", () => {
  assert.equal(shortKey("yb4k7qx1mz9c3tfe8hwpaa22"), "yb4k 7qx1 … 8hwp aa22");
  assert.equal(shortKey("abcdefgh"), "abcd efgh");
  assert.equal(shortKey(""), "");
});

test("network and system names are words", () => {
  assert.equal(networkName("own"), "Your own entry nodes");
  assert.equal(networkName("weird"), "Kolo's public network");
  assert.equal(systemName("darwin", "arm64"), "macOS · Apple silicon");
  assert.equal(systemName("linux", "amd64"), "Linux · x64");
  assert.equal(systemName("windows", "arm64"), "Windows · ARM");
});
