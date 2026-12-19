// SPDX-License-Identifier: AGPL-3.0-only

import type { Identity, LockState, Privacy } from "@bindings/models";
import { countdown } from "@/lib/format";
import { t, type Key } from "@/i18n/index";

export type LockMode = "off" | "touchid" | "pin";

export const pinLength = 6;

export const pinDigits = (text: string) => text.replace(/\D/g, "").slice(0, pinLength);

export const pinReady = (pin: string) => /^\d{6}$/.test(pin);

export function newPinError(pin: string, again: string): string {
  if (!pinReady(pin)) return t("lock.pinSixDigits");
  if (pin !== again) return t("lock.pinsDiffer");
  return "";
}

export const waitLine = (seconds: number) => t("lock.tooManyTries", { time: countdown(seconds) });

export const screenOn = (p: Privacy, front: boolean) => p.screen || (p.background && !front);

export const usesTouchID = (l: LockState) => l.mode === "touchid" && l.touchId && !l.broken;

export function lockModes(l: LockState): LockMode[] {
  return l.touchId || l.mode === "touchid" ? ["off", "touchid", "pin"] : ["off", "pin"];
}

export const lockRemoved = (before: LockState | null | undefined, after: LockState) => !!before?.locked && !after.locked && after.mode === "off";

export const modeNames: Record<LockMode, Key> = { off: "common.off", touchid: "lock.modeTouchId", pin: "lock.modePin" };

export type WordsGate = "touchid" | "pin" | "hold";

export function wordsGate(l: Pick<LockState, "mode" | "touchId">, usePin: boolean, opened: boolean): WordsGate {
  if (opened) return "hold";
  const set = l.mode !== "off";
  if (l.touchId && !(set && usePin)) return "touchid";
  return set ? "pin" : "hold";
}

export function lockLine(l: Pick<LockState, "mode" | "touchId">): string {
  if (l.mode === "touchid") return t("lock.lineTouchId");
  if (l.mode === "pin") return l.touchId ? t("lock.linePinTouchId") : t("lock.linePin");
  return l.touchId ? t("lock.lineOffTouchId") : t("lock.lineOff");
}

type Reminded = Pick<Identity, "words" | "noReminders" | "remindAt" | "lockCard">;

export const wordsReminder = (i: Reminded, now: number) => i.words !== "checked" && !i.noReminders && (!i.remindAt || new Date(i.remindAt).getTime() <= now);

export function lockCard(i: Reminded, l: LockState | null | undefined, now: number): boolean {
  if (!l || l.locked || l.mode !== "off" || i.lockCard) return false;
  return !wordsReminder(i, now) && (i.words === "checked" || i.noReminders);
}
