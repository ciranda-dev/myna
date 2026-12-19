// SPDX-License-Identifier: AGPL-3.0-only

import { createContext, useContext } from "react";
import type { Media, Post } from "@bindings/models";

export type SettingsPage = "profile" | "recovery" | "agents" | "accounts" | "notifications" | "privacy" | "appearance" | "about" | "devices" | "network";

export type Route =
  | { to: "posts"; view: "all" | "review" | "week"; account?: string; open?: string; batch?: string }
  | { to: "compose"; media?: Media[]; from?: Post; batch?: boolean; import?: boolean; pending?: number }
  | { to: "stats" }
  | { to: "settings"; page: SettingsPage; platform?: string };

export interface Nav {
  route: Route;
  go: (r: Route) => void;
}

export const NavContext = createContext<Nav>({ route: { to: "posts", view: "all" }, go: () => {} });

export const useNav = () => useContext(NavContext);
