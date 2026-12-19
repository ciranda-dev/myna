// SPDX-License-Identifier: AGPL-3.0-only

process.env.TZ = "America/New_York";

import { test } from "node:test";
import assert from "node:assert/strict";
import type { AccountStats, TotalsAt, VideoStats } from "@bindings/models";
import { accountsWithVideos, anyGives, asksOf, averageView, bestHour, byHour, changeLine, changeSince, compact, count, gainOf, givesOf, has, hourLabel, nextSort, niceMax, readAgo, recipeOf, shortNote, signed, sortVideos, sourceName, sourceShares, postViews, sparkPoints, tagsOf, ticks, totalsOf, trendOf, viewSeries, watchTime } from "@/lib/stats";

const acc = (accountId: string, platform: string, gives: string[]): AccountStats => ({
  gives, missing: null, accountId, account: accountId, platform, at: "2026-12-01T10:00:00Z", totals: { followers: 0, views: 0, videos: 0 }, history: null, sources: null,
});

const video = (v: Partial<VideoStats>): VideoStats => ({
  views: 0, likes: 0, comments: 0, reposts: 0, watchMinutes: 0, averageSeconds: 0, averagePercent: 0, postId: "p", targetId: "t", accountId: "yt", account: "Studio One",
  platform: "youtube", title: "", url: "", thumbnail: "", publishedAt: null, imported: false, tags: null, at: "2026-12-01T10:00:00Z", growth: null, history: null, ...v,
});

const accounts = [acc("yt", "youtube", ["views", "likes", "comments", "followers", "watchMinutes", "averageSeconds", "averagePercent"]), acc("bs", "bluesky", ["likes", "comments", "reposts", "followers"])];
const gives = givesOf(accounts);
const titles = (list: VideoStats[]) => list.map((v) => v.title);

test("a number counts only when the account gives it and the video was read", () => {
  assert.equal(has(video({}), "views", gives), true);
  assert.equal(has(video({ accountId: "bs" }), "views", gives), false);
  assert.equal(has(video({ at: null }), "views", gives), false);
  assert.equal(has(video({ accountId: "gone" }), "likes", gives), false);
  assert.equal(anyGives(accounts, "reposts"), true);
  assert.equal(anyGives(accounts.slice(0, 1), "reposts"), false);
});

test("videos sort by a column with the ones without that number last", () => {
  const list = [
    video({ title: "b", views: 10, likes: 9, publishedAt: "2026-11-03T10:00:00Z" }),
    video({ title: "No views", accountId: "bs", views: 0, likes: 50, publishedAt: "2026-11-05T10:00:00Z" }),
    video({ title: "a", views: 300, likes: 1, publishedAt: "2026-11-01T10:00:00Z" }),
    video({ title: "Unread", views: 0, at: null }),
  ];
  assert.deepEqual(titles(sortVideos(list, { key: "views", dir: "desc" }, gives)), ["a", "b", "No views", "Unread"]);
  assert.deepEqual(titles(sortVideos(list, { key: "views", dir: "asc" }, gives)), ["b", "a", "No views", "Unread"]);
  assert.deepEqual(titles(sortVideos(list, { key: "likes", dir: "desc" }, gives)), ["No views", "b", "a", "Unread"]);
  assert.deepEqual(titles(sortVideos(list, { key: "publishedAt", dir: "desc" }, gives)), ["No views", "b", "a", "Unread"]);
  assert.deepEqual(titles(sortVideos(list, { key: "title", dir: "asc" }, gives)), ["a", "b", "No views", "Unread"]);
  assert.equal(list[0].title, "b");
});

test("a header click sorts most first, then flips", () => {
  assert.deepEqual(nextSort({ key: "views", dir: "desc" }, "likes"), { key: "likes", dir: "desc" });
  assert.deepEqual(nextSort({ key: "likes", dir: "desc" }, "likes"), { key: "likes", dir: "asc" });
  assert.deepEqual(nextSort({ key: "likes", dir: "asc" }, "title"), { key: "title", dir: "asc" });
});

test("numbers read short on cards and whole in tables", () => {
  assert.equal(count(1234567), "1,234,567");
  assert.equal(compact(0), "0");
  assert.equal(compact(9999), "9,999");
  assert.equal(compact(10000), "10K");
  assert.equal(compact(12340), "12.3K");
  assert.equal(compact(123456), "123K");
  assert.equal(compact(999999), "1M");
  assert.equal(compact(1250000), "1.3M");
  assert.equal(compact(2400000000), "2.4B");
  assert.equal(signed(1204), "+1,204");
  assert.equal(signed(-30), "-30");
  assert.equal(signed(0), "0");
});

