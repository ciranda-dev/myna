// SPDX-License-Identifier: AGPL-3.0-only

import { goTexts } from "@/i18n/go/en";
import { goPtBR } from "@/i18n/go/pt-BR";
import { goEs } from "@/i18n/go/es";
import { current, fill, t, type Key, type Lang } from "@/i18n/index";

// Go speaks English to the CLI, MCP and the post history; the window translates what Go says here, keyed by the
// English text, where {name} stands for any non-empty part.
export type GoText = (typeof goTexts)[number];

const tables: Record<Exclude<Lang, "en">, Record<GoText, string>> = { "pt-BR": goPtBR, es: goEs };

type Pattern = { key: string; rx: RegExp; names: string[] };

let patterns: Pattern[] | undefined;

function compile(): Pattern[] {
  const out: Pattern[] = [];
  const all: readonly string[] = goTexts;
  for (const key of all) {
    if (!key.includes("{")) continue;
    const names: string[] = [];
    const src = key.split(/(\{\w+\})/).map((part) => {
      const m = /^\{(\w+)\}$/.exec(part);
      if (!m) return part.replace(/[.*+?^$()|[\]\\{}]/g, "\\$&");
      names.push(m[1]);
      return "((?:(?![.!?] )[\\s\\S])+?)";
    });
    out.push({ key, names, rx: new RegExp("^" + src.join("") + "$") });
  }
  // the most fixed text wins, as in Go's say
  const fixed = (k: string) => [...k.replace(/\{\w+\}/g, "")].length;
  return out.sort((a, b) => fixed(b.key) - fixed(a.key) || (a.key < b.key ? -1 : a.key > b.key ? 1 : 0));
}

// Go counts things in English ("2 uploads"); these read again in the window's language.
const counted: Record<string, Key> = {
  upload: "common.nUploads",
  post: "common.nPosts",
  change: "common.nChanges",
  "other device": "common.nOtherDevices",
  second: "common.nSeconds",
  minute: "common.nMinutes",
  hour: "common.nHours",
  account: "common.nAccounts",
};

function count(text: string): string | undefined {
  const m = /^(\d+) (.+?)s?$/.exec(text);
  const key = m && Object.hasOwn(counted, m[2]) ? counted[m[2]] : undefined;
  return m && key ? t(key, { count: Number(m[1]) }) : undefined;
}

function whole(text: string, table: Record<string, string>, depth: number): string | undefined {
  if (Object.hasOwn(table, text)) return table[text];
  const n = count(text);
  if (n !== undefined) return n;
  patterns ??= compile();
  for (const p of patterns) {
    const m = p.rx.exec(text);
    if (!m) continue;
    const params: Record<string, string> = {};
    // a name or a title stays as it is; only a sentence of Go's or a count is said again
    p.names.forEach((name, i) => (params[name] = depth < 3 && (/ .*[.!?]$/.test(m[i + 1]) || count(m[i + 1])) ? translate(m[i + 1], table, depth + 1) : m[i + 1]));
    return fill(Object.hasOwn(table, p.key) ? table[p.key] : p.key, params);
  }
  return undefined;
}

// sentences cuts a text after each . ! or ? followed by a space and a capital, a digit or a quote.
function sentences(text: string): string[] {
  const out: string[] = [];
  const rx = /[.!?]\s+(?=[A-Z0-9“"])/g;
  let at = 0;
  for (let m = rx.exec(text); m; m = rx.exec(text)) {
    out.push(text.slice(at, m.index + 1));
    at = rx.lastIndex;
  }
  out.push(text.slice(at));
  return out;
}

function translate(text: string, table: Record<string, string>, depth: number): string {
  // no Go text holds " · ": it joins several, each read on its own
  if (text.includes(" · ")) return text.split(" · ").map((s) => translate(s, table, depth)).join(" · ");
  const found = whole(text, table, depth);
  if (found !== undefined) return found;
  const parts = sentences(text);
  // Go joins some texts with a period of its own
  const one = (s: string) => whole(s, table, depth) ?? (s.endsWith(".") ? whole(s.slice(0, -1), table, depth)?.replace(/[^.!?]$/, "$&.") : undefined) ?? s;
  return parts.length > 1 ? parts.map(one).join(" ") : text;
}

export function goText(text: string | null | undefined, lang: Lang = current()): string {
  if (!text) return "";
  return lang === "en" ? text : translate(text, tables[lang], 0);
}

const weekdays = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
const months = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

// The words Go's own surfaces (the tray, notifications, the quit question) use in this language, with the weekday
// and month names of Go's time layouts.
export function goWords(lang: Lang = current()): Record<string, string> {
  if (lang === "en") return {};
  const out: Record<string, string> = { ...tables[lang] };
  weekdays.forEach((d, i) => (out[d] = new Intl.DateTimeFormat(lang, { weekday: "short" }).format(new Date(2024, 0, 7 + i))));
  months.forEach((m, i) => (out[m] = new Intl.DateTimeFormat(lang, { month: "short" }).format(new Date(2024, i, 1))));
  return out;
}
