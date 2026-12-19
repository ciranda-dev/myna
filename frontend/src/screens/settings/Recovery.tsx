// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useRef, useState, type KeyboardEvent, type PointerEvent } from "react";
import * as AccountService from "@bindings/accountservice";
import type { Identity, LockState } from "@bindings/models";
import { loadIdentity } from "@/lib/live";
import { loadLock, useGuard } from "@/lib/guard";
import { useNav } from "@/lib/route";
import { lockLine, modeNames, wordsGate, type LockMode } from "@/lib/lock";
import { errorCode, errorToast, isCancelled } from "@/lib/errors";
import { Button } from "@/ui/Button";
import { Card, Item, Note, Pill } from "@/ui/Bits";
import { Dialog } from "@/ui/Dialog";
import { Input } from "@/ui/Field";
import { Icon } from "@/ui/icons";
import { useToast } from "@/ui/Toast";
import { Hero } from "@/screens/settings/Settings";
import { PinTry } from "@/screens/lock/PinEntry";
import { LockDialog, type LockGoal } from "@/screens/settings/LockDialog";
import { useT, type Key } from "@/i18n/index";

export function WordsPill({ state }: { state: string }) {
  const t = useT();
  if (state === "checked") return <Pill tone="ok">{t("settings.wordsChecked")}</Pill>;
  if (state === "shown") return <Pill tone="warn">{t("settings.wordsShown")}</Pill>;
  if (state === "elsewhere") return <Pill>{t("settings.wordsLinked")}</Pill>;
  return <Pill tone="bad">{t("settings.wordsUnsaved")}</Pill>;
}

const asks: Record<"touchid" | "pin" | "hold", Key> = { touchid: "settings.wordsAskTouchId", pin: "settings.wordsAskPin", hold: "settings.wordsAskHold" };
const veiled = [5, 5, 6, 6, 6, 6, 5, 5, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 5, 4, 6, 6, 6];