test("watch time and the average view read in minutes, hours and a share", () => {
  assert.equal(watchTime(0), "0 min");
  assert.equal(watchTime(0.4), "under 1 min");
  assert.equal(watchTime(45), "45 min");
  assert.equal(watchTime(90), "1.5 h");
  assert.equal(watchTime(120), "2 h");
  assert.equal(watchTime(74400), "1,240 h");
  assert.equal(averageView(42, 63.4), "0:42 · 63%");
  assert.equal(averageView(75, 0), "1:15");
  assert.equal(averageView(0, 0), "0:00");
});

test("the last read says how long ago", () => {
  const now = new Date(2026, 11, 1, 12, 0);
  assert.equal(readAgo(null, now), "Not read yet");
  assert.equal(readAgo(new Date(2026, 11, 1, 11, 59, 50).toISOString(), now), "Read just now");
  assert.equal(readAgo(new Date(2026, 11, 1, 11, 35).toISOString(), now), "Read 25 min ago");
  assert.equal(readAgo(new Date(2026, 11, 1, 10, 0).toISOString(), now), "Read 2 h ago");
  assert.equal(readAgo(new Date(2026, 10, 29, 9, 0).toISOString(), now), "Read Sun, Nov 29 at 09:00");
});

test("traffic sources get readable names", () => {
  assert.equal(sourceName("YT_SEARCH"), "YouTube search");
  assert.equal(sourceName("SHORTS"), "Shorts feed");
  assert.equal(sourceName("RELATED_VIDEO"), "Suggested videos");
  assert.equal(sourceName("NO_LINK_OTHER"), "Direct or unknown");
  assert.equal(sourceName("CAMPAIGN_CARD"), "Campaign Card");
  assert.equal(sourceName("YT_NEW_THING"), "YouTube New Thing");
  assert.equal(sourceName("advertising"), "Advertising");
  assert.equal(sourceName(""), "Unknown");
});

test("sources show the biggest first and fold the tail", () => {
  const list = [
    { source: "YT_SEARCH", views: 10 },
    { source: "SHORTS", views: 70 },
    { source: "EXT_URL", views: 15 },
    { source: "PLAYLIST", views: 5 },
    { source: "HASHTAGS", views: 0 },
  ];
  assert.deepEqual(sourceShares(list, 2), [
    { name: "Shorts feed", views: 70, share: 0.7 },
    { name: "Other websites and apps", views: 15, share: 0.15 },
    { name: "Everything else", views: 15, share: 0.15 },
  ]);
  assert.equal(sourceShares(list).length, 4);
  assert.deepEqual(sourceShares([{ source: "SHORTS", views: 0 }]), []);
});

test("views average by the local hour a video went public", () => {
  const at = (h: number, day = 1) => new Date(2026, 10, day, h, 30).toISOString();
  const slots = byHour(
    [
      video({ views: 100, publishedAt: at(18) }),
      video({ views: 300, publishedAt: at(18, 2) }),
      video({ views: 900, publishedAt: at(9) }),
      video({ views: 5000, publishedAt: at(9), accountId: "bs" }),
      video({ views: 5000, publishedAt: at(7), at: null }),
      video({ views: 5000 }),
    ],
    gives,
  );
  assert.equal(slots.length, 24);
  assert.deepEqual(slots[18], { hour: 18, videos: 2, views: 400, average: 200 });
  assert.deepEqual(slots[9], { hour: 9, videos: 1, views: 900, average: 900 });
  assert.deepEqual(slots[7], { hour: 7, videos: 0, views: 0, average: 0 });
  assert.equal(bestHour(slots)?.hour, 9);
  assert.equal(bestHour(byHour([], gives)), null);
  assert.equal(hourLabel(9), "09:00");
});

test("the sparkline follows the number that moved", () => {
  const day = (d: number, followers: number, views: number): TotalsAt => ({ at: `2026-11-${String(d).padStart(2, "0")}T08:00:00Z`, followers, views, videos: 1 });
  assert.equal(trendOf([day(1, 5, 10)], ["totalViews"]), null);
  assert.deepEqual(trendOf([day(4, 7, 250), day(1, 5, 100), day(2, 5, 180)], ["followers", "totalViews"]), { key: "views", values: [100, 180, 250], change: 150, days: 3 });
  assert.deepEqual(trendOf([day(1, 5, 0), day(3, 9, 0)], ["followers", "totalViews"]), { key: "followers", values: [5, 9], change: 4, days: 2 });
  assert.equal(trendOf([day(4, 7, 250), day(1, 5, 100)], ["views", "followers"])?.key, "followers");
  assert.equal(trendOf([day(1, 5, 0), day(3, 9, 0)], ["likes"]), null);
  assert.equal(trendOf([day(1, 5, 0), day(3, 9, 0)], ["likes", "followers"])?.key, "followers");
  assert.deepEqual(sparkPoints([0, 50, 100], 104, 24, 2), [[2, 22], [52, 12], [102, 2]]);
  assert.deepEqual(sparkPoints([4, 4], 104, 24, 2), [[2, 12], [102, 12]]);
  assert.deepEqual(sparkPoints([4], 104, 24), []);
});

