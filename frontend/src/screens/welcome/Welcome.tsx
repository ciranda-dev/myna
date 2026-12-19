// SPDX-License-Identifier: AGPL-3.0-only

import { useState, type FormEvent } from "react";
import * as AccountService from "@bindings/accountservice";
import { setIdentity } from "@/lib/live";
import { isCancelled, toAppError } from "@/lib/errors";
import { Button } from "@/ui/Button";
import { Field, Input, WordsGrid, emptyWords } from "@/ui/Field";
import { Note } from "@/ui/Bits";
import { Mark } from "@/ui/icons";
import { Link } from "@/screens/welcome/Link";
import { useT } from "@/i18n/index";

export function Welcome() {
  const t = useT();
  const [mode, setMode] = useState<"create" | "restore" | "link">("create");
  return (
    <div className="welcome doodle">
      <div className="pitch">
        <Mark size={84} />
        <div className="echo-wm anim" aria-label="Myna">
          <span>Myna</span>
          <span aria-hidden="true">myna</span>
          <span aria-hidden="true">myna</span>
        </div>
        <p>{t("welcome.tagline")}</p>
      </div>
      {mode === "create" ? <Create onRestore={() => setMode("restore")} onLink={() => setMode("link")} /> : mode === "restore" ? <Restore onCreate={() => setMode("create")} /> : <Link onBack={() => setMode("create")} />}
    </div>
  );
}

function Create({ onRestore, onLink }: { onRestore: () => void; onLink: () => void }) {
  const t = useT();
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    if (!name.trim()) return setError(t("welcome.typeName"));
    setBusy(true);
    setError("");
    try {
      setIdentity(await AccountService.Create(name.trim()));
    } catch (err) {
      setError(toAppError(err).message);
      setBusy(false);
    }
  };
  return (
    <form className="formcol" onSubmit={submit}>
      <span className="eyebrow">{t("welcome.newHere")}</span>
      <h1>{t("welcome.callYou")}</h1>
      <Field label={t("welcome.yourName")} htmlFor="wname" error={error}>
        <Input id="wname" className="input-xl" placeholder={t("welcome.namePlaceholder")} maxLength={40} autoComplete="off" value={name} onChange={(e) => setName(e.target.value)} bad={!!error} autoFocus />
      </Field>
      <Button type="submit" variant="primary" size="xl" wide busy={busy}>
        {busy ? t("welcome.making") : t("welcome.create")}
      </Button>
      <p className="small muted">{t("welcome.noEmail")}</p>
      <div className="row wrap others">
        <button type="button" className="link" onClick={onRestore}>
          {t("welcome.haveWords")}
        </button>
        <button type="button" className="link" onClick={onLink}>
          {t("welcome.linkAccount")}
        </button>
      </div>
    </form>
  );
}

function Restore({ onCreate }: { onCreate: () => void }) {
  const t = useT();
  const [name, setName] = useState("");
  const [words, setWords] = useState(emptyWords);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const run = async (fromFile: boolean) => {
    if (busy) return;
    if (!name.trim()) return setError(t("welcome.typeName"));
    if (!fromFile && words.some((w) => !w)) return setError(t("welcome.typeAllWords"));
    setBusy(true);
    setError("");
    try {
      setIdentity(fromFile ? await AccountService.RestoreFromFile(name.trim()) : await AccountService.Restore(name.trim(), words.join(" ")));
    } catch (err) {
      if (!isCancelled(err)) setError(toAppError(err).message);
      setBusy(false);
    }
  };
  return (
    <form className="formcol" onSubmit={(e) => { e.preventDefault(); run(false); }}>
      <span className="eyebrow">{t("welcome.welcomeBack")}</span>
      <h1>{t("welcome.restoreTitle")}</h1>
      <p className="muted">{t("welcome.restoreHow")}</p>
      <Field label={t("welcome.yourName")} htmlFor="rname">
        <Input id="rname" placeholder={t("welcome.namePlaceholder")} maxLength={40} autoComplete="off" value={name} onChange={(e) => setName(e.target.value)} autoFocus />
      </Field>
      <WordsGrid words={words} onChange={setWords} />
      {error ? <Note tone="err">{error}</Note> : null}
      <div className="row">
        <Button type="submit" variant="primary" size="lg" className="grow" busy={busy}>
          {t("welcome.restore")}
        </Button>
        <Button size="lg" icon="doc" onClick={() => run(true)}>
          {t("welcome.openFile")}
        </Button>
      </div>
      <button type="button" className="link quiet start" onClick={onCreate}>
        {t("welcome.createInstead")}
      </button>
    </form>
  );
}
