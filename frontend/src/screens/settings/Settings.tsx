// SPDX-License-Identifier: AGPL-3.0-only

import { useState, type ReactNode } from "react";
import type { Identity } from "@bindings/models";
import { useNav, type SettingsPage } from "@/lib/route";
import { usePrefValue } from "@/lib/prefs";
import { shortId } from "@/lib/format";
import { Avatar } from "@/ui/Avatar";
import { IconButton } from "@/ui/Button";
import { Icon, Mark, type IconName } from "@/ui/icons";
import { Recovery } from "@/screens/settings/Recovery";
import { Accounts } from "@/screens/settings/Accounts";
import { LogOut } from "@/screens/settings/LogOut";
import { Profile } from "@/screens/settings/Profile";
import { Agents } from "@/screens/settings/Agents";
import { Notifications } from "@/screens/settings/Notifications";
import { Privacy } from "@/screens/settings/Privacy";
import { Appearance } from "@/screens/settings/Appearance";
import { About } from "@/screens/settings/About";
import { Devices } from "@/screens/devices/Devices";
import { Network } from "@/screens/devices/Network";
import { useT, type Key } from "@/i18n/index";

const groups: [Key | "Myna", [page: SettingsPage, icon: IconName, title: Key, desc: Key][]][] = [
  [
    "settings.groupAccount",
    [
      ["profile", "user", "settings.profile", "settings.profileDesc"],
      ["recovery", "key", "settings.recovery", "settings.recoveryDesc"],
      ["devices", "laptop", "devices.title", "settings.devicesDesc"],
      ["agents", "spark", "settings.agents", "settings.agentsDesc"],
    ],
  ],
  [
    "settings.groupPreferences",
    [
      ["accounts", "link", "settings.accounts", "settings.accountsDesc"],
      ["notifications", "bell", "settings.notifications", "settings.notificationsDesc"],
      ["network", "globe", "devices.network", "settings.networkDesc"],
      ["privacy", "shield", "settings.privacy", "settings.privacyDesc"],
      ["appearance", "palette", "settings.appearance", "settings.appearanceDesc"],
    ],
  ],
  ["Myna", [["about", "info", "settings.about", "settings.aboutDesc"]]],
];

export function Settings({ page, identity }: { page: SettingsPage; identity: Identity }) {
  const t = useT();
  const { route, go } = useNav();
  const [out, setOut] = useState(false);
  const [look] = usePrefValue("look", "0");
  return (
    <div className="set">
      <aside className="set-side">
        <div className="side__top">
          <Mark size={36} />
          <span className="beta">{t("settings.beta")}</span>
          <span className="grow" />
          <IconButton icon="x" label={t("settings.close")} small quiet onClick={() => go({ to: "posts", view: "all" })} />
        </div>
        <nav className="set-nav" aria-label={t("settings.settings")}>
          {groups.map(([g, items]) => (
            <div className="set-group" key={g}>
              <span className="caps">{g === "Myna" ? g : t(g)}</span>
              {items.map(([k, icon, title, desc]) => (
                <button key={k} className="snav" aria-current={page === k ? "page" : undefined} onClick={() => go({ to: "settings", page: k })}>
                  <span className="tile round">
                    <Icon name={icon} size={22} />
                  </span>
                  <span className="t">
                    <b>{t(title)}</b>
                    <span className="clip">{t(desc)}</span>
                  </span>
                </button>
              ))}
            </div>
          ))}
        </nav>
        <div className="set-out">
          <button className="snav out" onClick={() => setOut(true)}>
            <span className="tile round danger">
              <Icon name="logout" size={22} />
            </span>
            <span className="t">
              <b>{t("settings.logOut")}</b>
              <span>{t("settings.logOutDesc")}</span>
            </span>
          </button>
        </div>
        <div className="me">
          <Avatar name={identity.name || "?"} id={identity.person} photo={identity.photo} presence ring={`var(--look-${look})`} />
          <span className="t">
            <b className="clip">{identity.name}</b>
            <span className="clip">{shortId(identity.device)}</span>
          </span>
        </div>
      </aside>
      <div className="set-main">
        <div className="set-panel" key={page}>
          {page === "profile" ? <Profile identity={identity} /> : null}
          {page === "recovery" ? <Recovery identity={identity} /> : null}
          {page === "agents" ? <Agents /> : null}
          {page === "accounts" ? <Accounts focus={route.to === "settings" ? route.platform : undefined} /> : null}
          {page === "notifications" ? <Notifications /> : null}
          {page === "privacy" ? <Privacy /> : null}
          {page === "appearance" ? <Appearance /> : null}
          {page === "about" ? <About /> : null}
          {page === "devices" ? <Devices identity={identity} /> : null}
          {page === "network" ? <Network /> : null}
        </div>
      </div>
      {out ? <LogOut identity={identity} onClose={() => setOut(false)} /> : null}
    </div>
  );
}

export function Hero({ eyebrow, title, lede, extra }: { eyebrow: string; title: string; lede: string; extra?: ReactNode }) {
  const t = useT();
  return (
    <header className="set-hero">
      <span className="eyebrow">{t("settings.heroEyebrow", { section: eyebrow })}</span>
      <div className="row wrap">
        <h1 className="grow">{title}</h1>
        {extra}
      </div>
      <p className="lede">{lede}</p>
    </header>
  );
}
