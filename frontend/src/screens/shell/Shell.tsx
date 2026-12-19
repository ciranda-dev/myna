// SPDX-License-Identifier: AGPL-3.0-only

import { useMemo, useState, type ReactNode } from "react";
import * as AccountService from "@bindings/accountservice";
import type { Account, Identity, LockState, PlatformInfo, Post } from "@bindings/models";
import { retryLive, setIdentity, useLive, versionLabel } from "@/lib/live";
import { useNav } from "@/lib/route";
import { usePref, usePrefValue } from "@/lib/prefs";
import { savePrivacy, useGuard } from "@/lib/guard";
import { errorToast } from "@/lib/errors";
import { lockCard, wordsReminder } from "@/lib/lock";
import { shortId, weekdayTime } from "@/lib/format";
import { Avatar } from "@/ui/Avatar";
import { Button, IconButton } from "@/ui/Button";
import { Dot, EmptyState, Skeleton, SkeletonRows, mod, skelWidth } from "@/ui/Bits";
import { PostRowsSkeleton } from "@/screens/posts/PostList";
import { Icon, Mark } from "@/ui/icons";
import { useToast } from "@/ui/Toast";
import { LockDialog, type LockGoal } from "@/screens/settings/LockDialog";
import { useT } from "@/i18n/index";
import { goText } from "@/i18n/go";

export function Shell({ identity, children }: { identity: Identity; children: ReactNode }) {
  const [rail, setRail] = usePref("rail");
  return (
    <div className={"shell" + (rail ? " rail" : "")}>
      <Sidebar identity={identity} rail={rail} setRail={setRail} />
      <main className="main">{children}</main>
    </div>
  );
}

export function sortAccounts(accounts: Account[], platforms: PlatformInfo[]) {
  const order = platforms.map((p) => p.id);
  return accounts.toSorted((a, b) => order.indexOf(a.platform) - order.indexOf(b.platform) || a.name.localeCompare(b.name));
}

export function daysLeft(a: Account) {
  return a.expiresAt ? Math.max(0, Math.ceil((new Date(a.expiresAt).getTime() - Date.now()) / 86400000)) : 0;
}

function accountLines(accounts: Account[], posts: Map<string, Post>) {
  const now = Date.now();
  const out = new Map<string, { count: number; next: Date | null }>();
  for (const a of accounts) out.set(a.id, { count: 0, next: null });
  for (const p of posts.values()) {
    for (const t of p.targets ?? []) {
      const s = out.get(t.accountId);
      if (!s || t.status !== "scheduled") continue;
      s.count++;
      const at = t.scheduleAt ?? p.scheduleAt;
      if (at && new Date(at).getTime() > now && (!s.next || new Date(at) < s.next)) s.next = new Date(at);
    }
  }
  return out;
}

