// SPDX-License-Identifier: AGPL-3.0-only

import type en from "@/i18n/en/format";
import type { Translation } from "@/i18n/types";

export default {
  "format.today": "Hoy",
  "format.tomorrow": "Mañana",
  "format.yesterday": "Ayer",
  "format.dayTime": "{day}, {time}",
  "format.dateAt": "{date}, {time}",
  "format.inUnderAMinute": "en menos de un minuto",
  "format.justNow": "justo ahora",
  "format.zoneTime": "hora de {zone}",
  "format.leftSeconds": "faltan unos {n} s",
  "format.leftMinutes": "faltan unos {n} min",
  "format.leftHours": "faltan unos {h} h",
  "format.leftHoursMinutes": "faltan unos {h} h {m} min",
  "format.networkPublic": "La red pública de Kolo",
  "format.networkOwn": "Tus propios nodos de entrada",
  "format.networkLocal": "Solo esta computadora",
  "format.syncNewFrom": { one: "{count} nueva de {platform}", other: "{count} nuevas de {platform}" },
  "format.syncRemovedOn": { one: "{count} eliminada en {platform}", other: "{count} eliminadas en {platform}" },
  "format.syncCouldNotCheck": "Myna no pudo revisar tus publicaciones",
  "format.syncNothingToCheck": "No hay nada que revisar en las plataformas",
  "format.syncChecked": { one: "{count} publicación revisada", other: "{count} publicaciones revisadas" },
  "format.syncNothingRemoved": "no se eliminó nada",
  "format.syncUpdated": { one: "{count} actualizada", other: "{count} actualizadas" },
} satisfies Translation<typeof en>;
