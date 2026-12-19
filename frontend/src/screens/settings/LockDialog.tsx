// SPDX-License-Identifier: AGPL-3.0-only

import { useState, type FormEvent } from "react";
import * as PrivacyService from "@bindings/privacyservice";
import type { LockState } from "@bindings/models";
import { setLock } from "@/lib/guard";
import { loadIdentity } from "@/lib/live";
import { errorCode, isCancelled, toAppError } from "@/lib/errors";
import { newPinError, pinReady, usesTouchID, type LockMode } from "@/lib/lock";
import { Button } from "@/ui/Button";
import { Note } from "@/ui/Bits";
import { Dialog } from "@/ui/Dialog";
import { Field, PinInput } from "@/ui/Field";
import { useToast } from "@/ui/Toast";
import { useT, type Key } from "@/i18n/index";

export type LockGoal = LockMode | "change";

const titles: Record<LockGoal, Key> = { off: "settings.lockTurnOff", pin: "settings.lockWithPin", touchid: "settings.lockWithTouchId", change: "settings.changePin" };
const done: Record<LockGoal, Key> = { off: "settings.lockOffDone", pin: "settings.lockPinDone", touchid: "settings.lockTouchIdDone", change: "settings.pinChanged" };

export function LockDialog({ lock, goal, onClose }: { lock: LockState; goal: LockGoal; onClose: () => void }) {
  const t = useT();
  const toast = useToast();
  const set = lock.mode !== "off";
  const mode = goal === "change" ? lock.mode : goal;
  const canKeep = lock.mode === "pin" && goal === "touchid";
  const [byPin, setByPin] = useState(!usesTouchID(lock));
  const [proof, setProof] = useState("");
  const [keep, setKeep] = useState(canKeep);
  const [pin, setPin] = useState("");
  const [again, setAgain] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<{ at: "proof" | "pin" | "all"; text: string } | null>(null);
  const fresh = goal !== "off" && !keep;
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    if (set && byPin && !pinReady(proof)) return setError({ at: "proof", text: t("settings.typeCurrentPin") });
    const bad = fresh ? newPinError(pin, again) : "";
    if (bad) return setError({ at: "pin", text: bad });
    setBusy(true);
    setError(null);
    try {
      setLock(await PrivacyService.SetLock(mode, fresh ? pin : "", set && byPin ? proof : ""));
      loadIdentity();
      toast({ text: t(done[goal]) });
      onClose();
      return;
    } catch (err) {
      const code = errorCode(err);
      if (code === "pin_needed" || code === "no_touch_id") setByPin(true);
      if (code === "wrong_pin" || code === "pin_wait" || code === "pin_needed") {
        setProof("");
        setError({ at: "proof", text: toAppError(err).message });
      } else if (!isCancelled(err)) setError({ at: code === "bad_pin" ? "pin" : "all", text: toAppError(err).message });
    }
    setBusy(false);
  };
  return (
    <Dialog label={t(titles[goal])} onClose={onClose}>
      <form className="lockform" onSubmit={submit}>
        <h2>{t(titles[goal])}</h2>
        {goal === "off" ? <p className="muted">{lock.touchId ? t("settings.lockOffTouchId") : t("settings.lockOffHold")}</p> : null}
        {goal === "touchid" ? <p className="muted">{t("settings.lockTouchIdAbout")}</p> : null}
        {goal === "pin" ? <p className="muted">{lock.touchId ? t("settings.lockPinTouchId") : t("settings.lockPinAbout")}</p> : null}
        {set && byPin ? (
          <Field label={t("settings.currentPin")} htmlFor="lock-proof" error={error?.at === "proof" ? error.text : ""}>
            <PinInput id="lock-proof" value={proof} onChange={setProof} bad={error?.at === "proof"} data-autofocus />
          </Field>
        ) : null}
        {set && !byPin ? (
          <Note icon="finger">
            {t("settings.touchIdConfirms")}{" "}
            <button type="button" className="link" onClick={() => setByPin(true)}>
              {t("lock.usePin")}
            </button>
          </Note>
        ) : null}
        {fresh ? (
          <>
            <Field label={mode === "touchid" ? t("settings.pinForTouchId") : t("settings.newPin")} htmlFor="lock-pin" hint={t("settings.pinHint")}>
              <PinInput id="lock-pin" value={pin} onChange={setPin} bad={error?.at === "pin"} />
            </Field>
            <Field label={t("settings.typeAgain")} htmlFor="lock-again" error={error?.at === "pin" ? error.text : ""}>
              <PinInput id="lock-again" value={again} onChange={setAgain} bad={error?.at === "pin"} />
            </Field>
          </>
        ) : null}
        {canKeep ? (
          <button type="button" className="link start" onClick={() => setKeep(!keep)}>
            {keep ? t("settings.setNewPin") : t("settings.keepPin")}
          </button>
        ) : null}
        {canKeep && keep ? <p className="small muted">{t("settings.pinStays")}</p> : null}
        {error?.at === "all" ? <Note tone="err">{error.text}</Note> : null}
        <div className="acts">
          <Button onClick={onClose}>{t("common.cancel")}</Button>
          <Button type="submit" variant={goal === "off" ? "danger" : "primary"} busy={busy}>
            {goal === "off" ? t("settings.lockTurnOff") : goal === "change" ? t("settings.changePin") : t("settings.lockTurnOn")}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