function Sidebar({ identity, rail, setRail }: { identity: Identity; rail: boolean; setRail: (v: boolean) => void }) {
  const t = useT();
  const { route, go } = useNav();
  const accounts = useLive((s) => s.accounts);
  const platforms = useLive((s) => s.platforms);
  const posts = useLive((s) => s.posts);
  const sync = useLive((s) => s.sync);
  const load = useLive((s) => s.load);
  const [dense, setDense] = usePref("dense");
  const veiled = useGuard((s) => s.privacy.screen);
  const toast = useToast();
  const [look] = usePrefValue("look", "0");
  const version = versionLabel(useLive((s) => s.info?.version));
  const waiting = useMemo(() => [...posts.values()].filter((p) => p.approval?.state === "awaiting").length, [posts]);
  const lines = useMemo(() => accountLines(accounts, posts), [accounts, posts]);
  const sorted = useMemo(() => sortAccounts(accounts, platforms), [accounts, platforms]);
  const names = new Map(platforms.map((p) => [p.id, p.name]));
  const current = route.to === "posts" ? route : null;
  const lock = useGuard((s) => s.lock);
  const remind = wordsReminder(identity, Date.now());

  const search = () => window.dispatchEvent(new Event("myna-palette"));

  return (
    <aside className="side">
      <div className="side__top">
        <Mark size={36} />
        <span className="beta">{t("shell.beta")}</span>
        <span className="grow" />
        <IconButton icon="density" label={t("shell.compactList")} small quiet pressed={dense} onClick={() => setDense(!dense)} />
        <IconButton icon="eye" label={mod === "⌘" ? t("shell.privacyScreenKeys", { keys: "⇧⌘P" }) : t("shell.privacyScreen")} small quiet pressed={veiled} onClick={() => savePrivacy({ screen: !veiled }).catch((err) => toast(errorToast(err)))} />
        <IconButton icon="sidebar" label={rail ? t("shell.expandSidebar") : t("shell.collapseSidebar")} small quiet onClick={() => setRail(!rail)} />
      </div>
      <button className="search" onClick={search} title={t("shell.searchJumpKeys", { keys: mod + " K" })}>
        <Icon name="search" size={20} />
        <span>{t("shell.searchJump")}</span>
        <kbd>{mod} K</kbd>
      </button>
      <nav className="col navs" aria-label={t("shell.navPosts")}>
        <button className="nav" aria-current={current && current.view === "all" && !current.account ? "page" : undefined} onClick={() => go({ to: "posts", view: "all" })} title={t("shell.allPosts")}>
          <Icon name="posts" size={20} />
          <span className="lbl">{t("shell.allPosts")}</span>
        </button>
        <button className="nav" aria-current={current?.view === "review" ? "page" : undefined} onClick={() => go({ to: "posts", view: "review" })} title={t("shell.review")}>
          <Icon name="inbox" size={20} />
          <span className="lbl">{t("shell.review")}</span>
          {waiting ? <span className="badge">{waiting}</span> : null}
        </button>
        <button className="nav" aria-current={current?.view === "week" ? "page" : undefined} onClick={() => go({ to: "posts", view: "week" })} title={t("shell.thisWeek")}>
          <Icon name="cal" size={20} />
          <span className="lbl">{t("shell.thisWeek")}</span>
        </button>
        <button className="nav" aria-current={route.to === "stats" ? "page" : undefined} onClick={() => go({ to: "stats" })} title={t("shell.stats")}>
          <Icon name="chart" size={20} />
          <span className="lbl">{t("shell.stats")}</span>
        </button>
      </nav>
      <div className="side__heading">
        <span className="caps">{t("shell.accounts")}</span>
        <IconButton icon="plus" label={t("shell.addAccount")} small onClick={() => go({ to: "settings", page: "accounts" })} />
      </div>
      <div className="side__list">
        {sorted.map((a) => {
          const l = lines.get(a.id);
          const sub = a.status === "needsReconnect" ? t("shell.reconnect") : a.status === "expiresSoon" ? t("shell.loginExpires", { count: daysLeft(a) }) : load.posts === "loading" ? null : l?.count ? t("shell.scheduledCount", { count: l.count }) : t("shell.nothingScheduled");
          const on = current?.account === a.id;
          return (
            <button key={a.id} className="arow" aria-current={on || undefined} title={`${names.get(a.platform) ?? a.platform} · ${a.name}`} onClick={() => go({ to: "posts", view: "all", account: on ? undefined : a.id })}>
              <Avatar name={a.name} id={a.id} photo={a.photo} platform={a.platform} platformName={names.get(a.platform)} />
              <span className="t">
                <b className="clip">{a.name}</b>
                {sub === null ? (
                  <span className="skel-line">
                    <Skeleton w={skelWidth(a.name.length, 1.3)} h={12} />
                  </span>
                ) : (
                  <span className={"clip" + (a.status === "needsReconnect" ? " bad" : a.status === "expiresSoon" ? " warn" : "")}>{sub}</span>
                )}
              </span>
              <span className="r">{l?.next ? weekdayTime(l.next) : ""}</span>
            </button>
          );
        })}
        {!sorted.length && load.accounts === "loading" ? <AccountRowsSkeleton /> : null}
        {!sorted.length && load.accounts === "error" ? (
          <button className="arow empty-acc" onClick={retryLive}>
            <span className="t">
              <b>{t("shell.accountsFailed")}</b>
              <span className="link">{t("common.tryAgain")}</span>
            </span>
          </button>
        ) : null}
        {!sorted.length && load.accounts === "ready" ? (
          <button className="arow empty-acc" onClick={() => go({ to: "settings", page: "accounts" })}>
            <span className="t">
              <b>{t("shell.noAccounts")}</b>
              <span>{t("shell.connectMore")}</span>
            </span>
          </button>
        ) : null}
      </div>
      {remind ? <Reminder /> : lock && lockCard(identity, lock, Date.now()) ? <LockCard lock={lock} /> : null}
      <div className="side__status">
        <Dot on={!!sync && sync.peers > 0} />
        {sync || load.sync === "ready" ? (
          <span>{goText(sync?.text) || t("shell.nobodyConnected")}</span>
        ) : load.sync === "error" ? (
          <button className="link quiet small" onClick={retryLive}>
            {t("shell.networkUnknown")}
          </button>
        ) : (
          <span className="skel-line">
            <Skeleton w={150} h={12} />
          </span>
        )}
      </div>
      <div className="me">
        <Avatar name={identity.name || "?"} id={identity.person} photo={identity.photo} presence ring={`var(--look-${look})`} />
        <span className="t">
          <b className="clip">{identity.name}</b>
          <span className="clip">
            {shortId(identity.device)}
            {version ? " · " + version : ""}
            {load.info === "loading" ? <Skeleton w={52} h={11} className="ver-skel" /> : null}
          </span>
        </span>
        <IconButton icon="gear" label={t("shell.settingsKeys", { keys: mod + " ," })} small quiet onClick={() => go({ to: "settings", page: "profile" })} />
      </div>
    </aside>
  );
}

