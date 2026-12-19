// SPDX-License-Identifier: AGPL-3.0-only

import { test } from "node:test";
import assert from "node:assert/strict";
import { filterPosts } from "@/lib/posts";
import { postGroup, postStatus, targetLine, targetStatus } from "@/lib/status";
import { syncSummary } from "@/lib/format";
import { post, target, youtube } from "./fixtures.ts";

test("a sync reads as one sentence", () => {
  assert.equal(syncSummary(12, { youtube: 1 }, 0, 0), "12 posts checked, 1 removed on YouTube");
  assert.equal(syncSummary(1, {}, 2, 1), "1 post checked, nothing removed, 2 updated");
  assert.equal(syncSummary(0, {}, 0, 0), "Nothing on the platforms to check");
  assert.equal(syncSummary(0, {}, 0, 1), "Myna could not check your posts");
  assert.equal(syncSummary(0, {}, 0, 0, { youtube: 73 }), "73 new from YouTube");
  assert.equal(syncSummary(74, {}, 1, 0, { youtube: 1 }), "74 posts checked, 1 new from YouTube, nothing removed, 1 updated");
});

test("a destination removed on its platform reads as removed and has its own filter", () => {
  const gone = target({ id: "a", status: "removed", note: "Removed on YouTube." });
  assert.equal(targetLine(gone, post([gone]), youtube), "It is no longer on YouTube. Myna keeps it here until you remove it from the list.");
  const out = target({ id: "b", status: "published" });
  assert.deepEqual(targetStatus(gone, post([gone]), youtube), { tone: "removed", label: "Removed on YouTube" });
  assert.deepEqual(postStatus(post([gone])), { tone: "removed", label: "Removed" });
  assert.equal(postGroup(post([gone])), "removed");
  assert.equal(postGroup(post([gone, out])), "published");
  const all = [post([gone, out], { id: "mixed" }), post([out], { id: "fine" })];
  const shown = filterPosts(all, { status: "removed", platforms: [], range: "any", search: "" }, [], new Set());
  assert.deepEqual(shown.map((p) => p.id), ["mixed"]);
});
