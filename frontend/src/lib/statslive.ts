// SPDX-License-Identifier: AGPL-3.0-only

import { useSyncExternalStore } from "react";
import * as PlatformService from "@bindings/platformservice";
import * as PostService from "@bindings/postservice";
import type { Stats } from "@bindings/models";
import { errorToast, toAppError } from "@/lib/errors";
import { platformName } from "@/lib/format";
import { t } from "@/i18n/index";
import { goText } from "@/i18n/go";
import { afterFail, type LoadState } from "@/lib/load";
import type { ToastInput } from "@/ui/Toast";

export interface Asking {
  accountId: string;
  key: string;
  error: string;
}

interface State {
  stats: Stats | null;
  load: LoadState;
  busy: string[];
  asking: Asking | null;
}

export const everyAccount = "*";

let state: State = { stats: null, load: "loading", busy: [], asking: null };
let allowing: ReturnType<typeof PlatformService.AllowStats> | null = null;
const listeners = new Set<() => void>();

function set(patch: Partial<State>) {
  state = { ...state, ...patch };
  listeners.forEach((l) => l());
}

function subscribe(l: () => void) {
  listeners.add(l);
  return () => listeners.delete(l);
}

export function useStats<T>(select: (s: State) => T): T {
  return useSyncExternalStore(subscribe, () => select(state));
}

export async function loadStats() {
  try {
    set({ stats: await PostService.Stats(), load: "ready" });
  } catch {
    set({ load: afterFail(state.load) });
  }
}

export function retryStats() {
  set({ load: "loading" });
  return loadStats();
}

export async function refreshStats(toast: (t: ToastInput) => void, accountId?: string) {
  const mark = accountId ?? everyAccount;
  if (state.busy.includes(mark) || state.busy.includes(everyAccount)) return;
  set({ busy: [...state.busy, mark] });
  try {
    const stats = await PostService.RefreshStats(accountId ? [accountId] : []);
    if (!stats) return;
    set({ stats, load: "ready" });
    const problems = new Map<string, [string, string]>();
    for (const s of stats.sync?.skipped ?? []) problems.set(s.accountId, [platformName(s.platform) + " · " + s.account, goText(s.text)]);
    for (const a of stats.accounts ?? []) if (a.problem && (!accountId || a.accountId === accountId)) problems.set(a.accountId, [platformName(a.platform) + " · " + a.account, goText(a.problem)]);
    const lines = [...problems.values()];
    if (stats.syncError) toast({ text: t("stats.syncFailed"), lines: [[t("stats.syncLine"), goText(stats.syncError)], ...lines] });
    else if (lines.length) toast({ text: t("stats.accountsUnread", { count: lines.length }), lines });
  } catch (err) {
    toast(errorToast(err));
  } finally {
    set({ busy: state.busy.filter((b) => b !== mark) });
  }
}

export async function allowStats(toast: (t: ToastInput) => void, accountId: string, key: string) {
  allowing?.cancel();
  const call = PlatformService.AllowStats(accountId, key);
  allowing = call;
  set({ asking: { accountId, key, error: "" } });
  try {
    await call;
  } catch (err) {
    if (allowing === call) set({ asking: { accountId, key, error: toAppError(err).message } });
    return;
  } finally {
    if (allowing === call) allowing = null;
  }
  set({ asking: null });
  await refreshStats(toast, accountId);
}

// reopenAllow opens the page of the login that is waiting once more: a new login would leave the first tab on a dead page.
export async function reopenAllow(toast: (t: ToastInput) => void) {
  const platform = state.stats?.accounts?.find((a) => a.accountId === state.asking?.accountId)?.platform;
  if (!platform) return;
  try {
    await PlatformService.OpenLoginAgain(platform);
  } catch (err) {
    toast(errorToast(err));
  }
}

export function stopAllow() {
  const call = allowing;
  allowing = null;
  set({ asking: null });
  call?.cancel();
}