const hist = (...pts: [string, number, number][]): TotalsAt[] => pts.map(([at, views, followers]) => ({ at, views, followers, videos: 0 }));

test("a change is counted from the reading nearest a week before the newest", () => {
  const h = hist(["2026-12-01T10:00:00Z", 100, 5], ["2026-12-03T10:00:00Z", 150, 6], ["2026-12-10T10:00:00Z", 400, 9]);
  assert.deepEqual(changeSince(h, (p) => p.views), { change: 250, days: 7 });
  assert.deepEqual(changeSince(h.slice(1), (p) => p.views), { change: 250, days: 7 });
  assert.deepEqual(changeSince(h.slice(2), (p) => p.views), null);
  assert.deepEqual(changeSince(hist(["2026-12-08T10:00:00Z", 10, 0], ["2026-12-10T10:00:00Z", 30, 0]), (p) => p.views), { change: 20, days: 2 });
  assert.deepEqual(changeSince(hist(["2026-12-01T10:00:00Z", 100, 0], ["2026-12-06T10:00:00Z", 120, 0], ["2026-12-09T10:00:00Z", 160, 0], ["2026-12-10T10:00:00Z", 170, 0]), (p) => p.views, 1), { change: 10, days: 1 });
});

test("an account last read months ago still shows its last week", () => {
  const h = hist(["2026-05-01T10:00:00Z", 100, 0], ["2026-08-24T10:00:00Z", 500, 0], ["2026-08-31T10:00:00Z", 900, 0]);
  assert.deepEqual(changeSince(h, (p) => p.views), { change: 400, days: 7 });
  const t = totalsOf([{ ...acc("yt", "youtube", ["totalViews"]), totals: { followers: 0, views: 900, videos: 0 }, history: h }]);
  assert.deepEqual(t[0].change, { change: 400, days: 7 });
});

test("totals add up what each account gives, from its daily readings", () => {
  const yt = { ...acc("yt", "youtube", ["totalViews", "views", "followers"]), totals: { followers: 40, views: 1200, videos: 3 }, history: hist(["2026-12-03T10:00:00Z", 1000, 30], ["2026-12-10T10:00:00Z", 1200, 40]).map((p, i) => ({ ...p, videos: 2 + i })) };
  const yt2 = { ...acc("yt2", "youtube", ["totalViews", "views", "followers"]), totals: { followers: 6, views: 300, videos: 2 } };
  const bs = { ...acc("bs", "bluesky", ["likes", "followers"]), totals: { followers: 12, views: 0, videos: 30 } };
  const x = { ...acc("x", "x", ["views", "followers"]), totals: { followers: 3, views: 0, videos: 9 } };
  const off = { ...acc("li", "linkedin", []), at: null };
  const posts = [video({ accountId: "x", platform: "x", views: 70 }), video({ accountId: "x", platform: "x", views: 30 }), video({ accountId: "x", platform: "x", views: 999, at: null })];
  const t = totalsOf([yt, yt2, bs, x, off], posts);
  assert.deepEqual(t.map((r) => [r.key, r.label, r.value, r.change?.change ?? null, r.accounts, r.changed]), [
    ["views", "Views", 1600, 200, 3, 1],
    ["followers", "Followers", 61, 10, 4, 1],
    ["videos", "Videos", 5, 1, 2, 1],
  ]);
  assert.deepEqual(postViews(posts), new Map([["x", 100]]));
  assert.deepEqual(totalsOf([yt, yt2, bs, x, off])[0].accounts, 2, "an X account with no post read yet adds no views");
  assert.equal(totalsOf([yt, yt2])[1].label, "Subscribers");
  assert.deepEqual(totalsOf([off]), []);
});

test("totals add changes over one span, labelled with it", () => {
  const week = hist(["2026-12-03T10:00:00Z", 1000, 0], ["2026-12-09T10:00:00Z", 1100, 0], ["2026-12-10T10:00:00Z", 1200, 0]);
  const yt = { ...acc("yt", "youtube", ["totalViews"]), totals: { followers: 0, views: 1200, videos: 0 }, history: week };
  const fresh = { ...acc("yt2", "youtube", ["totalViews"]), totals: { followers: 0, views: 50, videos: 0 }, history: hist(["2026-12-09T10:00:00Z", 20, 0], ["2026-12-10T10:00:00Z", 50, 0]) };
  assert.deepEqual(totalsOf([yt, fresh])[0].change, { change: 130, days: 1 });
  assert.deepEqual(totalsOf([yt])[0].change, { change: 200, days: 7 });
  const sparse = { ...yt, history: hist(["2026-12-03T10:00:00Z", 0, 0], ["2026-12-10T10:00:00Z", 1000, 0]) };
  assert.deepEqual(totalsOf([sparse, fresh])[0], { ...totalsOf([sparse, fresh])[0], change: { change: 30, days: 1 }, changed: 1 }, "a week of one account is not added as one day");
  const x = { ...acc("x", "x", ["views"]), totals: { followers: 0, views: 0, videos: 0 } };
  const onlyX = totalsOf([x], [video({ accountId: "x", platform: "x", views: 40 })])[0];
  assert.deepEqual([onlyX.value, onlyX.change, onlyX.tracked], [40, null, 0]);
});

