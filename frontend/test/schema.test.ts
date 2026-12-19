// SPDX-License-Identifier: AGPL-3.0-only

import { test } from "node:test";
import assert from "node:assert/strict";
import type { Creator, Field, Media, PlatformInfo } from "@bindings/models";
import { emptyDraft, issues, type Draft } from "@/lib/compose";
import { effective, hints, schemaProblems, withHashtags } from "@/lib/schema";
import { account, tiktok } from "./fixtures.ts";

const fields: Field[] = [
  { key: "mode", label: "How to send", type: "select", default: "post", advanced: false, api: "", options: [{ value: "post", label: "Post now" }, { value: "draft", label: "Save as draft" }] },
  { key: "privacy_level", label: "Who can view this video", type: "select", dynamic: true, required: true, when: "mode=post", advanced: false, api: "",
    options: [{ value: "PUBLIC_TO_EVERYONE", label: "Everyone" }, { value: "SELF_ONLY", label: "Only me", private: true, off: "brand_content=true", offWhy: "Branded content visibility cannot be set to private." }] },
  { key: "allow_comment", label: "Allow comments", type: "toggle", when: "mode=post", advanced: false, api: "" },
  { key: "disclose", label: "Disclose video content", type: "toggle", when: "mode=post", advanced: false, api: "" },
  { key: "brand_organic", label: "Your brand", type: "toggle", when: "mode=post,disclose=true", advanced: false, api: "" },
  { key: "brand_content", label: "Branded content", type: "toggle", when: "mode=post,disclose=true", off: "privacy_level=SELF_ONLY", offWhy: "Branded content visibility cannot be set to private.", advanced: false, api: "",
    notes: [
      { when: "brand_organic=true,brand_content=false", text: "Your video will be labeled as 'Promotional content'" },
      { when: "brand_content=true", text: "Your video will be labeled as 'Paid partnership'" },
      { when: "brand_organic=false,brand_content=false", text: "You need to indicate if your content promotes yourself, a third party, or both.", stop: true },
    ] },
];
const tt: PlatformInfo = { ...tiktok, creator: true, hashtags: true, description: { max: 2200, bytes: false, required: false }, fields,
  notices: [{ when: "mode=post,brand_content=false", text: "By posting, you agree to TikTok's Music Usage Confirmation.", links: [{ text: "Music Usage Confirmation", url: "https://www.tiktok.com/legal/page/global/music-usage-confirmation/en" }] }] };
const info: Creator = { name: "Studio One", username: "studio_one", photo: "", maxDuration: 180, off: {},
  choices: { privacy_level: [{ value: "PUBLIC_TO_EVERYONE", label: "Everyone" }, { value: "SELF_ONLY", label: "Only me" }] } };
const video: Media = { path: "/v/myna.mp4", name: "myna.mp4", kind: "video", type: "video/mp4", size: 84e6, duration: 42 };
const now = new Date(2026, 11, 1, 12, 0);
const acc = account("tt1", "tiktok", "@studio_one");
const ctx = (creator?: Creator) => ({ accounts: new Map([["tt1", acc]]), platforms: new Map([["tiktok", tt]]), previews: {}, creators: creator ? { tt1: { info: creator } } : {}, now });
const draft = (options: Record<string, unknown>, d: Partial<Draft> = {}): Draft => ({ ...emptyDraft(now), media: [video], dests: ["tt1"], options: { tt1: options }, ...d });

test("hidden options are dropped and defaults filled", () => {
  assert.deepEqual(effective(fields, { mode: "draft", privacy_level: "SELF_ONLY", disclose: true }), { mode: "draft" });
  assert.deepEqual(effective(fields, { brand_content: true, privacy_level: "SELF_ONLY" }), { mode: "post", privacy_level: "SELF_ONLY" });
});

test("TikTok's rules show as issues", () => {
  const texts = (o: Record<string, unknown>, d?: Partial<Draft>) => issues(draft(o, d), ctx(info)).map((i) => i.text);
  assert.deepEqual(texts({}), ["TikTok · @studio_one: Choose who can view this video."]);
  assert.deepEqual(texts({ mode: "draft" }), []);
  assert.deepEqual(texts({ privacy_level: "PUBLIC_TO_EVERYONE", disclose: true }), ["TikTok · @studio_one: You need to indicate if your content promotes yourself, a third party, or both."]);
  assert.deepEqual(texts({ privacy_level: "SELF_ONLY", disclose: true, brand_content: true }), ["TikTok · @studio_one: Branded content visibility cannot be set to private."]);
  assert.deepEqual(texts({ privacy_level: "SELF_ONLY", disclose: true, brand_organic: true }), []);
  assert.deepEqual(texts({ privacy_level: "MUTUAL_FOLLOW_FRIENDS" }), ["TikTok · @studio_one: Choose who can view this video again: this account does not offer that choice now."]);
  assert.deepEqual(texts({ privacy_level: "SELF_ONLY" }, { media: [{ ...video, duration: 200 }] }), ["TikTok · @studio_one: the video is 3:20 and this account can post up to 3:00. Trim it or save it as a draft."]);
  assert.deepEqual(issues(draft({ privacy_level: "SELF_ONLY" }), ctx()).map((i) => i.text), ["TikTok · @studio_one: reading this account's settings from TikTok."]);
});

test("labels and consent follow the choices", () => {
  const notes = (o: Record<string, unknown>) => hints(fields[5].notes, effective(fields, o)).map((h) => h.text);
  assert.deepEqual(notes({ disclose: true, brand_organic: true }), ["Your video will be labeled as 'Promotional content'"]);
  assert.deepEqual(notes({ disclose: true, brand_organic: true, brand_content: true }), ["Your video will be labeled as 'Paid partnership'"]);
  assert.equal(hints(tt.notices, effective(fields, { mode: "draft" })).length, 0);
  assert.equal(hints(tt.notices, effective(fields, {})).length, 1);
  assert.deepEqual(schemaProblems(tt, effective(fields, { privacy_level: "PUBLIC_TO_EVERYONE" }), info), []);
});

test("the caption carries the hashtags", () => {
  assert.equal(withHashtags("Five birds ", ["#birds", "lock picking"]), "Five birds\n\n#birds #lockpicking");
  assert.equal(withHashtags("Five birds", []), "Five birds");
});
