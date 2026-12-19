// SPDX-License-Identifier: AGPL-3.0-only

import { test } from "node:test";
import assert from "node:assert/strict";
import { followTiming, planHint } from "@/lib/compose";
import { postStatus, targetLine, targetStatus } from "@/lib/status";
import { speedEta, zoneLine } from "@/lib/format";
import { post, target, tiktok, youtube } from "./fixtures.ts";
import type { PlatformInfo } from "@bindings/models";

test("the time zone line names the city", () => {
  assert.equal(zoneLine("Asia/Bangkok"), "Bangkok time");
  assert.equal(zoneLine("America/Sao_Paulo"), "Sao Paulo time");
});

test("each schedule kind explains itself in one sentence", () => {
  assert.equal(planHint("native", true, "myna.mp4"), "Myna uploads it now as private. You can delete the file after the upload.");
  assert.equal(planHint("app", true, "myna.mp4"), "Keep myna.mp4 where it is until then.");
  const facebook = { name: "Facebook Pages", cancelDeletes: true } as PlatformInfo;
  assert.equal(planHint("native", true, "myna.mp4", facebook), "Myna sends it now and Facebook Pages holds it until then. You can delete the file after the upload.");
  assert.equal(planHint("app", false, "myna.mp4"), "");
  assert.equal(followTiming(youtube, "Studio One", null), "Posts as soon as YouTube gives the link, usually a minute after the upload.");
  assert.match(followTiming(youtube, "Studio One", new Date(2026, 11, 3, 18, 0)), /^Waits until the video is public \(.*18:00\)\. Myna must be open on this computer then to post it\.$/);
});

test("a scheduled send says who keeps the time", () => {
  const at = new Date(2026, 11, 3, 18, 0).toISOString();
  const yt = target({ status: "scheduled", scheduleAt: at });
  assert.equal(targetLine(yt, post([yt]), youtube), "YouTube will publish it at 18:00 even if Myna is closed.");
  const tt = target({ status: "scheduled", scheduleAt: at, platform: "tiktok" });
  assert.equal(targetLine(tt, post([tt]), tiktok), "Myna must be open on this computer at 18:00 to send it to your TikTok drafts.");
  const q = target({ status: "waiting", queue: 1 });
  assert.equal(targetLine(q, post([q]), youtube), "Waiting for a free upload slot · next in line");
});

test("statuses read as a dot and a word", () => {
  const up = target({ id: "a", status: "uploading", progress: 0.634 });
  const done = target({ id: "b", status: "published" });
  assert.deepEqual(postStatus(post([up, done])), { tone: "uploading", label: "Uploading 63%" });
  const failed = target({ id: "c", status: "failed" });
  assert.deepEqual(postStatus(post([failed, done])), { tone: "failed", label: "1 of 2 failed" });
  const priv = target({ status: "cancelled", externalId: "vid" });
  assert.deepEqual(targetStatus(priv, post([priv]), youtube), { tone: "private", label: "Private on YouTube" });
  assert.equal(postStatus(post([done], { approval: { state: "awaiting", by: "", at: "" } })).label, "Awaiting approval");
  assert.equal(speedEta(4.2e6, 40), "4.2 MB/s · about 40 s left");
});

test("an upload cut by a lost connection reads as a calm resume", () => {
  const t = target({ status: "scheduled", note: "No connection. Myna continues the upload when it is back.", progress: 0.61 });
  assert.deepEqual(targetStatus(t, post([t]), youtube), { tone: "resuming", label: "Resuming" });
  assert.equal(targetLine(t, post([t]), youtube), "Resuming after the connection dropped. 61% is already there.");
  assert.deepEqual(postStatus(post([t])), { tone: "resuming", label: "Resuming 61%" });
});

test("a note saved while the app was still Arara reads the same", () => {
  const t = target({ status: "scheduled", note: "No connection. Arara continues the upload when it is back.", progress: 0.61 });
  assert.deepEqual(targetStatus(t, post([t]), youtube), { tone: "resuming", label: "Resuming" });
  const w = target({ status: "waiting", history: [{ at: "2026-12-01T10:00:00Z", text: "Arara was closed during the upload. It continues from where it stopped." }] });
  assert.deepEqual(targetStatus(w, post([w]), youtube).tone, "resuming");
});

test("a send held by a pause says it is paused, not that it is in line", () => {
  const q = target({ status: "waiting", queue: 2, note: "The upload queue is paused." });
  assert.deepEqual(targetStatus(q, post([q]), youtube), { tone: "queued", label: "Paused" });
  assert.equal(targetLine(q, post([q]), youtube), "The upload queue is paused.");
  assert.deepEqual(postStatus(post([q])), { tone: "queued", label: "Paused" });
  const fresh = target({ status: "waiting", queue: 1, note: "Waiting for a free upload slot." });
  assert.equal(targetStatus(fresh, post([fresh]), youtube).label, "In line");
  assert.equal(targetStatus(fresh, post([fresh]), youtube, true).label, "Paused");
  assert.equal(targetLine(fresh, post([fresh]), youtube, true), "The upload queue is paused.");
  const batch = target({ status: "waiting", queue: 1, note: "This batch is paused." });
  assert.equal(targetLine(batch, post([batch]), youtube), "This batch is paused.");
  const later = target({ status: "waiting", queue: 0 });
  assert.equal(targetStatus(later, post([later]), youtube, true).label, "Waiting");
});
