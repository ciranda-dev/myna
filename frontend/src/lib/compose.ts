// SPDX-License-Identifier: AGPL-3.0-only

import type { Account, Creator, Length, Media, NewPost, PlatformInfo, Post, Preview, Target } from "@bindings/models";
import { clock, duration, fromInputs, when } from "@/lib/format";
import { captioned, effective, needsCreator, rulesProblem, schemaProblems } from "@/lib/schema";
import { joinAnd, mediaProblem } from "@/lib/fit";
import { t } from "@/i18n/index";
import { goText } from "@/i18n/go";

export interface Draft {
  key: string;
  media: Media[];
  thumb: string;
  title: string;
  description: string;
  tags: string[];
  language: string;
  when: "now" | "later";
  date: string;
  time: string;
  dests: string[];
  active: string;
  custom: Record<string, { title: string; description: string }>;
  own: Record<string, { date: string; time: string }>;
  options: Record<string, Record<string, unknown>>;
  follow: Record<string, { to: string; text: string }>;
}

export interface Issue {
  account: string | null;
  text: string;
}

export interface CreatorState {
  info?: Creator;
  error?: string;
}

export interface Ctx {
  accounts: Map<string, Account>;
  platforms: Map<string, PlatformInfo>;
  previews: Record<string, Preview | undefined>;
  creators?: Record<string, CreatorState | undefined>;
  // lengths are PostService.Lengths of the draft by target ID: X, for one, counts a link as 23 and CJK as 2.
  lengths?: Record<string, Length | undefined>;
  now?: Date;
}

export const newKey = () => (crypto.randomUUID ? crypto.randomUUID() : String(Date.now()) + Math.random().toString(16).slice(2));

export function emptyDraft(now = new Date()): Draft {
  const later = new Date(now.getTime() + 2 * 3600e3);
  const pad = (n: number) => String(n).padStart(2, "0");
  return {
    key: newKey(),
    media: [],
    thumb: "",
    title: "",
    description: "",
    tags: [],
    language: "",
    when: "now",
    date: later.getFullYear() + "-" + pad(later.getMonth() + 1) + "-" + pad(later.getDate()),
    time: pad(later.getHours()) + ":00",
    dests: [],
    active: "",
    custom: {},
    own: {},
    options: {},
    follow: {},
  };
}

export function fromPost(p: Post, now = new Date()): Draft {
  const d = emptyDraft(now);
  const roots = (p.targets ?? []).filter((t) => !t.after);
  d.media = p.media ?? [];
  d.title = p.title;
  d.description = p.description;
  d.tags = p.tags ?? [];
  d.language = p.language;
  d.dests = roots.map((t) => t.accountId);
  d.active = d.dests[0] ?? "";
  for (const t of roots) {
    if (t.title || t.description) d.custom[t.accountId] = { title: t.title || p.title, description: t.description || p.description };
    const options = { ...(t.options ?? {}) };
    for (const k of Object.keys(options)) if (typeof options[k] === "string" && /^(data:|\/)/.test(options[k] as string)) delete options[k];
    d.options[t.accountId] = options;
    const f = (p.targets ?? []).find((x) => x.after === t.id);
    if (f) d.follow[t.accountId] = { to: f.accountId, text: f.text };
  }
  return d;
}

export const chars = (s: string) => [...s].length;

export function tagsLength(tags: string[]): number {
  if (!tags.length) return 0;
  return tags.reduce((n, t) => n + chars(t) + (t.includes(" ") ? 2 : 0), 0) + tags.length - 1;
}

export function textFor(d: Draft, account: string) {
  return d.custom[account] ?? { title: d.title, description: d.description };
}

export function timeFor(d: Draft, account: string): Date | null {
  const own = d.own[account];
  if (own) return fromInputs(own.date, own.time);
  return d.when === "later" ? fromInputs(d.date, d.time) : null;
}

export const blankTarget: Omit<Target, "id" | "accountId"> = {
  platform: "",
  ownerDevice: "",
  options: null,
  title: "",
  description: "",
  scheduleAt: null,
  after: "",
  text: "",
  delay: 0,
  status: "",
  progress: 0,
  url: "",
  externalId: "",
  thumbnail: "",
  note: "",
  nextRun: null,
  publicAt: null,
  queue: 0,
  sent: 0,
  total: 0,
  speed: 0,
  eta: 0,
  tries: 0,
  history: null,
};

