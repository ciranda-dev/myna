// SPDX-License-Identifier: AGPL-3.0-only

import { test } from "node:test";
import assert from "node:assert/strict";
import type { Media, PlatformInfo } from "@bindings/models";
import { addVideos, emptyDraft, issues, type Draft } from "@/lib/compose";
import { optionOff, rulesProblem } from "@/lib/schema";
import { account, youtube } from "./fixtures.ts";

const noPhotos = "Instagram's API takes photos only from a public web address, so Myna, which sends straight from your computer, cannot post them.";
const instagram: PlatformInfo = {
  ...youtube, id: "instagram", name: "Instagram", schedule: "app", title: { max: 0, bytes: false, weighted: false, required: false },
  description: { max: 2200, bytes: false, weighted: false, required: false }, maxBytes: 300e6, videos: 20, mediaNote: noPhotos, forbidden: "",
  types: ["video/mp4", "video/quicktime"], minSeconds: 3, maxSeconds: 0,
  fields: [
    { key: "post_as", label: "Post as", type: "select", default: "reel", advanced: false, api: "media_type",
      options: [{ value: "reel", label: "Reel" }, { value: "story", label: "Story" }, { value: "carousel", label: "Carousel of videos" }, { value: "photo", label: "Photo", off: "post_as=photo", offWhy: noPhotos }] },
  ],
  rules: [
    { when: "post_as=reel", name: "An Instagram Reel", min: 0, max: 1, minSeconds: 3, maxSeconds: 900, maxBytes: 300e6, minRatio: 0.01, maxRatio: 10, fix: "Choose Carousel of videos in Post as to post several." },
    { when: "post_as=story", name: "An Instagram Story", min: 0, max: 1, minSeconds: 3, maxSeconds: 60, maxBytes: 100e6, minRatio: 0.1, maxRatio: 10, fix: "Choose Carousel of videos in Post as to post several.", noCaption: true },
    { when: "post_as=carousel", name: "An Instagram carousel", min: 2, max: 20, minSeconds: 0, maxSeconds: 0, maxBytes: 0, minRatio: 0, maxRatio: 0, fix: "Add videos, or post one video as a Reel." },
  ],
};
const v = (name: string, extra: Partial<Media> = {}): Media => ({ path: "/v/" + name, name, kind: "video", type: "video/mp4", size: 20e6, duration: 30, width: 1080, height: 1920, ...extra });
const photo: Media = { path: "/v/p.jpg", name: "p.jpg", kind: "image", type: "image/jpeg", size: 1e6, width: 1080, height: 1080 };
const now = new Date(2026, 11, 1, 12, 0);
const ctx = { accounts: new Map([["ig", account("ig", "instagram", "@studio_one")], ["yt", account("yt", "youtube", "Studio One")]]), platforms: new Map([["instagram", instagram], ["youtube", youtube]]), previews: {}, now };
const texts = (media: Media[], options: Record<string, unknown> = {}, dests = ["ig"]) => {
  const d: Draft = { ...emptyDraft(now), media, dests, title: "Hi", options: { ig: options } };
  return issues(d, ctx).map((i) => i.text);
};

test("an Instagram Reel, Story and carousel take what Meta allows", () => {
  assert.deepEqual(texts([v("a.mp4")]), []);
  assert.deepEqual(texts([v("a.mp4")], { post_as: "story" }), []);
  assert.deepEqual(texts([v("a.mp4"), v("b.mp4")], { post_as: "carousel" }), []);
  assert.deepEqual(texts([v("a.mp4"), v("b.mp4")]), ["Instagram · @studio_one: An Instagram Reel has one video, and this post has 2. Choose Carousel of videos in Post as to post several."]);
  assert.deepEqual(texts([v("a.mp4")], { post_as: "carousel" }), ["Instagram · @studio_one: An Instagram carousel has 2 to 20 videos, and this post has 1. Add videos, or post one video as a Reel."]);
  assert.deepEqual(texts(Array.from({ length: 21 }, (_, i) => v(i + ".mp4")), { post_as: "carousel" }), ["Instagram · @studio_one: An Instagram carousel has 2 to 20 videos, and this post has 21. Add videos, or post one video as a Reel."]);
  assert.deepEqual(texts([v("a.mp4", { duration: 61 })], { post_as: "story" }), ["Instagram · @studio_one: An Instagram Story takes videos of 3 seconds to 1 minute, and this video is 1:01."]);
  assert.deepEqual(texts([v("a.mp4", { size: 120e6 })], { post_as: "story" }), ["Instagram · @studio_one: An Instagram Story takes videos up to 100 MB, and this video is 120 MB."]);
  assert.deepEqual(texts([v("a.mp4", { width: 100, height: 1200 })], { post_as: "story" }), ["Instagram · @studio_one: An Instagram Story takes videos from 1:10 to 10:1, width to height, and this video is 100 × 1200."]);
  assert.deepEqual(texts([v("a.mp4", { duration: 2 })]), ["Instagram · @studio_one: Instagram takes videos of at least 3 seconds, and this one is 0:02."]);
  assert.deepEqual(texts([v("a.mp4", { duration: 2 })], { post_as: "story" }), ["Instagram · @studio_one: Instagram takes videos of at least 3 seconds, and this one is 0:02."]);
  assert.deepEqual(texts([v("a.mp4", { type: "video/webm" })]), ["Instagram · @studio_one: Instagram takes MP4 and MOV videos, not WebM."]);
});

