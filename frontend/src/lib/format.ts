// SPDX-License-Identifier: AGPL-3.0-only

import { dateTime, num, relative, t } from "@/i18n/index";

const pad = (n: number) => String(n).padStart(2, "0");

export const clock = (d: Date) => pad(d.getHours()) + ":" + pad(d.getMinutes());

const dayKey = (d: Date) => d.getFullYear() * 10000 + d.getMonth() * 100 + d.getDate();

export function dayLabel(d: Date, now = new Date()): string {
  const diff = daysAway(d, now);
  if (diff === 0) return t("format.today");
  if (diff === 1) return t("format.tomorrow");
  if (diff === -1) return t("format.yesterday");
  const opts: Intl.DateTimeFormatOptions = { weekday: "long", month: "short", day: "numeric" };
  if (d.getFullYear() !== now.getFullYear()) opts.year = "numeric";
  return dateTime(d, opts);
}

export const sameDay = (a: Date, b: Date) => dayKey(a) === dayKey(b);

const daysAway = (d: Date, now: Date) => Math.round((new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime() - new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime()) / 86400000);

export function when(d: Date, now = new Date()): string {
  if (Math.abs(daysAway(d, now)) <= 1) return t("format.dayTime", { day: dayLabel(d, now), time: clock(d) });
  const opts: Intl.DateTimeFormatOptions = { weekday: "short", month: "short", day: "numeric" };
  if (d.getFullYear() !== now.getFullYear()) opts.year = "numeric";
  return t("format.dateAt", { date: dateTime(d, opts), time: clock(d) });
}

export function fromNow(d: Date, now = new Date()): string {
  const s = Math.round((d.getTime() - now.getTime()) / 1000);
  if (s <= 0) return ago(d, now);
  if (s < 60) return t("format.inUnderAMinute");
  const m = Math.round(s / 60);
  if (m < 60) return relative(m, "minute");
  const h = Math.round(m / 60);
  if (h < 24) return relative(h, "hour");
  return when(d, now);
}

export function shortId(id: string): string {
  return "#" + id.replace(/^.*·\s*/, "").slice(0, 6);
}

export function shortPath(path: string): string {
  const p = path.replace(/^\/(Users|home)\/[^/]+/, "~").replace(/^[A-Z]:\\Users\\[^\\]+/i, "~");
  const sep = p.includes("\\") && !p.includes("/") ? "\\" : "/";
  const parts = p.split(sep);
  return parts.length > 4 ? [parts[0], parts[1], "...", parts[parts.length - 1]].join(sep) : p;
}

const isoRx = /\d{4}-\d\d-\d\dT\d\d:\d\d(?::\d\d(?:\.\d+)?)?(?:Z|[+-]\d\d:\d\d)/g;

export function readable(text: string, now = new Date()): string {
  return text.replace(isoRx, (iso) => when(new Date(iso), now));
}

export function weekdayTime(d: Date, now = new Date()): string {
  if (sameDay(d, now)) return clock(d);
  return dateTime(d, { weekday: "short" }) + " " + clock(d);
}

export function zoneName(zone = Intl.DateTimeFormat().resolvedOptions().timeZone): string {
  const city = zone.split("/").pop() ?? zone;
  return city.replace(/_/g, " ");
}

export function zoneLine(zone?: string): string {
  return t("format.zoneTime", { zone: zoneName(zone) });
}

export function ago(d: Date, now = new Date()): string {
  const s = Math.max(0, Math.round((now.getTime() - d.getTime()) / 1000));
  if (s < 60) return t("format.justNow");
  const m = Math.round(s / 60);
  if (m < 60) return relative(-m, "minute");
  const h = Math.round(m / 60);
  if (h < 24) return relative(-h, "hour");
  return when(d, now);
}

export function duration(seconds?: number): string {
  if (!seconds) return "";
  const s = Math.round(seconds);
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  return (h ? h + ":" + pad(m) : String(m)) + ":" + pad(s % 60);
}

