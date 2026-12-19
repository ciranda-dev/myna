// SPDX-License-Identifier: AGPL-3.0-only

import { useCallback, useEffect, useMemo, useState } from "react";
import { Events } from "@wailsio/runtime";
import { useLive } from "@/lib/live";
import { useNav } from "@/lib/route";
import { accountsWithVideos, givesOf, postViews, readAgo, tagsOf, totalsOf, viewSeries } from "@/lib/stats";
import { everyAccount, loadStats, refreshStats, retryStats, useStats } from "@/lib/statslive";
import { Button } from "@/ui/Button";
import { EmptyState, LoadError, Skeleton, SkeletonRows, skelWidth } from "@/ui/Bits";
import { Tab, TabList } from "@/ui/Tabs";
import { useToast } from "@/ui/Toast";
import { useNow } from "@/screens/devices/clock";
import { AccountCard } from "@/screens/stats/AccountCard";
import { AccountFilter } from "@/screens/stats/AccountFilter";
import { Asks } from "@/screens/stats/Asks";
import { Hours, Tags } from "@/screens/stats/Breakdowns";
import { seriesColor } from "@/screens/stats/palette";
import { Totals } from "@/screens/stats/Totals";
import { Videos } from "@/screens/stats/Videos";
import { ViewsChart } from "@/screens/stats/ViewsChart";
import { num, useLang, useT } from "@/i18n/index";

type View = "videos" | "tags" | "hours";

const none: never[] = [];

export function Stats() {
  const t = useT();
  const lang = useLang();
  const { go } = useNav();
  const stats = useStats((s) => s.stats);
  const load = useStats((s) => s.load);
  const busy = useStats((s) => s.busy.includes(everyAccount));
  const known = useLive((s) => s.accounts);
  const toast = useToast();
  const [view, setView] = useState<View>("videos");
  const [chosen, setChosen] = useState<string[] | null>(null);

  useEffect(() => {
    loadStats();
    return Events.On("stats", () => {
      loadStats();
    });
  }, []);

  const accounts = stats?.accounts ?? none;
  const videos = stats?.videos ?? none;
  const gives = useMemo(() => givesOf(accounts), [accounts]);
  const photos = useMemo(() => new Map(known.map((a) => [a.id, a.photo])), [known]);
  // totalsOf translates its labels
  const totals = useMemo(() => totalsOf(accounts, videos), [accounts, videos, lang]);
  const posted = useMemo(() => postViews(videos), [videos]);
  const series = useMemo(() => viewSeries(accounts), [accounts]);
  const colors = useMemo(() => new Map(series.map((s, i) => [s.accountId, seriesColor(i)])), [series]);
  const counts = useMemo(() => {
    const out = new Map<string, number>();
    for (const v of videos) out.set(v.accountId, (out.get(v.accountId) ?? 0) + 1);
    return out;
  }, [videos]);
  const picked = useMemo(() => new Set(chosen?.filter((id) => gives.has(id)) ?? accountsWithVideos(accounts, videos)), [chosen, gives, accounts, videos]);
  const shownAccounts = useMemo(() => accounts.filter((a) => picked.has(a.accountId)), [accounts, picked]);
  const shownVideos = useMemo(() => videos.filter((v) => picked.has(v.accountId)), [videos, picked]);
  const tags = useMemo(() => tagsOf(shownVideos), [shownVideos]);
  const tagged = useMemo(() => videos.some((v) => v.tags?.length), [videos]);
  const timed = useMemo(() => videos.some((v) => v.publishedAt), [videos]);
  const now = (view === "tags" && !tagged) || (view === "hours" && !timed) ? "videos" : view;

  const toggle = useCallback(
    (id: string) => {
      const next = new Set(picked);
      if (!next.delete(id)) next.add(id);
      setChosen([...next]);
    },
    [picked],
  );

  return (
    <>
      <div className="head drag">
        <div className="ht">
          <h1 className="clip stitle">{t("stats.title")}</h1>
          <span className="sub clip">{stats ? <ReadAgo at={stats.at} /> : load === "error" ? t("stats.couldNotLoad") : <Skeleton w={140} h={14} />}</span>
        </div>
        <div className="cluster nodrag">
          <Button size="lg" icon={busy ? undefined : "sync"} busy={busy} disabled={!stats || !accounts.length} onClick={() => refreshStats(toast)}>
            {busy ? t("stats.reading") : t("stats.refresh")}
          </Button>
        </div>
      </div>
      <div className="body stats">
        {!stats ? (
          load === "error" ? (
            <LoadError what={t("stats.title")} onRetry={retryStats}>
              {t("stats.loadErrorBody")}
            </LoadError>
          ) : (
            <StatsSkeleton />
          )
        ) : !accounts.length ? (
          <EmptyState icon="chart" title={t("stats.noAccountsTitle")} action={<Button variant="primary" icon="plus" onClick={() => go({ to: "settings", page: "accounts" })}>{t("stats.addAccount")}</Button>}>
            <p>{t("stats.noAccountsBody")}</p>
          </EmptyState>
        ) : (
          <>
            <Totals totals={totals} several={accounts.length > 1} />
            <Asks accounts={accounts} />
            <ViewsChart series={series} />
            <section className="saccs" aria-label={t("stats.accounts")}>
              {accounts.map((a) => (
                <AccountCard key={a.accountId} stats={a} postViews={posted.get(a.accountId)} photo={photos.get(a.accountId)} color={colors.get(a.accountId)} />
              ))}
            </section>
            <section className="sviews">
              <div className="sbar">
                <TabList label={t("stats.viewTabs")}>
                  <Tab selected={now === "videos"} onSelect={() => setView("videos")}>
                    {t("stats.videos")}
                    <span className="tcount">{num(shownVideos.length)}</span>
                  </Tab>
                  {tagged ? (
                    <Tab selected={now === "tags"} onSelect={() => setView("tags")}>
                      {t("stats.byTag")}
                    </Tab>
                  ) : null}
                  {timed ? (
                    <Tab selected={now === "hours"} onSelect={() => setView("hours")}>
                      {t("stats.byHour")}
                    </Tab>
                  ) : null}
                </TabList>
                {accounts.length > 1 ? <AccountFilter accounts={accounts} picked={picked} counts={counts} onToggle={toggle} /> : null}
              </div>
              {!shownAccounts.length ? (
                <EmptyState icon="user" title={t("stats.noAccountPicked")}>
                  <p>{t("stats.pickAccount")}</p>
                </EmptyState>
              ) : !shownVideos.length ? (
                <EmptyState icon="film" title={t("stats.noVideosTitle")}>
                  <p>{videos.length ? t("stats.noVideosPicked") : t("stats.noVideosBody")}</p>
                </EmptyState>
              ) : now === "tags" ? (
                <Tags tags={tags} />
              ) : now === "hours" ? (
                <Hours videos={shownVideos} gives={gives} />
              ) : (
                <Videos videos={shownVideos} accounts={shownAccounts} gives={gives} />
              )}
            </section>
          </>
        )}
      </div>
    </>
  );
}

