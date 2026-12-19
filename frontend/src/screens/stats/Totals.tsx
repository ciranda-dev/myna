// SPDX-License-Identifier: AGPL-3.0-only

import { memo } from "react";
import { changeLine, compact, count, type Total } from "@/lib/stats";
import { useT } from "@/i18n/index";

export const Totals = memo(function Totals({ totals, several }: { totals: Total[]; several: boolean }) {
  const t = useT();
  if (!totals.length) return null;
  const change = (row: Total) => {
    if (!row.change) return row.tracked ? t("stats.firstReading") : t("stats.onPostsRead");
    const line = changeLine(row.change, row.key === "videos" ? "stats.noneNewIn" : "stats.noChangeIn");
    return row.changed < row.accounts ? t("stats.changeOfAccounts", { change: line, changed: row.changed, count: row.accounts }) : line;
  };
  return (
    <dl className="stot" aria-label={t("stats.totals")}>
      {totals.map((row) => (
        <div key={row.key}>
          <dt>
            {row.label}
            {several ? <span>{t("stats.accountsCount", { count: row.accounts })}</span> : null}
          </dt>
          <dd className="sbig" title={count(row.value)}>
            {row.value < 1e6 ? count(row.value) : compact(row.value)}
          </dd>
          <dd className={"schg" + (row.change && row.change.change > 0 ? " up" : "")}>{change(row)}</dd>
        </div>
      ))}
    </dl>
  );
});
