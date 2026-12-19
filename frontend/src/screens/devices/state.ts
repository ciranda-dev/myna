// SPDX-License-Identifier: AGPL-3.0-only

import type { Device, LinkRequest, LinkStep, SyncStatus } from "@bindings/models";
import { ago } from "@/lib/format";
import { goText } from "@/i18n/go";
import { t, type Key } from "@/i18n/index";

export type Tone = "ok" | "wait" | "idle";

export const joinSteps: Key[] = ["devices.joinLooking", "devices.joinFound", "devices.joinWaiting", "devices.joinReceiving", "common.done"];

const joinAt: Record<string, number> = { looking: 0, found: 1, waiting: 2, approved: 3, receiving: 3, done: 5 };

export function joinProgress(step: LinkStep | null): { index: number; digits: string; deadline: Date | null } {
  const waiting = step?.step === "waiting";
  return { index: step ? (joinAt[step.step] ?? 0) : 0, digits: waiting ? (step.digits ?? "") : "", deadline: waiting && step.deadline ? new Date(step.deadline) : null };
}

export function inviteProgress(step: LinkStep | null, requests: LinkRequest[], device = ""): { text: string; asking: boolean; done: boolean } {
  if (step?.step === "joined") return { text: device ? t("devices.added", { device }) : t("devices.addedNew"), asking: false, done: true };
  if (step?.step === "approved") return { text: t("devices.sendingAccount"), asking: false, done: false };
  if (requests.length) return { text: t("devices.waitingAccept"), asking: true, done: false };
  return { text: t("devices.waitingNew"), asking: false, done: false };
}

const networkLabels: Record<string, [Key, Tone]> = {
  online: ["devices.online", "ok"],
  connecting: ["devices.connecting", "wait"],
  reconnecting: ["devices.reconnecting", "wait"],
  offline: ["devices.offline", "idle"],
};

export function networkView(status: SyncStatus | null): { label: string; tone: Tone } {
  const [label, tone] = networkLabels[status?.network ?? ""] ?? networkLabels.connecting;
  return { label: t(label), tone };
}

export const deviceTitle = (d: Pick<Device, "name" | "kind">) => d.name || goText(d.kind);

export const deviceTag = (label: string) => label.split(" · ").pop() ?? label;

export function seen(d: Pick<Device, "this" | "online" | "lastSync">, now = new Date()): { text: string; tone: Tone } {
  if (d.this || d.online) return { text: t("devices.openNow"), tone: "ok" };
  if (!d.lastSync) return { text: t("devices.notSynced"), tone: "idle" };
  const when = ago(new Date(d.lastSync), now);
  return { text: t("devices.lastSynced", { when: midSentence(when) }), tone: "idle" };
}

// midSentence lowers "Today" or "Yesterday" for the middle of a sentence, in any language.
function midSentence(when: string): string {
  const day = [t("format.today"), t("format.yesterday")].find((d) => when.startsWith(d));
  return day ? day.toLowerCase() + when.slice(day.length) : when;
}

export function awayLine(d: Pick<Device, "name" | "kind" | "lastSync">, now = new Date()): string {
  const name = deviceTitle(d);
  if (!d.lastSync) return t("devices.awayNotSynced", { name });
  return t("devices.awaySynced", { name, when: midSentence(ago(new Date(d.lastSync), now)) });
}

export function lastSync(others: Pick<Device, "online" | "lastSync">[], now = new Date()): string {
  if (others.some((d) => d.online)) return t("devices.now");
  const times = others.map((d) => (d.lastSync ? new Date(d.lastSync).getTime() : 0)).filter(Boolean);
  if (!times.length) return t("devices.notYet");
  const when = ago(new Date(Math.max(...times)), now);
  return when.charAt(0).toUpperCase() + when.slice(1);
}

export function digitsReady(typed: string): boolean {
  return typed.replace(/\D/g, "").length === 12;
}
