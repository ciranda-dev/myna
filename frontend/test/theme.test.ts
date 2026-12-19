// SPDX-License-Identifier: AGPL-3.0-only

import { test } from "node:test";
import assert from "node:assert/strict";
import { setPref } from "@/lib/prefs";
import { isLight, startTheme, themeOf } from "@/lib/theme";

const data = new Map<string, string>();
const dataset: Record<string, string> = {};
const system = {
  matches: false,
  heard: new Set<() => void>(),
  addEventListener: (_: string, l: () => void) => void system.heard.add(l),
  removeEventListener: (_: string, l: () => void) => void system.heard.delete(l),
  turn(light: boolean) {
    system.matches = light;
    system.heard.forEach((l) => l());
  },
};
Object.assign(globalThis, {
  localStorage: { getItem: (k: string) => data.get(k) ?? null, setItem: (k: string, v: string) => data.set(k, v) },
  matchMedia: () => system,
  document: { documentElement: { dataset } },
});

test("a missing or unknown choice is Dark, so an update never changes how Myna looks", () => {
  assert.equal(themeOf(null), "dark");
  assert.equal(themeOf("sepia"), "dark");
  assert.equal(themeOf("light"), "light");
  assert.equal(themeOf("system"), "system");
});

test("System is light only while the computer is", () => {
  assert.equal(isLight("system", true), true);
  assert.equal(isLight("system", false), false);
  assert.equal(isLight("dark", true), false);
  assert.equal(isLight("light", false), true);
});

test("the theme lands on the page and follows the choice and the computer, painting once per change", () => {
  const painted: boolean[] = [];
  system.matches = true;
  const stop = startTheme((light) => painted.push(light));
  assert.equal(dataset.theme, "dark");
  setPref("theme", "light");
  assert.equal(dataset.theme, "light");
  setPref("theme", "system");
  assert.equal(dataset.theme, "light");
  system.turn(false);
  assert.equal(dataset.theme, "dark");
  system.turn(true);
  setPref("dense", "1");
  assert.deepEqual(painted, [false, true, false, true]);
  setPref("theme", "dark");
  system.turn(false);
  assert.equal(dataset.theme, "dark");
  stop();
  setPref("theme", "light");
  system.turn(true);
  assert.equal(dataset.theme, "dark");
  assert.deepEqual(painted, [false, true, false, true, false]);
  assert.equal(system.heard.size, 0);
});
