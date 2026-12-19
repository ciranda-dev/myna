// SPDX-License-Identifier: AGPL-3.0-only

import { Fragment, memo, useCallback, useMemo, useState } from "react";
import { Browser } from "@wailsio/runtime";
import type { AccountStats, Numbers, VideoStats } from "@bindings/models";
import { clock, platformName, when } from "@/lib/format";
import { anyGives, averageView, changeLine, count, gainOf, growthKeys, growthLabels, nextSort, recipeOf, sortVideos, watchTime, type Gives, type NumberKey, type Sort, type SortKey } from "@/lib/stats";
import { Button } from "@/ui/Button";
import { Icon, PlatformIcon } from "@/ui/icons";
import { Poster } from "@/screens/posts/Poster";
import { dateTime, useT, type Key } from "@/i18n/index";

interface Column {
  key: NumberKey;
  label: Key;
  kind?: "views" | "wide" | "low";
}

const page = 100;

const idOf = (v: VideoStats) => v.postId + "/" + (v.targetId || v.accountId);

const cell = (c: Column) => "n" + (c.kind ? " v" + c.kind : "");

function show(n: Numbers, key: NumberKey): string {
  if (key === "watchMinutes") return watchTime(n.watchMinutes);
  if (key === "averageSeconds") return averageView(n.averageSeconds, n.averagePercent);
  return count(n[key]);
}

function day(d: Date): string {
  return dateTime(d, { month: "short", day: "numeric", year: d.getFullYear() === new Date().getFullYear() ? undefined : "numeric" });
}

export function Videos({ videos, accounts, gives }: { videos: VideoStats[]; accounts: AccountStats[]; gives: Gives }) {
  const t = useT();
  const [sort, setSort] = useState<Sort>({ key: "views", dir: "desc" });
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set());
  const [limit, setLimit] = useState(page);

  const columns = useMemo(() => {
    const out: Column[] = [
      { key: "views", label: "stats.views", kind: "views" },
      { key: "likes", label: "stats.likes" },
      { key: "comments", label: "stats.comments" },
    ];
    if (anyGives(accounts, "reposts")) out.push({ key: "reposts", label: "stats.reposts", kind: "low" });
    if (anyGives(accounts, "watchMinutes")) out.push({ key: "watchMinutes", label: "stats.watchTime" }, { key: "averageSeconds", label: "stats.averageView", kind: "wide" });
    return out;
  }, [accounts]);

  const key = columns.some((c) => c.key === sort.key) || sort.key === "title" || sort.key === "publishedAt" ? sort.key : "views";
  const sorted = useMemo(() => sortVideos(videos, { key, dir: sort.dir }, gives), [videos, key, sort.dir, gives]);

  const toggle = useCallback(
    (id: string) =>
      setOpen((s) => {
        const next = new Set(s);
        if (!next.delete(id)) next.add(id);
        return next;
      }),
    [],
  );
  const head = (k: SortKey, label: string) => (
    <button type="button" className="vsort" onClick={() => setSort((s) => nextSort({ key, dir: s.dir }, k))}>
      {label}
      {key === k ? <Icon name={sort.dir === "asc" ? "up" : "down"} size={14} /> : null}
    </button>
  );
  const aria = (k: SortKey) => (key === k ? (sort.dir === "asc" ? "ascending" : "descending") : undefined);

  return (
    <>
      <table className="stable">
        <colgroup>
          <col />
          <col className="cd" />
          {columns.map((c) => (
            <col key={c.key} className={"cn" + (c.kind ? " v" + c.kind : "")} />
          ))}
          <col className="cx" />
        </colgroup>
        <thead>
          <tr>
            <th scope="col" aria-sort={aria("title")}>
              {head("title", t("stats.video"))}
            </th>
            <th scope="col" aria-sort={aria("publishedAt")}>
              {head("publishedAt", t("stats.published"))}
            </th>
            {columns.map((c) => (
              <th key={c.key} scope="col" className={cell(c)} aria-sort={aria(c.key)}>
                {head(c.key, t(c.label))}
              </th>
            ))}
            <th scope="col">
              <span className="sr">{t("stats.growth")}</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {sorted.slice(0, limit).map((v) => {
            const id = idOf(v);
            return <Row key={id} id={id} video={v} columns={columns} given={gives.get(v.accountId)} open={open.has(id)} onToggle={toggle} />;
          })}
        </tbody>
      </table>
      {sorted.length > limit ? (
        <div className="smore">
          <Button variant="ghost" icon="down" onClick={() => setLimit(sorted.length)}>
            {t("stats.showAll", { count: sorted.length })}
          </Button>
        </div>
      ) : null}
    </>
  );
}

