// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from "react";
import { Clipboard, Events } from "@wailsio/runtime";
import * as DeviceService from "@bindings/deviceservice";
import type { Identity, Invite, LinkRequest, LinkStep } from "@bindings/models";
import { countdown, shortKey } from "@/lib/format";
import { toAppError } from "@/lib/errors";
import { Avatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { Dialog } from "@/ui/Dialog";
import { LockLine, Note, Skeleton } from "@/ui/Bits";
import { Icon, Mark } from "@/ui/icons";
import { useToast } from "@/ui/Toast";
import { useNow } from "@/screens/devices/clock";
import { Request } from "@/screens/devices/Request";
import { inviteProgress } from "@/screens/devices/state";
import { useT } from "@/i18n/index";
import { rich } from "@/i18n/rich";

export function AddDevice({ identity, onClose }: { identity: Identity; onClose: () => void }) {
  const t = useT();
  const toast = useToast();
  const [invite, setInvite] = useState<Invite | null>(null);
  const [error, setError] = useState("");
  const [step, setStep] = useState<LinkStep | null>(null);
  const [requests, setRequests] = useState<LinkRequest[]>([]);
  const [asked, setAsked] = useState<LinkRequest | null>(null);
  const [show, setShow] = useState(false);
  const make = () => {
    setInvite(null);
    setStep(null);
    setError("");
    DeviceService.NewInvite().then(setInvite, (err) => setError(toAppError(err).message));
  };
  useEffect(() => {
    make();
    DeviceService.Pending().then((r) => {
      setRequests(r ?? []);
      if (r?.length) setAsked(r[0]);
    }, () => {});
    const offs = [
      Events.On("devices:requests", (e) => {
        setRequests(e.data ?? []);
        if (e.data?.length) setAsked(e.data[0]);
      }),
      Events.On("devices:link", (e) => {
        const s = e.data;
        if (!s || !["request", "approved", "joined"].includes(s.step)) return;
        setStep(s);
      }),
    ];
    return () => offs.forEach((off) => off());
  }, []);
  const now = useNow();
  const view = inviteProgress(step, requests, asked ? asked.name || asked.label : "");
  const left = invite ? (new Date(invite.expiresAt).getTime() - now) / 1000 : 0;
  const expired = !!invite && left <= 0 && !view.done && step?.step !== "approved";
  const copy = () => invite && Clipboard.SetText(invite.link).then(() => toast({ text: t("devices.linkCopied") }));
  return (
    <Dialog label={t("devices.add")} onClose={onClose} kind="center" closeButton className="adddev">
      {view.asking ? (
        <Request key={requests[0].id} request={requests[0]} center />
      ) : (
        <>
          <Avatar name={identity.name || "?"} id={identity.person} photo={identity.photo} size={72} />
          <h2>{t("devices.add")}</h2>
          <p>{rich(t("devices.addHow"), { b: (s) => <b>{s}</b> })}</p>
          {error ? (
            <Note tone="err">{error}</Note>
          ) : (
            <>
              <div className={"qrcard" + (expired || view.done ? " dim" : "")}>{invite ? (
                  <span className="qrbox">
                    <img src={invite.qr} width={232} height={232} alt={t("devices.qrAlt")} />
                    <span className="qrlogo" aria-hidden="true">
                      <Mark size={64} variant="small" />
                    </span>
                  </span>
                ) : (
                  <span className="qrwait" />
                )}
              </div>
              <span className="muted">{t("devices.scanOrCopy")}</span>
              <div className="codefield linkcode">
                {invite ? <span className={"grow num" + (show ? " all" : " clip")}>{show ? invite.link : shortKey(invite.code.replace(/^koloinv\d/, ""))}</span> : <span className="grow skel-line"><Skeleton w="72%" h={14} /></span>}
                <button type="button" className="link" onClick={() => setShow((s) => !s)} disabled={!invite}>
                  {show ? t("devices.hide") : t("devices.show")}
                </button>
              </div>
              <span className="small row tight linkstate" role="status">
                {view.done ? <Icon name="check" size={16} /> : <i className={"dot" + (expired ? "" : " on pulse")} />}
                <span>
                  {expired ? t("devices.linkExpired") : view.done ? t("devices.linkUsed", { text: view.text }) : view.text}
                  {invite && !view.done && !expired && step?.step !== "approved" ? (
                    <>
                      {" · "}
                      {rich(t("devices.worksFor", { time: countdown(left) }), { b: (s) => <b className="num">{s}</b> })}
                    </>
                  ) : null}
                </span>
              </span>
            </>
          )}
          {view.done || step?.step === "approved" ? (
            <Button variant="primary" size="xl" wide icon="check" onClick={onClose} busy={!view.done} disabled={!view.done} data-autofocus>
              {t("common.done")}
            </Button>
          ) : expired || error ? (
            <Button variant="primary" size="xl" wide icon="retry" onClick={make}>
              {t("devices.newLink")}
            </Button>
          ) : (
            <Button variant="primary" size="xl" wide icon="link" onClick={copy} disabled={!invite} data-autofocus>
              {t("devices.copyLink")}
            </Button>
          )}
          <LockLine />
        </>
      )}
    </Dialog>
  );
}
