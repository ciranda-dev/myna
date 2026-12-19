// SPDX-License-Identifier: AGPL-3.0-only

import type { AccountStats, Numbers, StatsNeed, TagStats, TotalsAt, VideoStats } from "@bindings/models";
import { duration, when } from "@/lib/format";
import { num, t, type Key } from "@/i18n/index";
import { goText } from "@/i18n/go";

export type NumberKey = keyof Numbers;
export type SortKey = NumberKey | "title" | "publishedAt";
export type SortDir = "asc" | "desc";
export interface Sort {
  key: SortKey;
  dir: SortDir;
}

export type Gives = Map<string, Set<string>>;

export const givesOf = (accounts: AccountStats[]): Gives => new Map(accounts.map((a) => [a.accountId, new Set(a.gives ?? [])]));

export const anyGives = (accounts: AccountStats[], key: string) => accounts.some((a) => a.gives?.includes(key));

export function has(v: VideoStats, key: NumberKey, gives: Gives): boolean {
  return !!v.at && !!gives.get(v.accountId)?.has(key);
}

export function sortValue(v: VideoStats, key: SortKey, gives: Gives): number | string | null {
  if (key === "title") return v.title.toLowerCase();
  if (key === "publishedAt") return v.publishedAt ? new Date(v.publishedAt).getTime() : null;
  return has(v, key, gives) ? v[key] : null;
}

export function sortVideos(videos: VideoStats[], sort: Sort, gives: Gives): VideoStats[] {
  const sign = sort.dir === "asc" ? 1 : -1;
  return videos
    .map((v) => ({ v, x: sortValue(v, sort.key, gives) }))
    .toSorted((a, b) => {
      if (a.x === null || b.x === null) return a.x === b.x ? 0 : a.x === null ? 1 : -1;
      if (typeof a.x === "string" || typeof b.x === "string") return sign * String(a.x).localeCompare(String(b.x));
      return sign * (a.x - b.x);
    })
    .map((p) => p.v);
}

export const firstDir = (key: SortKey): SortDir => (key === "title" ? "asc" : "desc");

export const nextSort = (now: Sort, key: SortKey): Sort => (now.key === key ? { key, dir: now.dir === "asc" ? "desc" : "asc" } : { key, dir: firstDir(key) });

export const count = (n: number) => num(Math.round(n));

const units: [number, Key][] = [
  [1e3, "stats.thousands"],
  [1e6, "stats.millions"],
  [1e9, "stats.billions"],
];

export function compact(n: number): string {
  const a = Math.abs(n);
  if (a < 10000) return count(n);
  const [div, unit] = units[a < 999950 ? 0 : a < 999950000 ? 1 : 2];
  const x = n / div;
  return t(unit, { n: num(x, { maximumFractionDigits: Math.abs(x) < 100 ? 1 : 0, useGrouping: false }) });
}

export function watchTime(minutes: number): string {
  if (minutes < 1) return minutes > 0 ? t("stats.underOneMinute") : t("stats.minutes", { n: 0 });
  if (minutes < 60) return t("stats.minutes", { n: Math.round(minutes) });
  const h = minutes / 60;
  return t("stats.hours", { n: h < 100 ? num(h, { maximumFractionDigits: 1 }) : count(h) });
}

export function averageView(seconds: number, percent: number): string {
  const time = seconds > 0 ? duration(seconds) : "0:00";
  return percent > 0 ? time + " · " + num(Math.round(percent) / 100, { style: "percent" }) : time;
}

export function readAgo(at: string | null | undefined, now = new Date()): string {
  if (!at) return t("stats.notReadYet");
  const d = new Date(at);
  const m = Math.max(0, Math.round((now.getTime() - d.getTime()) / 60000));
  if (m < 1) return t("stats.readJustNow");
  if (m < 60) return t("stats.readMinutesAgo", { n: m });
  const h = Math.round(m / 60);
  if (h < 24) return t("stats.readHoursAgo", { n: h });
  return t("stats.readAt", { when: when(d, now) });
}