test("a Story shows no caption, so a long one does not block it", () => {
  const long = { "t-ig": { title: 0, description: 2300 } };
  const d = (options: Record<string, unknown>): Draft => ({ ...emptyDraft(now), media: [v("a.mp4")], dests: ["ig"], title: "Hi", options: { ig: options } });
  assert.deepEqual(issues(d({ post_as: "story" }), { ...ctx, lengths: long }).map((i) => i.text), []);
  assert.equal(issues(d({}), { ...ctx, lengths: long }).length, 1);
});

test("photos on Instagram say why in one sentence", () => {
  assert.deepEqual(texts([photo]), ["Instagram · @studio_one: " + noPhotos]);
  assert.deepEqual(texts([v("a.mp4")], { post_as: "photo" }), ["Instagram · @studio_one: " + noPhotos]);
});

test("several videos go only where a post takes them, never mixed with pictures", () => {
  assert.deepEqual(texts([v("a.mp4"), v("b.mp4")], { post_as: "carousel" }, ["ig", "yt"]), ["YouTube · Studio One takes one video per post. Remove the other videos or this account."]);
  assert.ok(texts([v("a.mp4"), photo], { post_as: "carousel" }).includes("A post takes videos or pictures, not both. Remove the other files."));
});

test("a length just past a limit shows the hundredths that miss it", () => {
  assert.deepEqual(texts([v("a.mp4", { duration: 60.3 })], { post_as: "story" }), ["Instagram · @studio_one: An Instagram Story takes videos of 3 seconds to 1 minute, and this video is 1:00.3."]);
  assert.deepEqual(texts([v("a.mp4", { duration: 900.3 })]), ["Instagram · @studio_one: An Instagram Reel takes videos of 3 seconds to 15 minutes, and this video is 15:00.3."]);
  assert.equal(rulesProblem(instagram, { post_as: "reel" }, [v("a.mp4", { duration: 2.96 })]), "An Instagram Reel takes videos of 3 seconds to 15 minutes, and this video is 0:02.96.");
  assert.deepEqual(texts([v("a.mp4", { duration: 60 })], { post_as: "story" }), []);
});

test("several photos say the reason once", () => {
  assert.deepEqual(texts([photo, { ...photo, path: "/v/q.jpg" }]), ["Instagram · @studio_one: " + noPhotos]);
});

test("videos added for a carousel keep their order and skip pictures and repeats", () => {
  const a = v("a.mp4"), b = v("b.mp4");
  assert.deepEqual(addVideos([a], [b, a]), { media: [a, b], already: [a] });
  assert.equal(addVideos([a], [photo]), "Add videos only: a post has videos or pictures, not both.");
});

test("a choice is off when picking it would turn it off", () => {
  const f = instagram.fields![0];
  assert.equal(optionOff(f, f.options![3], { post_as: "reel" }), noPhotos);
  assert.equal(optionOff(f, f.options![1], { post_as: "reel" }), "");
  const privacy = { key: "privacy_level", label: "Who can view", type: "select", advanced: false, api: "" };
  const self = { value: "SELF_ONLY", label: "Only me", off: "brand_content=true", offWhy: "Branded content visibility cannot be set to private." };
  assert.equal(optionOff(privacy, self, { brand_content: false }), "");
  assert.equal(optionOff(privacy, self, { brand_content: true }), self.offWhy);
});
