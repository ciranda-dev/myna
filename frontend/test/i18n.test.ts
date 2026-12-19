// SPDX-License-Identifier: AGPL-3.0-only

import { test } from "node:test";
import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import ts from "typescript";
import { en } from "@/i18n/en";
import { ptBR } from "@/i18n/pt-BR";
import { es } from "@/i18n/es";
import { goTexts } from "@/i18n/go/en";
import { goPtBR } from "@/i18n/go/pt-BR";
import { goEs } from "@/i18n/go/es";
import { goText } from "@/i18n/go";
import { computerLanguage, languageOf, num, pickLanguage, setLanguage, t, wanted } from "@/i18n/index";
import { goWords } from "@/i18n/go";
import { ago, size, when } from "@/lib/format";
import type { Message, Messages } from "@/i18n/types";

const src = new URL("../src/", import.meta.url).pathname;
const forms = (m: Message) => (typeof m === "string" ? [m] : Object.values(m));
const holes = (s: string) => [...new Set(s.match(/\{\w+\}/g) ?? [])].sort();
const tags = (s: string) => [...new Set(s.match(/<\/?\w+>/g) ?? [])].sort();

for (const [name, catalog] of [["pt-BR", ptBR], ["es", es]] as [string, Messages][]) {
  test(`${name} has every key of English and nothing else`, () => {
    assert.deepEqual(Object.keys(catalog).filter((k) => !(k in en)), [], "keys English does not have");
    assert.deepEqual(Object.keys(en).filter((k) => !(k in catalog)), [], "keys missing");
  });

  test(`${name} keeps the placeholders, tags and plural forms of English`, () => {
    const bad: string[] = [];
    for (const [key, source] of Object.entries(en) as [string, Message][]) {
      const m = catalog[key];
      if (m === undefined) continue;
      if (typeof source !== typeof m) bad.push(key + ": plural in one language only");
      const want = forms(source).flatMap(holes);
      for (const form of forms(m)) {
        const extra = holes(form).filter((h) => !want.includes(h));
        if (extra.length) bad.push(key + ": " + extra.join());
        if (tags(form).join() !== tags(forms(source)[0]).join()) bad.push(key + ": tags differ");
        if (!form.trim()) bad.push(key + ": empty");
      }
      const other = typeof m === "string" ? m : m.other;
      const missing = holes(typeof source === "string" ? source : source.other).filter((h) => !holes(other).includes(h));
      if (missing.length) bad.push(key + ": misses " + missing.join());
    }
    assert.deepEqual(bad, []);
  });
}

test("what Go says has a translation in each language, with its placeholders", () => {
  const all: readonly string[] = goTexts;
  assert.deepEqual(all.filter((k) => k.includes(" · ")), [], "the window splits Go's text on ' · '");
  for (const table of [goPtBR, goEs] as Record<string, string>[]) {
    assert.deepEqual(Object.keys(table).filter((k) => !all.includes(k)), [], "texts Go does not say");
    assert.deepEqual(all.filter((k) => !(k in table)), [], "texts missing");
    assert.deepEqual(all.filter((k) => holes(k).join() !== holes(table[k]).join()), [], "placeholders differ");
  }
});

function files(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) => (e.isDirectory() ? (["en", "pt-BR", "es", "go"].includes(e.name) && dir.endsWith("i18n") ? [] : files(join(dir, e.name))) : /\.tsx?$/.test(e.name) ? [join(dir, e.name)] : []));
}

const code = files(src).map((f) => [f, readFileSync(f, "utf8")] as const);

test("every English key is used", () => {
  const text = code.map(([, s]) => s).join("\n");
  assert.deepEqual(Object.keys(en).filter((k) => !text.includes(`"${k}"`)), []);
});

