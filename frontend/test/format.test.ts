// SPDX-License-Identifier: AGPL-3.0-only

process.env.TZ = "America/New_York";

import { test } from "node:test";
import assert from "node:assert/strict";
import { ago, dayLabel, duration, fromNow, left, platformName, readable, shortId, shortPath, size, speedEta, when } from "@/lib/format";
import { pct } from "@/lib/status";

const now = new Date(2026, 11, 1, 12, 0);

test("dates read as words in the person's zone", () => {
  assert.equal(when(new Date(2026, 11, 1, 0, 0), now), "Today, 00:00");
  assert.equal(when(new Date(2026, 11, 1, 23, 59), now), "Today, 23:59");
  assert.equal(when(new Date(2026, 10, 30, 14, 32), now), "Yesterday, 14:32");
  assert.equal(when(new Date(2026, 11, 2, 9, 5), now), "Tomorrow, 09:05");
  assert.equal(when(new Date(2026, 11, 3, 18, 0), now), "Thu, Dec 3 at 18:00");
  assert.equal(when(new Date(2027, 0, 8, 18, 0), now), "Fri, Jan 8, 2027 at 18:00");
  assert.equal(fromNow(new Date(2026, 11, 1, 14, 0), now), "in 2 hours");
  assert.equal(fromNow(new Date(2026, 11, 1, 12, 1), now), "in 1 minute");
  assert.equal(ago(new Date(2026, 11, 1, 11, 55), now), "5 minutes ago");
  assert.equal(readable("Myna sends it at 2026-12-03T23:00:00Z.", now), "Myna sends it at Thu, Dec 3 at 18:00.");
});

test("a day that changes the clock still counts as one day", () => {
  const before = new Date(2026, 2, 7, 23, 30);
  assert.equal(dayLabel(new Date(2026, 2, 8, 12, 0), before), "Tomorrow");
  assert.equal(dayLabel(new Date(2026, 2, 9, 0, 30), before), "Monday, Mar 9");
  assert.equal(when(new Date(2026, 2, 8, 3, 0), new Date(2026, 2, 8, 1, 0)), "Today, 03:00");
});

test("counts, sizes, speeds and time left", () => {
  assert.equal(size(0), "0 B");
  assert.equal(size(999), "999 B");
  assert.equal(size(84.2e6), "84.2 MB");
  assert.equal(size(4.4e12), "4.4 TB");
  assert.equal(duration(58), "0:58");
  assert.equal(duration(3725), "1:02:05");
  assert.equal(duration(0), "");
  assert.equal(left(40), "about 40 s left");
  assert.equal(left(2), "about 5 s left");
  assert.equal(left(160), "about 3 min left");
  assert.equal(left(7500), "about 2 h 5 min left");
  assert.equal(left(0), "");
  assert.equal(speedEta(4.2e6, 40), "4.2 MB/s · about 40 s left");
  assert.equal(pct(0.634), 63);
  assert.equal(pct(1.2), 100);
});

test("ids, paths and platforms are short and named", () => {
  assert.equal(shortId("Mac · k7q2d9xyz"), "#k7q2d9");
  assert.equal(shortPath("/Users/alex/Videos/Studio One/week 3/myna-echo.mp4"), "~/Videos/.../myna-echo.mp4");
  assert.equal(shortPath("/Users/alex/Videos/myna-echo.mp4"), "~/Videos/myna-echo.mp4");
  assert.equal(shortPath("C:\\Users\\Dan\\Videos\\Week\\clip.mp4"), "~\\Videos\\Week\\clip.mp4");
  assert.equal(shortPath("C:\\Users\\Dan\\Videos\\Studio One\\Week\\clip.mp4"), "~\\Videos\\...\\clip.mp4");
  assert.equal(platformName("youtube"), "YouTube");
  assert.equal(platformName("linkedin"), "LinkedIn");
  assert.equal(platformName("mastodon"), "Mastodon");
});