function Reminder() {
  const t = useT();
  const { go } = useNav();
  const toast = useToast();
  const run = (fn: () => Promise<Identity | null>) => fn().then((i) => i && setIdentity(i)).catch((err) => toast(errorToast(err)));
  return (
    <div className="remind" id="remind">
      <div className="row tight">
        <Icon name="key" size={18} />
        <strong className="grow">{t("shell.saveWords")}</strong>
      </div>
      <div className="row tight">
        <Button size="sm" variant="primary" onClick={() => go({ to: "settings", page: "recovery" })}>
          {t("shell.saveMyWords")}
        </Button>
        <button className="link quiet small" onClick={() => run(AccountService.RemindLater)}>
          {t("shell.later")}
        </button>
        <button className="link quiet small" onClick={() => run(AccountService.StopReminders)}>
          {t("shell.dontRemind")}
        </button>
      </div>
    </div>
  );
}

function LockCard({ lock }: { lock: LockState }) {
  const t = useT();
  const toast = useToast();
  const [goal, setGoal] = useState<LockGoal | null>(null);
  return (
    <div className="remind">
      <div className="row tight">
        <Icon name="lock" size={18} />
        <strong className="grow">{lock.touchId ? t("shell.lockTouchId") : t("shell.lockPin")}</strong>
      </div>
      <p className="small muted">{lock.touchId ? t("shell.lockTouchIdBody") : t("shell.lockPinBody")}</p>
      <div className="row tight">
        {lock.touchId ? (
          <Button size="sm" variant="primary" icon="finger" onClick={() => setGoal("touchid")}>
            Touch ID
          </Button>
        ) : null}
        <Button size="sm" variant={lock.touchId ? "default" : "primary"} onClick={() => setGoal("pin")}>
          {t("shell.pin")}
        </Button>
        <button className="link quiet small" onClick={() => AccountService.SkipLockCard().then((i) => i && setIdentity(i), (err) => toast(errorToast(err)))}>
          {t("shell.dontRemind")}
        </button>
      </div>
      {goal ? <LockDialog lock={lock} goal={goal} onClose={() => setGoal(null)} /> : null}
    </div>
  );
}

