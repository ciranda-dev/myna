// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useRef, useState, type FormEvent } from "react";
import { Events, type CancellablePromise } from "@wailsio/runtime";
import * as DeviceService from "@bindings/deviceservice";
import type { Identity, LinkStep } from "@bindings/models";
import { setIdentity } from "@/lib/live";
import { countdown, groupDigits } from "@/lib/format";
import { toAppError } from "@/lib/errors";
import { Button } from "@/ui/Button";
import { Field, Input, Textarea } from "@/ui/Field";
import { Icon } from "@/ui/icons";
import { useNow } from "@/screens/devices/clock";
import { joinProgress, joinSteps } from "@/screens/devices/state";
import { Note } from "@/ui/Bits";
import { Clipboard } from "@wailsio/runtime";
import { RelayDialog, useRelay } from "@/screens/devices/Relay";
import { goText } from "@/i18n/go";
import { useT } from "@/i18n/index";

// Steps that say why the other device is not reached yet, while the search goes on.
const problems = ["notfound", "nopath", "offline"];

export function Link({ onBack }: { onBack: () => void }) {
  const t = useT();
  const [code, setCode] = useState("");
  const [name, setName] = useState("");
  const [error, setError] = useState("");
  const [step, setStep] = useState<LinkStep | null>(null);
  const [joining, setJoining] = useState(false);
  const [problem, setProblem] = useState<LinkStep | null>(null);
  const [relay, reloadRelay] = useRelay();
  const [editingRelay, setEditingRelay] = useState(false);
  const job = useRef<CancellablePromise<Identity | null> | null>(null);
  const now = useNow(joining);
  useEffect(() => {
    const off = Events.On("devices:link", (e) => {
      if (!e.data) return;
      if (problems.includes(e.data.step)) return setProblem(e.data);
      setProblem(null);
      setStep(e.data);
    });
    return () => {
      off();
      job.current?.cancel();
    };
  }, []);
  const submit = async (e?: FormEvent) => {
    e?.preventDefault();
    if (joining) return;
    if (!code.trim()) return setError(t("welcome.pasteLink"));
    setError("");
    setStep(null);
    setProblem(null);
    setJoining(true);
    const p = DeviceService.Join(code.trim(), name.trim());
    job.current = p;
    try {
      const id = await p;
      if (job.current === p && id) setIdentity(id);
    } catch (err) {
      if (job.current !== p) return;
      setError(toAppError(err).message);
      setJoining(false);
    }
    job.current = null;
  };
  const cancel = () => {
    job.current?.cancel();
    job.current = null;
    setJoining(false);
    setStep(null);
    setProblem(null);
  };
  // A relay saved while linking is used by a new attempt: the sync lists its relays when it starts.
  const [retry, setRetry] = useState(0);
  useEffect(() => {
    if (retry) submit();
  }, [retry]);
  const relayDialog = editingRelay ? (
    <RelayDialog
      current={relay}
      onClose={() => setEditingRelay(false)}
      onSaved={() => {
        reloadRelay();
        if (joining) {
          cancel();
          setRetry((r) => r + 1);
        }
      }}
    />
  ) : null;
  const { index, digits, deadline } = joinProgress(step);
  if (joining) {
    return (
      <div className="formcol linking">
        <span className="eyebrow">{t("welcome.anotherDevice")}</span>
        <h1>{t("welcome.linkAccount")}</h1>
        {digits ? (
          <div className="digitsbox">
            <span className="small muted">{t("welcome.typeDigits")}</span>
            <b className="num">{groupDigits(digits)}</b>
            {deadline ? <span className="small muted num">{t("welcome.timeLeft", { time: countdown((deadline.getTime() - now) / 1000) })}</span> : null}
          </div>
        ) : null}
        <ol className="steps4">
          {joinSteps.map((s, i) => (
            <li key={s} className={i < index ? "done" : i === index ? "now" : ""}>
              <i>{i < index ? <Icon name="check" size={12} /> : null}</i>
              {i === 3 && step?.step === "approved" ? t("welcome.approvedReceiving") : t(s)}
            </li>
          ))}
        </ol>
        {problem && index < 2 ? (
          <>
            <Note tone="warn">{goText(problem.text)}</Note>
            {problem.step === "nopath" ? (
              <Button variant="primary" icon="sync" onClick={() => setEditingRelay(true)}>
                {relay?.relay ? t("devices.changeRelay") : t("devices.addRelay")}
              </Button>
            ) : null}
          </>
        ) : null}
        <Button size="lg" onClick={cancel} disabled={index >= 3}>
          {t("common.cancel")}
        </Button>
        {relayDialog}
      </div>
    );
  }
  return (
    <>
      <form className="formcol linkform" onSubmit={submit}>
        <span className="eyebrow">{t("welcome.anotherDevice")}</span>
        <h1>{t("welcome.linkAccount")}</h1>
        <p className="muted">{t("welcome.linkHow")}</p>
        <Field label={t("welcome.linkOrCode")} htmlFor="lcode" error={error}>
          <Textarea id="lcode" className="num" rows={2} placeholder="myna://link/…" value={code} onChange={(e) => setCode(e.target.value)} bad={!!error} spellCheck={false} autoFocus />
        </Field>
        <Field label={t("welcome.deviceName")} htmlFor="lname" hint={t("welcome.optional")}>
          <Input id="lname" placeholder={t("welcome.deviceNamePlaceholder")} maxLength={40} autoComplete="off" value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <Button type="submit" variant="primary" size="xl" wide icon="link">
          {t("welcome.linkThis")}
        </Button>
        <p className="small muted">{t("welcome.wordsStay")}</p>
        <p className="small muted">
          {relay?.relay ? <>{t("welcome.usesRelay", { address: relay.relay.address })} </> : null}
          <button type="button" className="link small" onClick={() => setEditingRelay(true)}>
            {relay?.relay ? t("devices.changeRelay") : t("devices.addRelay")}
          </button>
        </p>
        {relay?.relay && relay.thisDevice ? (
          <p className="small muted linkkey">
            {t("welcome.listedKeys")}{" "}
            <code className="num">{relay.thisDevice}</code>{" "}
            <button type="button" className="link small" onClick={() => Clipboard.SetText(relay.thisDevice).catch(() => setError(t("welcome.copyFailed")))}>
              {t("common.copy")}
            </button>
          </p>
        ) : null}
        <button type="button" className="link quiet start" onClick={onBack}>
          {t("welcome.createInstead")}
        </button>
      </form>
      {relayDialog}
    </>
  );
}
