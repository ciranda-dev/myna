// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from "react";
import * as AccountService from "@bindings/accountservice";
import { setIdentity } from "@/lib/live";
import { Button } from "@/ui/Button";
import { useT, type Key } from "@/i18n/index";

const steps: [Key, Key, string][] = [
  ["shell.tourDropTitle", "shell.tourDropText", "#newbtn"],
  ["shell.tourConnectTitle", "shell.tourConnectText", ".side__list"],
  ["shell.tourWatchTitle", "shell.tourWatchText", "#detail"],
  ["shell.tourWordsTitle", "shell.tourWordsText", "#remind"],
];

export function Tour({ onDone }: { onDone: () => void }) {
  const t = useT();
  const [step, setStep] = useState(0);
  const [title, text, target] = steps[step];
  useEffect(() => {
    const el = document.querySelector(target);
    el?.classList.add("spot");
    return () => el?.classList.remove("spot");
  }, [target]);
  const finish = () => {
    onDone();
    AccountService.FinishTour().then((i) => i && setIdentity(i)).catch(() => {});
  };
  return (
    <div className="coach" role="dialog" aria-label={t("shell.tour")} aria-live="polite">
      <div className="row">
        <span className="dots" aria-hidden="true">
          {steps.map((_, i) => (
            <i key={i} className={i === step ? "on" : ""} />
          ))}
        </span>
        <span className="grow" />
        <span className="small muted num">{t("shell.tourStep", { step: step + 1, count: steps.length })}</span>
      </div>
      <h2>{t(title)}</h2>
      <p className="muted">{t(text)}</p>
      <div className="row">
        <button className="link quiet" onClick={finish}>
          {t("shell.skip")}
        </button>
        <span className="grow" />
        {step ? (
          <Button variant="ghost" onClick={() => setStep(step - 1)}>
            {t("common.back")}
          </Button>
        ) : null}
        <Button variant="primary" onClick={() => (step === 3 ? finish() : setStep(step + 1))} autoFocus>
          {step === 3 ? t("common.done") : t("shell.next")}
        </Button>
      </div>
    </div>
  );
}
