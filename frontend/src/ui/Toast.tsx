// SPDX-License-Identifier: AGPL-3.0-only

import { createContext, useCallback, useContext, useMemo, useRef, useState, type ReactNode } from "react";
import { useT } from "@/i18n/index";
import { Clipboard } from "@wailsio/runtime";
import { Button } from "@/ui/Button";
import { Icon } from "@/ui/icons";

export interface ToastInput {
  text: string;
  error?: boolean;
  undo?: () => void;
  action?: { label: string; run: () => void };
  lines?: [string, string][];
  details?: string;
}

interface Shown extends ToastInput {
  id: number;
}

const Ctx = createContext<(t: ToastInput) => void>(() => {});

export const useToast = () => useContext(Ctx);

export function Toasts({ children }: { children: ReactNode }) {
  const tr = useT();
  const [list, setList] = useState<Shown[]>([]);
  const next = useRef(0);
  const dismiss = useCallback((id: number) => setList((l) => l.filter((t) => t.id !== id)), []);
  const show = useCallback(
    (t: ToastInput) => {
      const id = ++next.current;
      setList((l) => [...l.slice(-2), { ...t, id }]);
      if (!t.lines?.length) setTimeout(() => dismiss(id), t.action ? 10000 : t.undo || t.details ? 6000 : 3200);
    },
    [dismiss],
  );
  const value = useMemo(() => show, [show]);
  return (
    <Ctx.Provider value={value}>
      {children}
      <div className="toasts" role="status" aria-live="polite">
        {list.map((t) =>
          t.lines?.length ? (
            <div className="toast result" key={t.id}>
              <div className="row">
                <Icon name="info" size={18} />
                <b className="grow">{t.text}</b>
                {t.undo ? (
                  <Button size="sm" onClick={() => { dismiss(t.id); t.undo?.(); }}>
                    {tr("common.undo")}
                  </Button>
                ) : null}
                <Button size="sm" variant="ghost" onClick={() => dismiss(t.id)}>
                  {tr("common.dismiss")}
                </Button>
              </div>
              <ul>
                {t.lines.slice(0, 5).map(([who, why], i) => (
                  <li key={i}>
                    <b>{who}</b> <span className="muted">{why}</span>
                  </li>
                ))}
                {t.lines.length > 5 ? <li className="muted">{tr("common.andMore", { count: t.lines.length - 5 })}</li> : null}
              </ul>
            </div>
          ) : (
            <div className={"toast" + (t.error ? " err" : "")} key={t.id}>
              <Icon name={t.error ? "warn" : "check"} size={18} />
              <span>{t.text}</span>
              {t.details ? (
                <Button size="sm" icon="copy" onClick={() => Clipboard.SetText(t.details ?? "").then(() => dismiss(t.id))}>
                  {tr("common.copyDetails")}
                </Button>
              ) : null}
              {t.undo ? (
                <Button size="sm" onClick={() => { dismiss(t.id); t.undo?.(); }}>
                  {tr("common.undo")}
                </Button>
              ) : null}
              {t.action ? (
                <Button size="sm" variant="primary" onClick={() => { dismiss(t.id); t.action?.run(); }}>
                  {t.action.label}
                </Button>
              ) : null}
            </div>
          ),
        )}
      </div>
    </Ctx.Provider>
  );
}
