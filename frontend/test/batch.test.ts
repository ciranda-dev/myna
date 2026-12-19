// SPDX-License-Identifier: AGPL-3.0-only

import { test } from "node:test";
import assert from "node:assert/strict";
import type { BatchTime, Media } from "@bindings/models";
import { batchIssues, batchSummary, buildBatch, buildSchedule, cellText, emptyBatch, span, timeTable, titleFromFile, type BatchDraft } from "@/lib/batch";
import { account, ctx } from "./fixtures.ts";

const now = new Date(2026, 11, 1, 12, 0);
const clip = (name: string, kind = "video"): Media => ({ path: "/v/" + name, name, kind, type: kind === "video" ? "video/mp4" : "image/png", size: 8e6 });
const yt = account("yt1", "youtube", "Studio One");
const tt = account("tt1", "tiktok", "@studio_one");
const draft = (d: Partial<BatchDraft> = {}): BatchDraft => ({ ...emptyBatch([clip("myna-echo.mp4"), clip("owl_hunt.mp4")], now), dests: ["yt1", "tt1"], date: "2026-12-03", time: "18:00", ...d });
const c = { ...ctx([yt, tt]), now };

test("a file name becomes a title", () => {
  assert.equal(titleFromFile("myna-echo.mp4"), "Myna echo");
  assert.equal(titleFromFile("owl_hunt.final.mov"), "Owl hunt.final");
});

test("the schedule strategies become what the engine reads", () => {
  const every = buildSchedule(draft({ every: 6, unit: "hours" }), now);
  assert.equal(every.mode, "interval");
  assert.equal(every.every, 360);
  assert.equal(every.start, new Date(2026, 11, 3, 18, 0).toISOString());
  assert.equal(buildSchedule(draft({ every: 45, unit: "minutes" }), now).every, 45);
  const daily = buildSchedule(draft({ mode: "daily", times: ["18:00", "09:00"] }), now);
  assert.deepEqual(daily.times, ["09:00", "18:00"]);
  assert.equal(daily.start, new Date(2026, 11, 3).toISOString());
  const d = draft({ mode: "manual" });
  d.manual = { [d.items[0].key]: { date: "2026-12-04", time: "09:30" } };
  assert.deepEqual(buildSchedule(d, now).manual, [new Date(2026, 11, 4, 9, 30).toISOString(), null]);
});

test("items keep their own text and follow the shared one when empty", () => {
  const d = draft({ description: "Sources in the first comment.", tags: ["birds"] });
  d.items[1] = { ...d.items[1], description: "Owls hear in 3D.", tags: ["owls"] };
  const b = buildBatch(d, now);
  assert.equal(b.items?.length, 2);
  assert.equal(b.items?.[0].description, "Sources in the first comment.");
  assert.deepEqual(b.items?.[0].tags, ["birds"]);
  assert.equal(b.items?.[1].description, "Owls hear in 3D.");
  assert.deepEqual(b.items?.[1].targets?.map((t) => t.id), ["t-yt1", "t-tt1"]);
  assert.equal(b.name, "2 items");
});

test("every problem is listed under its item", () => {
  const d = draft();
  d.items[0] = { ...d.items[0], title: "x".repeat(104) };
  d.items[1] = { ...d.items[1], title: " " };
  const found = batchIssues(d, { ...c, lengths: { [d.items[0].key]: { "t-yt1": { title: 104, description: 0 } } } });
  assert.deepEqual(found.general, []);
  assert.deepEqual(found.items[0], ["YouTube · Studio One: the title is 104 characters and the limit is 100."]);
  assert.deepEqual(found.items[1], ["YouTube · Studio One needs a title."]);
  assert.deepEqual(batchIssues(draft({ dests: [], time: "11:00", date: "2026-12-01" }), c).general, ["Pick at least one account to post to.", "Pick a start at least a minute from now."]);
  const pics = draft({ items: [{ key: "p", media: clip("a.png", "image"), title: "A picture", description: null, tags: null }] });
  assert.deepEqual(batchIssues(pics, c).items[0], ["YouTube · Studio One: YouTube takes only videos.", "TikTok · @studio_one: TikTok takes only videos."]);
  const manual = draft({ mode: "manual" });
  assert.deepEqual(batchIssues(manual, c).items[0], ["Pick a time for this item."]);
});

test("the preview table shows each send's date and time", () => {
  const at = (h: number) => new Date(2026, 11, 3, h, 0).toISOString();
  const times: BatchTime[] = [
    { index: 0, target: "t-yt1", accountId: "yt1", at: at(18) },
    { index: 0, target: "t-tt1", accountId: "tt1", at: at(18) },
    { index: 1, target: "t-yt1", accountId: "yt1", at: new Date(2026, 11, 4, 18, 0).toISOString() },
    { index: 1, target: "t-tt1", accountId: "tt1", at: null },
  ];
  const rows = timeTable(times, 2);
  assert.equal(cellText(rows[0].get("yt1"), now), "Thu, Dec 3 at 18:00");
  assert.equal(cellText(rows[1].get("tt1"), now), "Now");
  assert.equal(cellText(rows[1].get("nobody"), now), "");
  assert.equal(cellText(new Date(2026, 11, 1, 18, 0), now), "Today, 18:00");
  assert.equal(span(times, now), "Thu, Dec 3 at 18:00 to Fri, Dec 4 at 18:00");
  assert.equal(batchSummary(draft(), times, now), "2 items · 2 accounts · 4 sends · Thu, Dec 3 at 18:00 to Fri, Dec 4 at 18:00");
});
