// SPDX-License-Identifier: AGPL-3.0-only

import { test } from "node:test";
import assert from "node:assert/strict";
import { movePrefs } from "@/lib/prefs";

class Memory {
  data = new Map<string, string>();
  get length() {
    return this.data.size;
  }
  key = (i: number) => [...this.data.keys()][i] ?? null;
  getItem = (k: string) => this.data.get(k) ?? null;
  setItem = (k: string, v: string) => void this.data.set(k, v);
  removeItem = (k: string) => void this.data.delete(k);
  clear = () => this.data.clear();
}

test("Arara's window settings and drafts carry over once, never over Myna's", () => {
  const s = new Memory();
  s.setItem("arara.theme", "light");
  s.setItem("arara.draft.v1", "{}");
  s.setItem("arara.notify-off.failed", "1");
  s.setItem("myna.notify-off.failed", "0");
  s.setItem("other", "x");
  movePrefs(s);
  assert.equal(s.getItem("myna.theme"), "light");
  assert.equal(s.getItem("myna.draft.v1"), "{}");
  assert.equal(s.getItem("myna.notify-off.failed"), "0");
  assert.equal(s.getItem("arara.theme"), "light");
  assert.equal(s.getItem("myna.other"), null);
  s.setItem("arara.theme", "dark");
  movePrefs(s);
  assert.equal(s.getItem("myna.theme"), "light");
});
