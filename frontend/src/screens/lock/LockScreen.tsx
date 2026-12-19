// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useRef, useState, type FormEvent } from "react";
import * as PrivacyService from "@bindings/privacyservice";
import type { LockState } from "@bindings/models";
import { loadLock, setLock, useGuard } from "@/lib/guard";
import { errorCode, isCancelled, toAppError } from "@/lib/errors";
import { usesTouchID } from "@/lib/lock";
import { Button } from "@/ui/Button";
import { Note } from "@/ui/Bits";
import { WordsGrid, emptyWords } from "@/ui/Field";
import { Icon, Mark } from "@/ui/icons";
import { PinTry } from "@/screens/lock/PinEntry";
import { useT } from "@/i18n/index";

type View = "unlock" | "forgot" | "words" | "ask";

export function LockScreen({ lock }: { lock: LockState }) {
  const t = useT();
  const [view, setView] = useState<View>(lock.asked ? "ask" : "unlock");
  return (
    <div className="lockscreen doodle drag">
      <div className="lockbox nodrag">
        <Mark size={72} />
        <h1>{t("lock.locked")}</h1>
        {view === "unlock" ? <Unlock lock={lock} onForgot={() => setView("forgot")} /> : null}
        {view === "forgot" ? <Forgot lock={lock} go={setView} /> : null}
        {view === "words" ? <Words onBack={() => setView("forgot")} /> : null}
        {view === "ask" ? <Ask lock={lock} onBack={() => setView("forgot")} /> : null}
      </div>
      <p className="lockfoot">
        <Icon name="send" size={15} />
        {t("lock.stillGoOut")}
      </p>
    </div>
  );
}

function Unlock({ lock, onForgot }: { lock: LockState; onForgot: () => void }) {
  const t = useT();
  const touch = usesTouchID(lock);
  const [usePin, setUsePin] = useState(false);
  if (lock.broken) {
    return (
      <>
        <Note tone="warn">{t("lock.broken")}</Note>
        <Button variant="primary" size="lg" wide onClick={onForgot}>
          {t("lock.forgot")}
        </Button>
      </>
    );
  }
  if (touch && !usePin) return <TouchID onPin={() => setUsePin(true)} />;
  return (
    <>
      <PinTry lock={lock} id="lock-pin" label={t("lock.typePin")} prove={async (pin) => setLock(await PrivacyService.UnlockWithPIN(pin))} />
      <div className="row wrap lockmore">
        {touch ? (
          <button type="button" className="link" onClick={() => setUsePin(false)}>
            {t("lock.useTouchId")}
          </button>
        ) : null}
        <button type="button" className="link quiet" onClick={onForgot}>
          {t("lock.forgot")}
        </button>
      </div>
    </>
  );
}

function TouchID({ onPin }: { onPin: () => void }) {
  const t = useT();
  const first = useGuard((s) => !s.opened && s.front);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const asked = useRef(false);
  const ask = async () => {
    setBusy(true);
    setError("");
    try {
      setLock(await PrivacyService.UnlockWithTouchID());
    } catch (err) {
      if (errorCode(err) === "no_touch_id") onPin();
      else if (!isCancelled(err)) setError(toAppError(err).message);
      setBusy(false);
    }
  };
  useEffect(() => {
    if (!first || asked.current) return;
    asked.current = true;
    ask();
  }, [first]);
  return (
    <>
      <p className="muted">{t("lock.touchIdOpens")}</p>
      {error ? <Note tone="err">{error}</Note> : null}
      <Button variant="primary" size="xl" wide icon="finger" busy={busy} onClick={ask} data-autofocus>
        {t("lock.unlockTouchId")}
      </Button>
      <button type="button" className="link" onClick={onPin}>
        {t("lock.usePin")}
      </button>
    </>
  );
}

function Forgot({ lock, go }: { lock: LockState; go: (v: View) => void }) {
  const t = useT();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const ask = async () => {
    if (lock.asked) return go("ask");
    setBusy(true);
    setError("");
    try {
      await PrivacyService.AskOtherDevice();
      await loadLock();
      go("ask");
    } catch (err) {
      setError(toAppError(err).message);
      setBusy(false);
    }
  };
  return (
    <>
      <p className="muted">{t("lock.twoWays")}</p>
      <div className="lockways">
        <button type="button" className="help" onClick={() => go("words")}>
          <span className="tile round">
            <Icon name="key" size={22} />
          </span>
          <span className="t2">
            <b>{t("lock.typeWords")}</b>
            <span>{t("lock.typeWordsDesc")}</span>
          </span>
        </button>
        <button type="button" className="help" onClick={ask} disabled={busy} aria-busy={busy || undefined}>
          <span className="tile round">
            <Icon name="laptop" size={22} />
          </span>
          <span className="t2">
            <b>{t("lock.askDevice")}</b>
            <span>{t("lock.askDeviceDesc")}</span>
          </span>
        </button>
      </div>
      {error ? <Note tone="err">{error}</Note> : null}
      {lock.broken ? null : (
        <button type="button" className="link quiet" onClick={() => go("unlock")}>
          {t("lock.backToUnlock")}
        </button>
      )}
    </>
  );
}

function Words({ onBack }: { onBack: () => void }) {
  const t = useT();
  const [words, setWords] = useState(emptyWords);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    if (words.some((w) => !w)) return setError(t("lock.typeAllWords"));
    setBusy(true);
    setError("");
    try {
      setLock(await PrivacyService.ForgotWithWords(words.join(" ")));
    } catch (err) {
      setError(toAppError(err).message);
      setBusy(false);
    }
  };
  return (
    <form className="lockform" onSubmit={submit}>
      <p className="muted">{t("lock.wordsRemove")}</p>
      <WordsGrid words={words} onChange={setWords} />
      {error ? <Note tone="err">{error}</Note> : null}
      <div className="row">
        <Button size="lg" onClick={onBack}>
          {t("common.back")}
        </Button>
        <Button type="submit" variant="primary" size="lg" className="grow" busy={busy}>
          {t("lock.removeLock")}
        </Button>
      </div>
    </form>
  );
}

function Ask({ lock, onBack }: { lock: LockState; onBack: () => void }) {
  const t = useT();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const again = async () => {
    setBusy(true);
    setError("");
    try {
      await PrivacyService.AskOtherDevice();
      await loadLock();
    } catch (err) {
      setError(toAppError(err).message);
    }
    setBusy(false);
  };
  return (
    <>
      <p className="muted">{t("lock.askHow")}</p>
      <div className="digitsbox">
        <span className="small muted">{t("lock.requestCode")}</span>
        <b className="num">{lock.asked}</b>
      </div>
      <div className="codefield waiting" role="status">
        <i className="dot wait pulse" aria-hidden="true" />
        <span className="muted">{t("lock.waitingOther")}</span>
      </div>
      {error ? <Note tone="err">{error}</Note> : null}
      <p className="small muted">{t("lock.requestWaits", { minutes: 10 })}</p>
      <div className="row wrap lockmore">
        <button type="button" className="link" onClick={again} disabled={busy}>
          {t("lock.askAgain")}
        </button>
        <button type="button" className="link quiet" onClick={onBack}>
          {t("lock.anotherWay")}
        </button>
      </div>
    </>
  );
}
