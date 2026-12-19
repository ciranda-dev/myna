// SPDX-License-Identifier: AGPL-3.0-only

import { useState } from "react";
import * as AccountService from "@bindings/accountservice";
import type { Identity } from "@bindings/models";
import { setIdentity } from "@/lib/live";
import { useNav } from "@/lib/route";
import { errorToast } from "@/lib/errors";
import { Button } from "@/ui/Button";
import { Dialog } from "@/ui/Dialog";
import { Note } from "@/ui/Bits";
import { useToast } from "@/ui/Toast";
import { useT } from "@/i18n/index";

export function LogOut({ identity, onClose }: { identity: Identity; onClose: () => void }) {
  const t = useT();
  const { go } = useNav();
  const toast = useToast();
  const [busy, setBusy] = useState(false);
  const unsaved = identity.words !== "checked";
  const run = async () => {
    setBusy(true);
    try {
      await AccountService.LogOut();
      localStorage.removeItem("myna.draft.v1");
      setIdentity(null);
    } catch (err) {
      toast(errorToast(err));
      setBusy(false);
    }
  };
  return (
    <Dialog label={t("settings.logOut")} onClose={onClose} alert>
      <h2>{t("settings.logOutTitle")}</h2>
      <p className="muted">{t("settings.logOutBody")}</p>
      {unsaved ? <Note tone="err">{t("settings.logOutUnsaved")}</Note> : null}
      <div className="acts">
        {unsaved ? (
          <Button variant="primary" data-autofocus onClick={() => { onClose(); go({ to: "settings", page: "recovery" }); }}>
            {t("settings.saveWordsFirst")}
          </Button>
        ) : (
          <Button onClick={onClose} data-autofocus>
            {t("settings.stayLoggedIn")}
          </Button>
        )}
        <Button variant="danger" busy={busy} onClick={run}>
          {t("settings.logOut")}
        </Button>
      </div>
    </Dialog>
  );
}
