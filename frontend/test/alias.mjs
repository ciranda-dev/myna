// SPDX-License-Identifier: AGPL-3.0-only

import { registerHooks } from "node:module";

const src = new URL("../src/", import.meta.url);

registerHooks({
  resolve(spec, ctx, next) {
    if (spec.startsWith("@/")) return next(new URL(spec.slice(2) + ".ts", src).href, ctx);
    return next(spec, ctx);
  },
});
