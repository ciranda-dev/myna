// SPDX-License-Identifier: AGPL-3.0-only

import { test } from "node:test";
import assert from "node:assert/strict";
import { lockCard, lockLine, lockModes, lockRemoved, newPinError, pinDigits, pinReady, screenOn, usesTouchID, waitLine, wordsGate, wordsReminder } from "@/lib/lock";

const lock = (more: object = {}) => ({ mode: "pin", locked: true, touchId: false, wait: 0, broken: false, ...more });

test("a PIN keeps only its first six digits", () => {
  assert.equal(pinDigits("12a3 45-67"), "123456");
  assert.equal(pinDigits("abc"), "");
  assert.ok(pinReady("004200"));
  assert.ok(!pinReady("12345"));
  assert.ok(!pinReady("1234567"));
  assert.ok(!pinReady("12345a"));
});

test("a new PIN has six digits and is typed the same twice", () => {
  assert.equal(newPinError("123", "123"), "A PIN has six digits.");
  assert.equal(newPinError("123456", "123457"), "The two PINs are not the same. Type them again.");
  assert.equal(newPinError("123456", "123456"), "");
});

test("the wait after wrong PINs counts down in minutes and seconds", () => {
  assert.equal(waitLine(30), "Too many wrong PINs. Try again in 0:30.");
  assert.equal(waitLine(299.2), "Too many wrong PINs. Try again in 5:00.");
  assert.equal(waitLine(3600), "Too many wrong PINs. Try again in 60:00.");
});

test("the privacy screen is on when asked, or in the background when that is chosen", () => {
  assert.ok(!screenOn({ screen: false, background: false }, true));
  assert.ok(!screenOn({ screen: false, background: false }, false));
  assert.ok(screenOn({ screen: true, background: false }, true));
  assert.ok(!screenOn({ screen: false, background: true }, true));
  assert.ok(screenOn({ screen: false, background: true }, false));
});

test("Touch ID comes first only on a Touch ID lock this computer can use now", () => {
  assert.ok(usesTouchID(lock({ mode: "touchid", touchId: true })));
  assert.ok(!usesTouchID(lock({ mode: "touchid", touchId: false })));
  assert.ok(!usesTouchID(lock({ mode: "pin", touchId: true })));
  assert.ok(!usesTouchID(lock({ mode: "touchid", touchId: true, broken: true })));
});

test("Touch ID is offered where it works or is already the lock", () => {
  assert.deepEqual(lockModes(lock()), ["off", "pin"]);
  assert.deepEqual(lockModes(lock({ touchId: true })), ["off", "touchid", "pin"]);
  assert.deepEqual(lockModes(lock({ mode: "touchid" })), ["off", "touchid", "pin"]);
});

test("a lock is removed when a locked window opens with the lock off", () => {
  assert.ok(lockRemoved(lock(), lock({ locked: false, mode: "off" })));
  assert.ok(lockRemoved(lock({ broken: true }), lock({ locked: false, mode: "off" })));
  assert.ok(!lockRemoved(lock(), lock({ locked: false })));
  assert.ok(!lockRemoved(lock({ locked: false }), lock({ locked: false, mode: "off" })));
  assert.ok(!lockRemoved(undefined, lock({ locked: false, mode: "off" })));
});

test("the words ask Touch ID first, then the PIN of a lock, else only a hold", () => {
  assert.equal(wordsGate({ mode: "off", touchId: false }, false, false), "hold");
  assert.equal(wordsGate({ mode: "off", touchId: true }, false, false), "touchid");
  assert.equal(wordsGate({ mode: "off", touchId: true }, true, false), "touchid");
  assert.equal(wordsGate({ mode: "pin", touchId: false }, false, false), "pin");
  assert.equal(wordsGate({ mode: "pin", touchId: true }, false, false), "touchid");
  assert.equal(wordsGate({ mode: "pin", touchId: true }, true, false), "pin");
  assert.equal(wordsGate({ mode: "touchid", touchId: true }, false, false), "touchid");
  assert.equal(wordsGate({ mode: "touchid", touchId: true }, true, false), "pin");
  assert.equal(wordsGate({ mode: "touchid", touchId: false }, false, false), "pin");
});

test("a PIN that opened the words leaves the hold", () => {
  assert.equal(wordsGate({ mode: "pin", touchId: false }, false, true), "hold");
  assert.equal(wordsGate({ mode: "pin", touchId: true }, true, true), "hold");
});

test("the lock line says what guards the window and the words", () => {
  assert.match(lockLine({ mode: "off", touchId: false }), /^Off\..*hold to reveal\.$/);
  assert.match(lockLine({ mode: "off", touchId: true }), /^Off\..*still ask for Touch ID\.$/);
  assert.match(lockLine({ mode: "pin", touchId: false }), /PIN when it opens and before your 24 words show/);
  assert.match(lockLine({ mode: "pin", touchId: true }), /Touch ID first, or your PIN/);
  assert.match(lockLine({ mode: "touchid", touchId: true }), /Touch ID when it opens and before your 24 words show/);
});

const person = (more: object = {}) => ({ words: "checked", noReminders: false, remindAt: "", lockCard: false, ...more });
const open = (more: object = {}) => lock({ mode: "off", locked: false, ...more });
const now = Date.parse("2026-12-07T12:00:00Z");

test("the words reminder shows until the words are checked, unless put off or stopped", () => {
  assert.ok(wordsReminder(person({ words: "unsaved" }), now));
  assert.ok(wordsReminder(person({ words: "shown" }), now));
  assert.ok(!wordsReminder(person(), now));
  assert.ok(!wordsReminder(person({ words: "unsaved", noReminders: true }), now));
  assert.ok(!wordsReminder(person({ words: "shown", remindAt: "2026-12-08T12:00:00Z" }), now));
  assert.ok(wordsReminder(person({ words: "shown", remindAt: "2026-12-06T12:00:00Z" }), now));
});

test("the lock card shows once, with no lock, once the words card is settled", () => {
  assert.ok(lockCard(person(), open(), now));
  assert.ok(lockCard(person(), open({ touchId: true }), now));
  assert.ok(lockCard(person({ words: "elsewhere", noReminders: true }), open(), now));
  assert.ok(lockCard(person({ words: "unsaved", noReminders: true }), open(), now));
  assert.ok(!lockCard(person({ words: "shown", remindAt: "2026-12-08T12:00:00Z" }), open(), now));
  assert.ok(!lockCard(person({ words: "shown" }), open(), now));
  assert.ok(!lockCard(person({ words: "unsaved" }), open(), now));
  assert.ok(!lockCard(person({ words: "unsaved", remindAt: "2026-12-08T12:00:00Z" }), open(), now));
});

test("the lock card never shows with a lock, while locked, once answered or before the lock is known", () => {
  assert.ok(!lockCard(person(), open({ mode: "pin" }), now));
  assert.ok(!lockCard(person(), open({ mode: "touchid", touchId: true }), now));
  assert.ok(!lockCard(person(), open({ locked: true }), now));
  assert.ok(!lockCard(person({ lockCard: true }), open(), now));
  assert.ok(!lockCard(person(), undefined, now));
  assert.ok(!lockCard(person(), null, now));
});