export function buildPost(d: Draft, ctx: Pick<Ctx, "accounts" | "platforms">): NewPost {
  const at = d.when === "later" ? fromInputs(d.date, d.time) : null;
  const targets: Target[] = [];
  for (const acc of d.dests) {
    const a = ctx.accounts.get(acc);
    const p = a ? ctx.platforms.get(a.platform) : undefined;
    const options: Record<string, unknown> = { ...d.options[acc] };
    for (const f of p?.fields ?? []) if (f.type === "image" && options[f.key] === undefined && d.thumb) options[f.key] = d.thumb;
    const c = d.custom[acc];
    const own = d.own[acc] ? fromInputs(d.own[acc].date, d.own[acc].time) : null;
    targets.push({ ...blankTarget, id: "t-" + acc, accountId: acc, options, title: c?.title ?? "", description: c?.description ?? "", scheduleAt: own ? own.toISOString() : null });
    const f = d.follow[acc];
    if (f?.to) targets.push({ ...blankTarget, id: "f-" + acc, accountId: f.to, after: "t-" + acc, text: f.text, options: {} });
  }
  return {
    idempotencyKey: d.key,
    media: d.media.map((m) => m.path),
    title: d.title,
    description: d.description,
    tags: d.tags,
    language: d.language,
    scheduleAt: at ? at.toISOString() : null,
    targets,
  };
}

// addVideos puts picked videos after the post's own, for a carousel: the new list and the files left out, or why none fit.
export function addVideos(media: Media[], picked: Media[]): { media: Media[]; already: Media[] } | string {
  if (picked.some((m) => m.kind !== "video")) return t("compose.addVideosOnly");
  const already = picked.filter((m) => media.some((x) => x.path === m.path));
  return { media: [...media, ...picked.filter((m) => !already.includes(m))], already };
}

export function issues(d: Draft, ctx: Ctx): Issue[] {
  const now = ctx.now ?? new Date();
  const out: Issue[] = [];
  if (!d.media.length) out.push({ account: null, text: t("compose.chooseMedia") });
  const videos = d.media.filter((m) => m.kind === "video").length;
  if (videos && videos < d.media.length) out.push({ account: null, text: t("compose.mixedMedia") });
  if (!d.dests.length) out.push({ account: null, text: t("compose.pickAccount") });
  const shared = d.when === "later" ? fromInputs(d.date, d.time) : null;
  if (d.when === "later" && (!shared || shared.getTime() < now.getTime() + 60e3)) out.push({ account: null, text: t("compose.pickTimeSoon") });
  for (const acc of d.dests) {
    const a = ctx.accounts.get(acc);
    const p = a ? ctx.platforms.get(a.platform) : undefined;
    if (!a || !p) {
      out.push({ account: acc, text: t("compose.accountGone") });
      continue;
    }
    const who = p.name + " · " + a.name;
    const add = (text: string) => out.push({ account: acc, text });
    if (a.status === "needsReconnect") add([t("compose.needsReconnect", { who }), goText(a.reason), t("compose.reconnectInAccounts")].filter(Boolean).join(" "));
    const opts = effective(p.fields ?? [], d.options[acc]);
    const why = mediaProblem(p, d.media) || rulesProblem(p, opts, d.media);
    if (why) add(t("compose.issueFor", { who, text: why }));
    else if (videos > Math.max(p.videos ?? 0, 1)) add(t("compose.oneVideoPerPost", { who }));
    const text = textFor(d, acc);
    const custom = !!d.custom[acc];
    const fix = custom ? t("compose.shortenIt") : t("compose.shortenOrCustomize", { account: a.name });
    const len = ctx.lengths?.["t-" + acc];
    if (p.title.max) {
      if (p.title.required && !text.title.trim()) add(t("compose.needsTitle", { who }));
      else if (len && len.title > p.title.max) add(t("compose.titleTooLong", { who, count: String(len.title), max: String(p.title.max) }) + " " + fix);
    }
    if (p.description.max) {
      if (p.description.required && !text.description.trim()) add(t(p.text ? "compose.needsText" : "compose.needsDescription", { who }));
      else if (len && len.description > p.description.max && captioned(p, opts)) add(t(p.text ? "compose.textTooLong" : "compose.descriptionTooLong", { who, count: String(len.description), max: String(p.description.max) }) + " " + fix);
    }
    if (p.forbidden && (p.title.max || p.description.max)) {
      const bad = [...p.forbidden].filter((c) => text.title.includes(c) || text.description.includes(c));
      if (bad.length) add(t("compose.forbiddenChars", { who, chars: joinAnd(bad, true) }));
    }
    const at = timeFor(d, acc);
    if (at && p.schedule === "none") add(t("compose.cannotSchedule", { who }));
    if (d.own[acc] && (!at || at.getTime() < now.getTime() + 60e3)) add(t("compose.ownTimeSoon", { who }));
    if (a.expiresAt && new Date(a.expiresAt).getTime() < (at ?? now).getTime()) add(t("compose.loginExpires", { who, platform: p.name }));
    for (const problem of schemaProblems(p, opts, ctx.creators?.[acc]?.info)) add(t("compose.issueFor", { who, text: problem }));
    if (needsCreator(p, opts)) {
      const c = ctx.creators?.[acc];
      const video = d.media.find((m) => m.kind === "video");
      if (!c || (!c.info && !c.error)) add(t("compose.readingSettings", { who, platform: p.name }));
      else if (c.error) add(t("compose.issueFor", { who, text: goText(c.error) }));
      else if (c.info?.maxDuration && video?.duration && video.duration > c.info.maxDuration) add(t("compose.videoTooLongForAccount", { who, length: duration(video.duration), max: duration(c.info.maxDuration) }));
    }
    for (const f of p.fields ?? []) {
      const v = d.options[acc]?.[f.key];
      if (f.type === "tags" && Array.isArray(v) && f.max && tagsLength(v as string[]) > f.max) add(t("compose.tagsTooLong", { who, count: String(tagsLength(v as string[])), max: String(f.max) }));
      if ((f.type === "text" || f.type === "longtext") && typeof v === "string" && f.max && chars(v) > f.max) add(t("compose.fieldTooLong", { who, field: goText(f.label).toLowerCase(), count: String(chars(v)), max: String(f.max) }));
      if (f.type === "tags" && f.from === "tags" && v === undefined && f.max && tagsLength(d.tags) > f.max) add(t("compose.tagsTooLongCustomize", { who, count: String(tagsLength(d.tags)), max: String(f.max) }));
    }
    const fo = d.follow[acc];
    if (fo?.to) {
      const fa = ctx.accounts.get(fo.to);
      const fp = fa ? ctx.platforms.get(fa.platform) : undefined;
      if (!fa || !fp) out.push({ account: acc, text: t("compose.followPickAccount") });
      else if (fa.status === "needsReconnect") out.push({ account: acc, text: t("compose.followReconnect", { platform: fp.name, account: fa.name }) });
      else if (!fp.text) out.push({ account: acc, text: t("compose.followNoText", { platform: fp.name }) });
      else if (!fo.text.trim()) out.push({ account: acc, text: t("compose.followWriteText", { platform: fp.name }) });
      else {
        const pr = ctx.previews[acc];
        if (pr?.limit && pr.length > pr.limit) out.push({ account: acc, text: t("compose.followTooLong", { platform: fp.name, count: String(pr.length), max: String(pr.limit) }) });
        for (const problem of pr?.problems ?? []) out.push({ account: acc, text: t("compose.followProblem", { platform: fp.name, text: goText(problem) }) });
      }
    }
  }
  return out;
}

