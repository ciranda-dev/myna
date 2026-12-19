// SPDX-License-Identifier: AGPL-3.0-only

import type { Post } from "@bindings/models";
import { platformName } from "@/lib/format";

const marks = /\p{M}/gu;

// the final sigma folds like any other, as it does in the Go search
export const fold = (s: string) => s.normalize("NFD").replace(marks, "").toLowerCase().replace(/ς/g, "σ");

export const searchTerms = (q: string) => fold(q).split(/\s+/).filter(Boolean);

const hays = new WeakMap<Post, { names: ReadonlyMap<string, string>; hay: string }>();

export function postMatches(p: Post, terms: readonly string[], names: ReadonlyMap<string, string>): boolean {
  if (!terms.length) return true;
  let hit = hays.get(p);
  if (hit?.names !== names) hays.set(p, (hit = { names, hay: haystack(p, names) }));
  const { hay } = hit;
  return terms.every((t) => hay.includes(t));
}

function haystack(p: Post, names: ReadonlyMap<string, string>): string {
  return fold(
    [
      p.title,
      p.description,
      ...(p.tags ?? []).map((t) => "#" + t),
      ...(p.media ?? []).map((m) => m.name),
      ...(p.targets ?? []).flatMap((t) => [names.get(t.accountId) ?? "", t.platform, platformName(t.platform)]),
    ].join("\n"),
  );
}

export function matchRanges(text: string, terms: readonly string[]): [number, number][] {
  if (!text || !terms.length) return [];
  let folded = "";
  const from: number[] = [];
  const to: number[] = [];
  for (let i = 0; i < text.length; ) {
    const ch = String.fromCodePoint(text.codePointAt(i)!);
    const f = fold(ch);
    for (let k = 0; k < f.length; k++) {
      from.push(i);
      to.push(i + ch.length);
    }
    // a combining mark belongs to the letter before it
    if (!f && to.length) to[to.length - 1] = i + ch.length;
    folded += f;
    i += ch.length;
  }
  const hits: [number, number][] = [];
  for (const t of terms) {
    for (let j = folded.indexOf(t); j >= 0; j = folded.indexOf(t, j + 1)) hits.push([from[j], to[j + t.length - 1]]);
  }
  hits.sort((a, b) => a[0] - b[0]);
  const out: [number, number][] = [];
  for (const h of hits) {
    const last = out[out.length - 1];
    if (last && h[0] <= last[1]) last[1] = Math.max(last[1], h[1]);
    else out.push([...h]);
  }
  return out;
}

export function matchHint(p: Post, terms: readonly string[], shown: string): string | undefined {
  const seen = fold(shown);
  const rest = terms.filter((t) => !seen.includes(t));
  if (!rest.length) return undefined;
  const desc = p.description.replace(/\s+/g, " ").trim();
  const at = matchRanges(desc, rest)[0];
  if (at) {
    const start = at[0] <= 20 ? 0 : desc.lastIndexOf(" ", at[0] - 8) + 1;
    return (start ? "…" : "") + desc.slice(start);
  }
  const tags = (p.tags ?? []).map((t) => "#" + t).filter((t) => rest.some((r) => fold(t).includes(r)));
  return tags.length ? tags.join(" ") : undefined;
}

export function isSearchKey(e: { key: string; code: string; metaKey: boolean; ctrlKey: boolean; altKey: boolean; shiftKey: boolean }, typing: boolean, mac: boolean): boolean {
  if (e.altKey) return false;
  if (mac ? e.metaKey : e.ctrlKey) return !e.shiftKey && (e.code === "KeyF" || e.key.toLowerCase() === "f");
  return !e.metaKey && !e.ctrlKey && e.key === "/" && !typing;
}
