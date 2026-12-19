// SPDX-License-Identifier: AGPL-3.0-only

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import * as PostService from "@bindings/postservice";
import type { Length, Plan, Preview } from "@bindings/models";
import { retryLive, useLive } from "@/lib/live";
import { useNav } from "@/lib/route";
import { buildPost, emptyDraft, fromPost, issues as findIssues, keepNote, newKey, timeFor, type CreatorState, type Draft, type Issue } from "@/lib/compose";
import { errorToast, toAppError } from "@/lib/errors";
import { effective, hints } from "@/lib/schema";
import { HintText } from "@/screens/compose/SchemaField";
import { shortPath, when } from "@/lib/format";
import { Button } from "@/ui/Button";
import { EmptyState, LoadError, LockLine, Note } from "@/ui/Bits";
import { ComposeSkeleton } from "@/screens/compose/ComposeSkeleton";
import { Icon, Mark } from "@/ui/icons";
import { useToast } from "@/ui/Toast";
import { chooseFiles } from "@/screens/compose/media";
import { MediaCard } from "@/screens/compose/MediaCard";
import { SharedFields } from "@/screens/compose/SharedFields";
import { Destinations } from "@/screens/compose/Destinations";
import { Send } from "@/screens/compose/Send";
import { Batch } from "@/screens/compose/Batch";
import { joinAnd, unfit } from "@/lib/fit";
import { useT } from "@/i18n/index";
import { goText } from "@/i18n/go";
import { rich } from "@/i18n/rich";

const store = "myna.draft.v1";

function load(): Draft {
  try {
    const d = JSON.parse(localStorage.getItem(store) ?? "null");
    if (d && typeof d === "object" && Array.isArray(d.dests)) return { ...emptyDraft(), ...d };
  } catch {
    localStorage.removeItem(store);
  }
  return emptyDraft();
}

export function Compose() {
  const { route } = useNav();
  if (route.to === "compose" && route.pending) return <ComposeSkeleton batch={route.pending > 1} rows={route.pending} />;
  if (route.to === "compose" && (route.batch || route.import || (route.media?.length ?? 0) > 1 && route.media?.some((m) => m.kind === "video"))) {
    return <Batch media={route.media} startImport={route.import} />;
  }
  return <Single />;
}

