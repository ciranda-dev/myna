// SPDX-License-Identifier: AGPL-3.0-only

import { memo, type CSSProperties } from "react";
import { compact, niceMax, tickLabel, ticks, type Series } from "@/lib/stats";
import { seriesColor } from "@/screens/stats/palette";
import { dateTime, useT } from "@/i18n/index";

const w = 1000;
const h = 200;
const colorOf = (i: number) => ({ "--c": seriesColor(i) }) as CSSProperties;
const dayOf = (at: number) => dateTime(new Date(at), { month: "short", day: "numeric" });

export const ViewsChart = memo(function ViewsChart({ series }: { series: Series[] }) {
  const t = useT();
  if (!series.length) return null;
  const all = series.flatMap((s) => s.points);
  const from = Math.min(...all.map((p) => p.at));
  const span = Math.max(...all.map((p) => p.at)) - from;
  const peak = Math.max(...all.map((p) => p.value));
  const max = Math.min(niceMax(peak), 4 * niceMax(peak / 4));
  const x = (at: number) => Math.round(((at - from) / span) * w * 10) / 10;
  const y = (value: number) => Math.min(h - 1.5, Math.round((h - (value / max) * h) * 10) / 10);
  const days = Array.from({ length: 5 }, (_, i) => dayOf(from + (span / 4) * i)).filter((d, i, list) => d !== list[i - 1]);
  return (
    <section className="schart" aria-label={t("stats.viewsOverTime")}>
      <header className="schead">
        <h2>{t("stats.viewsOverTime")}</h2>
        <ul className="sleg">
          {series.map((s, i) => (
            <li key={s.accountId} style={colorOf(i)}>
              <i aria-hidden="true" />
              <span className="clip">{s.account}</span>
              <b>{compact(s.points[s.points.length - 1].value)}</b>
            </li>
          ))}
        </ul>
      </header>
      {span ? (
        <div className="sgraph">
          <div className="syax" aria-hidden="true">
            {ticks(max).map((tick) => (
              <span key={tick}>{tickLabel(tick, max)}</span>
            ))}
          </div>
          <div className="splot">
            <svg viewBox={`0 0 ${w} ${h}`} preserveAspectRatio="none" role="img" aria-label={t("stats.chartLabel", { accounts: series.map((s) => s.account).join(", "), from: dayOf(from), to: dayOf(from + span) })}>
              {ticks(max).map((tick) => (
                <line key={tick} x1={0} x2={w} y1={h - (tick / max) * h} y2={h - (tick / max) * h} />
              ))}
              {series.map((s, i) => (
                <polyline key={s.accountId} style={colorOf(i)} points={s.points.map((p) => x(p.at) + "," + y(p.value)).join(" ")} />
              ))}
            </svg>
            {series.map((s, i) => {
              const last = s.points[s.points.length - 1];
              return <i key={s.accountId} aria-hidden="true" style={{ ...colorOf(i), left: x(last.at) / 10 + "%", top: y(last.value) / 2 + "%" }} />;
            })}
          </div>
          <div className="sxax" aria-hidden="true">
            {days.map((d) => (
              <span key={d}>{d}</span>
            ))}
          </div>
        </div>
      ) : (
        <p className="scalm">{t("stats.chartCalm")}</p>
      )}
    </section>
  );
});
