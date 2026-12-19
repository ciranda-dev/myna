// SPDX-License-Identifier: AGPL-3.0-only

import type en from "@/i18n/en/scenes";
import type { Translation } from "@/i18n/types";

export default {
  "scenes.madeByCiranda": "Hecho por Ciranda",
  "scenes.openingAccount": "Abriendo tu cuenta",
  "scenes.checkingConnections": "Revisando tus conexiones",
  "scenes.ready": "Lista",
  "scenes.warmingUp": "Myna está calentando la voz…",
  "scenes.resting": "Myna está descansando la voz…",
  "scenes.uploadsRunning": { one: "{count} subida en curso.", other: "{count} subidas en curso." },
  "scenes.sendsLater": { one: "{count} envío necesita Myna abierta más tarde.", other: "{count} envíos necesitan Myna abierta más tarde." },
  "scenes.uploadsClause": { one: "{count} subida en curso", other: "{count} subidas en curso" },
  "scenes.sendsClause": { one: "{count} envío necesita Myna abierta más tarde", other: "{count} envíos necesitan Myna abierta más tarde" },
  "scenes.uploadsAndSends": "{uploads} y {sends}.",
  "scenes.uploadsPause": "Las subidas se pausan y continúan la próxima vez.",
  "scenes.sendsWait": { one: "El envío espera hasta que vuelvas a abrir Myna.", other: "Los {count} envíos esperan hasta que vuelvas a abrir Myna." },
  "scenes.quitTitle": "¿Salir de Myna?",
  "scenes.quitAnyway": "Salir de todos modos",
  "scenes.keepOpen": "Mantener abierta",
} satisfies Translation<typeof en>;