function ReadAgo({ at }: { at: string | null }) {
  useT();
  const now = useNow(!!at);
  return <>{readAgo(at, new Date(now))}</>;
}

function StatsSkeleton() {
  const t = useT();
  return (
    <div role="status" aria-busy="true" aria-label={t("stats.loading")} className="sload">
      <div className="stot">
        {[0, 1, 2].map((i) => (
          <div key={i}>
            <span className="skel-line">
              <Skeleton w={72} h={12} />
            </span>
            <Skeleton w={skelWidth(i + 1, 0.6)} h={30} />
            <span className="skel-line">
              <Skeleton w={110} h={12} />
            </span>
          </div>
        ))}
      </div>
      <Skeleton w="100%" h={248} r={20} />
      <div className="saccs">
        {[0, 1, 2].map((i) => (
          <div className="sacc" key={i}>
            <div className="shead">
              <Skeleton w={40} h={40} circle />
              <span className="who">
                <span className="skel-line">
                  <Skeleton w={skelWidth(i + 1)} h={15} />
                </span>
                <span className="skel-line">
                  <Skeleton w={skelWidth(i + 3)} h={12} />
                </span>
              </span>
            </div>
            <Skeleton w="70%" h={40} r={10} />
            <Skeleton w="85%" h={20} />
          </div>
        ))}
      </div>
      <SkeletonRows
        count={6}
        label={t("stats.loadingVideos")}
        row={(i) => (
          <div className="vskel">
            <Skeleton w={34} h={52} r={10} />
            <span className="grow skel-line">
              <Skeleton w={skelWidth(i)} h={15} />
            </span>
            <Skeleton w={64} h={15} />
            <Skeleton w={48} h={15} />
          </div>
        )}
      />
    </div>
  );
}