function Single() {
  const t = useT();
  const { route, go } = useNav();
  const accountList = useLive((s) => s.accounts);
  const platformList = useLive((s) => s.platforms);
  const accountsState = useLive((s) => s.load.accounts);
  const toast = useToast();
  const [draft, setDraft] = useState<Draft>(load);
  const [plans, setPlans] = useState<Record<string, Plan>>({});
  const [planning, setPlanning] = useState(false);
  const [previews, setPreviews] = useState<Record<string, Preview | undefined>>({});
  const [lengths, setLengths] = useState<Record<string, Length | undefined>>({});
  const [creators, setCreators] = useState<Record<string, CreatorState | undefined>>({});
  const [server, setServer] = useState<Issue[]>([]);
  const [showIssues, setShowIssues] = useState(false);
  const [busy, setBusy] = useState(false);
  const [sent, setSent] = useState<string | null>(null);
  const accounts = useMemo(() => new Map(accountList.map((a) => [a.id, a])), [accountList]);
  const platforms = useMemo(() => new Map(platformList.map((p) => [p.id, p])), [platformList]);
  const loadCreator = useCallback((acc: string) => {
    setCreators((c) => (c[acc] ? c : { ...c, [acc]: {} }));
    PostService.Creator(acc).then(
      (info) => setCreators((c) => ({ ...c, [acc]: info ? { info } : { error: t("compose.noSettings") } })),
      (err) => setCreators((c) => ({ ...c, [acc]: { error: toAppError(err).message } })),
    );
  }, []);
  const ctx = useMemo(() => ({ accounts, platforms, creators, loadCreator }), [accounts, platforms, creators, loadCreator]);

  useEffect(() => {
    if (route.to !== "compose") return;
    if (route.from) setDraft(fromPost(route.from));
    else if (route.media?.length) setDraft((d) => ({ ...d, media: route.media ?? [], thumb: "" }));
  }, [route]);

  useEffect(() => {
    const timer = setTimeout(() => localStorage.setItem(store, JSON.stringify({ ...draft, thumb: draft.thumb.startsWith("data:") ? "" : draft.thumb })), 300);
    return () => clearTimeout(timer);
  }, [draft]);

  useEffect(() => {
    for (const acc of draft.dests) if (platforms.get(accounts.get(acc)?.platform ?? "")?.creator && !creators[acc]) loadCreator(acc);
    // creators is left out: each account is read once here, and again when its tab opens.
  }, [draft.dests, accounts, platforms, loadCreator]);

  const planKey = JSON.stringify([draft.dests, draft.when, draft.date, draft.time, draft.own, draft.follow, draft.media.length, draft.options]);
  useEffect(() => {
    if (!draft.dests.length) return;
    setPlanning(true);
    const timer = setTimeout(() => {
      PostService.Plans(buildPost(draft, ctx))
        .then((list) => setPlans(Object.fromEntries((list ?? []).map((p) => [p.target, p]))))
        .catch(() => {})
        .finally(() => setPlanning(false));
    }, 250);
    return () => clearTimeout(timer);
    // planKey stands for the parts of the draft that change a plan.
  }, [planKey, ctx]);

  const textKey = JSON.stringify([draft.dests, draft.title, draft.description, draft.tags, draft.custom]);
  useEffect(() => {
    if (!draft.dests.length) return;
    let live = true;
    const timer = setTimeout(() => {
      PostService.Lengths(buildPost(draft, ctx))
        .then((m) => live && setLengths(m ?? {}))
        .catch(() => {});
    }, 150);
    return () => {
      live = false;
      clearTimeout(timer);
    };
    // textKey stands for the parts of the draft that change a length.
  }, [textKey, ctx]);

  const update = (fn: (d: Draft) => Draft) => {
    setDraft(fn);
    setServer([]);
  };

  // A new file unselects the accounts that cannot post it, with an undo.
  const mediaKey = draft.media.map((m) => [m.path, m.size, m.duration].join(" ")).join("\n");
  const known = platforms.size > 0 && accounts.size > 0;
  // A draft reopened with the same file keeps what the person chose, also after an undo.
  const checked = useRef(mediaKey);
  useEffect(() => {
    if (!known || checked.current === mediaKey) return;
    checked.current = mediaKey;
    const off = unfit(draft.dests, draft.media, accounts, platforms);
    if (!off.length) return;
    const active = draft.active;
    const gone = new Set(off.map((o) => o.id));
    update((d) => {
      const dests = d.dests.filter((id) => !gone.has(id));
      return { ...d, dests, active: gone.has(d.active) ? (dests[0] ?? "") : d.active };
    });
    const a = accounts.get(off[0].id);
    const name = (platforms.get(a?.platform ?? "")?.name ?? "") + " · " + (a?.name ?? "");
    toast({
      text: off.length === 1 ? t("compose.unselectedOne", { name, why: off[0].why }) : t("compose.unselectedMany", { count: off.length, why: off[0].why }),
      undo: () => update((d) => ({ ...d, dests: [...d.dests, ...[...gone].filter((id) => !d.dests.includes(id))], active: gone.has(active) ? active : d.active })),
    });
  }, [mediaKey, known]);
  const setPreview = useCallback((acc: string, p: Preview | undefined) => setPreviews((x) => (x[acc] === p ? x : { ...x, [acc]: p })), []);

  const local = findIssues(draft, { accounts, platforms, previews, creators, lengths });
  const consents = [
    ...new Map(
      draft.dests.flatMap((acc) => {
        const p = platforms.get(accounts.get(acc)?.platform ?? "");
        return p ? hints(p.notices, effective(p.fields ?? [], draft.options[acc])).filter((h) => h.links?.length).map((h) => [h.text, h] as const) : [];
      }),
    ).values(),
  ];
  const all = [...local, ...server.filter((s) => !local.some((l) => l.text === s.text))];
  const rootCount = draft.dests.length;
  const followCount = draft.dests.filter((a) => draft.follow[a]?.to).length;
  const times = new Set(draft.dests.map((a) => timeFor(draft, a)?.getTime() ?? 0));
  const later = [...times].some(Boolean);
  const first = timeFor(draft, draft.dests[0] ?? "");
  const accountsText = t("compose.accountCount", { count: rootCount });
  const summary = !rootCount
    ? t("compose.noAccountYet")
    : (followCount ? t("compose.summaryFollowUps", { accounts: accountsText, count: followCount }) : accountsText) + " · " + (times.size > 1 ? t("compose.differentTimes", { count: times.size }) : first ? when(first) : t("compose.rightNow"));

  const publish = async () => {
    if (busy) return;
    if (all.length) return setShowIssues(true);
    setBusy(true);
    try {
      const post = await PostService.Publish(buildPost(draft, ctx));
      if (post) setSent(post.id);
    } catch (err) {
      const e = toAppError(err);
      if (e.problems.length) {
        setServer(
          e.problems.map((p) => {
            const acc = p.target.replace(/^[tf]-/, "") || null;
            const a = acc ? accounts.get(acc) : undefined;
            const text = goText(p.message.replace(/^myna: /, ""));
            return { account: acc, text: a ? t("compose.issueFor", { who: (platforms.get(a.platform)?.name ?? a.platform) + " · " + a.name, text }) : text };
          }),
        );
        setShowIssues(true);
      } else toast({ text: goText(e.message), error: true });
    }
    setBusy(false);
  };

  const finish = (open?: string) => {
    localStorage.removeItem(store);
    setDraft({ ...emptyDraft(), key: newKey() });
    go({ to: "posts", view: "all", open });
  };

  const discard = () => {
    const before = draft;
    localStorage.removeItem(store);
    setDraft(emptyDraft());
    go({ to: "posts", view: "all" });
    toast({ text: t("compose.draftDiscarded"), undo: () => localStorage.setItem(store, JSON.stringify(before)) });
  };

  const pick = () =>
    chooseFiles().then(
      (m) => m && (m.length > 1 && m.some((x) => x.kind === "video") ? go({ to: "compose", media: m }) : update((d) => ({ ...d, media: m, thumb: "" }))),
      (err) => toast(errorToast(err)),
    );

  const header = (
    <div className="head drag">
      <Button variant="ghost" icon="back" className="nodrag" onClick={() => go({ to: "posts", view: "all" })}>
        {t("compose.posts")}
      </Button>
      <h1>{t("compose.newPost")}</h1>
      <span className="grow" />
      {draft.media.length ? (
        <span className="small muted">{t("compose.savedAsDraft")}</span>
      ) : (
        <button className="link small nodrag" onClick={() => go({ to: "compose", batch: true, import: true })}>
          {t("compose.importBatchJsonOrFolder")}
        </button>
      )}
    </div>
  );

  if (!accountList.length && accountsState === "loading") return <ComposeSkeleton empty={!draft.media.length} />;
  if (!accountList.length && accountsState === "error") {
    return (
      <>
        {header}
        <div className="body doodle">
          <LoadError what={t("compose.yourAccounts")} onRetry={retryLive} />
        </div>
      </>
    );
  }
  if (!accountList.length) {
    return (
      <>
        {header}
        <div className="body doodle">
          <EmptyState icon="link" title={t("compose.connectFirst")} action={<Button variant="primary" onClick={() => go({ to: "settings", page: "accounts" })}>{t("compose.goToAccounts")}</Button>}>
            <p>{platformList.length ? t("compose.ownKeys", { platforms: joinAnd(platformList.map((p) => p.name), true) }) : t("compose.ownKeysAny")}</p>
          </EmptyState>
        </div>
      </>
    );
  }

  if (!draft.media.length) {
    return (
      <>
        {header}
        <div className="cmp-empty doodle">
          <button className="dropzone" onClick={pick}>
            <span className="dz">
              <Mark size={84} />
              <h2>{t("compose.dropMedia")}</h2>
              <span className="muted">{t("compose.dropHelp")}</span>
              <span className="btn primary lg">
                <Icon name="upload" size={18} />
                {t("compose.chooseFile")}
              </span>
            </span>
          </button>
        </div>
        <LockLine />
      </>
    );
  }

  const keep = keepNote(draft, ctx);
  return (
    <>
      {header}
      <div className="cmp doodle">
        <section className="said" aria-label={t("compose.sharedByEvery")}>
          <div className="sec">
            <h2>{t("compose.sayItOnce")}</h2>
            <span className="small muted">{t("compose.everyAccountStarts")}</span>
          </div>
          <MediaCard draft={draft} update={update} onReplace={pick} />
          {keep ? (
            <Note>
              <b>{t("compose.keepFile", { count: draft.media.length, when: when(keep.until) })}</b> {t(draft.media[0]?.kind === "image" ? "compose.noCopyPictures" : draft.media.length > 1 ? "compose.noCopyVideos" : "compose.noCopyVideo")}{" "}
              {rich(
                t("compose.readsWhenSends", { files: joinAnd(draft.media.map((_, i) => `<f${i}>${i}</f${i}>`)), platforms: joinAnd(keep.platforms) }),
                Object.fromEntries(
                  draft.media.map((m, i) => [
                    "f" + i,
                    () => (
                      <span className="num" title={m.path}>
                        {shortPath(m.path)}
                      </span>
                    ),
                  ]),
                ),
              )}
            </Note>
          ) : null}
          <SharedFields draft={draft} update={update} platforms={platformList} accounts={accounts} />
        </section>
        <section className="echoes" aria-label={t("compose.accounts")}>
          <Destinations draft={draft} update={update} ctx={ctx} plans={plans} lengths={lengths} planning={planning} issues={all} setPreview={setPreview} />
        </section>
      </div>
      {consents.length ? (
        <div className="consent">
          {consents.map((h) => (
            <p key={h.text}>
              <HintText hint={h} />
            </p>
          ))}
        </div>
      ) : null}
      <div className="foot">
        <span className="sum">
          <Icon name="send" size={18} />
          <span className="clip">{summary}</span>
        </span>
        {all.length ? (
          <Button className="fix" icon="warn" aria-expanded={showIssues} onClick={() => setShowIssues((s) => !s)}>
            {t("compose.toFix", { count: all.length })}
          </Button>
        ) : null}
        <Button variant="ghost" onClick={discard}>
          {t("compose.discard")}
        </Button>
        <Button variant="primary" size="xl" busy={busy} onClick={publish} aria-disabled={all.length > 0}>
          {busy ? t(later ? "compose.scheduling" : "compose.publishing") : rootCount ? t(later ? "compose.scheduleTo" : "compose.publishTo", { count: rootCount }) : t(later ? "compose.schedule" : "compose.publish")}
        </Button>
        {showIssues && all.length ? (
          <div className="issues" role="alert">
            {all.map((i, n) => (
              <button
                key={n}
                onClick={() => {
                  if (i.account && draft.dests.includes(i.account)) update((d) => ({ ...d, active: i.account! }));
                  setShowIssues(false);
                }}
              >
                <span className="danger-text">
                  <Icon name="warn" size={16} />
                </span>
                <span>{i.text}</span>
              </button>
            ))}
          </div>
        ) : null}
      </div>
      <LockLine />
      {sent ? <Send postId={sent} draft={draft} onLeave={() => finish(sent)} /> : null}
    </>
  );
}
