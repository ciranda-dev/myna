// SPDX-License-Identifier: AGPL-3.0-only

import { useMemo } from "react";
import type { TagStats, VideoStats } from "@bindings/models";
import { zoneLine } from "@/lib/format";
import { bestHour, byHour, compact, count, hourLabel, type Gives } from "@/lib/stats";
import { EmptyState } from "@/ui/Bits";
import { useT } from "@/i18n/index";

export function Tags({ tags }: { tags: TagStats[] }) {
  const t = useT();
  const sorted = useMemo(() => tags.toSorted((a, b) => b.averageViews - a.averageViews), [tags]);
  const top = sorted[0]?.averageViews ?? 0;
  if (!sorted.length) {
    return (
      <EmptyState icon="chart" title={t("stats.noTaggedTitle")}>
        <p>{t("stats.noTaggedBody")}</p>
      </EmptyState>
    );
  }
  return (
    <table className="stable stags">
      <colgroup>
        <col />
        <col className="cn" />
        <col className="cn" />
        <col className="cw" />
      </colgroup>
      <thead>
        <tr>
          <th scope="col">{t("stats.tag")}</th>
          <th scope="col" className="n">{t("stats.videos")}</th>
          <th scope="col" className="n">{t("stats.views")}</th>
          <th scope="col" className="n" aria-sort="descending">{t("stats.averageViews")}</th>
        </tr>
      </thead>
      <tbody>
        {sorted.map((g) => (
          <tr key={g.tag}>
            <td>
              <span className="chipp">{g.tag}</span>
            </td>
            <td className="n">{count(g.videos)}</td>
            <td className="n">{count(g.views)}</td>
            <td className="n vviews">
              {count(g.averageViews)}
              {top ? <i aria-hidden="true" style={{ width: Math.max(2, (g.averageViews / top) * 100) + "%" }} /> : null}
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

export function Hours({ videos, gives }: { videos: VideoStats[]; gives: Gives }) {
  const t = useT();
  const slots = useMemo(() => byHour(videos, gives), [videos, gives]);
  const best = bestHour(slots);
  if (!best) {
    return (
      <EmptyState icon="clock" title={t("stats.noHoursTitle")}>
        <p>{t("stats.noHoursBody")}</p>
      </EmptyState>
    );
  }
  const thin = slots.some((s) => s.videos === 1);
  const line = t("stats.bestHour", { hour: hourLabel(best.hour), average: count(best.average), count: best.videos });
  return (
    <div className="shours">
      <p>
        <b>{line}</b> <span className="muted">{t("stats.hoursIn", { zone: zoneLine() }) + (thin ? " " + t("stats.paleBar") : "")}</span>
      </p>
      <ol className="hbars" aria-label={t("stats.hoursLabel")}>
        {slots.map((s) => (
          <li key={s.hour} className={s === best ? "best" : s.videos === 1 ? "thin" : undefined} title={s.videos ? t("stats.hourTitle", { hour: hourLabel(s.hour), count: s.videos, average: count(s.average) }) : t("stats.hourEmptyTitle", { hour: hourLabel(s.hour) })}>
            <span className="hv">{s.videos ? compact(Math.round(s.average)) : ""}</span>
            <span className="hb" aria-hidden="true">
              <i style={{ height: s.videos ? Math.max(3, (s.average / best.average) * 100) + "%" : 0 }} />
            </span>
            <span className="hh">{String(s.hour).padStart(2, "0")}</span>
            <span className="sr">{s.videos ? t("stats.hourSr", { count: s.videos, average: count(s.average) }) : t("stats.hourSrEmpty")}</span>
          </li>
        ))}
      </ol>
    </div>
  );
}
