// SPDX-License-Identifier: AGPL-3.0-only

import { useState, type FormEvent } from "react";
import { Browser } from "@wailsio/runtime";
import * as PlatformService from "@bindings/platformservice";
import type { PlatformInfo } from "@bindings/models";
import { refreshAccounts } from "@/lib/live";
import { toAppError } from "@/lib/errors";
import { Button } from "@/ui/Button";
import { Note } from "@/ui/Bits";
import { Dialog } from "@/ui/Dialog";
import { Field, Input } from "@/ui/Field";
import { PlatformIcon } from "@/ui/icons";
import { useToast } from "@/ui/Toast";
import { goText } from "@/i18n/go";
import { useT } from "@/i18n/index";

export function SignIn({ p, onClose }: { p: PlatformInfo; onClose: () => void }) {
  const t = useT();
  const toast = useToast();
  const [id, setId] = useState("");
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [idText, passwordText] = p.signIn ?? [];
  const idLabel = idText ? goText(idText) : t("settings.signInName");
  const passwordLabel = passwordText ? goText(passwordText) : t("settings.signInPassword");
  const site = new URL(p.setupUrl).hostname;
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (!id.trim() || !password.trim()) return setError(t("settings.signInMissing", { id: idLabel.toLowerCase(), password: passwordLabel.toLowerCase() }));
    setBusy(true);
    setError("");
    try {
      const a = await PlatformService.SignIn(p.id, id.trim(), password.trim());
      await refreshAccounts();
      toast({ text: t("settings.connected", { name: a?.name ?? p.name }) });
      onClose();
    } catch (err) {
      setError(toAppError(err).message);
      setBusy(false);
    }
  };
  return (
    <Dialog label={t("settings.connect", { name: p.name })} onClose={onClose} kind="center" closeButton>
      <PlatformIcon id={p.id} name={p.name} size={56} />
      <h2>{t("settings.connect", { name: p.name })}</h2>
      <form className="col signin" onSubmit={submit}>
        <ol className="guide">
          {(p.setup ?? []).map((s, i) => (
            <li key={i}>{goText(s)}</li>
          ))}
          <li className="nomark">
            <button type="button" className="link small" onClick={() => Browser.OpenURL(p.setupUrl)}>
              {t("settings.openSite", { site })}
            </button>
          </li>
        </ol>
        <div className="two">
          <Field label={idLabel} htmlFor={"si-id" + p.id}>
            <Input id={"si-id" + p.id} data-autofocus autoComplete="username" autoCapitalize="off" spellCheck={false} value={id} onChange={(e) => setId(e.target.value)} />
          </Field>
          <Field label={passwordLabel} htmlFor={"si-pw" + p.id}>
            <Input id={"si-pw" + p.id} type="password" autoComplete="off" value={password} onChange={(e) => setPassword(e.target.value)} />
          </Field>
        </div>
        {error ? <Note tone="err">{error}</Note> : null}
        <Button type="submit" variant="primary" size="xl" wide busy={busy}>
          {t("settings.connect", { name: p.name })}
        </Button>
      </form>
    </Dialog>
  );
}
