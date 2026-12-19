// SPDX-License-Identifier: AGPL-3.0-only

import { test } from "node:test";
import assert from "node:assert/strict";
import type { Media } from "@bindings/models";
import { buildPost, emptyDraft, insertVar, issues, linkParts, tagsLength, type Draft } from "@/lib/compose";
import { account, ctx } from "./fixtures.ts";

const video: Media = { path: "/v/myna.mp4", name: "myna.mp4", kind: "video", type: "video/mp4", size: 84e6 };
const now = new Date(2026, 11, 1, 12, 0);
const yt = account("yt1", "youtube", "Studio One");
const li = account("li1", "linkedin", "Daniel");
const draft = (d: Partial<Draft>): Draft => ({ ...emptyDraft(now), media: [video], title: "Why mynas repeat what you say", ...d });

test("validation names the account and the rule", () => {
  const c = { ...ctx([yt, li]), now };
  assert.deepEqual(issues(draft({ dests: [] }), c).map((i) => i.text), ["Pick at least one account to post to."]);
  const long = "x".repeat(104);
  assert.deepEqual(issues(draft({ dests: ["yt1"], title: long }), c), [], "no length until the service counted it");
  const counted = { ...c, lengths: { "t-yt1": { title: 104, description: 0 } } };
  assert.deepEqual(issues(draft({ dests: ["yt1"], title: long }), counted).map((i) => i.text), ["YouTube · Studio One: the title is 104 characters and the limit is 100. Shorten it or customize it for Studio One."]);
  assert.deepEqual(issues(draft({ dests: ["yt1"], title: " " }), c).map((i) => i.text), ["YouTube · Studio One needs a title."]);
  assert.deepEqual(issues(draft({ dests: ["yt1"], title: "a <b>" }), c).map((i) => i.text), ["YouTube · Studio One: the text cannot contain < or >."]);
  assert.equal(issues(draft({ dests: ["yt1", "li1"] }), c).length, 0);
});

test("a login that ends before the time is caught", () => {
  const soon = account("li1", "linkedin", "Daniel", { expiresAt: new Date(2026, 11, 2).toISOString(), status: "expiresSoon" });
  const d = draft({ dests: ["li1"], when: "later", date: "2026-12-05", time: "18:00" });
  assert.deepEqual(issues(d, { ...ctx([soon]), now }).map((i) => i.text), ["LinkedIn · Daniel: the login expires before this post is sent. Reconnect LinkedIn in Accounts first."]);
});

test("a follow-up over the limit shows in the summary", () => {
  const d = draft({ dests: ["yt1"], follow: { yt1: { to: "li1", text: "New video: {link}" } } });
  const c = { ...ctx([yt, li]), now, previews: { yt1: { text: "x", length: 3100, limit: 3000, thumbnail: false, problems: [] } } };
  assert.deepEqual(issues(d, c).map((i) => i.text), ["Follow-up on LinkedIn: the text is 3100 characters and the limit is 3000."]);
  const empty = draft({ dests: ["yt1"], follow: { yt1: { to: "li1", text: " " } } });
  assert.deepEqual(issues(empty, { ...ctx([yt, li]), now }).map((i) => i.text), ["Follow-up on LinkedIn: write the text."]);
});

test("tags count the YouTube way", () => {
  assert.equal(tagsLength(["birds", "myna facts"]), 5 + 12 + 1);
  assert.equal(tagsLength([]), 0);
});

test("the follow-up template inserts at the caret and links read as links", () => {
  assert.deepEqual(insertVar("New video: ", 11, 11, "{link}"), { text: "New video: {link}", caret: 17 });
  assert.deepEqual(insertVar("A B", 1, 2, "{title}"), { text: "A{title}B", caret: 8 });
  assert.deepEqual(linkParts("New video: https://youtu.be/k3 today"), [
    { text: "New video: ", link: false },
    { text: "https://youtu.be/k3", link: true },
    { text: " today", link: false },
  ]);
});

test("the post carries one target per account and its follow-up after it", () => {
  const d = draft({ dests: ["yt1"], thumb: "data:image/jpeg;base64,xx", follow: { yt1: { to: "li1", text: "New video: {link}" } }, custom: { yt1: { title: "Short", description: "" } } });
  const p = buildPost(d, ctx([yt, li]));
  assert.equal(p.targets?.length, 2);
  assert.equal(p.targets?.[0].id, "t-yt1");
  assert.equal(p.targets?.[0].title, "Short");
  assert.equal(p.targets?.[1].after, "t-yt1");
  assert.equal(p.targets?.[1].accountId, "li1");
  assert.equal(p.scheduleAt, null);
  assert.deepEqual(p.media, ["/v/myna.mp4"]);
});
