// SPDX-License-Identifier: AGPL-3.0-only

import type en from "@/i18n/en/format";
import type { Translation } from "@/i18n/types";

export default {
  "format.today": "Hoje",
  "format.tomorrow": "Amanhã",
  "format.yesterday": "Ontem",
  "format.dayTime": "{day}, {time}",
  "format.dateAt": "{date} às {time}",
  "format.inUnderAMinute": "em menos de um minuto",
  "format.justNow": "agora há pouco",
  "format.zoneTime": "horário de {zone}",
  "format.leftSeconds": "faltam cerca de {n} s",
  "format.leftMinutes": "faltam cerca de {n} min",
  "format.leftHours": "faltam cerca de {h} h",
  "format.leftHoursMinutes": "faltam cerca de {h} h {m} min",
  "format.networkPublic": "Rede pública do Kolo",
  "format.networkOwn": "Seus próprios nós de entrada",
  "format.networkLocal": "Só este computador",
  "format.syncNewFrom": { one: "{count} novo de {platform}", other: "{count} novos de {platform}" },
  "format.syncRemovedOn": { one: "{count} removido em {platform}", other: "{count} removidos em {platform}" },
  "format.syncCouldNotCheck": "O Myna não conseguiu conferir os seus posts",
  "format.syncNothingToCheck": "Nada nas plataformas para conferir",
  "format.syncChecked": { one: "{count} post conferido", other: "{count} posts conferidos" },
  "format.syncNothingRemoved": "nada removido",
  "format.syncUpdated": { one: "{count} atualizado", other: "{count} atualizados" },
} satisfies Translation<typeof en>;
