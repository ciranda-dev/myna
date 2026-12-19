// SPDX-License-Identifier: AGPL-3.0-only

import type { Creator, Field, Hint, Media, Option, PlatformInfo } from "@bindings/models";
import { t } from "@/i18n/index";
import { goText } from "@/i18n/go";

export type Options = Record<string, unknown>;

export function holds(cond: string | undefined, opts: Options): boolean {
  if (!cond) return true;
  return cond.split(",").every((c) => {
    const [k, want] = c.split("=");
    return (k in opts ? String(opts[k]) : "false") === want;
  });
}

export function effective(fields: Field[], raw: Options | undefined): Options {
  const out: Options = {};
  for (const f of fields) {
    const v = raw?.[f.key] ?? f.default;
    if (v !== undefined && v !== null && v !== "") out[f.key] = v;
  }
  for (const f of fields) if (!holds(f.when, out)) delete out[f.key];
  return out;
}

export const shown = (fields: Field[], opts: Options) => fields.filter((f) => holds(f.when, opts));

export const hints = (list: Hint[] | null | undefined, opts: Options) => (list ?? []).filter((h) => holds(h.when, opts));

export function offReason(f: Field, opts: Options, creator?: Creator | null): string {
  return goText(creator?.off?.[f.key]) || (f.off && holds(f.off, opts) ? goText(f.offWhy) : "");
}

// optionOff says why a choice cannot be picked: its Off condition holds once it is chosen.
export const optionOff = (f: Field, o: Option, opts: Options) => (o.off && holds(o.off, { ...opts, [f.key]: o.value }) ? goText(o.offWhy) : "");

const fieldName = (f: Field) => {
  const label = goText(f.label);
  return label.charAt(0).toLowerCase() + label.slice(1);
};

export function needsCreator(p: PlatformInfo, opts: Options): boolean {
  return p.creator && shown(p.fields ?? [], opts).some((f) => f.dynamic);
}

export function schemaProblems(p: PlatformInfo, opts: Options, creator?: Creator | null): string[] {
  const out: string[] = [];
  for (const f of shown(p.fields ?? [], opts)) {
    const v = opts[f.key];
    const choices = creator?.choices?.[f.key];
    if (f.required && v === undefined) out.push(t("compose.chooseField", { field: fieldName(f) }));
    else if (choices && v !== undefined && !choices.some((o) => o.value === v)) out.push(t("compose.chooseFieldAgain", { field: fieldName(f) }));
    if (v === true && f.off && holds(f.off, opts) && f.offWhy) out.push(goText(f.offWhy));
    const o = f.options?.find((x) => x.value === v);
    if (o?.off && holds(o.off, opts) && o.offWhy) out.push(goText(o.offWhy));
    for (const h of hints(f.notes, opts)) if (h.stop) out.push(goText(h.text));
  }
  return [...new Set(out)];
}

const spanWords = (s: number) => (s >= 60 && s % 60 === 0 ? t("compose.minutesCount", { count: s / 60 }) : t("compose.secondsCount", { count: s }));
const playerTime = (f: number) => {
  const c = Math.round(f * 100);
  const s = `${Math.floor(c / 6000)}:${String(Math.floor(c / 100) % 60).padStart(2, "0")}`;
  return c % 100 ? s + ("." + String(c % 100).padStart(2, "0")).replace(/0$/, "") : s;
};
const ratioWords = (r: number) => (r >= 1 ? `${+r.toPrecision(3)}:1` : `1:${+(1 / r).toPrecision(3)}`);

export const captioned = (p: PlatformInfo, opts: Options) => !(p.rules ?? []).some((r) => r.noCaption && holds(r.when, opts));

// rulesProblem mirrors Description.rulesProblem: why the files do not fit the kind of post the options choose.
export function rulesProblem(p: PlatformInfo, opts: Options, media: Media[]): string {
  for (const r of p.rules ?? []) {
    if (!holds(r.when, opts)) continue;
    const n = media.length;
    const rule = goText(r.name);
    const fix = r.fix ? " " + goText(r.fix) : "";
    if (r.max === 1 && n > 1) return t("compose.ruleOneVideo", { rule, count: n }) + fix;
    if ((r.min > 0 && n < r.min) || (r.max > 0 && n > r.max)) return t("compose.ruleVideoRange", { rule, min: r.min, max: r.max, count: n }) + fix;
    for (const m of media) {
      if (m.kind !== "video") continue;
      const named = n > 1;
      const ratio = m.width && m.height ? m.width / m.height : 0;
      if (m.duration && r.maxSeconds > 0 && (m.duration < r.minSeconds || m.duration > r.maxSeconds)) return t(named ? "compose.ruleLengthNamed" : "compose.ruleLengthThis", { rule, name: m.name, min: spanWords(r.minSeconds), max: spanWords(r.maxSeconds), length: playerTime(m.duration) });
      // strings, so fill does not group the digits: Go prints them plain
      if (r.maxBytes > 0 && m.size > r.maxBytes) return t(named ? "compose.ruleSizeNamed" : "compose.ruleSizeThis", { rule, name: m.name, max: String(Math.floor(r.maxBytes / 1e6)), size: String(Math.ceil(m.size / 1e6)) });
      if (ratio > 0 && ((r.minRatio > 0 && ratio < r.minRatio) || (r.maxRatio > 0 && ratio > r.maxRatio))) return t(named ? "compose.ruleRatioNamed" : "compose.ruleRatioThis", { rule, name: m.name, min: ratioWords(r.minRatio), max: ratioWords(r.maxRatio), width: String(m.width), height: String(m.height) });
    }
  }
  return "";
}

export function withHashtags(text: string, tags: string[]): string {
  const list = tags.map((t) => t.replace(/^#+/, "").split(/\s+/).join("")).filter(Boolean);
  if (!list.length) return text;
  return text.replace(/[ \n]+$/, "") + "\n\n" + list.map((t) => "#" + t).join(" ");
}
