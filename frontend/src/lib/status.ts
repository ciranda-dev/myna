// SPDX-License-Identifier: AGPL-3.0-only

import type { PlatformInfo, Post, Target } from "@bindings/models";
import { clock, platformName, readable } from "@/lib/format";
import { t, type Key } from "@/i18n/index";
import { goText } from "@/i18n/go";

export type Tone = "published" | "scheduled" | "uploading" | "processing" | "queued" | "resuming" | "waiting" | "draft" | "cancelled" | "private" | "removed" | "failed" | "missed" | "approval";

export interface StatusView {
  tone: Tone;
  label: string;
}

export const pct = (p: number) => Math.round(Math.min(1, Math.max(0, p)) * 100);

const held = (x: Target, paused: boolean) => x.status === "waiting" && !x.after && ((paused && x.queue > 0) || /^(The upload queue|This batch) is paused\.$/.test(x.note));

const missed = (x: Target) => x.status === "failed" && /^Missed/.test(x.note);

export function resuming(x: Target): boolean {
  if (x.status === "scheduled" && /^No connection\. (Myna|Arara) continues the upload/.test(x.note)) return true;
  const last = x.history?.[x.history.length - 1]?.text ?? "";
  return x.status === "waiting" && /^(Myna|Arara) was closed during the upload/.test(last);
}

const view = (tone: Tone, key: Key): StatusView => ({ tone, label: t(key) });

const nameOf = (x: Target, platform?: PlatformInfo) => (platform ? goText(platform.name) : platformName(x.platform));

export function targetStatus(x: Target, post: Post, platform?: PlatformInfo, paused = false): StatusView {
  if (post.approval?.state === "awaiting") return view("approval", "posts.statusAwaitingApproval");
  if (post.approval?.state === "rejected") return view("cancelled", "posts.statusRejected");
  if (resuming(x)) return view("resuming", "posts.statusResuming");
  switch (x.status) {
    case "waiting":
      if (held(x, paused)) return view("queued", "posts.statusPaused");
      if (x.queue > 0) return view("queued", "posts.statusInLine");
      return view("waiting", "posts.statusWaiting");
    case "scheduled":
      return view("scheduled", "posts.statusScheduled");
    case "uploading":
      return view("uploading", "posts.statusUploading");
    case "processing":
      return view("processing", "posts.statusProcessing");
    case "posting":
      return view("uploading", "posts.statusPosting");
    case "published":
      return view("published", x.after ? "posts.statusPosted" : "posts.statusPublished");
    case "draft":
      return view("draft", "posts.statusInDrafts");
    case "failed":
      return missed(x) ? view("missed", "posts.statusMissed") : view("failed", "posts.statusFailed");
    case "blocked":
      return view("cancelled", "posts.statusNotPosted");
    case "removed":
      return { tone: "removed", label: t("posts.statusRemovedOn", { platform: nameOf(x, platform) }) };
    case "cancelled":
      if (x.externalId && platform?.schedule === "native") return { tone: "private", label: t("posts.statusPrivateOn", { platform: goText(platform.name) }) };
      return view("cancelled", "posts.statusCancelled");
  }
  return { tone: "waiting", label: x.status };
}

