// SPDX-License-Identifier: AGPL-3.0-only

import { useSyncExternalStore } from "react";
import * as PostService from "@bindings/postservice";
import { errorToast } from "@/lib/errors";
import { platformName, syncSummary } from "@/lib/format";
import type { ToastInput } from "@/ui/Toast";
import { goText } from "@/i18n/go";

let running = false;
const listeners = new Set<() => void>();

function set(on: boolean) {
  running = on;
  listeners.forEach((l) => l());
}

function subscribe(l: () => void) {
  listeners.add(l);
  return () => listeners.delete(l);
}

export const useSyncing = () => useSyncExternalStore(subscribe, () => running);

export async function syncPlatforms(toast: (t: ToastInput) => void) {
  if (running) return;
  set(true);
  try {
    const r = await PostService.SyncPlatforms([]);
    if (!r) return;
    const skipped = r.skipped ?? [];
    const text = syncSummary(r.checked, r.removedOn ?? {}, r.changed, skipped.length, r.importedOn ?? {});
    toast(skipped.length ? { text, lines: skipped.map((s) => [platformName(s.platform) + " · " + s.account, goText(s.text)]) } : { text });
  } catch (err) {
    toast(errorToast(err));
  } finally {
    set(false);
  }
}