// Words that read the same in every language: names, units, formats.
const same = /^(Myna|Kolo|Ciranda|YouTube|TikTok|Instagram|LinkedIn|LinkedIn Pages|Facebook|Facebook Pages|Bluesky|X|GitHub|Touch ID|MCP|CLI|Myna MCP|OK|PIN|URL|ID|MP4|MOV|JPEG|PNG|MB|GB|KB|TB|B|px|AM|PM|UTC|Wi-Fi|QR|macOS|Windows|Linux|Homebrew|Apple silicon|myna)$/;
// An address, a link or a handle shown as an example reads the same everywhere.
const address = /^[\w.:/@…-]*[.:/][\w.:/@…-]*$/;
const visible = new Set(["title", "aria-label", "placeholder", "alt", "label", "lede", "eyebrow", "desc", "what", "hint", "note", "text", "empty", "confirm", "tip", "data-tip", "menuLabel", "heading", "caption", "action", "cta", "sub", "subtitle"]);

function raw(file: string, source: string): string[] {
  const sf = ts.createSourceFile(file, source, ts.ScriptTarget.Latest, true, file.endsWith("x") ? ts.ScriptKind.TSX : ts.ScriptKind.TS);
  const out: string[] = [];
  const at = (n: ts.Node) => relative(src, file) + ":" + (sf.getLineAndCharacterOfPosition(n.getStart()).line + 1);
  const words = (s: string) => /[A-Za-z]{2,}/.test(s) && !same.test(s.trim()) && !address.test(s.trim());
  const sentence = (s: string) => /^[A-Z][a-z']+[ ,][A-Za-z]/.test(s) || /[a-z]{2,}[.!?…]$/.test(s.trim()) && s.includes(" ");
  const visit = (n: ts.Node) => {
    if (ts.isImportDeclaration(n) || ts.isExportDeclaration(n)) return;
    if (ts.isJsxText(n) && words(n.text)) out.push(at(n) + " text " + JSON.stringify(n.text.trim()));
    if (ts.isJsxAttribute(n) && n.initializer && ts.isStringLiteral(n.initializer) && visible.has(n.name.getText()) && words(n.initializer.text)) out.push(at(n) + " " + n.name.getText() + " " + JSON.stringify(n.initializer.text));
    else if ((ts.isStringLiteral(n) || ts.isNoSubstitutionTemplateLiteral(n)) && sentence(n.text) && words(n.text) && !ts.isJsxAttribute(n.parent)) out.push(at(n) + " string " + JSON.stringify(n.text));
    else if (ts.isTemplateExpression(n) && sentence(n.head.text + n.templateSpans.map((s) => s.literal.text).join(" "))) out.push(at(n) + " template " + JSON.stringify(n.getText()));
    ts.forEachChild(n, visit);
  };
  visit(sf);
  return out;
}

test("no words are left outside the catalogs", () => {
  assert.deepEqual(code.flatMap(([f, s]) => raw(f, s)), []);
});

test("dates, numbers and Go's sentences read in the picked language", () => {
  const now = new Date(2026, 11, 1, 12, 0);
  try {
    setLanguage("pt-BR");
    assert.equal(when(new Date(2026, 11, 1, 14, 32), now), "Hoje, 14:32");
    assert.match(when(new Date(2026, 11, 3, 18, 0), now), /^qui\., 3 de dez\.?.* 18:00$/);
    assert.equal(ago(new Date(2026, 11, 1, 11, 55), now), "há 5 minutos");
    assert.equal(num(1200), "1.200");
    assert.equal(size(84.2e6), "84,2 MB");
    assert.equal(t("common.nPosts", { count: 0 }), "0 posts");
    assert.equal(goText("Reconnect Studio One in Accounts."), "Reconecte Studio One em Contas.");
    assert.equal(goText("Syncing with 2 other devices"), "Sincronizando com 2 outros aparelhos");
    assert.equal(goText("Only this computer has your account · 27 changes waiting"), goPtBR["Only this computer has your account"] + " · 27 mudanças esperando");
    setLanguage("es");
    assert.equal(when(new Date(2026, 10, 30, 9, 5), now), "Ayer, 09:05");
    assert.equal(num(1200.5), "1200,5");
  } finally {
    setLanguage("en");
  }
});

test("the language follows the computer until one is picked, else English", () => {
  assert.equal(languageOf("pt-PT"), "pt-BR");
  assert.equal(languageOf("es-MX"), "es");
  assert.equal(languageOf("fr-FR"), "");
  assert.equal(computerLanguage(["fr-FR", "es-AR", "en-US"]), "es");
  assert.equal(computerLanguage(["de-DE"]), "en");
});

test("words, plurals and Go's texts switch with the language", () => {
  try {
    setLanguage("pt-BR");
    assert.notEqual(t("common.cancel"), "Cancel");
    assert.equal(t("common.andMore", { count: 2 }), ptBR["common.andMore"] && typeof ptBR["common.andMore"] !== "string" ? ptBR["common.andMore"].other.replace("{count}", "2") : "");
    const sample = goTexts.find((s) => s.includes("{")) as string;
    assert.notEqual(goText(sample.replace(/\{\w+\}/g, "Studio")), sample.replace(/\{\w+\}/g, "Studio"));
    setLanguage("es");
    assert.notEqual(t("common.cancel"), "Cancel");
  } finally {
    setLanguage("en");
  }
  assert.equal(t("common.cancel"), "Cancel");
  assert.equal(goText("Open Myna"), "Open Myna");
});

test("Go's text that Myna did not write stays as it is", () => {
  try {
    setLanguage("pt-BR");
    for (const s of ["The access token expired or was revoked by the user", "Daily quota exceeded on project 1234", "Rock and Roll", "constructor", "toString"]) assert.equal(goText(s), s);
    assert.equal(goText("“Cats and dogs” failed on TikTok."), "“Cats and dogs” falhou em TikTok.");
    assert.equal(goText("Reconnect Open Myna in Accounts."), "Reconecte Open Myna em Contas.");
    assert.equal(goText("Nothing changed. 2 accounts not checked: open Myna to see why."), goPtBR["Nothing changed"] + ". " + goPtBR["{n} accounts not checked: open Myna to see why."].replace("{n}", "2"));
  } finally {
    setLanguage("en");
  }
});

test("every text Go says reads back through its own template", () => {
  try {
    for (const lang of ["pt-BR", "es"] as const) {
      setLanguage(lang);
      const table = (lang === "es" ? goEs : goPtBR) as Record<string, string>;
      for (const key of goTexts as readonly string[]) {
        const filled = key.replace(/\{\w+\}/g, "Zq");
        assert.equal(goText(filled), table[key].replace(/\{\w+\}/g, "Zq"), key);
      }
    }
  } finally {
    setLanguage("en");
  }
});

test("plurals and Go's weekday and month names", () => {
  try {
    setLanguage("pt-BR");
    assert.deepEqual([0, 1, 2].map((count) => t("common.nPosts", { count })), ["0 posts", "1 post", "2 posts"]);
    setLanguage("es");
    assert.deepEqual([0, 1, 2].map((count) => t("common.nAccounts", { count })), ["0 cuentas", "1 cuenta", "2 cuentas"]);
  } finally {
    setLanguage("en");
  }
  const words = goWords("pt-BR");
  for (const k of ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"]) assert.ok(words[k], k);
  assert.deepEqual(goWords("en"), {});
});

test("the pick is kept on this device, and automatic follows the computer", () => {
  const data = new Map<string, string>();
  const before = globalThis.localStorage;
  Object.assign(globalThis, { localStorage: { getItem: (k: string) => data.get(k) ?? null, setItem: (k: string, v: string) => data.set(k, v) } });
  try {
    assert.equal(wanted(), computerLanguage());
    pickLanguage("es");
    assert.equal(wanted(), "es");
    pickLanguage("auto");
    assert.equal(wanted(), computerLanguage());
    data.set("myna.language", "fr");
    data.set("myna.languageAuto", "0");
    assert.equal(wanted(), computerLanguage());
  } finally {
    Object.assign(globalThis, { localStorage: before });
  }
});
