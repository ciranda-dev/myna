// SPDX-License-Identifier: AGPL-3.0-only

import { test } from "node:test";
import assert from "node:assert/strict";
import { filterPosts, type Filters } from "@/lib/posts";
import { fold, isSearchKey, matchHint, matchRanges, postMatches, searchTerms } from "@/lib/search";
import { account, post, target } from "./fixtures.ts";

const accounts = [account("yt1", "youtube", "Faz Sentido"), account("tt1", "tiktok", "Makes Sense"), account("li1", "linkedin", "Daniela")];
const names = new Map(accounts.map((a) => [a.id, a.name]));
const now = new Date(2026, 11, 10, 12, 0);
const at = (day: number) => new Date(2026, 11, day, 9, 0).toISOString();

const posts = [
  post([target({ id: "a", accountId: "yt1", platform: "youtube", status: "published", scheduleAt: at(8) })], {
    id: "cats", title: "Why cats always land on their feet", description: "A short about physics.", tags: ["gatos", "physics"], scheduleAt: at(8), status: "published", batchId: "b1",
  }),
  post([target({ id: "b", accountId: "tt1", platform: "tiktok", status: "scheduled", scheduleAt: at(12) })], {
    id: "bees", title: "Como as abelhas escolhem uma casa nova", description: "Um vídeo sobre decisões.", tags: [], scheduleAt: at(12), status: "scheduled",
  }),
  post([target({ id: "c", accountId: "li1", platform: "linkedin", status: "failed", scheduleAt: at(10) })], {
    id: "tree", title: "The tallest tree on Earth", description: "", media: [{ name: "redwood-final.mp4" } as never], scheduleAt: at(10), status: "failed",
  }),
];

const run = (f: Partial<Filters>) => filterPosts(posts, { status: "all", platforms: [], range: "any", search: "", ...f }, accounts, new Set(), now).map((p) => p.id).sort();

test("search words ignore case, accents and extra spaces", () => {
  assert.deepEqual(searchTerms("  Vídeo   ÁRVORE "), ["video", "arvore"]);
  assert.equal(fold("Decisões"), "decisoes");
  assert.deepEqual(searchTerms(""), []);
});

test("a post matches on its title, description, tags, file name, account and platform", () => {
  const [cats, bees, tree] = posts;
  assert.ok(postMatches(cats, ["cats"], names));
  assert.ok(postMatches(cats, ["physics"], names), "description");
  assert.ok(postMatches(cats, ["gatos"], names), "tag");
  assert.ok(postMatches(cats, ["#gatos"], names), "tag with its #");
  assert.ok(postMatches(cats, ["sentido"], names), "account name");
  assert.ok(postMatches(cats, ["youtube"], names), "platform name");
  assert.ok(postMatches(bees, ["video", "decisoes"], names), "accents in the post");
  assert.ok(postMatches(tree, ["redwood"], names), "file name");
  assert.ok(postMatches(tree, ["linkedin"], names));
  const page = post([target({ accountId: "fb1", platform: "facebook" })]);
  assert.ok(postMatches(page, ["pages"], names), "platform display name");
  assert.ok(!postMatches(cats, ["cats", "bees"], names), "every word must match");
  assert.ok(postMatches(cats, [], names), "no words match everything");
});

test("the matched parts are found in the text as written", () => {
  assert.deepEqual(matchRanges("Um vídeo sobre vídeos", ["video"]), [[3, 8], [15, 20]]);
  assert.deepEqual(matchRanges("Cats and CATS", ["cats"]), [[0, 4], [9, 13]]);
  assert.deepEqual(matchRanges("abcdef", ["bcd", "cde"]), [[1, 5]], "overlapping words merge");
  const decomposed = "Cafe" + String.fromCharCode(0x301) + " time";
  assert.deepEqual(matchRanges(decomposed, ["cafe"]), [[0, 5]], "the accent stays with its letter");
  assert.deepEqual(matchRanges("ΟΔΟΣ ΚΑΛΟΣ", searchTerms("οδος")), [[0, 4]], "the final sigma");
  assert.deepEqual(matchRanges("nothing here", ["cats"]), []);
  assert.deepEqual(matchRanges("", ["cats"]), []);
});

