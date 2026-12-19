// SPDX-License-Identifier: AGPL-3.0-only

import { useMemo, useState } from "react";
import type { Post } from "@bindings/models";
import { useLive } from "@/lib/live";
import { postStatus, postTime } from "@/lib/status";
import { clock, sameDay, zoneLine } from "@/lib/format";
import { Button, IconButton } from "@/ui/Button";
import { PlatformIcon } from "@/ui/icons";
import { Highlight, Skeleton, skelWidth } from "@/ui/Bits";
import { matchHint } from "@/lib/search";
import { NoMatch } from "@/screens/posts/PostList";
import { dateTime, useT } from "@/i18n/index";

const skelDays = [1, 0, 2, 1, 0, 1, 0];

export function weekStart(d: Date): Date {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate() - ((d.getDay() + 6) % 7));
}

export function weekDays(start: Date): Date[] {
  return Array.from({ length: 7 }, (_, i) => new Date(start.getFullYear(), start.getMonth(), start.getDate() + i));
}

function WeekDot({ post }: { post: Post }) {
  useT();
  const v = postStatus(post, useLive((s) => s.queuePaused));
  return (
    <span className={"stt s-" + v.tone} title={v.label}>
      <i aria-hidden="true" />
      <span className="sr">{v.label}</span>
    </span>
  );
}

interface WeekProps {
  posts: Post[];
  openId?: string;
  onOpen: (id: string) => void;
  loading?: boolean;
  terms: readonly string[];
  query: string;
  onClearSearch: () => void;
  onClearFilters?: () => void;
}

export function Week({ posts, openId, onOpen, loading, terms, query, onClearSearch, onClearFilters }: WeekProps) {
  const t = useT();
  const now = new Date();
  const [start, setStart] = useState(() => weekStart(now));
  const days = weekDays(start);
  const shift = (n: number) => setStart(new Date(start.getFullYear(), start.getMonth(), start.getDate() + n * 7));
  const byDay = useMemo(() => {
    const out = days.map(() => [] as { post: Post; at: Date }[]);
    for (const p of posts) {
      const at = postTime(p);
      const i = days.findIndex((d) => sameDay(d, at));
      if (i >= 0) out[i].push({ post: p, at });
    }
    out.forEach((l) => l.sort((a, b) => a.at.getTime() - b.at.getTime()));
    return out;
    // days follow start.
  }, [posts, start]);
  const isThis = sameDay(start, weekStart(now));
  const none = terms.length > 0 && !loading && byDay.every((d) => !d.length);
  return (
    <div className="weekv">
      <div className="row">
        <IconButton icon="back" label={t("posts.previousWeek")} small onClick={() => shift(-1)} />
        <IconButton icon="chev" label={t("posts.nextWeek")} small onClick={() => shift(1)} />
        <h2 className="grow">{t("posts.weekOf", { date: dateTime(start, { month: "short", day: "numeric" }) })}</h2>
        {!isThis ? (
          <Button size="sm" onClick={() => setStart(weekStart(now))}>
            {t("posts.thisWeek")}
          </Button>
        ) : null}
        <span className="small muted num">
          {zoneLine()}
        </span>
      </div>
      {none ? <NoMatch query={query} where={isThis ? "thisWeek" : "inWeek"} onClear={onClearSearch} onClearFilters={onClearFilters} /> : null}
      <div className="week" role="grid" aria-label={t("posts.postsThisWeek")} aria-busy={loading || undefined}>
        {days.map((d, i) => (
          <div key={d.toISOString()} className={"wd" + (sameDay(d, now) ? " today" : "")} role="gridcell" aria-label={dateTime(d, { weekday: "long", month: "long", day: "numeric" })}>
            <header>
              <b>{dateTime(d, { weekday: "short" })}</b>
              <span className="num muted">{d.getDate()}</span>
            </header>
            {loading
              ? Array.from({ length: skelDays[i] }, (_, n) => (
                  <div className="wk wk-skel" key={n}>
                    <Skeleton w={44} h={12} />
                    <Skeleton w={skelWidth(i + n, 1.2)} h={14} />
                    <Skeleton w={20} h={16} r={5} />
                  </div>
                ))
              : null}
            {byDay[i].map(({ post, at }) => (
              <button key={post.id} className="wk" aria-current={openId === post.id || undefined} onClick={() => onOpen(post.id)}>
                <span className="row tight">
                  <span className="num muted">{clock(at)}</span>
                  <WeekDot post={post} />
                </span>
                <WeekTitle post={post} terms={terms} />
                <span className="ps">
                  {[...new Set((post.targets ?? []).map((t) => t.platform))].map((p) => (
                    <PlatformIcon key={p} id={p} size={16} />
                  ))}
                </span>
              </button>
            ))}
          </div>
        ))}
      </div>
    </div>
  );
}

function WeekTitle({ post, terms }: { post: Post; terms: readonly string[] }) {
  const t = useT();
  const title = post.title || post.media?.[0]?.name || t("posts.untitled");
  const hint = terms.length ? matchHint(post, terms, title) : undefined;
  return (
    <>
      <b>
        <Highlight text={title} terms={terms} />
      </b>
      {hint ? (
        <span className="hint clip">
          <Highlight text={hint} terms={terms} />
        </span>
      ) : null}
    </>
  );
}
