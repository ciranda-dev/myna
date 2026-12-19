// SPDX-License-Identifier: AGPL-3.0-only

import type { Account, Media, PlatformInfo } from "@bindings/models";
import { num, t } from "@/i18n/index";
import { goText } from "@/i18n/go";

// The English compose.takes* texts match Description.mediaProblem in Go, so the window and the CLI agree in English.

const typeNames: Record<string, string> = {
  "video/mp4": "MP4",
  "video/quicktime": "MOV",
  "video/webm": "WebM",
  "image/jpeg": "JPEG",
  "image/png": "PNG",
  "image/webp": "WebP",
};

const kindWord = (kind: string) => (kind === "image" ? t("compose.kindPictures") : kind === "video" ? t("compose.kindVideos") : kind + "s");

export function joinAnd(list: string[], or = false): string {
  if (list.length < 2) return list.join("");
  const parts = { rest: list.slice(0, -1).join(", "), last: list[list.length - 1] };
  return or ? t("compose.listOr", parts) : t("compose.listAnd", parts);
}

const bytesWord = (n: number) => (n < 2 ** 30 ? num(Math.floor(n / 1e6)) + " MB" : num(Math.floor(n / 2 ** 30)) + " GB");

export function minutes(f: number): string {
  const s = Math.round(f);
  const pad = (n: number) => String(n).padStart(2, "0");
  return s >= 3600 ? `${Math.floor(s / 3600)}:${pad(Math.floor(s / 60) % 60)}:${pad(s % 60)}` : `${Math.floor(s / 60)}:${pad(s % 60)}`;
}

export function seconds(s: number): string {
  if (s < 60) return t("compose.secondsCount", { count: s });
  if (s % 3600 === 0) return t("compose.hoursCount", { count: s / 3600 });
  if (s % 60 === 0) return t("compose.minutesCount", { count: s / 60 });
  return minutes(s);
}

export function mediaProblem(p: Pick<PlatformInfo, "name" | "media" | "mediaNote" | "types" | "maxBytes" | "pictures" | "minSeconds" | "maxSeconds">, files: Media[]): string {
  let pictures = 0;
  for (const m of files) {
    if (!(p.media ?? []).includes(m.kind)) return goText(p.mediaNote) || t("compose.takesOnly", { platform: p.name, kinds: joinAnd((p.media ?? []).map(kindWord)) });
    const types = p.types ?? [];
    if (types.length && !types.includes(m.type)) {
      const same = types.filter((t) => t.startsWith(m.kind + "/")).map((t) => typeNames[t] ?? "");
      return t(m.kind === "image" ? "compose.takesPictureTypes" : "compose.takesVideoTypes", { platform: p.name, types: joinAnd(same), type: typeNames[m.type] ?? m.type });
    }
    if (p.maxBytes > 0 && m.size > p.maxBytes) return t("compose.takesFilesUpTo", { platform: p.name, size: bytesWord(p.maxBytes) });
    if (m.kind === "image") pictures++;
    const d = m.duration ?? 0;
    const long = p.maxSeconds > 0 && d > p.maxSeconds;
    const short = p.minSeconds > 0 && d > 0 && d < p.minSeconds;
    if (m.kind !== "video" || (!long && !short)) continue;
    // rounded away from the limit it breaks, so 600.3 seconds over 10 minutes reads 10:01
    const shown = minutes(long ? Math.ceil(d) : Math.floor(d));
    if (p.minSeconds > 0 && !p.maxSeconds) return t("compose.takesVideosAtLeast", { platform: p.name, min: seconds(p.minSeconds), length: shown });
    if (p.minSeconds > 0) return t("compose.takesVideosRange", { platform: p.name, min: seconds(p.minSeconds), max: seconds(p.maxSeconds), length: shown });
    return t("compose.takesVideosUpTo", { platform: p.name, max: seconds(p.maxSeconds), length: shown });
  }
  if (p.pictures > 0 && pictures > p.pictures) return t("compose.takesPicturesUpTo", { platform: p.name, max: p.pictures, count: pictures });
  return "";
}

// batchProblem is the reason an account can take none of a batch's files; items it can take leave it on.
export function batchProblem(p: PlatformInfo, files: Media[]): string {
  const why = files.map((m) => mediaProblem(p, [m]));
  return why.length && why.every(Boolean) ? why[0] : "";
}

export function unfit(dests: string[], media: Media[], accounts: Map<string, Account>, platforms: Map<string, PlatformInfo>): { id: string; why: string }[] {
  if (!media.length) return [];
  return dests.flatMap((id) => {
    const p = platforms.get(accounts.get(id)?.platform ?? "");
    const why = p ? mediaProblem(p, media) : "";
    return why ? [{ id, why }] : [];
  });
}

export interface FollowChoice {
  value: string;
  label: string;
  disabled?: boolean;
}

// An account that needs reconnecting stays in the list, disabled, so it is never silently missing.
export function followChoices(parent: string, accounts: Map<string, Account>, platforms: Map<string, PlatformInfo>) {
  const choices: FollowChoice[] = [];
  const connect: PlatformInfo[] = [];
  for (const p of platforms.values()) {
    if (!p.text) continue;
    const own = [...accounts.values()].filter((a) => a.platform === p.id);
    if (!own.length) connect.push(p);
    for (const a of own) {
      if (a.id === parent) continue;
      const dead = a.status === "needsReconnect";
      const name = p.name + " · " + a.name;
      choices.push({ value: a.id, label: dead ? t("compose.reconnectFirstChoice", { name }) : name, disabled: dead });
    }
  }
  const cannot = [...platforms.values()].filter((p) => !p.text).map((p) => p.name);
  return {
    choices,
    usable: choices.filter((c) => !c.disabled),
    connect,
    why: cannot.length ? t("compose.cannotPostTextAlone", { count: cannot.length, platforms: joinAnd(cannot) }) : "",
  };
}

export function takesLine(p: PlatformInfo): string {
  const kinds = (p.media ?? []).map((k) => {
    const types = (p.types ?? []).filter((t) => t.startsWith(k + "/")).map((t) => typeNames[t]);
    return types.length ? t("compose.kindWithTypes", { kind: kindWord(k), types: types.join(", ") }) : kindWord(k);
  });
  const parts = [joinAnd(kinds)];
  if (p.maxBytes > 0) parts.push(t("compose.lineFilesUpTo", { size: bytesWord(p.maxBytes) }));
  if (p.pictures > 0) parts.push(t("compose.linePicturesUpTo", { count: p.pictures }));
  if (p.minSeconds > 0 && !p.maxSeconds) parts.push(t("compose.lineVideosAtLeast", { min: seconds(p.minSeconds) }));
  else if (p.minSeconds > 0) parts.push(t("compose.lineVideosRange", { min: seconds(p.minSeconds), max: seconds(p.maxSeconds) }));
  else if (p.maxSeconds > 0) parts.push(t("compose.lineVideosUpTo", { max: seconds(p.maxSeconds) }));
  return t("compose.takesLine", { list: parts.join(", ") }) + " " + t(p.text ? "compose.takesFollowUp" : "compose.takesNoFollowUp");
}
