// SPDX-License-Identifier: AGPL-3.0-only

import { useCallback, useEffect, useState } from "react";
import { toAppError } from "@/lib/errors";

export type LoadState = "loading" | "ready" | "error";

export const afterFail = (s: LoadState): LoadState => (s === "ready" ? "ready" : "error");

export function combine(...states: LoadState[]): LoadState {
  return states.includes("error") ? "error" : states.includes("loading") ? "loading" : "ready";
}

export interface Got<T> {
  key: string;
  data?: T;
  error: string;
}

export function settle<T>(prev: Got<T>, key: string, result: { data: T } | { error: string }): Got<T> {
  if ("data" in result) return { key, data: result.data, error: "" };
  return prev.key === key && prev.data !== undefined ? prev : { key, error: result.error };
}

export function useLoad<T>(fn: () => Promise<T>, deps: unknown[]): { data?: T; error: string; loading: boolean; reload: () => void } {
  const key = JSON.stringify(deps);
  const [got, setGot] = useState<Got<T>>({ key: "", error: "" });
  const [tick, setTick] = useState(0);
  useEffect(() => {
    let live = true;
    fn().then(
      (data) => live && setGot((g) => settle(g, key, { data })),
      (err) => live && setGot((g) => settle(g, key, { error: toAppError(err).message })),
    );
    return () => {
      live = false;
    };
    // key stands for deps.
  }, [key, tick]);
  const reload = useCallback(() => setTick((t) => t + 1), []);
  const mine = got.key === key;
  return { data: mine ? got.data : undefined, error: mine ? got.error : "", loading: !mine, reload };
}
