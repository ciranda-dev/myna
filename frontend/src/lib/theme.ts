// SPDX-License-Identifier: AGPL-3.0-only

import { onPrefs } from "@/lib/prefs";

export type Theme = "dark" | "light" | "system";

export const themeOf = (v: string | null): Theme => (v === "light" || v === "system" ? v : "dark");

export const isLight = (theme: Theme, systemLight: boolean) => theme === "light" || (theme === "system" && systemLight);

export function startTheme(paint: (light: boolean) => void) {
  const system = matchMedia("(prefers-color-scheme: light)");
  let shown: boolean | undefined;
  const apply = () => {
    const light = isLight(themeOf(localStorage.getItem("myna.theme")), system.matches);
    document.documentElement.dataset.theme = light ? "light" : "dark";
    if (light !== shown) paint((shown = light));
  };
  apply();
  const off = onPrefs(apply);
  system.addEventListener("change", apply);
  return () => {
    off();
    system.removeEventListener("change", apply);
  };
}