function AccountRowsSkeleton() {
  const t = useT();
  return (
    <SkeletonRows
      count={3}
      label={t("shell.loadingAccounts")}
      row={(i) => (
        <div className="arow">
          <Skeleton w={44} h={44} circle />
          <span className="t">
            <span className="skel-line">
              <Skeleton w={skelWidth(i + 2)} h={15} />
            </span>
            <span className="skel-line">
              <Skeleton w={skelWidth(i + 4)} h={12} />
            </span>
          </span>
        </div>
      )}
    />
  );
}

export function ShellSkeleton() {
  const t = useT();
  const [rail] = usePref("rail");
  const [noDetail] = usePref("nodetail");
  return (
    <div className={"shell" + (rail ? " rail" : "")} role="status" aria-busy="true" aria-label={t("shell.opening")}>
      <aside className="side">
        <div className="side__top">
          <Mark size={36} />
          <span className="beta">{t("shell.beta")}</span>
          <span className="grow" />
          <Skeleton w={36} h={36} r={10} className="lbl" />
          <Skeleton w={36} h={36} r={10} />
        </div>
        <div className="search">
          <Icon name="search" size={20} />
          <span className="skel-line">
            <Skeleton w="55%" h={13} />
          </span>
        </div>
        <div className="col navs">
          {[0, 1, 2, 3].map((i) => (
            <div className="nav" key={i}>
              <Skeleton w={20} h={20} r={6} />
              <span className="lbl skel-line grow">
                <Skeleton w={skelWidth(i + 1, 0.8)} h={14} />
              </span>
            </div>
          ))}
        </div>
        <div className="side__heading">
          <span className="caps">{t("shell.accounts")}</span>
          <Skeleton w={36} h={36} r={10} />
        </div>
        <div className="side__list">
          <AccountRowsSkeleton />
        </div>
        <div className="side__status">
          <Dot />
          <span className="skel-line">
            <Skeleton w={150} h={12} />
          </span>
        </div>
        <div className="me">
          <Skeleton w={44} h={44} circle />
          <span className="t">
            <span className="skel-line">
              <Skeleton w="50%" h={15} />
            </span>
            <span className="skel-line">
              <Skeleton w="70%" h={11} />
            </span>
          </span>
        </div>
      </aside>
      <main className="main">
        <div className="head drag">
          <Skeleton w={56} h={56} circle />
          <div className="ht">
            <span className="skel-line">
              <Skeleton w={150} h={22} />
            </span>
            <span className="skel-line">
              <Skeleton w={280} h={14} />
            </span>
          </div>
          <div className="cluster">
            {[48, 160, 48, 48, 48].map((w, i) => (
              <Skeleton key={i} w={w} h={48} r={14} />
            ))}
          </div>
        </div>
        <div className="toolbar">
          {[577, 212, 180, 132, 124].map((w, i) => (
            <Skeleton key={i} w={w} h={i === 2 || i === 3 ? 40 : 42} r={i === 2 || i === 3 ? 12 : 14} className={i === 2 ? "select-skel" : undefined} />
          ))}
        </div>
        <div className={"split2" + (noDetail ? " nodetail" : "")}>
          <div className="plist">
            <PostRowsSkeleton />
          </div>
          {noDetail ? null : (
            <aside className="detail">
              <EmptyState icon="panel">
                <p>{t("posts.pickPost")}</p>
              </EmptyState>
            </aside>
          )}
        </div>
      </main>
    </div>
  );
}
