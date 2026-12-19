// SPDX-License-Identifier: AGPL-3.0-only

import { useCallback, useDeferredValue, useEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import { Clipboard } from "@wailsio/runtime";
import * as PostService from "@bindings/postservice";
import type { BatchStatus, BulkResult, PlatformInfo, Post, Ref, Target } from "@bindings/models";
import { dropPost, getLive, hidePosts, loadBatches, retryLive, useLive } from "@/lib/live";
import { combine } from "@/lib/load";
import { useNav } from "@/lib/route";
import { usePref, usePrefValue } from "@/lib/prefs";
import { syncPlatforms, useSyncing } from "@/lib/platformsync";
import { filterPosts, groupByDay, readOnly, refsOf, type RangeFilter, type StatusFilter } from "@/lib/posts";
import { postGroup, targetTime } from "@/lib/status";
import { isSearchKey, searchTerms } from "@/lib/search";
import { errorToast } from "@/lib/errors";
import { clock, readable } from "@/lib/format";
import { Avatar } from "@/ui/Avatar";
import { Button, IconButton, Menu, SplitButton } from "@/ui/Button";
import { Select } from "@/ui/Field";
import { LoadError, Skeleton, mod } from "@/ui/Bits";
import { Icon, Mark, PlatformIcon } from "@/ui/icons";
import { useToast } from "@/ui/Toast";
import { Detail, type DestAction } from "@/screens/posts/Detail";
import { PostList } from "@/screens/posts/PostList";
import { ApproveAll, BulkReschedule, Confirm, RescheduleOne, type Bulk } from "@/screens/posts/Dialogs";
import { BatchGroup, type BatchAction } from "@/screens/posts/BatchGroup";
import { Week } from "@/screens/posts/Week";
import { zone } from "@/lib/batch";
import { useLang, useT, type Key } from "@/i18n/index";
import { goText } from "@/i18n/go";
import { rich } from "@/i18n/rich";

type Dialog =
  | { kind: "reschedule"; post: Post; target: Target }
  | { kind: "cancel"; post: Post; target: Target }
  | { kind: "delete"; post: Post; target: Target }
  | { kind: "approvePast"; post: Post }
  | { kind: "approveAll" }
  | { kind: "bulkReschedule" }
  | { kind: "bulkDelete" }
  | { kind: "cancelBatch"; batch: BatchStatus }
  | { kind: "removeOne"; post: Post; target: Target }
  | { kind: "clearRemoved" };

const statuses: [StatusFilter, Key][] = [
  ["all", "posts.filterAll"],
  ["review", "posts.filterReview"],
  ["scheduled", "posts.filterScheduled"],
  ["publishing", "posts.filterPublishing"],
  ["published", "posts.filterPublished"],
  ["failed", "posts.filterFailed"],
  ["removed", "posts.filterRemoved"],
];

type Verb = "cancelled" | "retrying" | "rescheduled" | "removed";

const reports: Record<Verb, [done: Key, partly: Key]> = {
  cancelled: ["posts.cancelledSends", "posts.cancelledSome"],
  retrying: ["posts.retryingSends", "posts.retryingSome"],
  rescheduled: ["posts.rescheduledSends", "posts.rescheduledSome"],
  removed: ["posts.removedSends", "posts.removedSome"],
};

export function Posts() {
  const t = useT();
  const lang = useLang();
  const { route, go } = useNav();
  const view = route.to === "posts" ? route : { view: "all" as const, account: undefined, open: undefined, batch: undefined };
  const posts = useLive((s) => s.posts);
  const batches = useLive((s) => s.batches);
  const load = useLive((s) => s.load);
  const postsState = combine(load.posts, load.batches, load.accounts);
  const hidden = useLive((s) => s.hidden);
  const accountList = useLive((s) => s.accounts);
  const platformList = useLive((s) => s.platforms);
  const toast = useToast();
  const syncing = useSyncing();
  const [dense] = usePref("dense");
  const [noDetail, setNoDetail] = usePref("nodetail");
  const [localStatus, setLocalStatus] = useState<StatusFilter>("all");
  const [localRange, setLocalRange] = useState<RangeFilter>("any");
  const [platforms, setPlatforms] = useState<string[]>([]);
  const [search, setSearch] = useState("");
  const query = useDeferredValue(search);
  const terms = useMemo(() => searchTerms(query), [query]);
  const searchRef = useRef<HTMLInputElement>(null);
  const [open, setOpen] = useState<string | undefined>(view.open);
  const [batchSel, setBatchSel] = useState(view.batch ?? "");
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  const [dialog, setDialog] = useState<Dialog | null>(null);
  const [menu, setMenu] = useState<{ id: string; x: number; y: number } | null>(null);
  const [page, setPage] = useState(false);
  useEffect(() => setPage(false), [route]);
  useEffect(() => {
    if (!page) return;
    const onEsc = (e: globalThis.KeyboardEvent) => {
      if (e.key === "Escape" && !e.defaultPrevented && !dialog && !menu) setPage(false);
    };
    window.addEventListener("keydown", onEsc);
    return () => window.removeEventListener("keydown", onEsc);
  }, [page, dialog, menu]);
  const anchor = useRef<string | null>(null);

  const status: StatusFilter = view.view === "review" ? "review" : localStatus;
  const range: RangeFilter = view.view === "week" ? "any" : localRange;
  const week = view.view === "week";
  const accounts = useMemo(() => new Map(accountList.map((a) => [a.id, a])), [accountList]);
  const platformMap = useMemo(() => new Map(platformList.map((p) => [p.id, p])), [platformList]);
  const names = useMemo(() => new Map(accountList.map((a) => [a.id, a.name])), [accountList]);
  const list = useMemo(
    () => filterPosts(posts.values(), { status, platforms, account: view.account, range, search: query, batch: batchSel }, accountList, hidden),
    [posts, status, platforms, view.account, range, query, accountList, hidden, batchSel],
  );
  const cards = useMemo(() => {
    if (status !== "all" || terms.length || week || batchSel === "none") return [];
    return [...batches.values()]
      .filter((b) => (batchSel ? b.id === batchSel : b.status !== "done" && b.status !== "cancelled"))
      .toSorted((a, b) => b.createdAt.localeCompare(a.createdAt))
      .map((b) => ({ batch: b, posts: (b.postIds ?? []).flatMap((id) => (posts.get(id) && !hidden.has(id) ? [posts.get(id)!] : [])) }));
  }, [batches, batchSel, posts, hidden, status, terms, week]);
  const groups = useMemo(() => {
    const inCards = new Set(cards.flatMap((c) => c.batch.postIds ?? []));
    return groupByDay(inCards.size ? list.filter((p) => !inCards.has(p.id)) : list);
    // lang: groupByDay translates the day labels
  }, [list, cards, lang]);
  const flat = useMemo(() => groups.flatMap((g) => g.rows), [groups]);
  const awaiting = useMemo(() => [...posts.values()].filter((p) => p.approval?.state === "awaiting" && !hidden.has(p.id)), [posts, hidden]);
  const removed = useMemo(() => [...posts.values()].flatMap((p) => (p.targets ?? []).filter((t) => t.status === "removed").map((t) => ({ postId: p.id, targetId: t.id }))), [posts]);
  const [kept] = usePrefValue("kept-removed", "");
  const clearable = removed.filter((r) => !kept.split(" ").includes(r.postId + ":" + r.targetId));
  const current = open ? posts.get(open) : undefined;
  const account = view.account ? accounts.get(view.account) : undefined;

  useEffect(() => {
    if (view.open) setOpen(view.open);
  }, [view.open]);

  useEffect(() => {
    setBatchSel(route.to === "posts" ? (route.batch ?? "") : "");
  }, [route]);

  useEffect(() => {
    const key = (e: globalThis.KeyboardEvent) => {
      const typing = e.target instanceof HTMLElement && (e.target.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(e.target.tagName));
      if (isSearchKey(e, typing, mod === "⌘") && !document.querySelector(".scrim")) {
        e.preventDefault();
        setPage(false);
        requestAnimationFrame(() => searchRef.current?.select());
        return;
      }
      if (e.key === "Escape" && !e.defaultPrevented) setSelected((s) => (s.size ? new Set() : s));
      if (e.key !== "Enter" || !(e.metaKey || e.ctrlKey) || e.target instanceof HTMLTextAreaElement || document.querySelector(".scrim")) return;
      const p = currentRef.current;
      if (!p) return;
      e.preventDefault();
      if (!e.shiftKey && p.approval?.state === "awaiting") approveRef.current(p);
      if (e.shiftKey) {
        const x = (p.targets ?? []).find((y) => y.status === "scheduled" || (y.status === "failed" && /^Missed/.test(y.note)));
        if (x) PostService.PublishNow(p.id, x.id).then(() => toast({ text: t("posts.sendingNow") }), (err) => toast(errorToast(err)));
      }
    };
    const approveAll = () => setDialog(getLive().posts.size && [...getLive().posts.values()].some((p) => p.approval?.state === "awaiting") ? { kind: "approveAll" } : null);
    window.addEventListener("myna-approve-all", approveAll);
    window.addEventListener("keydown", key);
    return () => {
      window.removeEventListener("myna-approve-all", approveAll);
      window.removeEventListener("keydown", key);
    };
  }, [toast, t]);

  const counts = useMemo(() => {
    let scheduled = 0;
    let uploading = 0;
    for (const p of list) {
      const g = postGroup(p);
      if (g === "scheduled") scheduled++;
      if (g === "publishing") uploading++;
    }
    return { scheduled, uploading };
  }, [list]);

  const setStatus = (s: StatusFilter) => {
    if (s === "review") return go({ to: "posts", view: "review", account: view.account });
    setLocalStatus(s);
    if (view.view === "review") go({ to: "posts", view: "all", account: view.account });
  };
  const setRange = (r: RangeFilter) => setLocalRange(r);
  const filtered = status !== "all" || platforms.length > 0 || !!view.account || range !== "any" || !!batchSel;
  const clearFilters = () => {
    setLocalStatus("all");
    setLocalRange("any");
    setPlatforms([]);
    setBatchSel("");
    go({ to: "posts", view: week ? "week" : "all" });
  };
  const clearSearch = () => {
    setSearch("");
    searchRef.current?.focus();
  };

  const check = useCallback(
    (id: string, on: boolean, shift: boolean) => {
      const ids = shift && anchor.current ? range2(flat, anchor.current, id) : [id];
      anchor.current = id;
      setSelected((s) => {
        const next = new Set(s);
        for (const pid of ids) {
          const p = getLive().posts.get(pid);
          if (p) refsOf(p).forEach((r) => (on ? next.add(r) : next.delete(r)));
        }
        return next;
      });
    },
    [flat],
  );
  const selectRef = useCallback((ref: string, on: boolean) => {
    setSelected((s) => {
      const next = new Set(s);
      if (on) next.add(ref);
      else next.delete(ref);
      return next;
    });
  }, []);
  const openPost = useCallback(
    (id: string) => {
      setOpen(id);
      if (noDetail) setNoDetail(false);
    },
    [noDetail, setNoDetail],
  );
  const openPage = useCallback((id: string) => {
    setOpen(id);
    setPage(true);
  }, []);
  const openMenu = useCallback((id: string, x: number, y: number) => setMenu({ id, x, y }), []);
  const menuPost = menu ? posts.get(menu.id) : undefined;
  const readOnlyMenu = !!menuPost && readOnly(menuPost);

  const fail = (err: unknown) => toast(errorToast(err));
  const platformLabel = (id: string) => goText(platformMap.get(id)?.name) || t("posts.thePlatform");
  const queuePaused = useLive((s) => s.queuePaused);

  const removeLater = (ids: string[], text: string, drop: boolean, run: (id: string) => Promise<unknown>) => {
    hidePosts(ids, true);
    let undone = false;
    toast({
      text,
      undo: () => {
        undone = true;
        hidePosts(ids, false);
      },
    });
    setTimeout(async () => {
      if (undone) return;
      for (const id of ids) {
        try {
          await run(id);
          if (drop) dropPost(id);
        } catch (err) {
          hidePosts([id], false);
          fail(err);
        }
      }
      if (!drop) hidePosts(ids, false);
    }, 6000);
  };

  const label = (r: Ref) => {
    const p = posts.get(r.postId);
    const x = p?.targets?.find((y) => y.id === r.targetId);
    return `${accounts.get(x?.accountId ?? "")?.name ?? t("posts.removedAccount")} · ${p?.title || t("posts.untitled")}`;
  };

  const report = (verb: Verb, results: BulkResult[] | null, undo?: () => void) => {
    const res = results ?? [];
    const done = res.filter((r) => r.result === "done").length;
    const rest = res.filter((r) => r.result !== "done");
    const [all, some] = reports[verb];
    setSelected(new Set());
    if (!rest.length) return toast({ text: t(all, { count: done }), undo });
    toast({ text: t(some, { done, count: rest.length }), lines: rest.map((r) => [label(r), readable(goText(r.reason))]), undo });
  };

  const refs = (): Ref[] => [...selected].map((k) => ({ postId: k.slice(0, k.indexOf(":")), targetId: k.slice(k.indexOf(":") + 1) }));

  const bulk = async (op: "cancel" | "retry") => {
    try {
      if (op === "cancel") report("cancelled", await PostService.BulkCancel(refs()));
      else report("retrying", await PostService.BulkRetry(refs()));
    } catch (err) {
      fail(err);
    }
  };

  const ask = (action: DestAction, post: Post, target: Target) => {
    if (action === "retry") {
      PostService.Retry(post.id, target.id).then(() => toast({ text: t("posts.trying") }), fail);
      return;
    }
    if (action === "reschedule" || action === "cancel" || action === "delete") setDialog({ kind: action, post, target });
    if (action === "remove") setDialog({ kind: "removeOne", post, target });
  };

  const approve = async (post: Post, sendNow = false) => {
    try {
      const r = await PostService.Approve(post.id, sendNow);
      if (r?.pastTimes) return setDialog({ kind: "approvePast", post });
      setDialog(null);
      const at = r?.post?.scheduleAt;
      toast({ text: at && new Date(at).getTime() > Date.now() ? t("posts.approvedAt", { time: clock(new Date(at)) }) : t("posts.approvedNow") });
    } catch (err) {
      fail(err);
    }
  };
  const currentRef = useRef(current);
  currentRef.current = current;
  const approveRef = useRef(approve);
  approveRef.current = approve;

  const checkBatch = useCallback((b: BatchStatus, on: boolean) => {
    setSelected((s) => {
      const next = new Set(s);
      for (const id of b.postIds ?? []) {
        const p = getLive().posts.get(id);
        if (p) refsOf(p).forEach((r) => (on ? next.add(r) : next.delete(r)));
      }
      return next;
    });
  }, []);

  const actOnBatch = useCallback(
    async (b: BatchStatus, action: BatchAction) => {
      try {
        if (action === "cancel") return setDialog({ kind: "cancelBatch", batch: b });
        if (action === "retry") report("retrying", await PostService.RetryBatch(b.id));
        else {
          await PostService.PauseBatch(b.id, action === "pause");
          toast({ text: action === "pause" ? t("posts.pausedBatch") : t("posts.resumed") });
        }
        loadBatches().catch(() => {});
      } catch (err) {
        fail(err);
      }
    },
    // report and fail only read state through setters and the toast.
    [toast, t],
  );

  const reject = (post: Post) => removeLater([post.id], t("posts.rejected"), false, (id) => PostService.Reject(id));

  const onKey = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.target instanceof HTMLInputElement) return;
    const i = flat.findIndex((p) => p.id === open);
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      const next = flat[Math.min(flat.length - 1, Math.max(0, i + (e.key === "ArrowDown" ? 1 : -1)))];
      if (next) {
        openPost(next.id);
        requestAnimationFrame(() => document.querySelector<HTMLElement>(`[data-post="${next.id}"]`)?.focus());
      }
    } else if (e.key === " " && current) {
      e.preventDefault();
      check(current.id, !refsOf(current).every((r) => selected.has(r)), e.shiftKey);
    }
  };

  const showDetail = !noDetail;
  const failedSelected = [...selected].filter((k) => {
    const [pid, tid] = [k.slice(0, k.indexOf(":")), k.slice(k.indexOf(":") + 1)];
    const x = posts.get(pid)?.targets?.find((y) => y.id === tid);
    return x?.status === "failed";
  }).length;

  return (
    <>
      <div className="head drag">
        {account ? (
          <Avatar name={account.name} id={account.id} photo={account.photo} platform={account.platform} size={56} />
        ) : view.account && load.accounts === "loading" ? (
          <Skeleton w={56} h={56} circle />
        ) : (
          <span className="rav mark-av">
            <span className="av">
              <Mark size={38} />
            </span>
          </span>
        )}
        <div className="ht">
          <h1 className="clip">{account ? account.name : status === "review" ? t("posts.review") : week ? t("posts.thisWeek") : t("posts.allPosts")}</h1>
          <span className="sub clip">
            {postsState === "loading" ? (
              <Skeleton w={280} h={14} />
            ) : postsState === "error" ? (
              t("posts.couldNotLoad")
            ) : (
              t("posts.headCounts", { count: list.length, scheduled: counts.scheduled, publishing: counts.uploading }) + (syncing ? " · " + t("posts.checkingPlatforms") : "")
            )}
          </span>
        </div>
        <div className="cluster nodrag">
          <SplitButton
            id="newbtn"
            label={t("posts.newPost")}
            icon="plus"
            menuLabel={t("posts.moreWays")}
            onClick={() => go({ to: "compose" })}
            items={[
              { label: t("posts.newPost"), icon: "plus", keys: mod + " N", onSelect: () => go({ to: "compose" }) },
              { label: t("posts.newBatch"), icon: "layers", onSelect: () => go({ to: "compose", batch: true }) },
              { label: t("posts.importBatch"), icon: "upload", onSelect: () => go({ to: "compose", batch: true, import: true }) },
            ]}
          />
          <IconButton icon="sync" label={syncing ? t("posts.checkingPosts") : t("posts.syncPlatforms")} className={syncing ? "busy" : undefined} aria-busy={syncing || undefined} onClick={() => syncPlatforms(toast)} />
          <IconButton icon="inbox" label={t("posts.reviewWaiting", { count: awaiting.length })} badge={awaiting.length} onClick={() => setStatus("review")} />
          <IconButton icon="panel" label={t("posts.detailsPanel")} pressed={showDetail} onClick={() => setNoDetail(showDetail)} />
        </div>
      </div>
      {page && current ? (
        <div className="ppage">
          <div className="pback">
            <Button variant="ghost" icon="back" onClick={() => setPage(false)}>
              {t("posts.allPosts")}
            </Button>
          </div>
          <Detail page post={current} accounts={accounts} platforms={platformMap} selected={selected} onSelect={selectRef} onClose={() => setPage(false)} onAsk={ask} onApprove={(p) => approve(p)} onReject={reject} />
        </div>
      ) : (
      <>
      {queuePaused ? (
        <div className="qpaused" role="status">
          <Icon name="pause" size={16} />
          <span className="grow">{t("posts.lineQueuePaused")}</span>
          <Button size="sm" onClick={() => PostService.PauseQueue(false).catch(fail)}>
            {t("posts.resume")}
          </Button>
        </div>
      ) : null}
      <div className="toolbar">
        <div className="seg" role="group" aria-label={t("posts.status")}>
          {statuses.map(([k, l]) => (
            <button key={k} aria-pressed={status === k} onClick={() => setStatus(k)}>
              {t(l)}
            </button>
          ))}
        </div>
        {load.accounts === "loading" && !platformList.length ? <Skeleton w={212} h={42} r={14} /> : null}
        {platformList.length > 1 ? (
          <div className="pf" role="group" aria-label={t("posts.platforms")}>
            {platformList.map((p) => (
              <button key={p.id} aria-pressed={platforms.includes(p.id)} title={p.name} onClick={() => setPlatforms((x) => (x.includes(p.id) ? x.filter((y) => y !== p.id) : [...x, p.id]))}>
                <PlatformIcon id={p.id} name={p.name} size={20} />
              </button>
            ))}
          </div>
        ) : null}
        {load.accounts === "loading" && !accountList.length ? (
          <Skeleton w={180} h={40} r={12} className="select-skel" />
        ) : (
        <Select aria-label={t("posts.account")} value={view.account ?? ""} onChange={(e) => go({ to: "posts", view: view.view, account: e.target.value || undefined })}>
          <option value="">{t("posts.allAccounts")}</option>
          {accountList.map((a) => (
            <option key={a.id} value={a.id}>
              {(platformMap.get(a.platform)?.name ?? a.platform) + " · " + a.name}
            </option>
          ))}
        </Select>
        )}
        {batches.size ? (
          <Select aria-label={t("posts.batch")} value={batchSel} onChange={(e) => setBatchSel(e.target.value)}>
            <option value="">{t("posts.allBatches")}</option>
            {[...batches.values()].map((b) => (
              <option key={b.id} value={b.id}>
                {b.name}
              </option>
            ))}
            <option value="none">{t("posts.notInBatch")}</option>
          </Select>
        ) : null}
        {week ? null : (
        <Select aria-label={t("posts.dateRange")} value={range} onChange={(e) => setRange(e.target.value as RangeFilter)}>
          <option value="any">{t("posts.anyDate")}</option>
          <option value="today">{t("posts.today")}</option>
          <option value="week">{t("posts.thisWeek")}</option>
          <option value="upcoming">{t("posts.upcoming")}</option>
          <option value="past">{t("posts.alreadyOut")}</option>
        </Select>
        )}
        <div className="seg" role="group" aria-label={t("posts.view")}>
          <button aria-pressed={!week} onClick={() => go({ to: "posts", view: status === "review" ? "review" : "all", account: view.account })}>
            {t("posts.list")}
          </button>
          <button aria-pressed={week} onClick={() => go({ to: "posts", view: "week", account: view.account })}>
            {t("posts.week")}
          </button>
        </div>
        <label className="tsearch">
          <Icon name="search" size={18} />
          <input
            ref={searchRef}
            id="posts-search"
            placeholder={t("posts.searchPosts")}
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            onKeyDown={(e) => {
              if (e.key !== "Escape") return;
              e.preventDefault();
              if (search) setSearch("");
              else e.currentTarget.blur();
            }}
            aria-label={t("posts.searchPosts")}
            aria-keyshortcuts="/ Meta+F Control+F"
            autoComplete="off"
            spellCheck={false}
          />
          {search ? <IconButton icon="x" label={t("posts.clearSearch")} small quiet onClick={clearSearch} /> : <kbd aria-hidden="true">/</kbd>}
        </label>
        {clearable.length ? (
          <Button size="sm" variant="ghost" icon="trash" onClick={() => setDialog({ kind: "clearRemoved" })}>
            {t("posts.clearRemovedCount", { count: clearable.length })}
          </Button>
        ) : null}
      </div>
      <div className={"split2" + (showDetail ? "" : " nodetail")}>
        {week ? (
          <div className="plist">
            {postsState === "error" ? <LoadError what={t("posts.title")} onRetry={retryLive}>{t("posts.loadErrorBody")}</LoadError> : <Week posts={list} loading={postsState === "loading"} openId={showDetail ? open : undefined} onOpen={openPost} terms={terms} query={query} onClearSearch={clearSearch} onClearFilters={filtered ? clearFilters : undefined} />}
          </div>
        ) : (
        <div className={"plist" + (dense ? " dense" : "") + (selected.size ? " selecting" : "")} onKeyDown={onKey} role="grid" aria-label={t("posts.title")}>
          <PostList
            top={cards.map((c) => (
              <BatchGroup
                key={c.batch.id}
                batch={c.batch}
                posts={c.posts}
                platforms={platformMap}
                checked={c.posts.length > 0 && c.posts.every((p) => refsOf(p).every((r) => selected.has(r)))}
                openId={showDetail ? open : undefined}
                onCheck={checkBatch}
                onOpen={openPage}
                onAct={actOnBatch}
              />
            ))}
            state={postsState}
            empty={posts.size === 0}
            groups={groups}
            openId={showDetail ? open : undefined}
            selected={selected}
            names={names}
            terms={terms}
            query={query}
            awaiting={status === "review" || terms.length ? [] : awaiting}
            onOpen={openPage}
            onCheck={check}
            onMenu={openMenu}
            onReview={() => setStatus("review")}
            onApproveAll={() => setDialog({ kind: "approveAll" })}
            onRetry={retryLive}
            onClearSearch={clearSearch}
            filtered={filtered}
            onClear={clearFilters}
          />
        </div>
        )}
        {showDetail ? <Detail post={current} loading={postsState === "loading" && !!open} accounts={accounts} platforms={platformMap} selected={selected} onSelect={selectRef} onClose={() => setNoDetail(true)} onAsk={ask} onApprove={(p) => approve(p)} onReject={reject} /> : null}
      </div>
      </>
      )}
      {selected.size ? (
        <div className={"bulk" + (showDetail ? "" : " wide")} role="toolbar" aria-label={t("posts.bulkLabel")}>
          <b className="num">{t("posts.selectedCount", { count: selected.size })}</b>
          <span className="sepv" />
          <Button size="sm" variant="ghost" icon="cal" onClick={() => setDialog({ kind: "bulkReschedule" })}>
            {t("posts.reschedule")}
          </Button>
          <Button size="sm" variant="ghost" icon="x" onClick={() => bulk("cancel")}>
            {t("common.cancel")}
          </Button>
          <Button size="sm" variant="ghost" icon="retry" disabled={!failedSelected} onClick={() => bulk("retry")}>
            {failedSelected ? t("posts.retryFailedCount", { count: failedSelected }) : t("posts.retryFailed")}
          </Button>
          <Button size="sm" variant="ghost" icon="trash" className="danger-text" onClick={() => setDialog({ kind: "bulkDelete" })}>
            {t("common.delete")}
          </Button>
          <span className="sepv" />
          <Button size="sm" variant="ghost" onClick={() => setSelected(new Set())}>
            {rich(t("posts.clearKeys"), { kbd: (s) => <kbd>{s}</kbd> })}
          </Button>
        </div>
      ) : null}
      {menu ? (
        <div className="menu-layer" onMouseDown={() => setMenu(null)}>
          <div onMouseDown={(e) => e.stopPropagation()}>
            <Menu
              style={{ position: "fixed", left: Math.min(menu.x, window.innerWidth - 260), top: Math.min(menu.y, window.innerHeight - 260) }}
              onDone={() => setMenu(null)}
              items={[
                { label: t("posts.openDetails"), icon: "panel", onSelect: () => openPage(menu.id) },
                ...(readOnlyMenu ? [] : [{ label: t("posts.useAsNew"), icon: "copy" as const, onSelect: () => go({ to: "compose", from: posts.get(menu.id) }) }]),
                {
                  label: t("posts.copyAllLinks"),
                  icon: "link",
                  onSelect: () => {
                    const links = (posts.get(menu.id)?.targets ?? []).map((x) => x.url).filter(Boolean);
                    if (!links.length) return toast({ text: t("posts.nothingPublic") });
                    Clipboard.SetText(links.join("\n")).then(() => toast({ text: t("common.copied") }));
                  },
                },
                { label: t("posts.select"), icon: "check", onSelect: () => check(menu.id, true, false) },
                ...(readOnlyMenu ? [] : [{ label: t("posts.removeFromThisList"), icon: "trash" as const, danger: true, onSelect: () => removeLater([menu.id], t("posts.removedFromListUndo"), true, (id) => PostService.Remove(id)) }]),
              ]}
            />
          </div>
        </div>
      ) : null}
      {dialog?.kind === "reschedule" ? (
        <RescheduleOne
          post={dialog.post}
          target={dialog.target}
          account={accounts.get(dialog.target.accountId)}
          onClose={() => setDialog(null)}
          onSave={async (at) => {
            try {
              await PostService.Reschedule(dialog.post.id, dialog.target.id, at.toISOString());
              setDialog(null);
              toast({ text: t("posts.rescheduled") });
            } catch (err) {
              setDialog(null);
              fail(err);
            }
          }}
        />
      ) : null}
      {dialog?.kind === "cancel" ? <CancelDialog post={dialog.post} target={dialog.target} names={names} platforms={platformMap} onClose={() => setDialog(null)} onFail={fail} /> : null}
      {dialog?.kind === "delete" ? (
        <Confirm
          title={t("posts.deleteFromTitle", { platform: platformLabel(dialog.target.platform) })}
          keep={t("posts.keepIt")}
          go={t("posts.deleteFrom", { platform: platformLabel(dialog.target.platform) })}
          danger
          onClose={() => setDialog(null)}
          onGo={async () => {
            try {
              await PostService.DeleteFromPlatform(dialog.post.id, dialog.target.id);
              toast({ text: t("posts.deletedFrom", { platform: platformLabel(dialog.target.platform) }) });
            } catch (err) {
              fail(err);
            }
            setDialog(null);
          }}
        >
          {t("posts.deleteBody", { title: dialog.post.title || t("posts.thisPost"), account: names.get(dialog.target.accountId) ?? t("posts.theAccount") })}
        </Confirm>
      ) : null}
      {dialog?.kind === "approvePast" ? (
        <Confirm title={t("posts.sendItNow")} keep={t("posts.notNow")} go={t("posts.approveAndSend")} onClose={() => setDialog(null)} onGo={() => approve(dialog.post, true)}>
          {t("posts.timePassedBody")}
        </Confirm>
      ) : null}
      {dialog?.kind === "approveAll" ? (
        <ApproveAll
          posts={awaiting}
          accounts={accounts}
          platforms={platformMap}
          onClose={() => setDialog(null)}
          onRun={async () => {
            try {
              const res = (await PostService.ApproveMany(awaiting.map((p) => p.id), true)) ?? [];
              const done = res.filter((r) => r.result === "done").length;
              toast(res.length === done ? { text: t("posts.approvedPosts", { count: done }) } : { text: t("posts.approvedSome", { done, count: res.length - done }), lines: res.filter((r) => r.result !== "done").map((r) => [posts.get(r.postId)?.title || t("posts.untitled"), goText(r.reason)]) });
            } catch (err) {
              fail(err);
            }
            setDialog(null);
          }}
        />
      ) : null}
      {dialog?.kind === "bulkReschedule" ? (
        <BulkReschedule
          count={selected.size}
          sample={refs().slice(0, 4).map((r) => {
            const p = posts.get(r.postId);
            const x = p?.targets?.find((y) => y.id === r.targetId);
            return { label: label(r), platform: x?.platform ?? "", at: x && p ? targetTime(x, p) : null, movable: x?.status === "scheduled" || (x?.status === "failed" && /^Missed/.test(x.note)) };
          })}
          onClose={() => setDialog(null)}
          onRun={async (b: Bulk) => {
            const rs = refs();
            try {
              if (b.mode === "shift") {
                const res = await PostService.RescheduleBy(rs, b.minutes);
                const moved = (res ?? []).filter((r) => r.result === "done").map((r) => ({ postId: r.postId, targetId: r.targetId }));
                report("rescheduled", res, () => PostService.RescheduleBy(moved, -b.minutes).then(() => toast({ text: t("posts.movedBack") }), fail));
              } else {
                const start = b.kind === "daily" ? new Date(b.start.getFullYear(), b.start.getMonth(), b.start.getDate()) : b.start;
                report("rescheduled", await PostService.RescheduleTo(rs, { mode: b.kind, zone: zone(), start: (start > new Date() ? start : new Date()).toISOString(), every: b.kind === "interval" ? b.every * 60 : 0, times: b.kind === "daily" ? b.times : [], manual: [] }));
              }
            } catch (err) {
              fail(err);
            }
            setDialog(null);
          }}
        />
      ) : null}
      {dialog?.kind === "cancelBatch" ? (
        <Confirm
          title={t("posts.cancelBatchTitle")}
          keep={t("posts.keepGoing")}
          go={t("posts.cancelRest")}
          danger
          onClose={() => setDialog(null)}
          onGo={async () => {
            try {
              report("cancelled", await PostService.CancelBatch(dialog.batch.id));
              loadBatches().catch(() => {});
            } catch (err) {
              fail(err);
            }
            setDialog(null);
          }}
        >
          {t("posts.cancelBatchBody")}
        </Confirm>
      ) : null}
      {dialog?.kind === "removeOne" ? (
        <Confirm
          title={t("posts.removeOneTitle")}
          keep={t("posts.keep")}
          go={t("posts.removeFromList")}
          danger
          onClose={() => setDialog(null)}
          onGo={async () => {
            try {
              await PostService.RemoveFromList(dialog.post.id, dialog.target.id);
              toast({ text: t("posts.removedFromList") });
            } catch (err) {
              fail(err);
            }
            setDialog(null);
          }}
        >
          {t("posts.removeOneBody", { title: dialog.post.title || t("posts.thisPostCap"), where: names.get(dialog.target.accountId) ?? platformLabel(dialog.target.platform) })}
        </Confirm>
      ) : null}
      {dialog?.kind === "clearRemoved" ? (
        <Confirm
          title={t("posts.clearRemovedTitle", { count: clearable.length })}
          keep={clearable.length === 1 ? t("posts.keepIt") : t("posts.keepThem")}
          go={t("posts.clearRemoved")}
          danger
          onClose={() => setDialog(null)}
          onGo={async () => {
            try {
              const n = clearable.length === removed.length ? await PostService.ClearRemoved() : (await Promise.all(clearable.map((r) => PostService.RemoveFromList(r.postId, r.targetId)))).length;
              toast({ text: t("posts.clearedRemoved", { count: n }) });
            } catch (err) {
              fail(err);
            }
            setDialog(null);
          }}
        >
          {clearable.length === 1 ? t("posts.clearOneBody") : t("posts.clearManyBody")}
          {clearable.length < removed.length ? " " + t("posts.keptStay") : ""}
        </Confirm>
      ) : null}
      {dialog?.kind === "bulkDelete" ? (
        <Confirm
          title={t("posts.bulkDeleteTitle", { count: selected.size })}
          keep={t("posts.keepThem")}
          go={t("posts.removeFromMyna")}
          danger
          onClose={() => setDialog(null)}
          onGo={async () => {
            try {
              report("removed", await PostService.BulkRemove(refs()));
            } catch (err) {
              fail(err);
            }
            setDialog(null);
          }}
        >
          {t("posts.bulkDeleteBody")}
        </Confirm>
      ) : null}
    </>
  );
}

