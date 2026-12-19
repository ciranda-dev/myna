// SPDX-License-Identifier: AGPL-3.0-only

import { useCallback, useEffect, useMemo, useState } from "react";
import { Events } from "@wailsio/runtime";
import * as AppService from "@bindings/appservice";
import * as PlatformService from "@bindings/platformservice";
import * as PostService from "@bindings/postservice";
import type { Identity, UpdateStatus } from "@bindings/models";
import { loadIdentity, retryLive, startLive, useLive } from "@/lib/live";
import { NavContext, type Route } from "@/lib/route";
import { loadLock, startGuard, takeHeld, useGuard, type Held } from "@/lib/guard";
import { screenOn } from "@/lib/lock";
import { errorToast } from "@/lib/errors";
import { afterRestart, restartToUpdate } from "@/lib/updatelive";
import { Boundary } from "@/ui/Boundary";
import { Toasts, useToast } from "@/ui/Toast";
import { Mark } from "@/ui/icons";
import { Welcome } from "@/screens/welcome/Welcome";
import { AccountGate } from "@/screens/welcome/Waiting";
import { Shell, ShellSkeleton } from "@/screens/shell/Shell";
import { LoadError } from "@/ui/Bits";
import { Tour } from "@/screens/shell/Tour";
import { Posts } from "@/screens/posts/Posts";
import { Stats } from "@/screens/stats/Stats";
import { Compose } from "@/screens/compose/Compose";
import { Settings } from "@/screens/settings/Settings";
import { Palette } from "@/screens/shell/Palette";
import { LockScreen } from "@/screens/lock/LockScreen";
import { LockAsks } from "@/screens/lock/LockAsks";
import { Launch, Quit } from "@/screens/scenes/Scenes";
import { kindsOff } from "@/lib/notifications";
import { setPref } from "@/lib/prefs";
import { startTheme } from "@/lib/theme";
import { onLanguage, useT } from "@/i18n/index";
import { goText, goWords } from "@/i18n/go";

const os = navigator.userAgent.includes("Mac") ? "mac" : "other";

export default function App() {
  const t = useT();
  const identity = useLive((s) => s.identity);
  const failed = useLive((s) => s.load.identity === "error");
  const veiled = useGuard((s) => screenOn(s.privacy, s.front));
  useEffect(() => {
    loadIdentity();
    return startGuard();
  }, []);
  useEffect(() => startTheme((light) => void AppService.SetLight(light).catch(() => {})), []);
  useEffect(() => {
    const tell = () => void AppService.SetWords(goWords()).catch((err) => console.error("myna: the tray and notifications keep their language", err));
    tell();
    return onLanguage(tell);
  }, []);
  return (
    <div className="win" id="win" data-os={os} data-private={veiled || undefined} data-file-drop-target>
      <Toasts>
        <Boundary>{identity === undefined ? failed ? <div className="boundary"><LoadError what={t("app.yourAccount")} onRetry={retryLive}>{t("app.accountUnreadable")}</LoadError></div> : <ShellSkeleton /> : identity ? <LockGate identity={identity} /> : <Welcome />}</Boundary>
        <Quit />
      </Toasts>
      <Launch />
    </div>
  );
}

function LockGate({ identity }: { identity: Identity }) {
  const t = useT();
  const lock = useGuard((s) => s.lock);
  if (lock === undefined) return <ShellSkeleton />;
  if (lock === null) return <div className="boundary"><LoadError what={t("app.theLock")} onRetry={loadLock}>{t("app.lockUnreadable")}</LoadError></div>;
  if (lock.locked) return <LockScreen lock={lock} />;
  return <AccountGate identity={identity}><Signed identity={identity} /></AccountGate>;
}

