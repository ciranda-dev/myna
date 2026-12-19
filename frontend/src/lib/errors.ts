// SPDX-License-Identifier: AGPL-3.0-only

import type { Problem } from "@bindings/models";
import { t, type Key } from "@/i18n/index";
import { goText } from "@/i18n/go";

export interface AppError {
  code: string;
  message: string;
  problems: Problem[];
  items: { index: number; problems: Problem[] | null }[];
  known: boolean;
  details: string;
}

const sentences: Record<string, Key> = {
  not_found: "errors.notFound",
  account_needs_reconnect: "errors.accountNeedsReconnect",
  account_expires_first: "errors.accountExpiresFirst",
  account_removed: "errors.accountRemoved",
  unknown_account: "errors.unknownAccount",
  unknown_platform: "errors.unknownPlatform",
  no_connection: "errors.noConnection",
  rate_limited: "errors.rateLimited",
  quota_exceeded: "errors.quotaExceeded",
  bad_words: "errors.badWords",
  needs_words: "errors.needsWords",
  approval_not_allowed: "errors.approvalNotAllowed",
  past_times: "errors.pastTimes",
  needs_approval: "errors.needsApproval",
  invalid_batch: "errors.invalidBatch",
  app_busy: "errors.appBusy",
  no_account: "errors.noAccount",
  version_mismatch: "errors.versionMismatch",
  bad_token: "errors.badToken",
  disconnected: "errors.disconnected",
  timeout: "errors.timeout",
  frame_too_large: "errors.frameTooLarge",
  data_not_private: "errors.dataNotPrivate",
  data_not_writable: "errors.dataNotWritable",
  not_ready: "errors.notReady",
  bad_link: "errors.badLink",
  wrong_digits: "errors.wrongDigits",
  not_approver: "errors.notApprover",
  wrong_pin: "errors.wrongPin",
  bad_pin: "errors.badPin",
  pin_needed: "errors.pinNeeded",
  locked: "errors.locked",
  lock_broken: "errors.lockBroken",
  no_touch_id: "errors.noTouchId",
  no_other_device: "errors.noOtherDevice",
  failed: "errors.generic",
};

const ownMessage = new Set(["invalid_post", "invalid_state", "platform_refused", "bad_request", "usage", "pin_wait", "login_refused", "login_timeout", "wrong_account"]);

const byMessage: [RegExp, string][] = [
  [/^check the words and try again/i, "bad_words"],
  [/^cancelled$/i, "cancelled"],
];

function sentence(text: string): string {
  const plain = text.replace(/^myna: /, "").trim();
  if (!plain) return t("errors.generic");
  const s = goText(plain.charAt(0).toUpperCase() + plain.slice(1));
  return /[.!?]$/.test(s) ? s : s + ".";
}

export function toAppError(err: unknown): AppError {
  const raw = err instanceof Error ? err.message : typeof err === "string" ? err : "";
  const cause = err instanceof Error ? (err as Error & { cause?: unknown }).cause : undefined;
  const c = cause && typeof cause === "object" ? (cause as Partial<AppError> & { message?: string }) : {};
  const plain = raw.replace(/^myna: /, "");
  let code = typeof c.code === "string" ? c.code : "";
  for (const [rx, k] of byMessage) if (!code && rx.test(plain)) code = k;
  const problems = Array.isArray(c.problems) ? c.problems : [];
  const items = Array.isArray(c.items) ? c.items : [];
  const details = [code, c.message || raw].filter(Boolean).join(": ");
  if (code === "cancelled") return { code, message: t("errors.cancelled"), problems, items, known: true, details };
  if (ownMessage.has(code)) return { code, message: sentence((c.message || plain).split("\n")[0]), problems, items, known: true, details };
  if (sentences[code]) return { code, message: t(sentences[code]), problems, items, known: true, details };
  if (!code && raw.startsWith("myna: ")) return { code: "failed", message: sentence(plain), problems, items, known: true, details };
  return { code: code || "failed", message: t("errors.generic"), problems, items, known: false, details: details || t("errors.noDetails") };
}

export function codeSentence(code: string): string {
  return t(sentences[code] ?? "errors.generic");
}

export function errorToast(err: unknown): { text: string; error: true; details?: string } {
  const e = toAppError(err);
  return { text: e.message, error: true, details: e.known ? undefined : e.details };
}

export const errorCode = (err: unknown) => toAppError(err).code;

export function isCancelled(err: unknown): boolean {
  return errorCode(err) === "cancelled";
}