const sources: Record<string, Key> = {
  YT_SEARCH: "stats.sourceYtSearch",
  SHORTS: "stats.sourceShorts",
  SUBSCRIBER: "stats.sourceSubscriber",
  EXT_URL: "stats.sourceExtUrl",
  NO_LINK_OTHER: "stats.sourceDirect",
  RELATED_VIDEO: "stats.sourceRelated",
  YT_CHANNEL: "stats.sourceChannel",
  PLAYLIST: "stats.sourcePlaylist",
  NOTIFICATION: "stats.sourceNotification",
  END_SCREEN: "stats.sourceEndScreen",
  YT_OTHER_PAGE: "stats.sourceYtOther",
  HASHTAGS: "stats.sourceHashtags",
  SOUND_PAGE: "stats.sourceSound",
};

export function sourceName(code: string): string {
  if (sources[code]) return t(sources[code]);
  const words = code.trim().split(/[\s_-]+/).filter(Boolean);
  if (!words.length) return t("stats.sourceUnknown");
  return words.map((w) => (w.toUpperCase() === "YT" ? "YouTube" : w.charAt(0).toUpperCase() + w.slice(1).toLowerCase())).join(" ");
}

export interface SourceShare {
  name: string;
  views: number;
  share: number;
}

export function sourceShares(list: { source: string; views: number }[], top = 5): SourceShare[] {
  const sorted = list.filter((s) => s.views > 0).toSorted((a, b) => b.views - a.views);
  const total = sorted.reduce((n, s) => n + s.views, 0);
  if (!total) return [];
  const out = sorted.slice(0, top).map((s) => ({ name: sourceName(s.source), views: s.views, share: s.views / total }));
  const rest = sorted.slice(top).reduce((n, s) => n + s.views, 0);
  if (rest) out.push({ name: t("stats.sourceRest"), views: rest, share: rest / total });
  return out;
}

export interface HourSlot {
  hour: number;
  videos: number;
  views: number;
  average: number;
}

export function byHour(videos: VideoStats[], gives: Gives): HourSlot[] {
  const slots: HourSlot[] = Array.from({ length: 24 }, (_, hour) => ({ hour, videos: 0, views: 0, average: 0 }));
  for (const v of videos) {
    if (!v.publishedAt || !has(v, "views", gives)) continue;
    const s = slots[new Date(v.publishedAt).getHours()];
    s.videos++;
    s.views += v.views;
  }
  for (const s of slots) s.average = s.videos ? s.views / s.videos : 0;
  return slots;
}

export function bestHour(slots: HourSlot[]): HourSlot | null {
  return slots.reduce<HourSlot | null>((best, s) => (s.videos && (!best || s.average > best.average) ? s : best), null);
}

export const hourLabel = (hour: number) => String(hour).padStart(2, "0") + ":00";

export interface Trend {
  key: "views" | "followers";
  values: number[];
  change: number;
  days: number;
}

export function trendOf(history: TotalsAt[], gives: string[]): Trend | null {
  const points = history.toSorted((a, b) => a.at.localeCompare(b.at));
  if (points.length < 2) return null;
  const keys = (["views", "followers"] as const).filter((k) => gives.includes(k === "views" ? "totalViews" : k));
  const key = keys.find((k) => points.some((p) => p[k] !== points[0][k])) ?? keys[0];
  if (!key) return null;
  const values = points.map((p) => p[key]);
  const days = Math.max(1, Math.round((new Date(points[points.length - 1].at).getTime() - new Date(points[0].at).getTime()) / 86400000));
  return { key, values, change: values[values.length - 1] - values[0], days };
}

export function sparkPoints(values: number[], w: number, h: number, pad = 2): [number, number][] {
  if (values.length < 2) return [];
  const min = Math.min(...values);
  const span = Math.max(...values) - min;
  const step = (w - pad * 2) / (values.length - 1);
  const round = (n: number) => Math.round(n * 10) / 10;
  return values.map((v, i) => [round(pad + i * step), round(span ? h - pad - ((v - min) / span) * (h - pad * 2) : h / 2)]);
}

