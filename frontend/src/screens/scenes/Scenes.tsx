// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useRef, useState } from "react";
import { Events } from "@wailsio/runtime";
import * as AppService from "@bindings/appservice";
import type { QuitQuestion, QuitStep, Stage } from "@bindings/models";
import { Button } from "@/ui/Button";
import { Dialog } from "@/ui/Dialog";
import { Mark } from "@/ui/icons";
import { LaunchScene } from "@/screens/scenes/LaunchScene";
import { QuitScene } from "@/screens/scenes/QuitScene";
import { t, useT } from "@/i18n/index";
import { goText } from "@/i18n/go";

const minimum = 1400;

export function stageOf(stages: Stage[]): { index: number; label: string; ready: boolean } {
  const done = (id: string) => stages.some((s) => s.stage === id && s.done);
  const ready = done("ready");
  const index = done("connections") ? 2 : done("account") ? 1 : 0;
  const last = stages[stages.length - 1];
  return { index, ready, label: ready ? t("scenes.ready") : last ? goText(last.text) : t("scenes.openingAccount") };
}

export function Launch() {
  useT();
  const [stages, setStages] = useState<Stage[]>([]);
  const [failed, setFailed] = useState(false);
  const [phase, setPhase] = useState<"on" | "leaving" | "gone">("on");
  const [elapsed, setElapsed] = useState(false);
  useEffect(() => {
    const off = Events.On("startup", (e) => e.data && setStages((s) => [...s, e.data]));
    AppService.Startup().then(
      (list) => setStages((s) => [...(list ?? []), ...s]),
      () => setFailed(true),
    );
    const timer = setTimeout(() => setElapsed(true), minimum);
    return () => {
      off();
      clearTimeout(timer);
    };
  }, []);
  const { index, label, ready } = stageOf(stages);
  useEffect(() => {
    if (phase !== "on" || !elapsed || !(ready || failed)) return;
    setPhase("leaving");
    const timer = setTimeout(() => setPhase("gone"), 400);
    return () => clearTimeout(timer);
  }, [elapsed, ready, failed, phase]);
  if (phase === "gone") return null;
  return <LaunchScene stage={ready ? 2 : index} label={label} leaving={phase === "leaving"} />;
}

function question(q: QuitQuestion): string {
  const sends = Math.max(0, q.pending - q.uploads);
  if (!q.uploads && !sends) return goText(q.text);
  const busy = q.uploads && sends ? t("scenes.uploadsAndSends", { uploads: t("scenes.uploadsClause", { count: q.uploads }), sends: t("scenes.sendsClause", { count: sends }) }) : q.uploads ? t("scenes.uploadsRunning", { count: q.uploads }) : t("scenes.sendsLater", { count: sends });
  return [busy, q.uploads ? t("scenes.uploadsPause") : "", sends ? t("scenes.sendsWait", { count: sends }) : ""].filter(Boolean).join(" ");
}

export function Quit() {
  const t = useT();
  const [ask, setAsk] = useState<QuitQuestion | null>(null);
  const [step, setStep] = useState<QuitStep | null>(null);
  const [slow, setSlow] = useState(false);
  const timer = useRef(0);
  useEffect(() => {
    const offs = [
      Events.On("quit:confirm", (e) => e.data && setAsk(e.data)),
      Events.On("quit", (e) => {
        if (!e.data) return;
        setAsk(null);
        setStep(e.data);
        if (!timer.current) timer.current = window.setTimeout(() => setSlow(true), 2000);
      }),
    ];
    return () => {
      offs.forEach((off) => off());
      clearTimeout(timer.current);
    };
  }, []);
  return (
    <>
      {step ? <QuitScene line={goText(step.text)} slow={slow && !step.done} /> : null}
      {ask ? (
        <Dialog label={t("scenes.quitTitle")} onClose={() => setAsk(null)} kind="center" alert>
          <Mark size={72} />
          <h2>{t("scenes.quitTitle")}</h2>
          <p>{question(ask)}</p>
          <div className="acts wide2">
            <Button size="lg" onClick={() => AppService.Quit(true).catch(() => {})}>
              {t("scenes.quitAnyway")}
            </Button>
            <Button size="lg" variant="primary" onClick={() => setAsk(null)} data-autofocus>
              {t("scenes.keepOpen")}
            </Button>
          </div>
        </Dialog>
      ) : null}
    </>
  );
}