test("the chart has one line per account that counts views", () => {
  const yt = { ...acc("yt", "youtube", ["totalViews", "views"]), history: hist(["2026-12-03T10:00:00Z", 1000, 0], ["2026-12-01T10:00:00Z", 900, 0]) };
  const x = { ...acc("x", "x", ["views"]), history: hist(["2026-12-03T10:00:00Z", 0, 0]) };
  const s = viewSeries([yt, x, acc("bs", "bluesky", ["likes"]), acc("yt2", "youtube", ["totalViews"])]);
  assert.equal(s.length, 1);
  assert.deepEqual(s[0].points.map((p) => p.value), [900, 1000]);
  assert.equal(niceMax(0), 10);
  assert.equal(niceMax(1968), 2000);
  assert.equal(niceMax(2100), 2500);
  assert.equal(niceMax(7), 10);
  assert.deepEqual(ticks(2000), [0, 500, 1000, 1500, 2000]);
});

test("the table starts on the accounts that have videos", () => {
  const all = [acc("yt", "youtube", ["views"]), acc("li", "linkedin", []), acc("yt2", "youtube", ["views"])];
  assert.deepEqual(accountsWithVideos(all, [video({ accountId: "yt2" }), video({ accountId: "yt" })]), ["yt", "yt2"]);
  assert.deepEqual(accountsWithVideos(all, []), ["yt", "li", "yt2"]);
});

test("a recipe tag reads as its letter", () => {
  assert.equal(recipeOf(["birds", "recipe-c"]), "Recipe C");
  assert.equal(recipeOf(["Recipe A"]), "Recipe A");
  assert.equal(recipeOf(["recipe"]), "Recipe");
  assert.equal(recipeOf(["recipes", "x"]), "");
  assert.equal(recipeOf(null), "");
});

test("what Myna can ask for is listed once per account, and the rest is one short line", () => {
  const need = (canAsk: boolean) => ({ code: "stats_not_allowed", key: canAsk ? "youtube-analytics" : "tiktok-stats", label: "Allow", numbers: [], text: "First sentence. Second one.", canAsk });
  const yt = { ...acc("yt", "youtube", ["views"]), missing: [need(true)] };
  const tt = { ...acc("tt", "tiktok", []), missing: [need(false)] };
  assert.deepEqual(asksOf([yt, tt]).map((a) => a.accountId), ["yt"]);
  assert.equal(shortNote(tt), "First sentence.");
  assert.equal(shortNote({ ...acc("bs", "bluesky", []), note: "Bluesky does not count views." }), "Bluesky does not count views.");
  assert.equal(shortNote(yt), "");
});

test("a video's views of the last week come from its daily readings", () => {
  const v = video({ history: [{ at: "2026-12-02T10:00:00Z", views: 10, likes: 0, comments: 0, reposts: 0, watchMinutes: 0, averageSeconds: 0, averagePercent: 0 }, { at: "2026-12-10T10:00:00Z", views: 60, likes: 0, comments: 0, reposts: 0, watchMinutes: 0, averageSeconds: 0, averagePercent: 0 }] });
  assert.deepEqual(gainOf(v), { change: 50, days: 8 });
  assert.equal(gainOf(video({})), null);
});

test("a change reads as a signed count over its days", () => {
  assert.equal(changeLine({ change: 1240, days: 7 }), "+1,240 in 7 days");
  assert.equal(changeLine({ change: -3, days: 1 }), "-3 in 1 day");
  assert.equal(changeLine({ change: 0, days: 7 }), "No change in 7 days");
  assert.equal(changeLine({ change: 0, days: 7 }, "stats.noneNewIn"), "None new in 7 days");
});

test("tags add up the given videos, best average first", () => {
  const list = tagsOf([video({ tags: ["Recipe-C", "birds"], views: 100, likes: 4 }), video({ tags: ["recipe-c"], views: 300, comments: 2 }), video({ views: 900 })]);
  assert.deepEqual(list, [
    { tag: "recipe-c", videos: 2, views: 400, likes: 4, comments: 2, averageViews: 200 },
    { tag: "birds", videos: 1, views: 100, likes: 4, comments: 0, averageViews: 100 },
  ]);
  assert.deepEqual(tagsOf([]), []);
});
