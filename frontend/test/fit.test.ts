// SPDX-License-Identifier: AGPL-3.0-only

import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import type { Media, PlatformInfo } from "@bindings/models";
import { batchProblem, followChoices, mediaProblem, seconds, takesLine, unfit } from "@/lib/fit";
import { emptyDraft, issues } from "@/lib/compose";
import { account, ctx, linkedin, tiktok, youtube } from "./fixtures.ts";

const video = (type = "video/mp4", duration = 60, size = 1e6): Media => ({ path: "/v/a", name: "a", kind: "video", type, size, duration });
const picture = (type = "image/jpeg"): Media => ({ path: "/p/" + type, name: "p", kind: "image", type, size: 1e6 });
const bluesky: PlatformInfo = { ...linkedin, id: "bluesky", name: "Bluesky", types: ["video/mp4", "image/jpeg", "image/png", "image/webp"], pictures: 4, minSeconds: 0, maxSeconds: 600, maxBytes: 300e6 };
const x: PlatformInfo = { ...linkedin, id: "x", name: "X", types: ["video/mp4", "video/quicktime", "image/jpeg", "image/png", "image/webp"], pictures: 4, minSeconds: 0, maxSeconds: 0 };
const instagram: PlatformInfo = { ...youtube, id: "instagram", name: "Instagram", text: false, links: true };

test("each platform says in one sentence why it cannot post a file, as validate does", () => {
  assert.equal(mediaProblem(youtube, [picture()]), "YouTube takes only videos.");
  assert.equal(mediaProblem(tiktok, [picture()]), "TikTok takes only videos.");
  assert.equal(mediaProblem(linkedin, [video("video/webm")]), "LinkedIn takes MP4 videos, not WebM.");
  assert.equal(mediaProblem(linkedin, [picture("image/webp")]), "LinkedIn takes JPEG and PNG pictures, not WebP.");
  assert.equal(mediaProblem(linkedin, [video("video/mp4", 2)]), "LinkedIn takes videos of 3 seconds to 30 minutes, and this one is 0:02.");
  assert.equal(mediaProblem(bluesky, [video("video/mp4", 661)]), "Bluesky takes videos up to 10 minutes, and this one is 11:01.");
  assert.equal(mediaProblem(bluesky, Array(5).fill(picture())), "Bluesky takes up to 4 pictures in a post, and this one has 5.");
  assert.equal(mediaProblem(x, [video("video/webm")]), "X takes MP4 and MOV videos, not WebM.");
  assert.equal(mediaProblem(x, Array(4).fill(picture())), "");
  assert.equal(mediaProblem({ ...tiktok, maxBytes: 4 * 2 ** 30 }, [video("video/mp4", 60, 5 * 2 ** 30)]), "TikTok takes files up to 4 GB.");
  for (const p of [youtube, tiktok, linkedin, bluesky, x]) assert.equal(mediaProblem(p, [video()]), "", p.name);
  assert.equal(mediaProblem({ ...youtube, name: "Clip", minSeconds: 3 }, [video("video/mp4", 2)]), "Clip takes videos of at least 3 seconds, and this one is 0:02.");
  assert.equal(mediaProblem(bluesky, [video("video/mp4", 600.3)]), "Bluesky takes videos up to 10 minutes, and this one is 10:01.");
  assert.equal(mediaProblem(linkedin, [video("video/mp4", 2.9)]), "LinkedIn takes videos of 3 seconds to 30 minutes, and this one is 0:02.");
  assert.equal(seconds(140), "2:20");
  assert.equal(seconds(43200), "12 hours");
});

test("a batch account is off only when it can take none of the files", () => {
  assert.equal(batchProblem(youtube, [picture(), video()]), "");
  assert.equal(batchProblem(youtube, [picture(), picture()]), "YouTube takes only videos.");
  assert.equal(batchProblem(youtube, []), "");
});

test("a picture unselects the accounts that take only videos", () => {
  const c = ctx([account("yt1", "youtube", "Studio"), account("li1", "linkedin", "Daniel")]);
  assert.deepEqual(unfit(["yt1", "li1"], [picture()], c.accounts, c.platforms), [{ id: "yt1", why: "YouTube takes only videos." }]);
  assert.deepEqual(unfit(["yt1", "li1"], [video()], c.accounts, c.platforms), []);
  assert.deepEqual(unfit(["yt1"], [], c.accounts, c.platforms), []);
  const d = { ...emptyDraft(), media: [picture()], title: "Hi", dests: ["yt1"] };
  assert.deepEqual(issues(d, { ...c, previews: {} }).map((i) => i.text), ["YouTube · Studio: YouTube takes only videos."]);
});

test("follow-ups list every text account, the ones to reconnect, the platforms to connect and why others are missing", () => {
  const accounts = [account("yt1", "youtube", "Studio"), account("li1", "linkedin", "Daniel"), account("bs1", "bluesky", "Ciranda", { status: "needsReconnect" })];
  const platforms = new Map([youtube, tiktok, linkedin, bluesky, x, instagram].map((p) => [p.id, { ...p, text: p.id === "linkedin" || p.id === "bluesky" || p.id === "x" }]));
  const c = { accounts: new Map(accounts.map((a) => [a.id, a])), platforms };
  const f = followChoices("yt1", c.accounts, c.platforms);
  assert.deepEqual(f.choices, [
    { value: "li1", label: "LinkedIn · Daniel", disabled: false },
    { value: "bs1", label: "Bluesky · Ciranda (reconnect first)", disabled: true },
  ]);
  assert.deepEqual(f.usable.map((u) => u.value), ["li1"]);
  assert.deepEqual(f.connect.map((p) => p.name), ["X"]);
  assert.equal(f.why, "YouTube, TikTok and Instagram cannot post text alone, so they are not offered here.");
  assert.deepEqual(followChoices("li1", c.accounts, c.platforms).choices.map((x) => x.value), ["bs1"]);
  const d = { ...emptyDraft(), media: [video()], title: "Hi", dests: ["yt1"], follow: { yt1: { to: "bs1", text: "{link}" } } };
  assert.deepEqual(issues(d, { ...c, previews: {} }).map((i) => i.text), ["Follow-up on Bluesky: reconnect Ciranda in Accounts first, or pick another account."]);
});

test("Settings says what each platform takes before anyone connects", () => {
  assert.equal(takesLine(linkedin), "Takes videos (MP4) and pictures (JPEG, PNG), files up to 256 GB, up to 20 pictures in a post, videos of 3 seconds to 30 minutes. It can post a follow-up with a link.");
  assert.equal(takesLine(youtube), "Takes videos, files up to 256 GB. It cannot post text alone, so it is never a follow-up.");
});

test("the window says the same sentence as validate for every platform", () => {
  // written by go test ./internal/app -run TestMediaSentences -update
  const cases = JSON.parse(readFileSync(new URL("../../internal/app/testdata/media-sentences.json", import.meta.url), "utf8"));
  assert.ok(cases.length > 50);
  for (const c of cases) assert.equal(mediaProblem(c.platform, c.files), c.want, c.platform.name + " " + JSON.stringify(c.files.slice(0, 1)));
});
