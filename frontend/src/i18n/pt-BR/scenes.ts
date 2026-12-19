// SPDX-License-Identifier: AGPL-3.0-only

import type en from "@/i18n/en/scenes";
import type { Translation } from "@/i18n/types";

export default {
  "scenes.madeByCiranda": "Feito pela Ciranda",
  "scenes.openingAccount": "Abrindo a sua conta",
  "scenes.checkingConnections": "Conferindo suas conexões",
  "scenes.ready": "Pronto",
  "scenes.warmingUp": "O Myna está aquecendo a voz…",
  "scenes.resting": "O Myna está descansando a voz…",
  "scenes.uploadsRunning": { one: "{count} envio em andamento.", other: "{count} envios em andamento." },
  "scenes.sendsLater": { one: "{count} publicação precisa do Myna aberto mais tarde.", other: "{count} publicações precisam do Myna aberto mais tarde." },
  "scenes.uploadsClause": { one: "{count} envio em andamento", other: "{count} envios em andamento" },
  "scenes.sendsClause": { one: "{count} publicação precisa do Myna aberto mais tarde", other: "{count} publicações precisam do Myna aberto mais tarde" },
  "scenes.uploadsAndSends": "{uploads} e {sends}.",
  "scenes.uploadsPause": "Os envios pausam e continuam na próxima vez.",
  "scenes.sendsWait": { one: "A publicação espera até você abrir o Myna de novo.", other: "As {count} publicações esperam até você abrir o Myna de novo." },
  "scenes.quitTitle": "Encerrar o Myna?",
  "scenes.quitAnyway": "Encerrar mesmo assim",
  "scenes.keepOpen": "Manter aberto",
} satisfies Translation<typeof en>;
