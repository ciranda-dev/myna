// SPDX-License-Identifier: AGPL-3.0-only

import { getPref } from "@/lib/prefs";

export const notificationKinds = ["published", "failed", "followup", "expiring"];

export const kindsOff = () => notificationKinds.filter((k) => getPref("notify-off." + k));