export const growthKeys = ["1h", "24h", "7d", "28d"] as const;

export const growthLabels: Record<(typeof growthKeys)[number], Key> = { "1h": "stats.after1h", "24h": "stats.after24h", "7d": "stats.after7d", "28d": "stats.after28d" };

export const signed = (n: number) => (n > 0 ? "+" : "") + compact(n);

export const dayMs = 86400000;

export interface Change {
  change: number;
  days: number;
}

// changeSince compares the newest reading with the one nearest to `days` before it, so an account read long ago still
// shows its last week, and the days are the real span between the two readings.
export function changeSince<T extends { at: string }>(history: T[], value: (p: T) => number, days = 7): Change | null {
  const points = history.toSorted((a, b) => a.at.localeCompare(b.at));
  if (points.length < 2) return null;
  const time = (p: T) => new Date(p.at).getTime();
  const last = points[points.length - 1];
  const target = time(last) - days * dayMs;
  const base = points.slice(0, -1).reduce((b, p) => (Math.abs(time(p) - target) < Math.abs(time(b) - target) ? p : b));
  return { change: value(last) - value(base), days: Math.max(1, Math.round((time(last) - time(base)) / dayMs)) };
}

export type TotalKey = "views" | "followers" | "videos";

export interface Total {
  key: TotalKey;
  label: string;
  value: number;
  change: Change | null;
  accounts: number;
  // changed is how many of the accounts the change counts: one with a single reading has no change yet. tracked is
  // how many keep a daily reading of this number at all: X's views are the posts' views, not a history.
  changed: number;
  tracked: number;
}

export const countsPosts = (platform: string) => ["linkedin", "facebook", "bluesky", "x"].includes(platform);

// postViews adds up the views read on each account's posts, for platforms that give no account total, such as X; an
// account with no post read yet is left out rather than shown as 0.
export function postViews(videos: VideoStats[]): Map<string, number> {
  const out = new Map<string, number>();
  for (const v of videos) if (v.at) out.set(v.accountId, (out.get(v.accountId) ?? 0) + v.views);
  return out;
}

export const viewsFromPosts = (a: AccountStats) => !!a.gives?.includes("views") && !a.gives.includes("totalViews");

// changeOf adds the accounts' changes over one span: the shortest one any of them has, up to a week.
function changeOf(accounts: AccountStats[], value: (p: TotalsAt) => number): { change: Change | null; changed: number } {
  const week = accounts.map((a) => changeSince(a.history ?? [], value)).filter((c): c is Change => !!c);
  if (!week.length) return { change: null, changed: 0 };
  const days = Math.min(...week.map((c) => c.days));
  // an account with no reading near the shorter span is left out, never added under its label
  const same = week.every((c) => c.days === days) ? week : accounts.map((a) => changeSince(a.history ?? [], value, days)).filter((c): c is Change => c?.days === days);
  return { change: { change: same.reduce((n, c) => n + c.change, 0), days }, changed: same.length };
}

export function totalsOf(accounts: AccountStats[], videos: VideoStats[] = []): Total[] {
  const out: Total[] = [];
  const read = accounts.filter((a) => a.at && a.gives?.length);
  const posted = postViews(videos);
  const rows = [
    { key: "views", label: t("stats.views"), from: read.filter((a) => a.gives?.includes("totalViews") || (viewsFromPosts(a) && posted.has(a.accountId))) },
    { key: "followers", label: read.filter((a) => a.gives?.includes("followers")).every((a) => a.platform === "youtube") ? t("stats.subscribers") : t("stats.followers"), from: read.filter((a) => a.gives?.includes("followers")) },
    { key: "videos", label: t("stats.videos"), from: read.filter((a) => !countsPosts(a.platform)) },
  ] as const;
  for (const { key, label, from } of rows) {
    if (!from.length) continue;
    const histories = key === "views" ? from.filter((a) => !viewsFromPosts(a)) : from;
    const value = from.reduce((n, a) => n + (key === "views" && viewsFromPosts(a) ? (posted.get(a.accountId) ?? 0) : a.totals[key]), 0);
    out.push({ key, label, value, ...changeOf(histories, (p) => p[key]), accounts: from.length, tracked: histories.length });
  }
  return out;
}

