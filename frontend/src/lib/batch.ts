// SPDX-License-Identifier: AGPL-3.0-only

import type { Account, BatchSchedule, BatchTime, Length, Media, NewBatch, PlatformInfo } from "@bindings/models";
import { blankTarget, newKey, tagsLength } from "@/lib/compose";
import { dateInput, fromInputs, when } from "@/lib/format";
import { joinAnd, mediaProblem } from "@/lib/fit";
import { t } from "@/i18n/index";
import { goText } from "@/i18n/go";

export interface BatchItem {
  key: string;
  media: Media;
  title: string;
  description: string | null;
  tags: string[] | null;
}

export type Strategy = "interval" | "daily" | "slots" | "manual";

export interface BatchDraft {
  key: string;
  name: string;
  items: BatchItem[];
  description: string;
  tags: string[];
  dests: string[];
  mode: Strategy;
  date: string;
  time: string;
  every: number;
  unit: "hours" | "minutes";
  times: string[];
  manual: Record<string, { date: string; time: string }>;
}

export interface BatchCtx {
  accounts: Map<string, Account>;
  platforms: Map<string, PlatformInfo>;
  // lengths are PostService.Lengths by item key, then by target ID.
  lengths?: Record<string, Record<string, Length | undefined> | null | undefined>;
  now?: Date;
}

export type BatchField = "title" | "scheduleAt";

export interface BatchIssues {
  general: string[];
  items: string[][];
  fields: BatchField[][];
}

export function titleFromFile(name: string): string {
  const t = name.replace(/\.[^.]+$/, "").replace(/[-_]+/g, " ").trim();
  return t.charAt(0).toUpperCase() + t.slice(1);
}

export const itemsFrom = (media: Media[]): BatchItem[] => media.map((m) => ({ key: newKey(), media: m, title: titleFromFile(m.name), description: null, tags: null }));

export function emptyBatch(media: Media[] = [], now = new Date()): BatchDraft {
  const start = new Date(now.getTime() + 2 * 3600e3);
  return {
    key: newKey(),
    name: "",
    items: itemsFrom(media),
    description: "",
    tags: [],
    dests: [],
    mode: "interval",
    date: dateInput(start),
    time: String(start.getHours()).padStart(2, "0") + ":00",
    every: 24,
    unit: "hours",
    times: ["09:00", "18:00"],
    manual: {},
  };
}

export const zone = () => Intl.DateTimeFormat().resolvedOptions().timeZone;

export function buildSchedule(d: BatchDraft, now = new Date()): BatchSchedule {
  const base = { mode: d.mode, zone: zone(), start: now.toISOString(), every: 0, times: [] as string[], manual: [] as (string | null)[] };
  if (d.mode === "interval") {
    const start = fromInputs(d.date, d.time);
    return { ...base, start: start ? start.toISOString() : now.toISOString(), every: Math.max(0, Math.round(d.every)) * (d.unit === "hours" ? 60 : 1) };
  }
  if (d.mode === "daily") {
    const day = fromInputs(d.date, "00:00");
    return { ...base, start: day && day > now ? day.toISOString() : now.toISOString(), times: d.times.toSorted() };
  }
  if (d.mode === "manual") return { ...base, manual: d.items.map((it) => fromInputs(d.manual[it.key]?.date ?? "", d.manual[it.key]?.time ?? "")?.toISOString() ?? null) };
  return base;
}

export function buildBatch(d: BatchDraft, now = new Date(), accounts?: Map<string, Account>): NewBatch {
  return {
    name: d.name.trim() || t("compose.itemCount", { count: d.items.length }),
    items: d.items.map((it, i) => ({
      idempotencyKey: d.key + "-" + i,
      media: [it.media.path],
      title: it.title,
      description: it.description ?? d.description,
      tags: it.tags ?? d.tags,
      language: "",
      scheduleAt: null,
      // a batch has no per-post TikTok choices (who can view it, consent), so TikTok gets drafts
      targets: d.dests.map((acc) => ({ ...blankTarget, id: "t-" + acc, accountId: acc, options: accounts?.get(acc)?.platform === "tiktok" ? { mode: "draft" } : {} })),
    })),
    schedule: buildSchedule(d, now),
  };
}

