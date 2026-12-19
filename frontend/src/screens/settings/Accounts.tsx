// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from "react";
import { Browser } from "@wailsio/runtime";
import * as PlatformService from "@bindings/platformservice";
import type { Account, PlatformInfo } from "@bindings/models";
import { refreshAccounts, retryLive, useLive } from "@/lib/live";
import { errorToast, isCancelled, toAppError } from "@/lib/errors";
import { Avatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { Card, Item, LoadError, Note, Skeleton, SkeletonRows, Status, skelWidth } from "@/ui/Bits";
import { Dialog } from "@/ui/Dialog";
import { Field, Input } from "@/ui/Field";
import { PlatformIcon } from "@/ui/icons";
import { useToast } from "@/ui/Toast";
import { Hero } from "@/screens/settings/Settings";
import { Confirm } from "@/screens/posts/Dialogs";
import { Slots } from "@/screens/settings/Slots";
import { SignIn } from "@/screens/settings/SignIn";
import { daysLeft } from "@/screens/shell/Shell";
import { takesLine } from "@/lib/fit";
import { goText } from "@/i18n/go";
import { dateTime, list, useT } from "@/i18n/index";
import { rich } from "@/i18n/rich";

const later: [string, string][] = [
  ["youtube", "YouTube"],
  ["tiktok", "TikTok"],
  ["linkedin", "LinkedIn"],
  ["instagram", "Instagram"],
  ["facebook", "Facebook Pages"],
  ["x", "X"],
  ["bluesky", "Bluesky"],
];

export function Accounts({ focus }: { focus?: string }) {
  const t = useT();
  const platforms = useLive((s) => s.platforms);
  const accounts = useLive((s) => s.accounts);
  const state = useLive((s) => s.load.accounts);
  const soon = platforms.length || state === "ready" ? later.filter(([id]) => !platforms.some((p) => p.id === id)) : [];
  useEffect(() => {
    if (focus) document.getElementById("pc-" + focus)?.scrollIntoView({ block: "start" });
  }, [focus]);
  return (
    <>
      <Hero eyebrow={t("settings.accounts")} title={t("settings.accounts")} lede={t("settings.accountsLede")} />
      {!platforms.length && state === "loading" ? <PlatformCardsSkeleton /> : null}
      {!platforms.length && state === "error" ? <LoadError what={t("settings.yourAccounts")} onRetry={retryLive} /> : null}
      {platforms.map((p) => (
        <PlatformCard key={p.id} p={p} accounts={accounts.filter((a) => a.platform === p.id)} />
      ))}
      {soon.length ? (
        <Card title={t("settings.comingLater")} desc={t("settings.comingLaterDesc", { platforms: list(soon.map(([, n]) => n)) })}>
          <div className="row later">
            {soon.map(([id, name]) => (
              <span className="row tight" key={id}>
                <PlatformIcon id={id} name={name} size={36} />
                <b>{name}</b>
              </span>
            ))}
          </div>
        </Card>
      ) : null}
    </>
  );
}

function PlatformCardsSkeleton() {
  const t = useT();
  return (
    <SkeletonRows
      count={3}
      label={t("settings.loadingAccounts")}
      row={(i) => (
        <section className="set-card">
          <header className="row">
            <Skeleton w={44} h={44} r={11} />
            <div className="grow skel-lines">
              <Skeleton w={skelWidth(i, 0.4)} h={17} />
              <Skeleton w={skelWidth(i + 2, 0.5)} h={14} />
            </div>
            <Skeleton w={i ? 180 : 150} h={40} r={12} />
          </header>
          <div className="rows">
            <div className="item">
              <Skeleton w={44} h={44} circle />
              <span className="t skel-lines">
                <Skeleton w={skelWidth(i + 1, 0.6)} h={15} />
                <Skeleton w={skelWidth(i + 3, 0.5)} h={13} />
              </span>
              <Skeleton w={96} h={17} />
            </div>
          </div>
          <div className="rows">
            {[0, 1].map((n) => (
              <div className="item" key={n}>
                <Skeleton w={44} h={44} r={12} />
                <span className="t skel-lines">
                  <Skeleton w={skelWidth(n + 4, 0.4)} h={15} />
                  <Skeleton w={skelWidth(n + 1, 0.9)} h={13} />
                </span>
                <Skeleton w={104} h={40} r={12} />
              </div>
            ))}
          </div>
        </section>
      )}
    />
  );
}

function PlatformCard({ p, accounts }: { p: PlatformInfo; accounts: Account[] }) {
  const t = useT();
  const toast = useToast();
  const [editKeys, setEditKeys] = useState(false);
  const [connect, setConnect] = useState(false);
  const [slots, setSlots] = useState(false);
  const [ask, setAsk] = useState<{ kind: "disconnect" | "remove"; a: Account } | null>(null);
  const fail = (err: unknown) => toast(errorToast(err));
  const n = accounts.length;
  return (
    <section className="set-card" id={"pc-" + p.id}>
      <header className="row">
        <PlatformIcon id={p.id} name={p.name} size={44} />
        <div className="grow">
          <h2>{p.name}</h2>
          <p>{!p.hasKeys ? t("settings.notSetUp") : n ? t("settings.accountsConnected", { count: n }) : t("settings.noAccountYet")}</p>
        </div>
        {p.hasKeys ? (
          <Button variant={n ? "outline" : "primary"} icon="plus" onClick={() => setConnect(true)}>
            {n ? t("settings.addAnother") : t("settings.connect", { name: p.name })}
          </Button>
        ) : null}
      </header>
      {n ? (
        <div className="rows">
          {accounts.map((a) => (
            <Item key={a.id} tile={<Avatar name={a.name} id={a.id} photo={a.photo} />} title={a.name} desc={a.status === "expiresSoon" ? <span className="warn">{t("settings.expiresIn", { count: daysLeft(a) })}</span> : a.status === "needsReconnect" ? <span className="bad">{a.reason ? (a.connected ? t("settings.reasonReconnect", { reason: goText(a.reason) }) : goText(a.reason)) : a.connected ? t("settings.loginEnded") : t("settings.disconnectedReconnect")}</span> : p.refreshes || !a.expiresAt ? t("settings.staysSignedIn") : a.expiresAt ? t("settings.goodUntil", { date: dateTime(new Date(a.expiresAt), { month: "short", day: "numeric" }) }) : ""}>
              {a.status === "ok" ? <Status view={{ tone: "published", label: t("settings.connectedStatus") }} /> : <Button onClick={() => setConnect(true)}>{t("settings.reconnect")}</Button>}
              {a.connected ? (
                <Button variant="ghost" onClick={() => setAsk({ kind: "disconnect", a })}>
                  {t("settings.disconnect")}
                </Button>
              ) : null}
              <Button variant="ghost" className="danger-text" onClick={() => setAsk({ kind: "remove", a })}>
                {t("common.remove")}
              </Button>
            </Item>
          ))}
        </div>
      ) : null}
      <span className="small muted">{takesLine(p)}</span>
      {p.note ? <span className="small muted">{goText(p.note)}</span> : null}
      <div className="rows">
        {!p.keys?.length ? null : p.hasKeys && !editKeys ? (
          <Item icon="key" title={t("settings.devKeys")} desc={rich(t("settings.keysEnd", { key: p.keys?.[0] ? goText(p.keys[0]) : t("settings.clientId"), last: p.clientId.slice(-4) }), { n: (s) => <span className="num">{s}</span> })}>
            <Button variant="ghost" onClick={() => setEditKeys(true)}>
              {t("settings.changeKeys")}
            </Button>
          </Item>
        ) : (
          <KeysForm p={p} onDone={() => setEditKeys(false)} />
        )}
        {p.hasKeys && n ? (
          slots ? (
            <div className="slots-wrap">
              <Slots accounts={accounts} onDone={() => setSlots(false)} />
            </div>
          ) : (
            <Item icon="cal" title={t("settings.postingSlots")} desc={t("settings.slotsDesc")}>
              <Button variant="ghost" onClick={() => setSlots(true)}>
                {t("settings.editSlots")}
              </Button>
            </Item>
          )
        ) : null}
      </div>
      {connect && p.signIn?.length ? <SignIn p={p} onClose={() => setConnect(false)} /> : connect ? <Connect p={p} onClose={() => setConnect(false)} /> : null}
      {ask?.kind === "disconnect" ? (
        <Confirm
          title={t("settings.disconnectTitle", { name: ask.a.name })}
          keep={t("settings.keepIt")}
          go={t("settings.disconnect")}
          danger
          onClose={() => setAsk(null)}
          onGo={async () => {
            try {
              await PlatformService.Disconnect(ask.a.id);
              await refreshAccounts();
              toast({ text: t("settings.disconnected", { name: ask.a.name }) });
            } catch (err) {
              fail(err);
            }
            setAsk(null);
          }}
        >
          {t("settings.disconnectBody", { name: ask.a.name, platform: p.name })}
        </Confirm>
      ) : null}
      {ask?.kind === "remove" ? (
        <Confirm
          title={t("settings.removeTitle", { name: ask.a.name })}
          keep={t("settings.keepIt")}
          go={t("settings.removeAccount")}
          danger
          onClose={() => setAsk(null)}
          onGo={async () => {
            try {
              await PlatformService.RemoveAccount(ask.a.id);
              await refreshAccounts();
              toast({ text: t("settings.removed", { name: ask.a.name }) });
            } catch (err) {
              fail(err);
            }
            setAsk(null);
          }}
        >
          {t("settings.removeBody", { name: ask.a.name, platform: p.name })}
        </Confirm>
      ) : null}
    </section>
  );
}

function KeysForm({ p, onDone }: { p: PlatformInfo; onDone: () => void }) {
  const t = useT();
  const toast = useToast();
  const [steps, setSteps] = useState(false);
  const [id, setId] = useState("");
  const [secret, setSecret] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  let site = "";
  try {
    site = new URL(p.setupUrl).hostname.replace(/^www\./, "");
  } catch {
    site = "";
  }
  const save = async () => {
    if (!id.trim() || !secret.trim()) return setError(t("settings.pasteBoth"));
    setBusy(true);
    setError("");
    try {
      await PlatformService.SetKeys(p.id, id.trim(), secret.trim());
      await refreshAccounts();
      toast({ text: t("settings.keysSaved") });
      setSteps(false);
      onDone();
    } catch (err) {
      setError(toAppError(err).message);
    }
    setBusy(false);
  };
  return (
    <div className="col keys">
      <div className="row tight">
        <b>{t("settings.pasteKeys")}</b>
        <span className="muted">{t("settings.needHelp")}</span>
        <button className="link" aria-expanded={steps} onClick={() => setSteps(!steps)}>
          {steps ? t("settings.hideSteps") : t("settings.showSteps")}
        </button>
      </div>
      {steps ? (
        <ol className="guide">
          {(p.setup ?? []).map((s, i) => (
            <li key={i}>{goText(s)}</li>
          ))}
          {site ? (
            <li className="nomark">
              <button className="link small" onClick={() => Browser.OpenURL(p.setupUrl)}>
                {t("settings.openSite", { site })}
              </button>
            </li>
          ) : null}
        </ol>
      ) : null}
      <div className="two">
        <Field label={p.keys?.[0] ? goText(p.keys[0]) : t("settings.clientId")} htmlFor={"kid" + p.id}>
          <Input id={"kid" + p.id} autoComplete="off" spellCheck={false} value={id} onChange={(e) => setId(e.target.value)} />
        </Field>
        <Field label={p.keys?.[1] ? goText(p.keys[1]) : t("settings.clientSecret")} htmlFor={"ksec" + p.id}>
          <Input id={"ksec" + p.id} type="password" autoComplete="off" value={secret} onChange={(e) => setSecret(e.target.value)} />
        </Field>
      </div>
      {error ? <Note tone="err">{error}</Note> : null}
      <div className="row">
        <Button variant="primary" busy={busy} onClick={save}>
          {t("settings.saveKeys")}
        </Button>
        {p.hasKeys ? (
          <Button variant="ghost" onClick={onDone}>
            {t("common.cancel")}
          </Button>
        ) : null}
        <span className="small muted">{t("settings.secretKept")}</span>
      </div>
    </div>
  );
}

function Connect({ p, onClose }: { p: PlatformInfo; onClose: () => void }) {
  const t = useT();
  const toast = useToast();
  const [error, setError] = useState("");
  const [round, setRound] = useState(0);
  useEffect(() => {
    let live = true;
    setError("");
    // the delay keeps React's double mount in development from opening the browser twice
    let c: ReturnType<typeof PlatformService.Connect> | undefined;
    const start = setTimeout(() => {
      c = PlatformService.Connect(p.id);
      c.then(
        async (a) => {
          if (!live) return;
          await refreshAccounts();
          // a login that adds every page the person manages names the platform, not only the first page
          toast({ text: a?.authorizedBy ? t("settings.connectedYour", { platform: p.name }) : t("settings.connected", { name: a?.name ?? p.name }) });
          onClose();
        },
        (err) => live && !isCancelled(err) && setError(toAppError(err).message),
      );
    }, 150);
    return () => {
      live = false;
      clearTimeout(start);
      c?.cancel();
    };
    // Reconnecting only when the platform or the retry round changes, not when the parent re-renders.
  }, [p.id, p.name, round]);
  return (
    <Dialog label={t("settings.connect", { name: p.name })} onClose={onClose} kind="center" closeButton>
      <PlatformIcon id={p.id} name={p.name} size={72} />
      <h2>{t("settings.connect", { name: p.name })}</h2>
      <p>{t("settings.openedBrowser", { platform: p.name })}</p>
      {error ? (
        <Note tone="err">{error}</Note>
      ) : (
        <div className="codefield waiting">
          <i className="dot on pulse" aria-hidden="true" />
          <span className="muted">{t("settings.waitingBrowser")}</span>
        </div>
      )}
      <Button variant="primary" size="xl" wide icon="out" onClick={() => setRound((r) => r + 1)}>
        {error ? t("common.tryAgain") : t("settings.openBrowserAgain")}
      </Button>
    </Dialog>
  );
}
