// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useRef, type KeyboardEvent } from "react";
import type { AccountStats } from "@bindings/models";
import { platformName } from "@/lib/format";
import { num, useT } from "@/i18n/index";
import { Button } from "@/ui/Button";
import { Icon, PlatformIcon } from "@/ui/icons";
import { usePopover } from "@/ui/popover";

interface Props {
  accounts: AccountStats[];
  picked: ReadonlySet<string>;
  counts: Map<string, number>;
  onToggle: (accountId: string) => void;
}

export function AccountFilter({ accounts, picked, counts, onToggle }: Props) {
  const t = useT();
  const { open, setOpen, ref, onBlur } = usePopover<HTMLSpanElement>();
  const button = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (open) ref.current?.querySelector<HTMLElement>("[role=menuitemcheckbox]")?.focus();
  }, [open, ref]);

  const keys = (e: KeyboardEvent<HTMLSpanElement>) => {
    if (!open) return;
    if (e.key === "Escape") {
      setOpen(false);
      button.current?.focus();
      return;
    }
    if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
    e.preventDefault();
    const all = [...e.currentTarget.querySelectorAll<HTMLElement>("[role=menuitemcheckbox]")];
    const i = all.indexOf(document.activeElement as HTMLElement);
    const step = e.key === "ArrowDown" ? 1 : -1;
    all[i < 0 ? (step > 0 ? 0 : all.length - 1) : (i + step + all.length) % all.length]?.focus();
  };

  const only = picked.size === 1 ? accounts.find((a) => picked.has(a.accountId)) : undefined;
  const label = picked.size === accounts.length ? t("stats.allAccounts") : only ? only.account : picked.size ? t("stats.someAccounts", { picked: picked.size, count: accounts.length }) : t("stats.noAccounts");
  return (
    <span className="menu-anchor sfilter" ref={ref} onBlur={onBlur} onKeyDown={keys}>
      <Button ref={button} aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)}>
        <span className="clip">{label}</span>
        <Icon name="down" size={16} />
      </Button>
      {open ? (
        <div className="menu" role="menu" aria-label={t("stats.filterLabel")}>
          {accounts.map((a) => (
            <button key={a.accountId} type="button" role="menuitemcheckbox" aria-checked={picked.has(a.accountId)} onClick={() => onToggle(a.accountId)}>
              <span className="sck" aria-hidden="true">
                <Icon name="check" size={12} />
              </span>
              <PlatformIcon id={a.platform} name={platformName(a.platform)} size={18} />
              <span className="grow clip">{a.account}</span>
              <span className="scount">{counts.has(a.accountId) ? num(counts.get(a.accountId)!) : t("stats.noVideos")}</span>
            </button>
          ))}
        </div>
      ) : null}
    </span>
  );
}