function Signed({ identity }: { identity: Identity }) {
  const t = useT();
  const [route, setRoute] = useState<Route>({ to: "posts", view: "all" });
  const [dragging, setDragging] = useState(false);
  const [palette, setPalette] = useState(false);
  const [tour, setTour] = useState(false);
  const toast = useToast();
  useEffect(() => startLive(), []);

  useEffect(() => {
    PlatformService.SetNotificationsOff(kindsOff()).catch((err) => toast(errorToast(err)));
  }, [toast]);

  useEffect(() => {
    let last = "";
    return Events.On("update", (e) => {
      const st = e.data as UpdateStatus | null;
      if (st?.state === "ready" && last !== "ready" && !st.error) {
        const restart = () =>
          restartToUpdate().then(
            (s) => {
              const t = afterRestart(s);
              if (t) toast(t);
            },
            (err) => toast(errorToast(err)),
          );
        toast({ text: goText(st.text), action: { label: t("app.restart"), run: restart } });
      }
      last = st?.state ?? last;
    });
  }, [toast]);

  const open = useCallback(
    async (name: Held["name"], data?: unknown) => {
      if (name === "compose") return setRoute({ to: "compose" });
      if (name === "navigate") return data ? setRoute(data as Route) : undefined;
      setDragging(false);
      const paths = (data as string[] | null) ?? [];
      if (!paths.length) return;
      setRoute({ to: "compose", pending: paths.length });
      try {
        setRoute({ to: "compose", media: (await PostService.MediaInfo(paths)) ?? [] });
      } catch (err) {
        setRoute({ to: "compose" });
        toast(errorToast(err));
      }
    },
    [toast],
  );

  useEffect(() => {
    const held = takeHeld();
    if (held?.say) toast({ text: held.say });
    if (held) open(held.name, held.data);
    const offs = [Events.On("compose", () => open("compose")), Events.On("navigate", (e) => open("navigate", e.data)), Events.On("files", (e) => open("files", e.data))];
    return () => offs.forEach((off) => off());
  }, [open, toast]);

  useEffect(() => {
    let depth = 0;
    const files = (e: DragEvent) => !!e.dataTransfer && [...e.dataTransfer.types].includes("Files");
    const enter = (e: DragEvent) => {
      if (!files(e)) return;
      depth++;
      setDragging(true);
    };
    const leave = (e: DragEvent) => {
      if (files(e) && --depth <= 0) {
        depth = 0;
        setDragging(false);
      }
    };
    const over = (e: DragEvent) => files(e) && e.preventDefault();
    const drop = (e: DragEvent) => {
      e.preventDefault();
      depth = 0;
      setDragging(false);
    };
    window.addEventListener("dragenter", enter);
    window.addEventListener("dragleave", leave);
    window.addEventListener("dragover", over);
    window.addEventListener("drop", drop);
    return () => {
      window.removeEventListener("dragenter", enter);
      window.removeEventListener("dragleave", leave);
      window.removeEventListener("dragover", over);
      window.removeEventListener("drop", drop);
    };
  }, []);

  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if (!(e.metaKey || e.ctrlKey) || e.altKey) return;
      const k = e.key.toLowerCase();
      if (k === "k" && !e.shiftKey) {
        e.preventDefault();
        setPalette((p) => !p);
      } else if (k === "n" && !e.shiftKey) {
        e.preventDefault();
        setRoute({ to: "compose" });
      } else if (k === "," && !e.shiftKey) {
        e.preventDefault();
        setRoute({ to: "settings", page: "profile" });
      } else if (k === "d" && e.shiftKey) {
        e.preventDefault();
        setPref("dense", localStorage.getItem("myna.dense") === "1" ? "0" : "1");
      }
    };
    const palette = () => setPalette(true);
    const tour = () => setTour(true);
    window.addEventListener("keydown", key);
    window.addEventListener("myna-palette", palette);
    window.addEventListener("myna-tour", tour);
    return () => {
      window.removeEventListener("keydown", key);
      window.removeEventListener("myna-palette", palette);
      window.removeEventListener("myna-tour", tour);
    };
  }, []);

  const nav = useMemo(() => ({ route, go: setRoute }), [route]);
  const screen = route.to === "settings" ? "settings" : route.to;
  return (
    <NavContext.Provider value={nav}>
      <Boundary resetKey={screen}>
        {route.to === "settings" ? (
          <Settings page={route.page} identity={identity} />
        ) : (
          <Shell identity={identity}>{route.to === "posts" ? <Posts /> : route.to === "stats" ? <Stats /> : <Compose />}</Shell>
        )}
      </Boundary>
      {(tour || !identity.tourDone) && route.to === "posts" ? <Tour onDone={() => setTour(false)} /> : null}
      {palette ? <Palette onClose={() => setPalette(false)} /> : null}
      <LockAsks />
      {dragging ? (
        <div className="dropover" aria-live="polite">
          <div className="dz">
            <Mark size={72} />
            <h2>{t("app.dropTitle")}</h2>
            <span className="muted">{t("app.dropBody")}</span>
          </div>
        </div>
      ) : null}
    </NavContext.Provider>
  );
}
