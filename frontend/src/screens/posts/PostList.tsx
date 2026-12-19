// SPDX-License-Identifier: AGPL-3.0-only

import type { ReactNode } from "react";
import type { Post } from "@bindings/models";
import type { DayGroup } from "@/lib/posts";
import { refsOf } from "@/lib/posts";
import { useLive } from "@/lib/live";
import { useNav } from "@/lib/route";
import { Button } from "@/ui/Button";
import { EmptyState, LockLine, Skeleton, SkeletonRows, mod, skelWidth } from "@/ui/Bits";
import { Icon, Mark } from "@/ui/icons";
import { useToast } from "@/ui/Toast";
import { errorToast } from "@/lib/errors";
import { PostRow } from "@/screens/posts/PostRow";
import { chooseFiles } from "@/screens/compose/media";
import { list, useT, type Key } from "@/i18n/index";
import { rich } from "@/i18n/rich";

interface ListProps {
  state: "loading" | "ready" | "error";
  empty: boolean;
  groups: DayGroup[];
  openId?: string;
  selected: ReadonlySet<string>;
  names: Map<string, string>;
  terms: readonly string[];
  query: string;
  awaiting: Post[];
  onOpen: (id: string) => void;
  onCheck: (id: string, on: boolean, shift: boolean) => void;
  onMenu: (id: string, x: number, y: number) => void;
  onReview: () => void;
  onApproveAll: () => void;
  onRetry: () => void;
  onClear: () => void;
  onClearSearch: () => void;
  filtered: boolean;
  top?: ReactNode[];
}

export function PostRowsSkeleton({ count = 6 }: { count?: number }) {
  const t = useT();
  return (
    <SkeletonRows
      count={1}
      label={t("posts.loadingPosts")}
      row={() => (
        <>
          <div className="datesep">
            <Skeleton w={72} h={27} r={999} />
          </div>
          {Array.from({ length: count }, (_, i) => (
            <div className="prow" key={i}>
              <span />
              <Skeleton w={44} h={44} r={10} className="poster-skel" />
              <span className="skel-lines">
                <Skeleton w={skelWidth(i)} h={15} />
                <Skeleton w={skelWidth(i + 3, 0.7)} h={12} className="sub-skel" />
              </span>
              <span className="stt">
                <Skeleton w={8} h={8} circle />
                <Skeleton w={[86, 72, 96, 64, 80, 90][i % 6]} h={13} />
              </span>
              <Skeleton w={44} h={13} className="when-skel" />
            </div>
          ))}
        </>
      )}
    />
  );
}

export function PostList(props: ListProps) {
  const t = useT();
  const { state, empty, groups, openId, selected, names, terms, awaiting, onOpen, onCheck, onMenu } = props;
  if (state === "loading") return <PostRowsSkeleton />;
  if (state === "error") {
    return (
      <EmptyState icon="warn" title={t("posts.couldNotLoad")} action={<Button icon="retry" onClick={props.onRetry}>{t("common.tryAgain")}</Button>}>
        <p>{t("posts.loadErrorBody")}</p>
      </EmptyState>
    );
  }
  if (empty) return <Welcome />;
  return (
    <>
      {awaiting.length ? <Inbox posts={awaiting} onReview={props.onReview} onApproveAll={props.onApproveAll} /> : null}
      {props.top}
      {!groups.length && !props.top?.length && terms.length ? <NoMatch query={props.query} onClear={props.onClearSearch} onClearFilters={props.filtered ? props.onClear : undefined} /> : null}
      {!groups.length && !props.top?.length && !terms.length ? (
        <EmptyState icon="search" title={t("posts.noMatchTitle")} action={<Button onClick={props.onClear}>{t("posts.clearFilters")}</Button>}>
          <p>{t("posts.noMatchBody")}</p>
        </EmptyState>
      ) : null}
      {groups.map((g) => (
        <div key={g.key} role="rowgroup">
          <div className="datesep" role="row">
            <span role="columnheader">{g.label}</span>
          </div>
          {g.rows.map((p) => (
            <PostRow key={p.id} post={p} open={openId === p.id} checked={refsOf(p).every((r) => selected.has(r))} names={names} terms={terms} onOpen={onOpen} onCheck={onCheck} onMenu={onMenu} />
          ))}
        </div>
      ))}
    </>
  );
}

function Inbox({ posts, onReview, onApproveAll }: { posts: Post[]; onReview: () => void; onApproveAll: () => void }) {
  const t = useT();
  const from = new Set<Key>(posts.map((p) => (p.origin === "cli" ? "posts.fromCli" : p.origin === "import" ? "posts.fromImport" : "posts.fromAgent")));
  const who = list([...from].map((k) => t(k)));
  const past = posts.some((p) => p.scheduleAt && new Date(p.scheduleAt).getTime() < Date.now());
  return (
    <div className="inbox">
      <span className="tile">
        <Icon name="inbox" size={22} />
      </span>
      <span className="t">
        <b>{t("posts.inboxWaiting", { count: posts.length, who })}</b>
        <span>{t("posts.inboxNothing") + (past ? " " + t("posts.inboxPast") : "")}</span>
      </span>
      <Button onClick={onReview}>{t("posts.review")}</Button>
      <Button variant="primary" onClick={onApproveAll}>
        {t("posts.approveAll")}
      </Button>
    </div>
  );
}

function Welcome() {
  const t = useT();
  const name = useLive((s) => s.identity?.name);
  const { go } = useNav();
  const toast = useToast();
  return (
    <div className="empty doodle hello welcome-back">
      <Mark size={96} />
      <h2>{name ? t("posts.welcomeBackName", { name }) : t("posts.welcomeBack")}</h2>
      <p className="strong-line">{t("posts.sayItOnce")}</p>
      <p className="lede-44">{t("posts.welcomeLede")}</p>
      <Button variant="primary" size="lg" icon="upload" onClick={() => chooseFiles().then((m) => m && go({ to: "compose", media: m }), (err) => toast(errorToast(err)))}>
        {t("posts.chooseFile")}
      </Button>
      <span className="small muted">{rich(t("posts.orPress", { mod }), { kbd: (s) => <kbd>{s}</kbd> })}</span>
      <LockLine />
    </div>
  );
}

const noMatch: Record<"all" | "thisWeek" | "inWeek", [Key, Key]> = {
  all: ["posts.noMatch", "posts.noMatchFiltered"],
  thisWeek: ["posts.noMatchThisWeek", "posts.noMatchThisWeekFiltered"],
  inWeek: ["posts.noMatchInWeek", "posts.noMatchInWeekFiltered"],
};

export function NoMatch({ query, where = "all", onClear, onClearFilters }: { query: string; where?: keyof typeof noMatch; onClear: () => void; onClearFilters?: () => void }) {
  const t = useT();
  return (
    <div className="nomatch" role="status">
      <Icon name="search" size={18} />
      <span className="grow">{t(noMatch[where][onClearFilters ? 1 : 0], { query: query.trim() })}</span>
      {onClearFilters ? (
        <Button size="sm" variant="ghost" onClick={onClearFilters}>
          {t("posts.clearFilters")}
        </Button>
      ) : null}
      <Button size="sm" onClick={onClear}>
        {t("posts.clearSearch")}
      </Button>
    </div>
  );
}