export function postStatus(post: Post, paused = false): StatusView {
  const all = post.targets ?? [];
  const roots = all.filter((x) => !x.after);
  const count = (...s: string[]) => roots.filter((x) => s.includes(x.status)).length;
  if (post.approval?.state === "awaiting") return view("approval", "posts.statusAwaitingApproval");
  if (post.approval?.state === "rejected") return view("cancelled", "posts.statusRejected");
  const failed = all.filter((x) => x.status === "failed").length;
  if (failed) return all.length > 1 ? { tone: "failed", label: t("posts.statusFailedOf", { failed, count: all.length }) } : view("failed", missed(all[0]) ? "posts.statusMissed" : "posts.statusFailed");
  const back = roots.filter(resuming);
  if (back.length) {
    const p = pct(Math.max(...back.map((x) => x.progress)));
    return { tone: "resuming", label: p ? t("posts.statusResumingPct", { pct: p }) : t("posts.statusResuming") };
  }
  const up = roots.filter((x) => x.status === "uploading");
  if (up.length) return { tone: "uploading", label: t("posts.statusUploadingPct", { pct: pct(Math.max(...up.map((x) => x.progress))) }) };
  if (count("processing", "posting")) return view("processing", "posts.statusProcessing");
  if (roots.some((x) => held(x, paused))) return view("queued", "posts.statusPaused");
  if (roots.some((x) => x.status === "waiting" && x.queue > 0)) return view("queued", "posts.statusInLine");
  if (count("waiting")) return view("waiting", "posts.statusWaiting");
  const sch = count("scheduled");
  if (sch) return { tone: "scheduled", label: sch > 1 ? t("posts.statusScheduledCount", { count: sch }) : t("posts.statusScheduled") };
  if (roots.length && count("cancelled", "blocked") === roots.length) return view("cancelled", "posts.statusCancelled");
  if (roots.length && count("draft") === roots.length) return view("draft", "posts.statusInDrafts");
  if (roots.length && count("removed") === roots.length) return view("removed", "posts.statusRemoved");
  return view("published", "posts.statusPublished");
}

export type Group = "review" | "scheduled" | "publishing" | "published" | "failed" | "removed" | "other";

export function postGroup(post: Post): Group {
  const tone = postStatus(post).tone;
  if (tone === "approval") return "review";
  if (tone === "failed" || tone === "missed") return "failed";
  if (tone === "uploading" || tone === "processing" || tone === "queued" || tone === "resuming" || tone === "waiting") return "publishing";
  if (tone === "scheduled") return "scheduled";
  if (tone === "published" || tone === "draft") return "published";
  if (tone === "removed") return "removed";
  return "other";
}

const time = (s?: string | null) => (s ? new Date(s) : null);

export function postTime(post: Post): Date {
  const roots = (post.targets ?? []).filter((x) => !x.after);
  const pending = roots.map((x) => (x.status === "scheduled" || x.status === "waiting" ? time(x.scheduleAt ?? post.scheduleAt) : null)).filter((d): d is Date => !!d);
  if (pending.length) return new Date(Math.min(...pending.map((d) => d.getTime())));
  const sched = time(post.scheduleAt);
  if (sched) return sched;
  return new Date(post.createdAt);
}

export function targetTime(x: Target, post: Post): Date | null {
  return time(x.publicAt) ?? time(x.scheduleAt) ?? time(post.scheduleAt);
}

function inLine(n: number): string {
  if (n === 1) return t("posts.lineSlotNext");
  if (n === 2) return t("posts.lineSlot2");
  if (n === 3) return t("posts.lineSlot3");
  return t("posts.lineSlotNth", { n });
}

export function targetLine(x: Target, post: Post, platform?: PlatformInfo, paused = false): string {
  if (resuming(x)) {
    const why = x.status === "scheduled" ? t("posts.lineResumingConnection") : t("posts.lineResumingClosed");
    return x.progress > 0 ? why + " " + t("posts.lineAlreadyThere", { pct: pct(x.progress) }) : why;
  }
  if (held(x, paused)) return /^This batch/.test(x.note) ? goText(x.note) : t("posts.lineQueuePaused");
  if (x.status === "waiting" && x.queue > 0) return inLine(x.queue);
  if (x.status === "removed") return t("posts.lineRemoved", { platform: nameOf(x, platform) });
  if (x.note) return readable(goText(x.note));
  const at = time(x.scheduleAt ?? post.scheduleAt);
  if (x.status === "scheduled" && at && platform) {
    return platform.schedule === "native"
      ? t("posts.lineNativeSchedule", { platform: goText(platform.name), time: clock(at) })
      : t("posts.lineMustBeOpen", { time: clock(at), action: goText(platform.action) });
  }
  if (x.status === "cancelled" && !x.externalId && platform) return t("posts.lineNothingSent", { platform: goText(platform.name) });
  return "";
}

export const isWorking = (x: Target) => resuming(x) || x.status === "uploading" || x.status === "processing" || x.status === "posting" || (x.status === "waiting" && !x.after);