export function size(bytes: number): string {
  const one = (n: number) => num(n, { minimumFractionDigits: 1, maximumFractionDigits: 1 });
  if (bytes >= 1e12) return one(bytes / 1e12) + " TB";
  if (bytes >= 1e9) return one(bytes / 1e9) + " GB";
  if (bytes >= 1e6) return one(bytes / 1e6) + " MB";
  if (bytes >= 1e3) return num(Math.round(bytes / 1e3)) + " KB";
  return num(Math.max(0, Math.round(bytes))) + " B";
}

export function left(seconds: number): string {
  if (seconds <= 0) return "";
  if (seconds < 60) return t("format.leftSeconds", { n: Math.max(5, Math.round(seconds / 5) * 5) });
  if (seconds < 3600) return t("format.leftMinutes", { n: Math.round(seconds / 60) });
  const h = Math.floor(seconds / 3600);
  const m = Math.round((seconds % 3600) / 60);
  return m ? t("format.leftHoursMinutes", { h, m }) : t("format.leftHours", { h });
}

export function speedEta(speed: number, eta: number): string {
  const parts: string[] = [];
  if (speed > 0) parts.push(num(speed / 1e6, { minimumFractionDigits: 1, maximumFractionDigits: 1 }) + " MB/s");
  if (eta > 0) parts.push(left(eta));
  return parts.join(" · ");
}

export const dateInput = (d: Date) => d.getFullYear() + "-" + pad(d.getMonth() + 1) + "-" + pad(d.getDate());

export function fromInputs(date: string, time: string): Date | null {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(date);
  const t = /^(\d{2}):(\d{2})$/.exec(time);
  if (!m || !t) return null;
  return new Date(+m[1], +m[2] - 1, +m[3], +t[1], +t[2]);
}

export function countdown(seconds: number): string {
  const s = Math.max(0, Math.ceil(seconds));
  return Math.floor(s / 60) + ":" + pad(s % 60);
}

export function groupDigits(digits: string): string {
  return digits.replace(/\D/g, "").replace(/(\d{4})(?=\d)/g, "$1 ");
}

export function shortKey(key: string): string {
  const k = key.replace(/\s/g, "");
  if (k.length <= 20) return k.replace(/(.{4})(?=.)/g, "$1 ");
  return k.slice(0, 4) + " " + k.slice(4, 8) + " … " + k.slice(-8, -4) + " " + k.slice(-4);
}

const networks = { public: "format.networkPublic", own: "format.networkOwn", local: "format.networkLocal" } as const;

export const networkName = (mode: string) => t(networks[mode as keyof typeof networks] ?? networks.public);

export function systemName(os: string, arch: string): string {
  const name = ({ darwin: "macOS", windows: "Windows", linux: "Linux" } as Record<string, string>)[os] ?? os;
  const chip = arch === "arm64" ? (os === "darwin" ? "Apple silicon" : "ARM") : arch === "amd64" ? (os === "darwin" ? "Intel" : "x64") : arch;
  return chip ? name + " · " + chip : name;
}

const platformNames: Record<string, string> = { youtube: "YouTube", tiktok: "TikTok", linkedin: "LinkedIn", "linkedin-pages": "LinkedIn Pages", instagram: "Instagram", facebook: "Facebook Pages", x: "X", bluesky: "Bluesky" };

export const platformName = (id: string) => platformNames[id] ?? id.charAt(0).toUpperCase() + id.slice(1);

type Counts = Record<string, number | undefined>;

export function syncSummary(checked: number, removedOn: Counts, changed: number, skipped: number, importedOn: Counts = {}): string {
  const found = Object.entries(importedOn).map(([id, n]) => t("format.syncNewFrom", { count: n ?? 0, platform: platformName(id) }));
  if (!checked) return found.length ? found.join(", ") : skipped ? t("format.syncCouldNotCheck") : t("format.syncNothingToCheck");
  const removed = Object.entries(removedOn).map(([id, n]) => t("format.syncRemovedOn", { count: n ?? 0, platform: platformName(id) }));
  const parts = [t("format.syncChecked", { count: checked }), ...found, ...(removed.length ? removed : [t("format.syncNothingRemoved")])];
  if (changed) parts.push(t("format.syncUpdated", { count: changed }));
  return parts.join(", ");
}