export interface SeriesPoint {
  at: number;
  value: number;
}

export interface Series {
  accountId: string;
  account: string;
  platform: string;
  points: SeriesPoint[];
}

export function viewSeries(accounts: AccountStats[]): Series[] {
  return accounts
    .filter((a) => a.at && a.gives?.includes("totalViews") && a.history?.length)
    .map((a) => ({
      accountId: a.accountId,
      account: a.account,
      platform: a.platform,
      points: (a.history ?? []).map((p) => ({ at: new Date(p.at).getTime(), value: p.views })).toSorted((x, y) => x.at - y.at),
    }));
}

export function niceMax(n: number): number {
  if (n <= 0) return 10;
  const step = 10 ** Math.floor(Math.log10(n));
  return [1, 2, 2.5, 5, 10].map((m) => m * step).find((m) => m >= n) ?? 10 * step;
}

export function tickLabel(tick: number, max: number): string {
  if (!tick) return "0";
  const n = (div: number) => num(tick / div, { maximumFractionDigits: 2 });
  return max >= 1e7 ? t("stats.millions", { n: n(1e6) }) : max >= 1e4 ? t("stats.thousands", { n: n(1e3) }) : n(1);
}

export const ticks = (max: number, count = 4) => Array.from({ length: count + 1 }, (_, i) => (max / count) * i);

export function accountsWithVideos(accounts: AccountStats[], videos: VideoStats[]): string[] {
  const has = new Set(videos.map((v) => v.accountId));
  const ids = accounts.filter((a) => has.has(a.accountId)).map((a) => a.accountId);
  return ids.length ? ids : accounts.map((a) => a.accountId);
}

export function recipeOf(tags: string[] | null | undefined): string {
  const tag = (tags ?? []).find((t) => /^recipe\b/i.test(t.trim()));
  if (!tag) return "";
  const rest = tag.trim().replace(/^recipe[-_ ]*/i, "");
  return rest ? t("stats.recipeNamed", { name: rest.toUpperCase() }) : t("stats.recipe");
}

export interface Ask {
  accountId: string;
  account: string;
  platform: string;
  need: StatsNeed;
}

export function asksOf(accounts: AccountStats[]): Ask[] {
  return accounts.flatMap((a) => (a.missing ?? []).filter((n) => n.canAsk).map((need) => ({ accountId: a.accountId, account: a.account, platform: a.platform, need })));
}

const firstSentence = (s: string) => s.match(/^.*?[.!?](\s|$)/)?.[0].trim() ?? s;

export function shortNote(a: AccountStats): string {
  if (a.note) return firstSentence(goText(a.note));
  const need = (a.missing ?? []).find((n) => !n.canAsk);
  return need ? firstSentence(goText(need.text)) : "";
}

export function gainOf(v: VideoStats): Change | null {
  return changeSince(v.history ?? [], (p) => p.views);
}

export const plusCount = (n: number) => (n > 0 ? "+" : "") + count(n);

export function changeLine(c: Change, none: "stats.noChangeIn" | "stats.noneNewIn" = "stats.noChangeIn"): string {
  return c.change ? t("stats.changeIn", { change: plusCount(c.change), count: c.days }) : t(none, { count: c.days });
}

export function tagsOf(videos: VideoStats[]): TagStats[] {
  const tags = new Map<string, TagStats>();
  for (const v of videos) {
    for (const raw of v.tags ?? []) {
      const tag = raw.toLowerCase();
      const t = tags.get(tag) ?? { tag, videos: 0, views: 0, likes: 0, comments: 0, averageViews: 0 };
      t.videos++;
      t.views += v.views;
      t.likes += v.likes;
      t.comments += v.comments;
      tags.set(tag, t);
    }
  }
  return [...tags.values()].map((t) => ({ ...t, averageViews: t.views / t.videos })).toSorted((a, b) => b.averageViews - a.averageViews || a.tag.localeCompare(b.tag));
}
