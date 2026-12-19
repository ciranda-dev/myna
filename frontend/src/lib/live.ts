// SPDX-License-Identifier: AGPL-3.0-only

import { useSyncExternalStore } from "react";
import { Events } from "@wailsio/runtime";
import * as AccountService from "@bindings/accountservice";
import * as PlatformService from "@bindings/platformservice";
import * as PostService from "@bindings/postservice";
import * as DeviceService from "@bindings/deviceservice";
import * as AppService from "@bindings/appservice";
import type { Account, BatchStatus, Identity, Info, PlatformInfo, Post, SyncStatus } from "@bindings/models";
import { afterFail, type LoadState } from "@/lib/load";
import { t } from "@/i18n/index";

export type LiveKey = "identity" | "accounts" | "posts" | "batches" | "sync" | "info";

export interface Live {
  identity: Identity | null | undefined;
  platforms: PlatformInfo[];
  accounts: Account[];
  posts: Map<string, Post>;
  batches: Map<string, BatchStatus>;
  load: Record<LiveKey, LoadState>;
  hidden: ReadonlySet<string>;
  pending: number;
  queuePaused: boolean;
  sync: SyncStatus | null;
  info: Info | null;
}

let state: Live = {
  identity: undefined,
  platforms: [],
  accounts: [],
  posts: new Map(),
  batches: new Map(),
  load: { identity: "loading", accounts: "loading", posts: "loading", batches: "loading", sync: "loading", info: "loading" },
  hidden: new Set(),
  pending: 0,
  queuePaused: false,
  sync: null,
  info: null,
};
const listeners = new Set<() => void>();

function set(patch: Partial<Live>) {
  state = { ...state, ...patch };
  listeners.forEach((l) => l());
}

function subscribe(l: () => void) {
  listeners.add(l);
  return () => listeners.delete(l);
}

export function useLive<T>(select: (s: Live) => T): T {
  return useSyncExternalStore(subscribe, () => select(state));
}

export const getLive = () => state;

export function setIdentity(identity: Identity | null) {
  set({ identity });
}

async function track(key: LiveKey, run: () => Promise<Partial<Live>>) {
  if (state.load[key] === "error") set({ load: { ...state.load, [key]: "loading" } });
  try {
    const patch = await run();
    set({ ...patch, load: { ...state.load, [key]: "ready" } });
  } catch (err) {
    set({ load: { ...state.load, [key]: afterFail(state.load[key]) } });
    throw err;
  }
}

export function loadIdentity() {
  return track("identity", async () => ({ identity: await AccountService.Current() })).catch(() => {});
}

export function refreshAccounts() {
  return track("accounts", async () => {
    const [platforms, accounts] = await Promise.all([PlatformService.Platforms(), PlatformService.Accounts()]);
    return { platforms: platforms ?? [], accounts: accounts ?? [] };
  });
}

const loadSync = () => track("sync", async () => ({ sync: await DeviceService.Status() }));
const loadInfo = () => track("info", async () => ({ info: await AppService.Info() }));

export const versionLabel = (v?: string) => (!v ? "" : /^\d/.test(v) ? "v" + v : v === "dev" ? t("posts.versionDev") : v);

export function loadPosts() {
  return track("posts", async () => {
    const list = (await PostService.Posts({ status: "", platform: "", accountId: "", batchId: "", origin: "", approval: "", from: null, to: null, search: "" })) ?? [];
    return { posts: new Map(list.map((p) => [p.id, p])) };
  }).catch(() => {});
}

export function loadBatches() {
  return track("batches", async () => {
    const list = (await PostService.Batches()) ?? [];
    return { batches: new Map(list.map((b) => [b.id, b])) };
  });
}

const loaders: Record<LiveKey, () => Promise<unknown>> = { identity: loadIdentity, accounts: refreshAccounts, posts: loadPosts, batches: loadBatches, sync: loadSync, info: loadInfo };

export function retryLive() {
  for (const [key, run] of Object.entries(loaders)) if (state.load[key as LiveKey] === "error") run().catch(() => {});
}

export function upsertBatch(b: BatchStatus) {
  const batches = new Map(state.batches);
  batches.set(b.id, b);
  set({ batches });
}

export function upsertPost(p: Post) {
  const posts = new Map(state.posts);
  posts.set(p.id, p);
  set({ posts });
}

export function dropPost(id: string) {
  const posts = new Map(state.posts);
  posts.delete(id);
  set({ posts });
}

export function hidePosts(ids: string[], hide: boolean) {
  const hidden = new Set(state.hidden);
  ids.forEach((id) => (hide ? hidden.add(id) : hidden.delete(id)));
  set({ hidden });
}

let started = 0;
let stop: () => void = () => {};

export function startLive(): () => void {
  if (started++ === 0) {
    const offPost = Events.On("post", (e) => {
      if (e.data) upsertPost(e.data);
    });
    const offs = [
      Events.On("pending", (e) => set({ pending: e.data ?? 0 })),
      Events.On("queue", (e) => set({ queuePaused: !!e.data })),
      Events.On("batch", (e) => e.data && upsertBatch(e.data)),
      Events.On("post:removed", (e) => e.data && dropPost(e.data)),
      Events.On("accounts", (e) => set({ accounts: e.data ?? [] })),
      Events.On("platforms", (e) => set({ platforms: e.data ?? [] })),
      Events.On("account", (e) => e.data && set({ identity: e.data })),
      Events.On("devices:status", (e) => e.data && set({ sync: e.data, load: { ...state.load, sync: "ready" } })),
    ];
    const onFocus = () => {
      refreshAccounts().catch(() => {});
    };
    window.addEventListener("focus", onFocus);
    stop = () => {
      offPost();
      offs.forEach((off) => off());
      window.removeEventListener("focus", onFocus);
    };
    [refreshAccounts(), loadPosts(), loadBatches(), PostService.PendingWork().then((pending) => set({ pending })), PostService.QueuePaused().then((queuePaused) => set({ queuePaused })), loadSync(), loadInfo()].forEach((p) => p.catch(() => {}));
  }
  return () => {
    if (--started === 0) stop();
  };
}