function range2(flat: Post[], from: string, to: string): string[] {
  const a = flat.findIndex((p) => p.id === from);
  const b = flat.findIndex((p) => p.id === to);
  if (a < 0 || b < 0) return [to];
  return flat.slice(Math.min(a, b), Math.max(a, b) + 1).map((p) => p.id);
}

function CancelDialog({ post, target, names, platforms, onClose, onFail }: { post: Post; target: Target; names: Map<string, string>; platforms: Map<string, PlatformInfo>; onClose: () => void; onFail: (e: unknown) => void }) {
  const t = useT();
  const toast = useToast();
  const p = platforms.get(target.platform);
  const name = goText(p?.name);
  const onPlatform = p?.schedule === "native" && !!target.externalId;
  const go = async () => {
    try {
      await PostService.Cancel(post.id, target.id);
      toast({ text: !onPlatform ? t("posts.cancelledNothingSent") : p?.cancelDeletes ? t("posts.scheduleCancelledDeleted", { platform: name }) : t("posts.scheduleCancelledPrivate") });
    } catch (err) {
      onFail(err);
    }
    onClose();
  };
  return onPlatform && p?.cancelDeletes ? (
    <Confirm title={t("posts.cancelScheduleTitle")} keep={t("posts.keepSchedule")} go={t("posts.cancelSchedule")} danger onClose={onClose} onGo={go}>
      {t("posts.cancelDeletesBody", { account: names.get(target.accountId) ?? "", platform: name })}
    </Confirm>
  ) : onPlatform ? (
    <Confirm title={t("posts.cancelScheduleTitle")} keep={t("posts.keepSchedule")} go={t("posts.cancelSchedule")} danger onClose={onClose} onGo={go}>
      {t("posts.cancelPrivateBody", { account: names.get(target.accountId) ?? "", platform: name })}
    </Confirm>
  ) : (
    <Confirm title={t("posts.cancelSendTitle")} keep={t("posts.keepIt")} go={t("posts.cancelSend")} danger onClose={onClose} onGo={go}>
      {t("posts.cancelNothingBody", { platform: name || t("posts.thePlatform") })}
    </Confirm>
  );
}
