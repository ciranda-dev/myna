// SPDX-License-Identifier: AGPL-3.0-only

import { useMemo, useRef, useState, type ReactNode } from "react";
import { retryLive, useLive } from "@/lib/live";
import { combine } from "@/lib/load";
import { Skeleton, skelWidth } from "@/ui/Bits";
import { useNav, type Route } from "@/lib/route";
import { usePref } from "@/lib/prefs";
import { rank } from "@/lib/palette";
import { syncPlatforms } from "@/lib/platformsync";
import { refreshStats } from "@/lib/statslive";
import { mod } from "@/lib/shortcuts";
import { Avatar } from "@/ui/Avatar";
import { Dialog } from "@/ui/Dialog";
import { Icon, type IconName } from "@/ui/icons";
import { useToast } from "@/ui/Toast";
import { useLang, useT, type Key } from "@/i18n/index";

interface Command {
  group: Key;
  label: string;
  icon?: IconName;
  lead?: ReactNode;
  keys?: string[];
  run: () => void;
}

export function Palette({ onClose }: { onClose: () => void }) {
  const t = useT();
  const lang = useLang();
  const { go } = useNav();
  const posts = useLive((s) => s.posts);
  const hidden = useLive((s) => s.hidden);
  const accounts = useLive((s) => s.accounts);
  const platforms = useLive((s) => s.platforms);
  const state = useLive((s) => combine(s.load.posts, s.load.accounts));
  const [dense, setDense] = usePref("dense");
  const toast = useToast();
  const [q, setQ] = useState("");
  const [at, setAt] = useState(0);
  const list = useRef<HTMLUListElement>(null);

  const commands = useMemo(() => {
    const to = (r: Route) => () => go(r);
    const waiting = [...posts.values()].filter((p) => p.approval?.state === "awaiting" && !hidden.has(p.id)).length;
    const names = new Map(platforms.map((p) => [p.id, p.name]));
    const out: Command[] = [
      { group: "shell.groupActions", label: t("shell.newPost"), icon: "plus", keys: [mod, "N"], run: to({ to: "compose" }) },
      { group: "shell.groupActions", label: t("shell.newBatch"), icon: "layers", run: to({ to: "compose", batch: true }) },
      { group: "shell.groupActions", label: t("shell.importBatch"), icon: "upload", run: to({ to: "compose", batch: true, import: true }) },
      {
        group: "shell.groupActions",
        label: waiting ? t("shell.approveAllCount", { count: waiting }) : t("shell.approveAll"),
        icon: "check",
        run: () => {
          go({ to: "posts", view: "review" });
          setTimeout(() => window.dispatchEvent(new Event("myna-approve-all")), 0);
        },
      },
      { group: "shell.groupActions", label: t("shell.syncPlatforms"), icon: "sync", run: () => syncPlatforms(toast) },
      {
        group: "shell.groupActions",
        label: t("shell.refreshStats"),
        icon: "chart",
        run: () => {
          go({ to: "stats" });
          refreshStats(toast);
        },
      },
      { group: "shell.groupActions", label: dense ? t("shell.comfortableList") : t("shell.toCompactList"), icon: "density", keys: [mod, "Shift", "D"], run: () => setDense(!dense) },
      { group: "shell.groupGoTo", label: t("shell.allPosts"), icon: "posts", run: to({ to: "posts", view: "all" }) },
      { group: "shell.groupGoTo", label: t("shell.review"), icon: "inbox", run: to({ to: "posts", view: "review" }) },
      { group: "shell.groupGoTo", label: t("shell.thisWeek"), icon: "cal", run: to({ to: "posts", view: "week" }) },
      { group: "shell.groupGoTo", label: t("shell.stats"), icon: "chart", run: to({ to: "stats" }) },
      { group: "shell.groupGoTo", label: t("shell.goProfile"), icon: "user", keys: [mod, ","], run: to({ to: "settings", page: "profile" }) },
      { group: "shell.groupGoTo", label: t("shell.goRecovery"), icon: "key", run: to({ to: "settings", page: "recovery" }) },
      { group: "shell.groupGoTo", label: t("shell.goAgents"), icon: "spark", run: to({ to: "settings", page: "agents" }) },
      { group: "shell.groupGoTo", label: t("shell.goAccounts"), icon: "link", run: to({ to: "settings", page: "accounts" }) },
      { group: "shell.groupGoTo", label: t("shell.goNotifications"), icon: "bell", run: to({ to: "settings", page: "notifications" }) },
      { group: "shell.groupGoTo", label: t("shell.goPrivacy"), icon: "shield", run: to({ to: "settings", page: "privacy" }) },
      { group: "shell.groupGoTo", label: t("shell.goAppearance"), icon: "palette", run: to({ to: "settings", page: "appearance" }) },
      { group: "shell.groupGoTo", label: t("shell.goAbout"), icon: "info", run: to({ to: "settings", page: "about" }) },
      ...accounts.map((a) => ({
        group: "shell.groupAccounts" as Key,
        label: (names.get(a.platform) ?? a.platform) + " · " + a.name,
        lead: <Avatar name={a.name} id={a.id} photo={a.photo} platform={a.platform} size={24} />,
        run: to({ to: "posts", view: "all", account: a.id }),
      })),
      ...[...posts.values()]
        .filter((p) => !hidden.has(p.id) && (p.title || p.media?.[0]?.name))
        .map((p) => ({ group: "shell.groupPosts" as Key, label: p.title || p.media?.[0]?.name || "", icon: "film" as IconName, run: to({ to: "posts", view: "all", open: p.id }) })),
    ];
    return out;
    // lang: the labels are translated here
  }, [posts, hidden, accounts, platforms, dense, go, setDense, toast, t, lang]);

  const shown = q.trim() ? rank(commands, q, 12) : commands.filter((c) => c.group === "shell.groupActions" || c.group === "shell.groupGoTo").slice(0, 16);
  const i = Math.min(at, Math.max(0, shown.length - 1));
  const run = (c?: Command) => {
    if (!c) return;
    onClose();
    c.run();
  };
  const move = (d: number) => {
    const n = (i + d + shown.length) % Math.max(1, shown.length);
    setAt(n);
    list.current?.querySelectorAll("[role=option]")[n]?.scrollIntoView({ block: "nearest" });
  };

  let last = "";
  return (
    <Dialog label={t("shell.searchJump")} onClose={onClose} className="palbox">
      <div className="pin">
        <Icon name="search" size={22} />
        <input
          autoFocus
          role="combobox"
          aria-expanded="true"
          aria-controls="palette-list"
          aria-activedescendant={shown.length ? "pal-" + i : undefined}
          aria-label={t("shell.searchEverything")}
          placeholder={t("shell.searchEverything")}
          value={q}
          onChange={(e) => {
            setQ(e.target.value);
            setAt(0);
          }}
          onKeyDown={(e) => {
            if (e.key === "ArrowDown" || e.key === "ArrowUp") {
              e.preventDefault();
              move(e.key === "ArrowDown" ? 1 : -1);
            } else if (e.key === "Enter") {
              e.preventDefault();
              run(shown[i]);
            }
          }}
        />
        <kbd>{t("shell.keyEsc")}</kbd>
      </div>
      <ul role="listbox" id="palette-list" ref={list} aria-label={t("shell.results")}>
        {shown.length ? (
          shown.map((c, n) => {
            const head = c.group !== last ? t((last = c.group)) : null;
            return (
              <li key={c.group + c.label + n} role="presentation">
                {head ? <span className="caps">{head}</span> : null}
                <div id={"pal-" + n} role="option" aria-selected={n === i} className="popt" onMouseMove={() => n !== i && setAt(n)} onClick={() => run(c)}>
                  {c.lead ?? (c.icon ? <Icon name={c.icon} size={20} /> : null)}
                  <span className="clip grow">{c.label}</span>
                  {c.keys ? (
                    <span className="row tight">
                      {c.keys.map((k) => (
                        <kbd key={k}>{k}</kbd>
                      ))}
                    </span>
                  ) : null}
                </div>
              </li>
            );
          })
        ) : state === "ready" ? (
          <li className="pnone">{t("shell.nothingMatches")}</li>
        ) : null}
        {q.trim() && state === "loading" ? (
          <li role="presentation" aria-busy="true" aria-label={t("shell.loadingResults")}>
            {[0, 1, 2].map((n) => (
              <div className="popt" key={n} aria-hidden="true">
                <Skeleton w={20} h={20} r={6} />
                <span className="grow skel-line">
                  <Skeleton w={skelWidth(n + 2)} h={14} />
                </span>
              </div>
            ))}
          </li>
        ) : null}
        {q.trim() && state === "error" ? (
          <li className="pnone">
            {t("shell.resultsFailed")}{" "}
            <button className="link" onClick={retryLive}>
              {t("common.tryAgain")}
            </button>
          </li>
        ) : null}
      </ul>
    </Dialog>
  );
}
