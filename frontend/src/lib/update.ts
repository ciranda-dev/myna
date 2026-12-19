// SPDX-License-Identifier: AGPL-3.0-only

import type { UpdateStatus } from "@bindings/models";
import { ago } from "@/lib/format";
import { goText } from "@/i18n/go";
import { num, t } from "@/i18n/index";

export interface UpdateView {
  title: string;
  desc: string;
  action: "check" | "restart" | null;
  label: string;
  busy: boolean;
  command: string;
  checked: string;
}

// updateView is what Settings > About shows for where the update stands.
export function updateView(st: UpdateStatus | null, now = new Date()): UpdateView {
  const v: UpdateView = { title: t("update.updates"), desc: "", action: "check", label: t("update.check"), busy: false, command: "", checked: "" };
  if (!st) return { ...v, busy: true };
  const text = goText(st.text);
  v.desc = text;
  v.checked = st.checkedAt ? ago(new Date(st.checkedAt), now) : t("update.notYet");
  const version = st.latest ?? "";
  switch (st.state) {
    case "checking":
      return { ...v, title: t("update.checkingTitle"), label: t("update.checking"), busy: true };
    case "up-to-date":
      return { ...v, title: t("update.upToDate") };
    case "available":
      return { ...v, title: t("update.isOut", { version }), desc: st.install.selfUpdate ? text : st.install.command ? t("update.useCommand") : goText(st.install.note || st.text), command: st.install.command ?? "" };
    case "downloading":
      return { ...v, title: t("update.getting", { version }), desc: st.progress ? t("update.downloaded", { percent: num(st.progress, { style: "percent", maximumFractionDigits: 0 }) }) : text, label: t("update.downloading"), busy: true };
    case "ready":
      return { ...v, title: t("update.isReady", { version }), desc: goText(st.error) || t("update.restartToUpdate"), action: "restart", label: t("update.restart") };
    case "waiting":
      return { ...v, title: t("update.isReady", { version }), action: null };
    case "restarting":
      return { ...v, title: t("update.restarting"), action: null, busy: true };
    case "error":
      return { ...v, title: st.latest ? t("update.notInstalled") : t("update.couldNotCheck"), desc: goText(st.error ?? st.text), label: t("common.tryAgain") };
  }
  return { ...v, command: st.install.selfUpdate ? "" : (st.install.command ?? "") };
}
