// SPDX-License-Identifier: AGPL-3.0-only

import { useSyncExternalStore } from "react";
import { Events } from "@wailsio/runtime";
import * as PrivacyService from "@bindings/privacyservice";
import type { LockState, Privacy } from "@bindings/models";
import { lockRemoved } from "@/lib/lock";
import { t } from "@/i18n/index";

export interface Held {
  name: "navigate" | "compose" | "files";
  data?: unknown;
  say?: string;
}

export interface Guard {
  lock: LockState | null | undefined;
  opened: boolean;
  privacy: Privacy;
  front: boolean;
}

const inFront = () => document.visibilityState === "visible" && document.hasFocus();

let state: Guard = { lock: undefined, opened: false, privacy: { screen: false, background: false }, front: true };
let held: Held | null = null;
const listeners = new Set<() => void>();

function set(patch: Partial<Guard>) {
  state = { ...state, ...patch };
  listeners.forEach((l) => l());
}

function subscribe(l: () => void) {
  listeners.add(l);
  return () => listeners.delete(l);
}

export function useGuard<T>(select: (s: Guard) => T): T {
  return useSyncExternalStore(subscribe, () => select(state));
}

export function setLock(lock: LockState) {
  if (lockRemoved(state.lock, lock)) held = { name: "navigate", data: { to: "settings", page: "privacy" }, say: t("compose.lockOff") };
  set({ lock, opened: state.opened || !lock.locked });
}

export function loadLock() {
  return PrivacyService.State().then(setLock, () => set({ lock: null }));
}

export function savePrivacy(patch: Partial<Privacy>) {
  return PrivacyService.SetPrivacy({ ...state.privacy, ...patch }).then((privacy) => set({ privacy }));
}

export function takeHeld(): Held | null {
  const h = held;
  held = null;
  return h;
}

export function startGuard(): () => void {
  const hold = (name: Held["name"]) =>
    Events.On(name, (e) => {
      if (state.lock?.locked !== false) held = { name, data: e.data };
    });
  const offs = [
    Events.On("lock", (e) => e.data && setLock(e.data)),
    Events.On("privacy", (e) => e.data && set({ privacy: e.data })),
    hold("navigate"),
    hold("compose"),
    hold("files"),
  ];
  const front = () => set({ front: inFront() });
  window.addEventListener("focus", front);
  window.addEventListener("blur", front);
  document.addEventListener("visibilitychange", front);
  front();
  loadLock();
  PrivacyService.Privacy().then(
    (privacy) => set({ privacy }),
    () => {},
  );
  return () => {
    offs.forEach((off) => off());
    window.removeEventListener("focus", front);
    window.removeEventListener("blur", front);
    document.removeEventListener("visibilitychange", front);
  };
}
