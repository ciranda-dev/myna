// SPDX-License-Identifier: AGPL-3.0-only

export interface Entry {
  group: string;
  label: string;
}

const starts = /[\s·.,:_\-/@]/;

export function fuzzy(query: string, text: string): number {
  const q = query.trim().toLowerCase().replace(/\s+/g, " ");
  if (!q) return 0;
  const t = text.toLowerCase();
  const at = t.indexOf(q);
  if (at >= 0) return 1000 - at + (at === 0 || starts.test(t[at - 1]) ? 200 : 0) - t.length / 100;
  let score = 0;
  let last = -2;
  let i = 0;
  for (const c of q.replace(/ /g, "")) {
    if (t[last + 1] === c) i = last + 1;
    else {
      while ((i = t.indexOf(c, i)) > 0 && !starts.test(t[i - 1])) i++;
      if (i < 0) return -1;
    }
    score += 10 + (i === last + 1 ? 15 : 0) - Math.min(i - last, 10);
    last = i;
    i = last + 1;
  }
  return score;
}

export function rank<T extends Entry>(entries: T[], query: string, limit = 12): T[] {
  if (!query.trim()) return entries.slice(0, limit);
  const groups = [...new Set(entries.map((e) => e.group))];
  return entries
    .map((e) => ({ e, s: fuzzy(query, e.label) }))
    .filter((x) => x.s >= 0)
    .sort((a, b) => b.s - a.s)
    .slice(0, limit)
    .sort((a, b) => groups.indexOf(a.e.group) - groups.indexOf(b.e.group) || b.s - a.s)
    .map((x) => x.e);
}
