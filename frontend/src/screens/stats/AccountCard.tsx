// SPDX-License-Identifier: AGPL-3.0-only

import { memo, useMemo, type CSSProperties } from "react";
import type { AccountStats } from "@bindings/models";
import { platformName } from "@/lib/format";
import { changeLine, changeSince, compact, count, countsPosts, plusCount, readAgo, shortNote, sourceShares, sparkPoints, trendOf, viewsFromPosts, type Change, type SourceShare } from "@/lib/stats";
import { everyAccount, refreshStats, useStats } from "@/lib/statslive";
import { Avatar } from "@/ui/Avatar";
import { IconButton } from "@/ui/Button";
import { Icon } from "@/ui/icons";
import { useToast } from "@/ui/Toast";
import { seriesColor } from "@/screens/stats/palette";
import { num, useLang, useT, type Key } from "@/i18n/index";
import { goText } from "@/i18n/go";

type Word = "views" | "followers" | "subscribers";

const changes: Record<Word, Key> = { views: "stats.viewsChange", followers: "stats.followersChange", subscribers: "stats.subscribersChange" };

export const AccountCard = memo(function AccountCard({ stats: a, postViews, photo, color }: { stats: AccountStats; postViews?: number; photo?: string; color?: string }) {
  const t = useT();
  const lang = useLang();
  const busy = useStats((s) => s.busy.includes(a.accountId) || s.busy.includes(everyAccount));
  const toast = useToast();
  const trend = useMemo(() => trendOf(a.history ?? [], a.gives ?? []), [a.history, a.gives]);
  const week = useMemo(() => (trend ? changeSince(a.history ?? [], (p) => p[trend.key]) : null), [a.history, trend]);
  // sourceShares translates the source names
  const shares = useMemo(() => sourceShares(a.sources ?? []), [a.sources, lang]);
  const name = platformName(a.platform);
  const gives = a.gives ?? [];
  const youtube = a.platform === "youtube";
  const note = shortNote(a);
  return (
    <article className="sacc" aria-label={name + " · " + a.account}>
      <header className="shead">
        <Avatar name={a.account} id={a.accountId} photo={photo} platform={a.platform} platformName={name} size={40} />
        <span className="who">
          <b className="clip">{a.account}</b>
          <span className="clip">{name}</span>
        </span>
        <IconButton icon="sync" label={busy ? t("stats.readingAccount", { account: a.account }) : t("stats.refreshAccount", { account: a.account })} title={t("stats.refreshAccountTitle", { account: a.account, read: readAgo(a.at) })} small quiet className={busy ? "busy" : undefined} aria-busy={busy || undefined} onClick={() => refreshStats(toast, a.accountId)} />
      </header>
      {a.at ? (
        <dl className="snums">
          {gives.includes("followers") ? <Figure label={youtube ? t("stats.subscribers") : t("stats.followers")} value={a.totals.followers} about={a.totals.hidden} /> : null}
          {gives.includes("totalViews") ? <Figure label={t("stats.views")} value={a.totals.views} /> : viewsFromPosts(a) && postViews !== undefined ? <Figure label={t("stats.views")} value={postViews} title={t("stats.viewsOnPosts", { count: Math.round(postViews) })} /> : null}
          <Figure label={countsPosts(a.platform) ? t("stats.posts") : t("stats.videos")} value={a.totals.videos} />
        </dl>
      ) : gives.length || !note ? (
        <p className="sfine">{t("stats.notReadYet")}</p>
      ) : null}
      {trend && week ? <Spark values={trend.values} week={week} word={trend.key === "views" ? "views" : youtube ? "subscribers" : "followers"} color={trend.key === "views" ? color : undefined} /> : null}
      {shares.length ? <Sources shares={shares} /> : null}
      {a.problem ? (
        <p className="sfine warn" title={goText(a.problem)}>
          <Icon name="warn" size={14} />
          <span>{goText(a.problem)}</span>
        </p>
      ) : null}
      {note ? (
        <p className="sfine" title={note}>
          <span>{note}</span>
        </p>
      ) : null}
    </article>
  );
});

function Figure({ label, value, about, title }: { label: string; value: number; about?: boolean; title?: string }) {
  const t = useT();
  return (
    <div>
      <dt>{label}</dt>
      <dd title={about ? t("stats.hiddenSubscribers") : (title ?? count(value))}>{(about ? "~" : "") + compact(value)}</dd>
    </div>
  );
}

function Spark({ values, week, word, color }: { values: number[]; week: Change; word: Word; color?: string }) {
  const t = useT();
  const w = 72;
  const h = 28;
  const points = sparkPoints(values, w, h, 3);
  const line = points.map((p) => p.join(",")).join(" ");
  const last = points[points.length - 1];
  return (
    <p className="spark" style={color ? ({ "--c": color } as CSSProperties) : undefined}>
      <svg width={w} height={h} viewBox={`0 0 ${w} ${h}`} aria-hidden="true">
        <polygon points={`${points[0][0]},${h} ${line} ${last[0]},${h}`} />
        <polyline points={line} />
        <circle cx={last[0]} cy={last[1]} r={2.5} />
      </svg>
      <span className={"clip" + (week.change > 0 ? " up" : "")}>{week.change ? t("stats.changeIn", { change: t(changes[word], { count: week.change, change: plusCount(week.change) }), count: week.days }) : changeLine(week)}</span>
    </p>
  );
}

function Sources({ shares }: { shares: SourceShare[] }) {
  const t = useT();
  const pct = (s: SourceShare) => num(s.share, { style: "percent" });
  return (
    <div className="ssrc">
      <span className="clip">
        {t("stats.mostViewsFrom", { source: shares[0].name, pct: pct(shares[0]) })}
      </span>
      <ul aria-label={t("stats.sourcesLabel")}>
        {shares.map((s, i) => (
          <li key={s.name} title={t("stats.sourceTitle", { name: s.name, pct: pct(s), count: Math.round(s.views) })} style={{ flexGrow: s.share, "--c": i < 5 ? seriesColor(i) : "var(--text-4)" } as CSSProperties}>
            <span className="sr">
              {s.name} {pct(s)}
            </span>
          </li>
        ))}
      </ul>
    </div>
  );
}
