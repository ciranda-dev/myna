// SPDX-License-Identifier: AGPL-3.0-only

import { useState, type FormEvent } from "react";
import * as DeviceService from "@bindings/deviceservice";
import type { LinkRequest } from "@bindings/models";
import { ago, groupDigits } from "@/lib/format";
import { toAppError } from "@/lib/errors";
import { Button } from "@/ui/Button";
import { Field, Input } from "@/ui/Field";
import { Icon } from "@/ui/icons";
import { digitsReady } from "@/screens/devices/state";
import { useT } from "@/i18n/index";

export function Request({ request, center }: { request: LinkRequest; center?: boolean }) {
  const t = useT();
  const [digits, setDigits] = useState("");
  const [busy, setBusy] = useState<"" | "approve" | "deny">("");
  const [error, setError] = useState("");
  const approve = async (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    if (!digitsReady(digits)) return setError(t("devices.typeDigits"));
    setBusy("approve");
    setError("");
    try {
      await DeviceService.Approve(digits);
    } catch (err) {
      setError(toAppError(err).message);
      setBusy("");
    }
  };
  const deny = async () => {
    if (busy) return;
    setBusy("deny");
    try {
      await DeviceService.Deny(request.id);
    } catch (err) {
      setError(toAppError(err).message);
      setBusy("");
    }
  };
  return (
    <form className={"req" + (center ? " center" : " set-card accent")} onSubmit={approve} aria-label={t("devices.addLabel", { name: request.label })}>
      <span className="tile round">
        <Icon name="laptop" size={center ? 32 : 24} />
      </span>
      <div className="req__body">
        <h2>{t("devices.addThis")}</h2>
        <p>
          <b className="num">{request.label}</b>
          {request.name ? <span className="muted"> · {request.name}</span> : null}
          <br />
          {t("devices.asked", { when: ago(new Date(request.askedAt)) })}
        </p>
        <Field label={t("devices.digitsLabel")} htmlFor={"digits" + request.id} error={error}>
          <Input id={"digits" + request.id} className="digits num" inputMode="numeric" autoComplete="off" placeholder="0000 0000 0000" value={groupDigits(digits)} onChange={(e) => setDigits(e.target.value.replace(/\D/g, "").slice(0, 12))} bad={!!error} autoFocus={center} />
        </Field>
        <div className="row">
          <Button size="lg" className="grow" busy={busy === "deny"} onClick={deny}>
            {t("devices.deny")}
          </Button>
          <Button type="submit" variant="primary" size="lg" className="grow" busy={busy === "approve"}>
            {t("devices.approve")}
          </Button>
        </div>
      </div>
    </form>
  );
}