export function batchIssues(d: BatchDraft, ctx: BatchCtx): BatchIssues {
  const now = ctx.now ?? new Date();
  const soon = now.getTime() + 60e3;
  const general: string[] = [];
  if (!d.items.length) general.push(t("compose.addFile"));
  if (!d.dests.length) general.push(t("compose.pickAccount"));
  const start = fromInputs(d.date, d.time);
  if (d.mode === "interval") {
    if (!start || start.getTime() < soon) general.push(t("compose.pickStartSoon"));
    if (!(d.every >= 1)) general.push(t("compose.pickInterval"));
  }
  if (d.mode === "daily") {
    if (!fromInputs(d.date, "00:00")) general.push(t("compose.pickFirstDay"));
    if (!d.times.length) general.push(t("compose.addTimeOfDay"));
  }
  const dests = d.dests.map((id) => {
    const a = ctx.accounts.get(id);
    const p = a ? ctx.platforms.get(a.platform) : undefined;
    if (!a || !p) general.push(t("compose.batchAccountGone"));
    else if (a.status === "needsReconnect") general.push(t("compose.needsReconnect", { who: p.name + " · " + a.name }) + " " + t("compose.reconnectInAccounts"));
    return a && p ? { a, p } : null;
  });
  const fields: BatchField[][] = [];
  const items = d.items.map((it) => {
    const out: string[] = [];
    const marks = new Set<BatchField>();
    fields.push([]);
    const description = it.description ?? d.description;
    const tags = it.tags ?? d.tags;
    if (d.mode === "manual") {
      const m = d.manual[it.key];
      const at = m ? fromInputs(m.date, m.time) : null;
      if (!at || at.getTime() < soon) marks.add("scheduleAt");
      if (!at) out.push(t("compose.pickItemTime"));
      else if (at.getTime() < soon) out.push(t("compose.pickTimeSoon"));
    }
    for (const x of dests) {
      if (!x) continue;
      const { a, p } = x;
      const who = p.name + " · " + a.name;
      const why = mediaProblem(p, [it.media]);
      if (why) out.push(t("compose.issueFor", { who, text: why }));
      const len = ctx.lengths?.[it.key]?.["t-" + a.id];
      if (p.title.max) {
        if (p.title.required && !it.title.trim()) out.push(t("compose.needsTitle", { who }));
        else if (len && len.title > p.title.max) out.push(t("compose.titleTooLong", { who, count: String(len.title), max: String(p.title.max) }));
        if ((p.title.required && !it.title.trim()) || (len && len.title > p.title.max)) marks.add("title");
      }
      if (p.description.max) {
        if (p.description.required && !description.trim()) out.push(t("compose.needsDescription", { who }));
        else if (len && len.description > p.description.max) out.push(t("compose.descriptionTooLong", { who, count: String(len.description), max: String(p.description.max) }));
      }
      if (p.forbidden && (p.title.max || p.description.max)) {
        const bad = [...p.forbidden].filter((c) => it.title.includes(c) || description.includes(c));
        if (bad.length) out.push(t("compose.forbiddenChars", { who, chars: joinAnd(bad, true) }));
      }
      const tf = (p.fields ?? []).find((f) => f.type === "tags" && f.from === "tags");
      if (tf?.max && tagsLength(tags) > tf.max) out.push(t("compose.tagsTooLong", { who, count: String(tagsLength(tags)), max: String(tf.max) }));
    }
    fields[fields.length - 1] = [...marks];
    return [...new Set(out)];
  });
  return { general: [...new Set(general)], items, fields };
}

export function timeTable(times: BatchTime[], count: number): Map<string, Date | null>[] {
  const rows = Array.from({ length: count }, () => new Map<string, Date | null>());
  for (const t of times) rows[t.index]?.set(t.accountId, t.at ? new Date(t.at) : null);
  return rows;
}

export function cellText(at: Date | null | undefined, now = new Date()): string {
  if (at === undefined) return "";
  return at ? when(at, now) : t("compose.now");
}

export function span(times: BatchTime[], now = new Date()): string {
  const all = times.flatMap((t) => (t.at ? [new Date(t.at).getTime()] : []));
  if (!all.length) return times.length ? t("compose.rightAway") : "";
  const first = Math.min(...all);
  const last = Math.max(...all);
  return first === last ? when(new Date(first), now) : t("compose.span", { first: when(new Date(first), now), last: when(new Date(last), now) });
}

export function batchSummary(d: BatchDraft, times: BatchTime[], now = new Date()): string {
  const n = d.items.length;
  const a = d.dests.length;
  const s = n * a;
  const parts = [t("compose.itemCount", { count: n }), t("compose.accountCount", { count: a }), t("compose.sendCount", { count: s })];
  const range = span(times, now);
  return parts.join(" · ") + (range ? " · " + range : "");
}

export const serverFields = (items: { index: number; problems: { field: string }[] | null }[], count: number): BatchField[][] => {
  const out: BatchField[][] = Array.from({ length: count }, () => []);
  for (const it of items) for (const p of it.problems ?? []) if (p.field === "title" || p.field === "scheduleAt") out[it.index]?.push(p.field);
  return out;
};

export function serverIssues(items: { index: number; problems: { message: string; target: string }[] | null }[], d: BatchDraft, ctx: BatchCtx): string[][] {
  const out: string[][] = d.items.map(() => []);
  for (const it of items) {
    for (const p of it.problems ?? []) {
      const a = ctx.accounts.get(p.target.replace(/^t-/, ""));
      const text = goText(p.message.replace(/^myna: /, ""));
      out[it.index]?.push(a ? t("compose.issueFor", { who: (ctx.platforms.get(a.platform)?.name ?? a.platform) + " · " + a.name, text }) : text);
    }
  }
  return out;
}
