// SPDX-License-Identifier: AGPL-3.0-only

import type en from "@/i18n/en/app";
import type { Translation } from "@/i18n/types";

export default {
  "app.yourAccount": "Tu cuenta",
  "app.accountUnreadable": "Myna no pudo leer tu cuenta en esta computadora. Revisa que el disco no esté lleno y reintenta.",
  "app.theLock": "El bloqueo",
  "app.lockUnreadable": "Myna no pudo comprobar si está bloqueada. Inténtalo de nuevo en un momento.",
  "app.restart": "Reiniciar",
  "app.dropTitle": "Suelta para empezar una publicación",
  "app.dropBody": "Un archivo es una publicación. Varios videos son un lote, varias imágenes una sola publicación.",
} satisfies Translation<typeof en>;
