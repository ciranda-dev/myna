// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from "react";
import { Events } from "@wailsio/runtime";
import * as UpdateService from "@bindings/updateservice";
import type { UpdateStatus } from "@bindings/models";
import { goText } from "@/i18n/go";

// useUpdate follows where the update stands: the status once, then every change Myna sends as "update".
export function useUpdate(): [UpdateStatus | null, boolean] {
  const [st, setSt] = useState<UpdateStatus | null>(null);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let live = true;
    UpdateService.Status()
      .then((s) => live && setSt((cur) => cur ?? s))
      .catch(() => live && setFailed(true));
    const off = Events.On("update", (e) => {
      if (!e.data) return;
      setSt(e.data as UpdateStatus);
      setFailed(false);
    });
    return () => {
      live = false;
      off();
    };
  }, []);
  return [st, failed];
}

export const checkForUpdates = () => UpdateService.Check();
export const restartToUpdate = () => UpdateService.Restart();

// afterRestart is the toast a Restart click needs: why it waits, or why it failed.
export const afterRestart = (st: UpdateStatus) => (st.error ? { text: goText(st.error), error: true } : st.state === "waiting" ? { text: goText(st.text) } : null);