export function Recovery({ identity }: { identity: Identity }) {
  const t = useT();
  const toast = useToast();
  const [words, setWords] = useState<string[] | null>(null);
  const [check, setCheck] = useState(false);
  const [usePin, setUsePin] = useState(false);
  const [opened, setOpened] = useState(false);
  const lock = useGuard((s) => s.lock);
  const shown = useRef(false);
  const gone = useRef(false);
  useEffect(() => {
    loadLock();
    return () => {
      gone.current = true;
      if (shown.current) AccountService.HideWords().catch(() => {});
    };
  }, []);
  useEffect(() => {
    if (!opened) return;
    const timer = window.setTimeout(() => setOpened(false), 55_000);
    return () => window.clearTimeout(timer);
  }, [opened]);
  const fail = (err: unknown) => !isCancelled(err) && toast(errorToast(err));
  const show = async () => {
    const w = await AccountService.ShowWords("");
    if (gone.current) return void AccountService.HideWords().catch(() => {});
    shown.current = true;
    setWords(w ?? []);
    loadIdentity();
  };
  const hide = () => {
    setWords(null);
    setOpened(false);
    shown.current = false;
    AccountService.HideWords().catch(() => {});
  };
  const linked = identity.words === "elsewhere";
  const gate = lock ? wordsGate(lock, usePin, opened) : null;
  return (
    <>
      <Hero
        eyebrow={t("settings.recovery")}
        title={t("settings.recovery")}
        lede={linked ? t("settings.recoveryLinked") : t("settings.recoveryLede")}
        extra={<WordsPill state={identity.words} />}
      />
      <Card title={t("settings.yourWords")} desc={linked ? t("settings.wordsNotKept") : words ? t("settings.wordsHidden") : gate ? t(asks[gate]) : null}>
        {linked ? (
          <Note>{t("settings.wordsElsewhere")}</Note>
        ) : (
          <div className="sheet">
            <ol className={"words" + (words ? "" : " veiled")} aria-label={words ? t("settings.wordsLabel") : undefined} aria-hidden={!words}>
              {words
                ? words.map((w, i) => (
                    <li key={i}>
                      <span>{i + 1}</span>
                      <b>{w}</b>
                    </li>
                  ))
                : veiled.map((n, i) => (
                    <li key={i}>
                      <span>{i + 1}</span>
                      <b>{"•".repeat(n)}</b>
                    </li>
                  ))}
            </ol>
            {words || !lock || !gate ? null : (
              <div className="cover">
                {gate === "touchid" ? <TouchGate run={show} onPin={lock.mode === "off" ? undefined : () => setUsePin(true)} /> : null}
                {gate === "pin" ? (
                  <div className="gate">
                    <PinTry
                      lock={lock}
                      id="words-pin"
                      label={
                        <span className="gate-title">
                          <Icon name="lock" size={18} />
                          {t("settings.pinToSee")}
                        </span>
                      }
                      prove={async (pin) => {
                        await AccountService.OpenWords(pin);
                        setOpened(true);
                      }}
                    />
                    {lock.touchId ? (
                      <button type="button" className="link small" onClick={() => setUsePin(false)}>
                        {t("lock.useTouchId")}
                      </button>
                    ) : null}
                  </div>
                ) : null}
                {gate === "hold" ? (
                  <Hold
                    focus={opened}
                    run={() =>
                      show().catch((err) => {
                        setOpened(false);
                        fail(err);
                      })
                    }
                  />
                ) : null}
              </div>
            )}
          </div>
        )}
        {words ? (
          <div className="row wrap">
            <Button variant="outline" icon="copy" onClick={() => AccountService.CopyWords().then(() => toast({ text: t("settings.wordsCopied") }), fail)}>
              {t("common.copy")}
            </Button>
            <Button variant="outline" icon="download" onClick={() => AccountService.SaveWordsToFile().then((ok) => ok && toast({ text: t("settings.wordsSaved") }), fail)}>
              {t("settings.saveFile")}
            </Button>
            <Button icon="check" onClick={() => { hide(); setCheck(true); }}>
              {t("settings.checkWords")}
            </Button>
            <span className="grow" />
            <Button variant="ghost" onClick={hide}>
              {t("settings.hide")}
            </Button>
          </div>
        ) : null}
        <div className="rows">
          {lock && !linked ? <LockRows lock={lock} /> : null}
          {identity.words === "shown" && !words ? (
            <Item icon="check" title={t("settings.checkYourWords")} desc={t("settings.checkYourWordsDesc")}>
              <Button onClick={() => setCheck(true)}>{t("settings.checkWords")}</Button>
            </Item>
          ) : null}
          {linked ? null : <Item icon="shield" title={t("settings.whereKept")} desc={t("settings.whereKeptDesc")} />}
        </div>
      </Card>
      {check ? <CheckWords onClose={() => setCheck(false)} /> : null}
    </>
  );
}

function TouchGate({ run, onPin }: { run: () => Promise<void>; onPin?: () => void }) {
  const t = useT();
  const toast = useToast();
  const [line, setLine] = useState("");
  const [busy, setBusy] = useState(false);
  const ask = async () => {
    setBusy(true);
    setLine(t("settings.touchIdAsking"));
    try {
      await run();
      return;
    } catch (err) {
      const code = errorCode(err);
      setLine(isCancelled(err) ? t("settings.notRecognised") : "");
      if (code === "no_touch_id" || code === "pin_needed") {
        loadLock();
        onPin?.();
      } else if (!isCancelled(err)) toast(errorToast(err));
    }
    setBusy(false);
  };
  return (
    <div className="gate">
      <p className="gate-title">
        <Icon name="finger" size={18} />
        {t("settings.touchIdToSee")}
      </p>
      <p className="gate-line small muted" aria-live="polite">
        {line}
      </p>
      <Button variant="primary" icon="finger" busy={busy} onClick={ask}>
        {t("settings.revealTouchId")}
      </Button>
      {onPin ? (
        <button type="button" className="link small" onClick={onPin}>
          {t("lock.usePin")}
        </button>
      ) : null}
    </div>
  );
}