test("a row shows why it matched when the title and accounts do not say it", () => {
  const [cats, bees] = posts;
  assert.equal(matchHint(cats, ["cats"], cats.title + " Faz Sentido"), undefined);
  assert.equal(matchHint(cats, ["physics"], cats.title + " Faz Sentido"), "A short about physics.");
  assert.equal(matchHint(cats, ["gatos"], cats.title + " Faz Sentido"), "#gatos");
  assert.equal(matchHint(posts[2], ["redwood"], posts[2].title + " Daniela"), undefined, "a file name match keeps the origin");
  const long = { ...bees, description: "Uma introdução bem longa que fala de muitas coisas antes de chegar nas decisões das abelhas." };
  assert.equal(matchHint(long, ["decisoes"], long.title), "…chegar nas decisões das abelhas.");
});

test("slash and Cmd+F on a Mac or Ctrl+F elsewhere open the search, slash only when not typing", () => {
  const k = (key: string, mods: Partial<{ code: string; metaKey: boolean; ctrlKey: boolean; altKey: boolean; shiftKey: boolean }> = {}) => ({ key, code: "", metaKey: false, ctrlKey: false, altKey: false, shiftKey: false, ...mods });
  for (const mac of [true, false]) {
    assert.ok(isSearchKey(k("/"), false, mac));
    assert.ok(!isSearchKey(k("/"), true, mac));
    assert.ok(!isSearchKey(k("f"), false, mac));
  }
  assert.ok(isSearchKey(k("f", { metaKey: true }), true, true));
  assert.ok(!isSearchKey(k("f", { ctrlKey: true }), true, true), "Ctrl+F moves the cursor on a Mac");
  assert.ok(isSearchKey(k("F", { ctrlKey: true }), false, false));
  assert.ok(!isSearchKey(k("f", { metaKey: true }), false, false));
  assert.ok(isSearchKey(k("а", { code: "KeyF", ctrlKey: true }), false, false), "another keyboard layout");
  assert.ok(!isSearchKey(k("f", { metaKey: true, shiftKey: true }), false, true));
  assert.ok(!isSearchKey(k("f", { metaKey: true, altKey: true }), false, true));
  assert.ok(!isSearchKey(k("/", { metaKey: true }), false, true));
});

test("search alone", () => {
  assert.deepEqual(run({ search: "the" }), ["cats", "tree"]);
  assert.deepEqual(run({ search: "nothing like this" }), []);
});

test("search with a status tab", () => {
  assert.deepEqual(run({ search: "the", status: "failed" }), ["tree"]);
  assert.deepEqual(run({ search: "the", status: "scheduled" }), []);
});

test("search with platform icons", () => {
  assert.deepEqual(run({ search: "the", platforms: ["youtube"] }), ["cats"]);
  assert.deepEqual(run({ search: "the", platforms: ["youtube", "linkedin"] }), ["cats", "tree"]);
  assert.deepEqual(run({ search: "abelhas", platforms: ["youtube"] }), []);
});

test("search with an account", () => {
  assert.deepEqual(run({ search: "the", account: "li1" }), ["tree"]);
  assert.deepEqual(run({ search: "cats", account: "li1" }), []);
});

test("search with a date range", () => {
  assert.deepEqual(run({ search: "the", range: "past" }), ["cats", "tree"]);
  assert.deepEqual(run({ search: "casa", range: "upcoming" }), ["bees"]);
  assert.deepEqual(run({ search: "the", range: "today" }), ["tree"]);
});

test("search with a batch", () => {
  assert.deepEqual(run({ search: "the", batch: "b1" }), ["cats"]);
  assert.deepEqual(run({ search: "the", batch: "none" }), ["tree"]);
});

test("search with every filter at once", () => {
  assert.deepEqual(run({ search: "sentido youtube", status: "published", platforms: ["youtube"], account: "yt1", range: "week", batch: "b1" }), ["cats"]);
  assert.deepEqual(run({ search: "sentido youtube", status: "failed", platforms: ["youtube"], account: "yt1", range: "week" }), []);
});