export function planHint(mode: string, scheduled: boolean, fileName: string, p?: PlatformInfo): string {
  if (!scheduled) return "";
  if (mode === "native" && p?.cancelDeletes) return t("compose.planNativeHolds", { platform: p.name });
  if (mode === "native") return t("compose.planNative");
  if (mode === "app") return fileName ? t("compose.planKeepFile", { file: fileName }) : t("compose.planKeepTheFile");
  return "";
}

export function followTiming(parent: PlatformInfo, account: string, at: Date | null, now = new Date()): string {
  if (!at) return t("compose.followSoon", { platform: parent.name });
  if (parent.schedule === "native") return t("compose.followWhenPublic", { when: when(at, now) });
  return t("compose.followAfter", { account, time: clock(at) });
}

export function insertVar(text: string, start: number, end: number, v: string): { text: string; caret: number } {
  const s = Math.max(0, Math.min(start, text.length));
  const e = Math.max(s, Math.min(end, text.length));
  return { text: text.slice(0, s) + v + text.slice(e), caret: s + v.length };
}

const linkRx = /(https?:\/\/\S+)/g;

export function linkParts(text: string): { text: string; link: boolean }[] {
  return text
    .split(linkRx)
    .filter(Boolean)
    .map((t) => ({ text: t, link: /^https?:\/\//.test(t) }));
}

export function keepNote(d: Draft, ctx: Pick<Ctx, "accounts" | "platforms">): { until: Date; platforms: string[] } | null {
  let until: Date | null = null;
  const names = new Set<string>();
  for (const acc of d.dests) {
    const p = ctx.platforms.get(ctx.accounts.get(acc)?.platform ?? "");
    const at = timeFor(d, acc);
    if (!p || p.schedule !== "app" || !at) continue;
    names.add(p.name);
    if (!until || at > until) until = at;
  }
  return until ? { until, platforms: [...names] } : null;
}
