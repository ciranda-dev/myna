// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { Events } from "@wailsio/runtime";
import * as DeviceService from "@bindings/deviceservice";
import type { Identity, SyncStatus } from "@bindings/models";
import { setIdentity } from "@/lib/live";
import { toAppError } from "@/lib/errors";
import { Button } from "@/ui/Button";
import { Field, Input } from "@/ui/Field";
import { Note } from "@/ui/Bits";
import { Mark } from "@/ui/icons";
import { useToast } from "@/ui/Toast";
import { networkView } from "@/screens/devices/state";
import { ShellSkeleton } from "@/screens/shell/Shell";
import { useT } from "@/i18n/index";

export function AccountGate({ identity, children }: { identity: Identity; children: ReactNode }) {
  const t = useT();
  const toast = useToast();
  const [status, setStatus] = useState<SyncStatus | null>(null);
  useEffect(() => {
    DeviceService.Status().then(setStatus, () => setStatus({ network: "offline", account: "ready", peers: 0, waiting: 0, devices: 0, text: "" }));
    const offs = [
      Events.On("devices:status", (e) => e.data && setStatus(e.data)),
      Events.On("devices:removed", () => {
        setIdentity(null);
        toast({ text: t("welcome.removedHere") });
      }),
    ];
    return () => offs.forEach((off) => off());
  }, [toast]);
  if (!status) return <ShellSkeleton />;
  if (status.account === "waiting" && identity.words !== "elsewhere") return <Restored identity={identity} status={status} />;
  return children;
}

function Restored({ identity, status }: { identity: Identity; status: SyncStatus }) {
  const t = useT();
  const [fresh, setFresh] = useState(false);
  const [name, setName] = useState(identity.name ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const net = networkView(status);
  const start = async (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    if (!name.trim()) return setError(t("welcome.typeName"));
    setBusy(true);
    setError("");
    try {
      const id = await DeviceService.StartFresh(name.trim());
      if (id) setIdentity(id);
    } catch (err) {
      setError(toAppError(err).message);
      setBusy(false);
    }
  };
  return (
    <div className="welcome doodle">
      <div className="pitch">
        <Mark size={84} />
        <div className="echo-wm" aria-label="Myna">
          <span>Myna</span>
          <span aria-hidden="true">myna</span>
          <span aria-hidden="true">myna</span>
        </div>
        <p>{t("welcome.tagline")}</p>
      </div>
      {fresh ? (
        <form className="formcol" onSubmit={start}>
          <span className="eyebrow">{t("welcome.startFresh")}</span>
          <h1>{t("welcome.emptyAccount")}</h1>
          <Note tone="warn">{t("welcome.freshWarn")}</Note>
          <Field label={t("welcome.yourName")} htmlFor="fname" error={error}>
            <Input id="fname" maxLength={40} autoComplete="off" value={name} onChange={(e) => setName(e.target.value)} bad={!!error} />
          </Field>
          <div className="row">
            <Button size="lg" className="grow" onClick={() => setFresh(false)}>
              {t("welcome.keepWaiting")}
            </Button>
            <Button type="submit" variant="danger" size="lg" className="grow" busy={busy}>
              {t("welcome.startFresh")}
            </Button>
          </div>
        </form>
      ) : (
        <div className="formcol" role="status">
          <span className="eyebrow">{t("welcome.welcomeBackName", { name: identity.name ?? "" })}</span>
          <h1>{t("welcome.looking")}</h1>
          <p className="muted">{t("welcome.openOther")}</p>
          <div className="codefield waiting">
            <i className={"dot" + (net.tone === "ok" ? " on pulse" : net.tone === "wait" ? " wait pulse" : "")} aria-hidden="true" />
            <span className="muted">{net.tone === "idle" ? net.label : t("welcome.waitingOther")}</span>
          </div>
          <p className="small muted">{navigator.userAgent.includes("Mac") ? t("welcome.keepsLookingMac") : t("welcome.keepsLooking")}</p>
          <button type="button" className="link quiet start" onClick={() => setFresh(true)}>
            {t("welcome.noneWillOpen")}
          </button>
        </div>
      )}
    </div>
  );
}
