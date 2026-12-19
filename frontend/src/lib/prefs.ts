// SPDX-License-Identifier: AGPL-3.0-only

import { useSyncExternalStore } from "react";

const listeners = new Set<() => void>();
const key = (k: string) => "myna." + k;

export function onPrefs(l: () => void) {
  listeners.add(l);
  return () => listeners.delete(l);
}

export function setPref(name: string, v: string) {
  localStorage.setItem(key(name), v);
  listeners.forEach((l) => l());
}

export const getPref = (name: string) => localStorage.getItem(key(name)) === "1";

export const getPrefValue = (name: string) => localStorage.getItem(key(name));

export function usePrefValue(name: string, fallback: string): [string, (v: string) => void] {
  const value = useSyncExternalStore(onPrefs, () => localStorage.getItem(key(name)) ?? fallback);
  return [value, (v: string) => setPref(name, v)];
}

// Myna was called Arara: its window settings and drafts carry over once.
export function movePrefs(storage: Storage = localStorage) {
  for (let i = 0; i < storage.length; i++) {
    const k = storage.key(i);
    const v = k?.startsWith("arara.") ? storage.getItem(k) : null;
    if (k && v !== null && storage.getItem("myna." + k.slice(6)) === null) storage.setItem("myna." + k.slice(6), v);
  }
}

export function usePref(name: string): [boolean, (v: boolean) => void] {
  const [value, set] = usePrefValue(name, "0");
  return [value === "1", (v: boolean) => set(v ? "1" : "0")];
}