function Hold({ run, focus }: { run: () => void; focus: boolean }) {
  const t = useT();
  const [holding, setHolding] = useState(false);
  const timer = useRef(0);
  const button = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (focus) button.current?.focus();
  }, [focus]);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  const stop = () => {
    window.clearTimeout(timer.current);
    setHolding(false);
  };
  const start = (e: PointerEvent | KeyboardEvent) => {
    e.preventDefault();
    window.clearTimeout(timer.current);
    setHolding(true);
    timer.current = window.setTimeout(() => {
      setHolding(false);
      run();
    }, 650);
  };
  return (
    <button
      ref={button}
      type="button"
      className={"hold" + (holding ? " on" : "")}
      onPointerDown={start}
      onPointerUp={stop}
      onPointerLeave={stop}
      onPointerCancel={stop}
      onKeyDown={(e) => (e.key === " " || e.key === "Enter") && !e.repeat && start(e)}
      onKeyUp={stop}
      onBlur={stop}
    >
      <i aria-hidden="true" />
      <Icon name="eye" size={20} />
      <span>{t("settings.holdReveal")}</span>
    </button>
  );
}

function LockRows({ lock }: { lock: LockState }) {
  const t = useT();
  const { go } = useNav();
  const [goal, setGoal] = useState<LockGoal | null>(null);
  return (
    <>
      {lock.mode === "off" ? (
        <Item icon="key" title={lock.touchId ? t("settings.lockWithEither") : t("settings.lockWithPin")} desc={t("settings.lockAsks")}>
          {lock.touchId ? (
            <Button variant="primary" icon="finger" onClick={() => setGoal("touchid")}>
              {t(modeNames.touchid)}
            </Button>
          ) : null}
          <Button variant={lock.touchId ? "default" : "primary"} onClick={() => setGoal("pin")}>
            {t(modeNames.pin)}
          </Button>
        </Item>
      ) : null}
      <Item
        icon="lock"
        title={
          <>
            {t("settings.lockMyna")} <Pill tone={lock.mode === "off" ? "" : "ok"}>{t(modeNames[lock.mode as LockMode])}</Pill>
          </>
        }
        desc={lockLine(lock)}
      >
        <Button onClick={() => go({ to: "settings", page: "privacy" })}>{t("devices.change")}</Button>
      </Item>
      {goal ? <LockDialog lock={lock} goal={goal} onClose={() => setGoal(null)} /> : null}
    </>
  );
}

function CheckWords({ onClose }: { onClose: () => void }) {
  const t = useT();
  const toast = useToast();
  const [spots] = useState(() => {
    const all = Array.from({ length: 24 }, (_, i) => i + 1);
    for (let i = all.length - 1; i > 0; i--) {
      const j = Math.floor(Math.random() * (i + 1));
      [all[i], all[j]] = [all[j], all[i]];
    }
    return all.slice(0, 3).sort((a, b) => a - b);
  });
  const [answers, setAnswers] = useState<Record<number, string>>({});
  const [wrong, setWrong] = useState(false);
  const [busy, setBusy] = useState(false);
  const run = async () => {
    setBusy(true);
    try {
      const ok = await AccountService.CheckWords(Object.fromEntries(spots.map((n) => [String(n), (answers[n] ?? "").trim().toLowerCase()])));
      if (ok) {
        await loadIdentity();
        toast({ text: t("settings.wordsCheckedToast") });
        onClose();
        return;
      }
      setWrong(true);
    } catch (err) {
      toast(errorToast(err));
    }
    setBusy(false);
  };
  return (
    <Dialog label={t("settings.checkWords")} onClose={onClose}>
      <h2>{t("settings.checkWords")}</h2>
      <p className="muted">{t("settings.typeFromPaper")}</p>
      <div className="wgrid three">
        {spots.map((n) => (
          <label key={n}>
            <span>{n}</span>
            <Input value={answers[n] ?? ""} onChange={(e) => setAnswers({ ...answers, [n]: e.target.value })} aria-label={t("settings.wordN", { n })} autoComplete="off" autoCapitalize="off" spellCheck={false} />
          </label>
        ))}
      </div>
      {wrong ? <Note tone="err">{t("settings.wordsWrong")}</Note> : null}
      <div className="acts">
        <Button onClick={onClose}>{t("settings.notNow")}</Button>
        <Button variant="primary" busy={busy} disabled={spots.some((n) => !answers[n]?.trim())} onClick={run}>
          {t("settings.check")}
        </Button>
      </div>
    </Dialog>
  );
}
