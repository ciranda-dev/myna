// SPDX-License-Identifier: AGPL-3.0-only

import type { Account, PlatformInfo, Post, Target } from "@bindings/models";

export const youtube: PlatformInfo = {
  id: "youtube", name: "YouTube", keys: ["Client ID", "Client secret"], setupUrl: "", setup: [], media: ["video"], text: false, hashtags: false,
  maxBytes: 256 * 2 ** 30, types: null, pictures: 0, minSeconds: 0, maxSeconds: 0, chunkSize: 0,
  title: { max: 100, bytes: false, weighted: false, utf16: false, graphemes: false, required: true }, description: { max: 5000, bytes: true, weighted: false, utf16: false, graphemes: false, required: false },
  forbidden: "<>", schedule: "native", lateOk: false, action: "upload it to YouTube", refreshes: true, links: true, linkExample: "https://youtu.be/xxxxxxxxxxx",
  linkInText: false, note: "", clientId: "abc", hasKeys: true,
  fields: [{ key: "tags", label: "Tags", type: "tags", max: 500, advanced: false, api: "snippet.tags", from: "tags" }],
};

export const tiktok: PlatformInfo = {
  ...youtube, id: "tiktok", name: "TikTok", title: { max: 0, bytes: false, weighted: false, utf16: false, graphemes: false, required: false }, description: { max: 0, bytes: false, weighted: false, utf16: true, graphemes: false, required: false },
  schedule: "app", lateOk: true, action: "send it to your TikTok drafts", links: false, linkExample: "", fields: null, forbidden: "",
};

export const linkedin: PlatformInfo = {
  ...youtube, id: "linkedin", name: "LinkedIn", media: ["video", "image"], types: ["video/mp4", "image/jpeg", "image/png"], pictures: 20, minSeconds: 3, maxSeconds: 1800, text: true, hashtags: true,
  title: { max: 0, bytes: false, weighted: false, utf16: false, graphemes: false, required: false }, description: { max: 3000, bytes: false, weighted: false, utf16: false, graphemes: false, required: false }, schedule: "app", action: "post it to LinkedIn", refreshes: false, fields: [], forbidden: "",
};

export const account = (id: string, platform: string, name: string, extra: Partial<Account> = {}): Account => ({
  id, platform, name, photo: "", externalId: id, connected: true, status: "ok", agentsMayPublish: false, ...extra,
});

export const ctx = (accounts: Account[]) => ({
  accounts: new Map(accounts.map((a) => [a.id, a])),
  platforms: new Map([youtube, tiktok, linkedin].map((p) => [p.id, p])),
  previews: {},
});

export const target = (t: Partial<Target>): Target => ({
  id: "t", accountId: "a", platform: "youtube", ownerDevice: "", options: null, title: "", description: "", scheduleAt: null, after: "", text: "", delay: 0,
  status: "waiting", progress: 0, url: "", externalId: "", thumbnail: "", note: "", nextRun: null, publicAt: null, queue: 0, sent: 0, total: 0, speed: 0,
  eta: 0, tries: 0, history: null, ...t,
});

export const post = (targets: Target[], extra: Partial<Post> = {}): Post => ({
  id: "p", origin: "window", approval: { state: "approved", by: "window", at: "" }, ownerDevice: "", createdAt: "2026-12-01T10:00:00Z", status: "waiting",
  media: [], title: "Why mynas repeat what you say", description: "", tags: [], language: "", scheduleAt: null, targets, ...extra,
});
