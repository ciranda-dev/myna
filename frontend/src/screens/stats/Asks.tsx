// SPDX-License-Identifier: AGPL-3.0-only

import { useMemo, useRef } from "react";
import type { AccountStats } from "@bindings/models";
import { asksOf, type Ask } from "@/lib/stats";
import { allowStats, reopenAllow, stopAllow, useStats } from "@/lib/statslive";
import { Button, Menu } from "@/ui/Button";
import { Icon } from "@/ui/icons";
import { useToast } from "@/ui/Toast";
import { usePopover } from "@/ui/popover";
import { list, useT, type Key } from "@/i18n/index";
import { goText } from "@/i18n/go";
import { rich } from "@/i18n/rich";

const leads: Record<string, Key> = { "youtube-analytics": "stats.leadYoutubeAnalytics" };

export function Asks({ accounts }: { accounts: AccountStats[] }) {
  const t = useT();
  const asking = useStats((s) => s.asking);
  const toast = useToast();
  const groups = useMemo(() => {
    const byKey = new Map<string, Ask[]>();
    for (const a of asksOf(accounts)) byKey.set(a.need.key, [...(byKey.get(a.need.key) ?? []), a]);
    return [...byKey.values()];
  }, [accounts]);

  if (asking) {
    const name = accounts.find((a) => a.accountId === asking.accountId)?.account ?? t("stats.thisAccount");
    const again = () => allowStats(toast, asking.accountId, asking.key);
    return asking.error ? (
      <div className="sask warn" role="alert">
        <Icon name="warn" size={18} />
        <p className="st">
          <b className="swho">{name}</b>
          <span>{asking.error}</span>
        </p>
        <span className="sacts">
          <Button size="sm" icon="retry" onClick={again}>
            {t("common.tryAgain")}
          </Button>
          <Button size="sm" variant="ghost" onClick={stopAllow}>
            {t("common.close")}
          </Button>
        </span>
      </div>
    ) : (
      <div className="sask" role="status">
        <i className="swait pulse" aria-hidden="true" />
        <p className="st">
          <b>{t("stats.finishInBrowser")}</b>
          <span>{rich(t("stats.openedPage", { name }), { who: (s) => <span className="swho">{s}</span> })}</span>
        </p>
        <span className="sacts">
          <Button size="sm" icon="out" onClick={() => reopenAllow(toast)}>
            {t("stats.openPageAgain")}
          </Button>
          <Button size="sm" variant="ghost" onClick={stopAllow}>
            {t("common.cancel")}
          </Button>
        </span>
      </div>
    );
  }
  return (
    <>
      {groups.map((asks) => (
        <Group key={asks[0].need.key} asks={asks} />
      ))}
    </>
  );
}

function Group({ asks }: { asks: Ask[] }) {
  const t = useT();
  const toast = useToast();
  const { open, setOpen, ref, onBlur } = usePopover<HTMLSpanElement>();
  const button = useRef<HTMLButtonElement>(null);
  const { need } = asks[0];
  const text = goText(need.text);
  const first = text.match(/^.*?[.!?](?=\s|$)/)?.[0] ?? text;
  const allow = (a: Ask) => allowStats(toast, a.accountId, a.need.key);
  return (
    <div className="sask">
      <Icon name="info" size={18} />
      <p className="st">
        <b>{t("stats.askFor", { need: leads[need.key] ? t(leads[need.key]) : first.replace(/[.!?]$/, ""), accounts: list(asks.map((a) => a.account)) })}</b>
        <span>{text.slice(first.length).trim()}</span>
      </p>
      {asks.length === 1 ? (
        <Button size="sm" icon="out" onClick={() => allow(asks[0])}>
          {goText(need.label)}
        </Button>
      ) : (
        <span className="menu-anchor sacts" ref={ref} onBlur={onBlur}>
          <Button ref={button} size="sm" aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)}>
            {goText(need.label)}
            <Icon name="down" size={16} />
          </Button>
          {open ? (
            <Menu
              items={asks.map((a) => ({ label: a.account, icon: "out", onSelect: () => allow(a) }))}
              onDone={() => {
                setOpen(false);
                button.current?.focus();
              }}
            />
          ) : null}
        </span>
      )}
    </div>
  );
}
