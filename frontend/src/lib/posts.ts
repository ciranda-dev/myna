// SPDX-License-Identifier: AGPL-3.0-only

import type { Account, Post } from "@bindings/models";
import { postGroup, postTime, type Group } from "@/lib/status";
import { dayLabel, platformName, sameDay } from "@/lib/format";
import { postMatches, searchTerms } from "@/lib/search";
import { t } from "@/i18n/index";

export type StatusFilter = "all" | Exclude<Group, "other">;
export type RangeFilter = "any" | "today" | "week" | "upcoming" | "past";

export interface Filters {
  status: StatusFilter;
  platforms: string[];
  account?: string;
  range: RangeFilter;
  search: string;
  // a batch ID, "none" for the posts in no batch, or empty for all
  batch?: string;
}

export interface DayGroup {
  key: string;
  label: string;
  rows: Post[];
}

function inRange(d: Date, range: RangeFilter, now: Date) {
  if (range === "any") return true;
  if (range === "today") return sameDay(d, now);
  if (range === "upcoming") return d.getTime() > now.getTime();
  if (range === "past") return d.getTime() <= now.getTime();
  const start = new Date(now.getFullYear(), now.getMonth(), now.getDate() - ((now.getDay() + 6) % 7));
  const end = new Date(start.getFullYear(), start.getMonth(), start.getDate() + 7);
  return d >= start && d < end;
}

const nameMaps = new WeakMap<Account[], Map<string, string>>();

// one map per account list, so the search can keep each post's folded text between keystrokes
function namesOf(accounts: Account[]) {
  let m = nameMaps.get(accounts);
  if (!m) nameMaps.set(accounts, (m = new Map(accounts.map((a) => [a.id, a.name]))));
  return m;
}

export function filterPosts(posts: Iterable<Post>, f: Filters, accounts: Account[], hidden: ReadonlySet<string>, now = new Date()): Post[] {
  const names = namesOf(accounts);
  const terms = searchTerms(f.search);
  const out: Post[] = [];
  for (const p of posts) {
    if (hidden.has(p.id)) continue;
    const targets = p.targets ?? [];
    if (f.account && !targets.some((t) => t.accountId === f.account)) continue;
    if (f.platforms.length && !targets.some((t) => f.platforms.includes(t.platform))) continue;
    if (f.status === "removed" ? !targets.some((t) => t.status === "removed") : f.status !== "all" && postGroup(p) !== f.status) continue;
    if (!inRange(postTime(p), f.range, now)) continue;
    if (f.batch && (f.batch === "none" ? p.batchId : p.batchId !== f.batch)) continue;
    if (!postMatches(p, terms, names)) continue;
    out.push(p);
  }
  return out;
}

export function groupByDay(posts: Post[], now = new Date()): DayGroup[] {
  const today = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const days = new Map<number, { date: Date; rows: Post[] }>();
  for (const p of posts) {
    const d = postTime(p);
    const k = new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
    const g = days.get(k) ?? { date: d, rows: [] };
    g.rows.push(p);
    days.set(k, g);
  }
  const keys = [...days.keys()];
  const order = [...keys.filter((k) => k === today), ...keys.filter((k) => k > today).sort((a, b) => a - b), ...keys.filter((k) => k < today).sort((a, b) => b - a)];
  return order.map((k) => {
    const g = days.get(k)!;
    const up = k > today;
    const rows = g.rows.toSorted((a, b) => (up ? 1 : -1) * (postTime(a).getTime() - postTime(b).getTime()));
    const pending = rows.some((p) => postGroup(p) === "scheduled");
    return { key: String(k), label: up && pending ? t("posts.dayScheduled", { day: dayLabel(g.date, now) }) : dayLabel(g.date, now), rows };
  });
}

export const refsOf = (p: Post) => (p.targets ?? []).map((t) => p.id + ":" + t.id);

export const readOnly = (p: Post) => p.origin === "platform";

export function originOf(p: Post): { icon: "laptop" | "spark" | "upload" | "out"; label: string; agent?: boolean } {
  if (readOnly(p)) return { icon: "out", label: t("posts.originOn", { platform: platformName(p.targets?.[0]?.platform ?? "") }) };
  if (p.origin === "import") return { icon: "upload", label: t("posts.originImport") };
  if (p.origin === "cli") return { icon: "spark", label: t("posts.originCli") };
  if (p.origin === "mcp") return p.approval?.by && p.approval.by !== "mcp" ? { icon: "spark", label: p.approval.by } : { icon: "spark", label: t("posts.originAgent"), agent: true };
  return { icon: "laptop", label: t("posts.originApp") };
}
