// SPDX-License-Identifier: AGPL-3.0-only

import { test } from "node:test";
import assert from "node:assert/strict";
import { errorCode, errorToast, isCancelled, toAppError } from "@/lib/errors";

const wails = (message: string, cause?: unknown) => Object.assign(new Error(message), { cause });

test("a publish error keeps every problem and a plain first line", () => {
  const e = toAppError(
    wails("myna: the title is 104 characters\nYouTube needs a title", {
      code: "invalid_post",
      problems: [
        { target: "t-yt", field: "title", code: "title_too_long", message: "the title is 104 characters" },
        { target: "t-yt", field: "title", code: "missing_title", message: "YouTube needs a title" },
      ],
    }),
  );
  assert.equal(e.code, "invalid_post");
  assert.equal(e.problems.length, 2);
  assert.equal(e.message, "The title is 104 characters.");
});

test("known codes become the design's sentences", () => {
  assert.equal(toAppError(wails("myna: x", { code: "account_needs_reconnect", message: "x" })).message, "Reconnect the account in Accounts, then try again.");
  assert.equal(toAppError(wails("myna: check the words and try again", {})).message, "Those words did not open an account. Check each word and its order, then try again.");
});

test("other errors read as a sentence without the prefix", () => {
  assert.equal(toAppError(wails("myna: choose a time at least a minute from now", {})).message, "Choose a time at least a minute from now.");
  assert.equal(toAppError(wails("myna: The video file moved or was deleted. Put it back at /a.mp4 and retry.", {})).message, "The video file moved or was deleted. Put it back at /a.mp4 and retry.");
  assert.equal(toAppError(wails("myna: x", { code: "invalid_state", message: "it has already finished" })).message, "It has already finished.");
});

test("every known code is a plain sentence and an unknown one is generic with details", () => {
  for (const code of ["not_found", "account_removed", "unknown_account", "rate_limited", "quota_exceeded", "no_connection", "app_busy", "version_mismatch", "approval_not_allowed", "invalid_batch", "data_not_writable"]) {
    const e = toAppError(wails("myna: x", { code, message: "x" }));
    assert.ok(e.known, code);
    assert.match(e.message, /^[A-Z].*\.$/, code);
    assert.notEqual(e.message, "Something went wrong. Try again.", code);
  }
  const odd = toAppError(wails("myna: the zebra escaped", { code: "zebra_escaped", message: "the zebra escaped" }));
  assert.equal(odd.known, false);
  assert.equal(odd.message, "Something went wrong. Try again.");
  assert.equal(odd.details, "zebra_escaped: the zebra escaped");
  assert.deepEqual(errorToast(wails("boom")), { text: "Something went wrong. Try again.", error: true, details: "boom" });
  assert.equal(errorToast(wails("myna: x", { code: "not_found" })).details, undefined);
  assert.equal(toAppError(undefined).message, "Something went wrong. Try again.");
});

test("a batch error keeps the problems of each item", () => {
  const e = toAppError(wails("myna: invalid batch", { code: "invalid_batch", items: [{ index: 1, problems: [{ target: "t-yt", field: "title", code: "missing_title", message: "YouTube needs a title" }] }] }));
  assert.equal(e.items[0].index, 1);
  assert.equal(e.message, "Some items need a fix. Nothing of the batch was created.");
});

test("a cancelled dialog is not an error to show", () => {
  assert.ok(isCancelled(wails("myna: cancelled", {})));
  assert.ok(!isCancelled(wails("myna: paste both keys", {})));
});

test("the lock's codes are plain sentences and a wait keeps how long it is", () => {
  for (const code of ["wrong_pin", "bad_pin", "pin_needed", "locked", "lock_broken", "no_touch_id", "no_other_device"]) {
    const e = toAppError(wails("myna: x", { code, message: "x" }));
    assert.ok(e.known, code);
    assert.match(e.message, /^[A-Z].*\.$/, code);
    assert.notEqual(e.message, "Something went wrong. Try again.", code);
  }
  assert.equal(toAppError(wails("myna: x", { code: "pin_wait", message: "Too many wrong PINs. Try again in 5 minutes" })).message, "Too many wrong PINs. Try again in 5 minutes.");
  assert.equal(errorCode(wails("myna: x", { code: "pin_needed", message: "x" })), "pin_needed");
});
