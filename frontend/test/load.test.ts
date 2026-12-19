// SPDX-License-Identifier: AGPL-3.0-only

import { test } from "node:test";
import assert from "node:assert/strict";
import { afterFail, combine, settle } from "@/lib/load";

test("a failed refresh keeps what was already loaded", () => {
  assert.equal(afterFail("ready"), "ready");
  assert.equal(afterFail("loading"), "error");
  assert.equal(afterFail("error"), "error");
});

test("combine waits for every part and reports any error", () => {
  assert.equal(combine("ready", "ready"), "ready");
  assert.equal(combine("ready", "loading"), "loading");
  assert.equal(combine("loading", "error"), "error");
  assert.equal(combine(), "ready");
});

test("settle keeps old data on a failed reload of the same thing", () => {
  const a = settle({ key: "", error: "" }, "k", { data: 1 });
  assert.deepEqual(a, { key: "k", data: 1, error: "" });
  assert.equal(settle(a, "k", { error: "boom" }), a);
  assert.deepEqual(settle(a, "other", { error: "boom" }), { key: "other", error: "boom" });
  assert.deepEqual(settle({ key: "k", error: "boom" }, "k", { data: 2 }), { key: "k", data: 2, error: "" });
});
