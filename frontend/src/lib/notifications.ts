import { getPref } from "@/lib/prefs";

export const notificationKinds = ["published", "failed", "followup", "expiring"];

export const kindsOff = () => notificationKinds.filter((k) => getPref("notify-off." + k));
