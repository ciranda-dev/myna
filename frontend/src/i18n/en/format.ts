// SPDX-License-Identifier: AGPL-3.0-only

import type { Messages } from "@/i18n/types";

export default {
  "format.today": "Today",
  "format.tomorrow": "Tomorrow",
  "format.yesterday": "Yesterday",
  "format.dayTime": "{day}, {time}",
  "format.dateAt": "{date} at {time}",
  "format.inUnderAMinute": "in less than a minute",
  "format.justNow": "just now",
  "format.zoneTime": "{zone} time",
  "format.leftSeconds": "about {n} s left",
  "format.leftMinutes": "about {n} min left",
  "format.leftHours": "about {h} h left",
  "format.leftHoursMinutes": "about {h} h {m} min left",
  "format.networkPublic": "Kolo's public network",
  "format.networkOwn": "Your own entry nodes",
  "format.networkLocal": "This computer only",
  "format.syncNewFrom": { one: "{count} new from {platform}", other: "{count} new from {platform}" },
  "format.syncRemovedOn": { one: "{count} removed on {platform}", other: "{count} removed on {platform}" },
  "format.syncCouldNotCheck": "Myna could not check your posts",
  "format.syncNothingToCheck": "Nothing on the platforms to check",
  "format.syncChecked": { one: "{count} post checked", other: "{count} posts checked" },
  "format.syncNothingRemoved": "nothing removed",
  "format.syncUpdated": { one: "{count} updated", other: "{count} updated" },
} satisfies Messages;
