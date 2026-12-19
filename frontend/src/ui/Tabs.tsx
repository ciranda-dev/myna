// SPDX-License-Identifier: AGPL-3.0-only

import type { KeyboardEvent, ReactNode } from "react";

export function TabList({ label, children, className = "tabs" }: { label: string; children: ReactNode; className?: string }) {
  const move = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key !== "ArrowRight" && e.key !== "ArrowLeft") return;
    const tabs = [...e.currentTarget.querySelectorAll<HTMLButtonElement>("[role=tab]")];
    const i = tabs.indexOf(document.activeElement as HTMLButtonElement);
    if (i < 0) return;
    e.preventDefault();
    const next = tabs[(i + (e.key === "ArrowRight" ? 1 : -1) + tabs.length) % tabs.length];
    next.focus();
    next.click();
  };
  return (
    <div className={className} role="tablist" aria-label={label} onKeyDown={move}>
      {children}
    </div>
  );
}

export function Tab({ selected, onSelect, children, className = "tab", title }: { selected: boolean; onSelect: () => void; children: ReactNode; className?: string; title?: string }) {
  return (
    <button type="button" className={className} role="tab" aria-selected={selected} tabIndex={selected ? 0 : -1} onClick={onSelect} title={title}>
      {children}
    </button>
  );
}
