// SPDX-License-Identifier: AGPL-3.0-only

import type { Account, PlatformInfo } from "@bindings/models";
import { useNav } from "@/lib/route";
import { retryLive, useLive } from "@/lib/live";
import { LoadError } from "@/ui/Bits";
import { ChipsSkeleton } from "@/screens/compose/ComposeSkeleton";
import { Avatar } from "@/ui/Avatar";
import { Icon, PlatformIcon } from "@/ui/icons";
import { daysLeft, sortAccounts } from "@/screens/shell/Shell";
import { useT } from "@/i18n/index";

const later: [string, string][] = [
  ["youtube", "YouTube"],
  ["tiktok", "TikTok"],
  ["linkedin", "LinkedIn"],
  ["instagram", "Instagram"],
  ["facebook", "Facebook Pages"],
  ["x", "X"],
  ["bluesky", "Bluesky"],
];

interface Props {
  accounts: Map<string, Account>;
  platforms: Map<string, PlatformInfo>;
  selected: string[];
  toggle: (id: string) => void;
  // why says in one sentence why a platform cannot post the chosen files; its accounts then cannot be picked.
  why?: (p: PlatformInfo) => string;
}

export function AccountChips({ accounts: accountMap, platforms: platformMap, selected, toggle, why }: Props) {
  const t = useT();
  const { go } = useNav();
  const state = useLive((s) => s.load.accounts);
  if (!platformMap.size && state === "loading") return <ChipsSkeleton />;
  if (!platformMap.size && state === "error") return <LoadError inline what={t("compose.yourAccounts")} onRetry={retryLive} />;
  const platforms = [...platformMap.values()];
  const accounts = sortAccounts([...accountMap.values()], platforms);
  const soon = later.filter(([id]) => !platformMap.has(id));
  return (
    <div className="groups">
      {platforms.map((p) => {
        const own = accounts.filter((a) => a.platform === p.id);
        const reason = why?.(p) ?? "";
        return (
          <div className="grp" role="group" aria-label={p.name} key={p.id}>
            <PlatformIcon id={p.id} name={p.name} size={22} />
            {own.map((a) => {
              const dead = a.status === "needsReconnect";
              const on = selected.includes(a.id);
              const off = (dead || !!reason) && !on;
              return (
                <button
                  key={a.id}
                  className="chip"
                  aria-pressed={on}
                  aria-disabled={off || undefined}
                  title={reason || (dead ? t("compose.loginExpired") : a.status === "expiresSoon" ? t("compose.loginExpiresIn", { platform: p.name, count: daysLeft(a) }) : `${p.name} · ${a.name}`)}
                  onClick={() => !off && toggle(a.id)}
                >
                  <Avatar name={a.name} id={a.id} photo={a.photo} size={28} />
                  <span className="clip">{a.name}</span>
                  {a.status === "expiresSoon" ? <Icon name="clock" size={14} /> : null}
                  {dead ? <span className="small danger-text">{t("compose.reconnect")}</span> : null}
                  <span className="ck">
                    <Icon name="check" size={14} />
                  </span>
                </button>
              );
            })}
            {reason ? (
              <span className="small muted">{reason}</span>
            ) : (
              <button className="chip add" onClick={() => go({ to: "settings", page: "accounts", platform: p.id })}>
                <Icon name="plus" size={14} />
                {own.length ? t("compose.addAccount") : p.hasKeys ? t("compose.connectPlatform", { platform: p.name }) : t("compose.setUpPlatform", { platform: p.name })}
              </button>
            )}
          </div>
        );
      })}
      {soon.length ? (
        <div className="grp later" aria-label={t("compose.comingLater")}>
          {soon.map(([id, name]) => (
            <PlatformIcon key={id} id={id} name={name} size={22} />
          ))}
          <span className="lbl2">{t("compose.comingLater")}</span>
        </div>
      ) : null}
    </div>
  );
}
