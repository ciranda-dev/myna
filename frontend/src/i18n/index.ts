// SPDX-License-Identifier: AGPL-3.0-only

import { useSyncExternalStore } from "react";
import { en, type Key } from "@/i18n/en";
import { ptBR } from "@/i18n/pt-BR";
import { es } from "@/i18n/es";
import type { Message, Plural } from "@/i18n/types";
import { getPrefValue, onPrefs, setPref } from "@/lib/prefs";

export type { Key } from "@/i18n/en";
export type Params = Record<string, string | number>;

// name is the language in itself and english its English name: neither is translated, so the way back is findable
// whatever the window speaks.
export const LANGUAGES = [
  { code: "en", name: "English", english: "English" },
  { code: "pt-BR", name: "Português", english: "Portuguese (Brazil)" },
  { code: "es", name: "Español", english: "Spanish" },
] as const;

export type Lang = (typeof LANGUAGES)[number]["code"];

const isLang = (code: string | null): code is Lang => LANGUAGES.some((l) => l.code === code);

const catalogs: Record<Lang, Record<Key, Message>> = { en, "pt-BR": ptBR, es };

export function languageOf(locale: string): Lang | "" {
  const base = locale.toLowerCase().split(/[-_]/)[0];
  return base === "pt" ? "pt-BR" : base === "es" ? "es" : base === "en" ? "en" : "";
}

export function computerLanguage(list: readonly string[] = typeof navigator === "undefined" ? [] : navigator.languages ?? [navigator.language]): Lang {
  for (const locale of list) {
    const code = languageOf(locale);
    if (code) return code;
  }
  return "en";
}

// The language picked on this device, or the computer's while the pick is automatic.
export function wanted(): Lang {
  const picked = getPrefValue("language");
  return isLang(picked) && getPrefValue("languageAuto") === "0" ? picked : computerLanguage();
}

export const isAuto = () => getPrefValue("languageAuto") !== "0";

export function pickLanguage(code: Lang | "auto") {
  if (code === "auto") return setPref("languageAuto", "1");
  setPref("language", code);
  setPref("languageAuto", "0");
}

let lang: Lang = "en";
const listeners = new Set<() => void>();

export const current = () => lang;

export function onLanguage(l: () => void) {
  listeners.add(l);
  return () => void listeners.delete(l);
}

export function setLanguage(code: Lang) {
  if (code === lang) return;
  lang = code;
  formatters.clear();
  if (typeof document !== "undefined") document.documentElement.lang = code;
  listeners.forEach((l) => l());
}

// Follows the pick and, while it is automatic, the computer's language, without reloading the window.
export function startLanguage(): () => void {
  setLanguage(wanted());
  const apply = () => setLanguage(wanted());
  const off = onPrefs(apply);
  window.addEventListener("languagechange", apply);
  return () => {
    off();
    window.removeEventListener("languagechange", apply);
  };
}

const formatters = new Map<string, unknown>();

function cached<T>(kind: string, opts: object | undefined, make: () => T): T {
  const id = kind + JSON.stringify(opts ?? {});
  let f = formatters.get(id) as T | undefined;
  if (!f) formatters.set(id, (f = make()));
  return f;
}

export const num = (n: number, opts?: Intl.NumberFormatOptions) => cached("n", opts, () => new Intl.NumberFormat(lang, opts)).format(n);
export const dateTime = (d: Date, opts?: Intl.DateTimeFormatOptions) => cached("d", opts, () => new Intl.DateTimeFormat(lang, opts)).format(d);
export const relative = (n: number, unit: Intl.RelativeTimeFormatUnit) => cached("r", { unit }, () => new Intl.RelativeTimeFormat(lang, { numeric: "auto" })).format(n, unit);
export const list = (items: string[], type: Intl.ListFormatType = "conjunction") => cached("l", { type }, () => new Intl.ListFormat(lang, { type })).format(items);
const pluralRule = (n: number) => cached("p", undefined, () => new Intl.PluralRules(lang)).select(n);

export function fill(text: string, params?: Params): string {
  if (!params) return text;
  return text.replace(/\{(\w+)\}/g, (all, k: string) => {
    const v = params[k];
    return v === undefined ? all : typeof v === "number" ? num(v) : v;
  });
}

function pick(m: Message, params?: Params): string {
  if (typeof m === "string") return m;
  const n = Number(params?.count ?? 0);
  // CLDR counts zero as singular in Portuguese; Brazilian copy says "0 posts".
  if (n === 0 && lang === "pt-BR") return m.other;
  return (m as Plural)[pluralRule(n) as keyof Plural] ?? m.other;
}

export function t(key: Key, params?: Params): string {
  return fill(pick(catalogs[lang][key], params), params);
}

// A component that shows words calls useT, so it draws again in a new language.
export function useT(): typeof t {
  useSyncExternalStore(onLanguage, current);
  return t;
}

export const useLang = () => useSyncExternalStore(onLanguage, current);
