// SPDX-License-Identifier: AGPL-3.0-only

import { test } from "node:test";
import assert from "node:assert/strict";
import { kindsOff, notificationKinds } from "@/lib/notifications";

const data = new Map<string, string>();
Object.assign(globalThis, { localStorage: { getItem: (k: string) => data.get(k) ?? null, setItem: (k: string, v: string) => data.set(k, v) } });

test("each switch turns off the kind of the same name and nothing else", () => {
  assert.deepEqual(kindsOff(), []);
  data.set("myna.notify-off.failed", "1");
  data.set("myna.notify-off.expiring", "1");
  assert.deepEqual(kindsOff(), ["failed", "expiring"]);
  data.set("myna.notify-off.failed", "0");
  assert.deepEqual(kindsOff(), ["expiring"]);
});

test("old choices for switches that no longer exist are not sent", () => {
  data.clear();
  data.set("myna.notify-off.agents", "1");
  data.set("myna.notify-off.badge", "1");
  assert.deepEqual(kindsOff(), []);
  assert.deepEqual(notificationKinds, ["published", "failed", "followup", "expiring"]);
});