interface RowProps {
  id: string;
  video: VideoStats;
  columns: Column[];
  given?: Set<string>;
  open: boolean;
  onToggle: (id: string) => void;
}

const Row = memo(function Row({ id, video: v, columns, given, open, onToggle }: RowProps) {
  const t = useT();
  const title = v.title || t("stats.untitledVideo");
  const growth = growthKeys.filter((k) => v.growth?.[k]);
  const tags = v.tags ?? [];
  const recipe = recipeOf(v.tags);
  const published = v.publishedAt ? new Date(v.publishedAt) : null;
  const gain = v.at && given?.has("views") ? gainOf(v) : null;
  return (
    <>
      <tr className="vrow" data-open={open || undefined}>
        <td>
          <span className="vid">
            <Poster id={v.postId || id} w={34} h={52} src={v.thumbnail || undefined} />
            <span className="vtt">
              {v.url ? (
                <button type="button" className="vt clip" title={title} aria-label={t("stats.openOn", { title, platform: platformName(v.platform) })} onClick={() => Browser.OpenURL(v.url)}>
                  {title}
                </button>
              ) : (
                <b className="vt clip" title={title}>
                  {title}
                </b>
              )}
              <span className="vsub">
                <PlatformIcon id={v.platform} size={16} />
                <span className="vacc clip">{v.account}</span>
                {recipe ? <span className="vrecipe">{recipe}</span> : null}
              </span>
            </span>
          </span>
        </td>
        <td className="vdate" title={published ? when(published) : undefined}>
          {published ? (
            <>
              {day(published)}
              <small>{clock(published)}</small>
            </>
          ) : null}
        </td>
        {columns.map((c) => (
          <td key={c.key} className={cell(c)}>
            {!v.at ? c.kind === "views" ? <small>{t("stats.notReadYet")}</small> : null : given?.has(c.key) ? show(v, c.key) : null}
            {c.kind === "views" && gain?.change ? <small className={gain.change > 0 ? "up" : undefined}>{changeLine(gain)}</small> : null}
          </td>
        ))}
        <td className="x">
          <button type="button" className="vmore" aria-expanded={open} aria-label={t("stats.growthOf", { title })} title={t("stats.growthHint")} onClick={() => onToggle(id)}>
            <Icon name={open ? "up" : "down"} size={18} />
          </button>
        </td>
      </tr>
      {open ? (
        <>
          {growth.map((k) => (
            <tr key={k} className="vgrow">
              <th scope="row" colSpan={2}>
                {t(growthLabels[k])}
              </th>
              {columns.map((c) => (
                <td key={c.key} className={cell(c)}>
                  {given?.has(c.key) ? show(v.growth?.[k] as Numbers, c.key) : null}
                </td>
              ))}
              <td />
            </tr>
          ))}
          <tr className="vgrow last">
            <td colSpan={2}>
              {growth.length ? null : <span className="block">{t("stats.growthNone")}</span>}
              {tags.length ? (
                <span className="vtags">
                  {tags.map((tag) => (
                    <Fragment key={tag}>
                      <span className="chipp">{tag}</span>{" "}
                    </Fragment>
                  ))}
                </span>
              ) : null}
            </td>
            {columns.map((c) => (
              <td key={c.key} className={cell(c)} />
            ))}
            <td />
          </tr>
        </>
      ) : null}
    </>
  );
});
