// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useRef, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { IconButton } from "@/ui/Button";
import { useT } from "@/i18n/index";

interface DialogProps {
  label: string;
  onClose: () => void;
  kind?: "plain" | "wide" | "center";
  alert?: boolean;
  closeButton?: boolean;
  className?: string;
  children: ReactNode;
}

export function Dialog({ label, onClose, kind = "plain", alert, closeButton, className = "", children }: DialogProps) {
  const t = useT();
  const ref = useRef<HTMLDivElement>(null);
  const close = useRef(onClose);
  close.current = onClose;
  useEffect(() => {
    const before = document.activeElement as HTMLElement | null;
    const box = ref.current;
    const first = box?.querySelector<HTMLElement>("[data-autofocus]") ?? box?.querySelector<HTMLElement>("input, select, textarea, button");
    first?.focus();
    const key = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        close.current();
        return;
      }
      if (e.key !== "Tab" || !box) return;
      const all = [...box.querySelectorAll<HTMLElement>("button:not([disabled]), input:not([disabled]), select, textarea, a[href], [tabindex='0']")];
      if (!all.length) return;
      const i = all.indexOf(document.activeElement as HTMLElement);
      if (e.shiftKey && i <= 0) {
        e.preventDefault();
        all[all.length - 1].focus();
      } else if (!e.shiftKey && i === all.length - 1) {
        e.preventDefault();
        all[0].focus();
      }
    };
    document.addEventListener("keydown", key, true);
    return () => {
      document.removeEventListener("keydown", key, true);
      before?.focus?.();
    };
  }, []);
  const root = document.getElementById("win") ?? document.body;
  return createPortal(
    <div className="scrim" onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <div ref={ref} className={["dialog", kind !== "plain" && kind, className].filter(Boolean).join(" ")} role={alert ? "alertdialog" : "dialog"} aria-modal="true" aria-label={label}>
        {closeButton ? <IconButton icon="x" label={t("common.close")} small quiet className="x" onClick={onClose} /> : null}
        {children}
      </div>
    </div>,
    root,
  );
}
