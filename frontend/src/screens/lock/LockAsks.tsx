// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from "react";
import { Events } from "@wailsio/runtime";
import * as PrivacyService from "@bindings/privacyservice";
import type { LockReset } from "@bindings/models";
import { errorCode, errorToast, isCancelled, toAppError } from "@/lib/errors";
import { Button } from "@/ui/Button";
import { Note } from "@/ui/Bits";
import { Dialog } from "@/ui/Dialog";
import { Icon } from "@/ui/icons";
import { useToast } from "@/ui/Toast";
import { useAsksSystem } from "@/lib/system";
import { useT } from "@/i18n/index";
import { rich } from "@/i18n/rich";

export function LockAsks() {
  const t = useT();
  const toast = useToast();
  const system = useAsksSystem();
  const [asks, setAsks] = useState<LockReset[]>([]);
  const [later, setLater] = useState("");
  const [busy, setBusy] = useState<"" | "approve" | "deny">("");
  const [error, setError] = useState("");
  useEffect(() => {
    PrivacyService.LockResets().then(
      (list) => setAsks(list ?? []),
      () => {},
    );
    return Events.On("lock:asks", (e) => setAsks(e.data ?? []));
  }, []);
  const ask = asks.find((a) => a.device + a.code !== later);
  if (!ask) return null;
  const answer = async (kind: "approve" | "deny") => {
    if (busy) return;
    setBusy(kind);
    setError("");
    try {
      await (kind === "approve" ? PrivacyService.ApproveLockReset(ask.device) : PrivacyService.DenyLockReset(ask.device));
      setAsks((list) => list.filter((a) => a.device !== ask.device));
      toast({ text: kind === "approve" ? t("lock.askApproved", { device: ask.label }) : t("lock.askDenied", { device: ask.label }) });
    } catch (err) {
      if (errorCode(err) === "not_found") {
        setAsks((list) => list.filter((a) => a.device !== ask.device));
        toast(errorToast(err));
      } else if (!isCancelled(err)) setError(toAppError(err).message);
    }
    setBusy("");
  };
  return (
    <Dialog key={ask.device + ask.code} label={t("lock.asksLabel", { device: ask.label })} kind="center" alert onClose={() => setLater(ask.device + ask.code)}>
      <span className="tile round asktile">
        <Icon name="lock" size={32} />
      </span>
      <h2>{rich(t("lock.asksTitle", { device: ask.label }), { n: (s) => <span className="num">{s}</span> })}</h2>
      <p>{t("lock.checkCode")}</p>
      <div className="digitsbox">
        <b className="num">{ask.code}</b>
      </div>
      <p className="small muted">{system ? t("lock.onlyLockSystem") : t("lock.onlyLock")}</p>
      {error ? <Note tone="err">{error}</Note> : null}
      <div className="acts wide2">
        <Button size="lg" busy={busy === "deny"} onClick={() => answer("deny")}>
          {t("devices.deny")}
        </Button>
        <Button size="lg" variant="primary" busy={busy === "approve"} onClick={() => answer("approve")}>
          {t("devices.approve")}
        </Button>
      </div>
    </Dialog>
  );
}
