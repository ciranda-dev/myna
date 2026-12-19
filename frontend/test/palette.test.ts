// SPDX-License-Identifier: AGPL-3.0-only

import { test } from "node:test";
import assert from "node:assert/strict";
import { fuzzy, rank } from "@/lib/palette";

const entries = [
  { group: "Actions", label: "New post" },
  { group: "Actions", label: "New batch" },
  { group: "Go to", label: "Settings: Notifications" },
  { group: "Accounts", label: "YouTube · Studio One" },
  { group: "Posts", label: "Why mynas repeat what you say" },
];

test("fuzzy matching finds words in order, letters apart", () => {
  assert.ok(fuzzy("np", "New post") > 0);
  assert.ok(fuzzy("wmr", "Why mynas repeat what you say") > 0);
  assert.equal(fuzzy("mac", "Import a batch from a JSON file or a folder"), -1);
  assert.equal(fuzzy("mcw", "Why mynas repeat what you say"), -1);
  assert.equal(fuzzy("xyz", "New post"), -1);
  assert.equal(fuzzy("tsop", "New post"), -1);
  assert.ok(fuzzy("new", "New post") > fuzzy("new", "Renew the login"));
});

test("results keep their groups and the best match first", () => {
  assert.deepEqual(rank(entries, "new").map((e) => e.label), ["New post", "New batch"]);
  assert.deepEqual(rank(entries, "studio one").map((e) => e.label), ["YouTube · Studio One"]);
  assert.deepEqual(rank(entries, "notif").map((e) => e.group), ["Go to"]);
  assert.equal(rank(entries, "").length, entries.length);
  assert.deepEqual(rank(entries, "qqq"), []);
});
