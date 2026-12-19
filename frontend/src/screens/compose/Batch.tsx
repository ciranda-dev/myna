// SPDX-License-Identifier: AGPL-3.0-only

import { useCallback, useEffect, useMemo, useState } from "react";
import * as PostService from "@bindings/postservice";
import type { BatchTime, Length, Media } from "@bindings/models";
import { useLive } from "@/lib/live";
import { useNav } from "@/lib/route";
import { batchIssues, batchSummary, buildBatch, emptyBatch, itemsFrom, serverFields, serverIssues, type BatchDraft, type BatchField, type BatchItem } from "@/lib/batch";
import { errorToast, toAppError, type AppError } from "@/lib/errors";
import { Button } from "@/ui/Button";
import { Field, Input } from "@/ui/Field";
import { LockLine } from "@/ui/Bits";
import { Icon } from "@/ui/icons";
import { useToast } from "@/ui/Toast";
import { chooseFiles } from "@/screens/compose/media";
import { Tags } from "@/screens/compose/SharedFields";
import { AccountChips } from "@/screens/compose/AccountChips";
import { batchProblem } from "@/lib/fit";
import { BatchRow } from "@/screens/compose/BatchRow";
import { BatchWhen } from "@/screens/compose/BatchWhen";
import { ImportDialog } from "@/screens/compose/ImportDialog";
import { useT } from "@/i18n/index";
import { goText } from "@/i18n/go";

const store = "myna.batch.v1";
const pageSize = 50;

function load(): BatchDraft {
  try {
    const d = JSON.parse(localStorage.getItem(store) ?? "null");
    if (d && typeof d === "object" && Array.isArray(d.items)) return { ...emptyBatch(), ...d };
  } catch {
    localStorage.removeItem(store);
  }
  return emptyBatch();
}

export function Batch({ media, startImport }: { media?: Media[]; startImport?: boolean }) {
  const t = useT();
  const { go } = useNav();
  const toast = useToast();
  const accountList = useLive((s) => s.accounts);
  const platformList = useLive((s) => s.platforms);
  const [draft, setDraft] = useState<BatchDraft>(load);
  const [times, setTimes] = useState<BatchTime[]>([]);
  const [previewError, setPreviewError] = useState("");
  const [previewing, setPreviewing] = useState(false);
  const [serverItems, setServerItems] = useState<AppError["items"]>([]);
  const [lengths, setLengths] = useState<Record<string, Record<string, Length | undefined> | null>>({});
  const [showIssues, setShowIssues] = useState(false);
  const [busy, setBusy] = useState(false);
  const [page, setPage] = useState(0);
  const [importing, setImporting] = useState(!!startImport);
  const accounts = useMemo(() => new Map(accountList.map((a) => [a.id, a])), [accountList]);
  const platforms = useMemo(() => new Map(platformList.map((p) => [p.id, p])), [platformList]);
  const ctx = useMemo(() => ({ accounts, platforms }), [accounts, platforms]);

  useEffect(() => {
    if (!media?.length) return;
    setDraft((d) => {
      const have = new Set(d.items.map((i) => i.media.path));
      return { ...d, items: [...d.items, ...itemsFrom(media.filter((m) => !have.has(m.path)))] };
    });
  }, [media]);

  useEffect(() => {
    const timer = setTimeout(() => localStorage.setItem(store, JSON.stringify(draft)), 300);
    return () => clearTimeout(timer);
  }, [draft]);

  const textKey = JSON.stringify([draft.items.map((i) => [i.title, i.description, i.tags]), draft.description, draft.tags, draft.dests]);
  useEffect(() => {
    if (!draft.items.length || !draft.dests.length) return;
    let live = true;
    const timer = setTimeout(() => {
      Promise.all((buildBatch(draft).items ?? []).map((n) => PostService.Lengths(n)))
        .then((all) => live && setLengths(Object.fromEntries(draft.items.map((it, i) => [it.key, all[i]]))))
        .catch(() => {});
    }, 200);
    return () => {
      live = false;
      clearTimeout(timer);
    };
    // textKey stands for the parts of the draft that change a length.
  }, [textKey]);

  const found = batchIssues(draft, { ...ctx, lengths });
  const scheduleKey = JSON.stringify([draft.items.map((i) => i.key), draft.dests, draft.mode, draft.date, draft.time, draft.every, draft.unit, draft.times, draft.manual]);
  useEffect(() => {
    if (!draft.items.length || !draft.dests.length) return setTimes([]);
    setPreviewing(true);
    const timer = setTimeout(() => {
      PostService.PreviewBatchSchedule(buildBatch(draft)).then(
        (list) => {
          setTimes(list ?? []);
          setPreviewError("");
          setPreviewing(false);
        },
        (err) => {
          setTimes([]);
          setPreviewError(toAppError(err).message);
          setPreviewing(false);
        },
      );
    }, 200);
    return () => clearTimeout(timer);
    // scheduleKey stands for the parts of the draft that change a time.
  }, [scheduleKey]);

  const update = useCallback((fn: (d: BatchDraft) => BatchDraft) => {
    setDraft(fn);
    setServerItems([]);
  }, []);
  const change = useCallback((key: string, patch: Partial<BatchItem>) => update((d) => ({ ...d, items: d.items.map((i) => (i.key === key ? { ...i, ...patch } : i)) })), [update]);
  const move = useCallback(
    (key: string, to: number) =>
      update((d) => {
        const items = d.items.filter((i) => i.key !== key);
        const it = d.items.find((i) => i.key === key);
        if (!it) return d;
        items.splice(Math.max(0, Math.min(items.length, to)), 0, it);
        return { ...d, items };
      }),
    [update],
  );
  const setTime = useCallback((key: string, date: string, time: string) => update((d) => ({ ...d, manual: { ...d.manual, [key]: { date, time } } })), [update]);
  const remove = useCallback((key: string) => update((d) => ({ ...d, items: d.items.filter((i) => i.key !== key) })), [update]);
  const toggle = (id: string) => update((d) => ({ ...d, dests: d.dests.includes(id) ? d.dests.filter((x) => x !== id) : [...d.dests, id] }));

  const server = serverIssues(serverItems, draft, ctx);
  const fieldsKey = JSON.stringify([found.fields, serverFields(serverItems, draft.items.length)]);
  // one array per row that keeps its identity while the marks stay the same, so memo(BatchRow) holds
  const rowFields = useMemo(() => {
    const [own, server] = JSON.parse(fieldsKey) as BatchField[][][];
    return own.map((f, i) => [...f, ...(server[i] ?? [])]);
  }, [fieldsKey]);
  const itemProblems = draft.items.map((_, i) => [...new Set([...(found.items[i] ?? []), ...(server[i] ?? [])])]);
  const issueLines = [...found.general, ...(previewError ? [goText(previewError)] : []), ...itemProblems.flatMap((ps, i) => ps.map((p) => t("compose.issueItem", { n: i + 1, title: (draft.items[i].title || draft.items[i].media.name).slice(0, 40), text: p })))];
  const pages = Math.ceil(draft.items.length / pageSize);
  const from = Math.min(page, Math.max(0, pages - 1)) * pageSize;
  const to = Math.min(draft.items.length, from + pageSize);

  const publish = async () => {
    if (busy) return;
    if (issueLines.length) return setShowIssues(true);
    setBusy(true);
    try {
      const b = await PostService.PublishBatch(buildBatch(draft, undefined, accounts));
      localStorage.removeItem(store);
      toast({ text: b?.name ? t("compose.batchScheduledIn", { count: draft.items.length, name: b.name }) : t("compose.batchScheduled", { count: draft.items.length }) });
      go({ to: "posts", view: "all", batch: b?.id });
    } catch (err) {
      const e = toAppError(err);
      if (e.items.length) {
        setServerItems(e.items);
        setShowIssues(true);
      } else toast(errorToast(err));
    }
    setBusy(false);
  };

  const discard = () => {
    const before = draft;
    localStorage.removeItem(store);
    go({ to: "posts", view: "all" });
    toast({ text: t("compose.batchDiscarded"), undo: () => localStorage.setItem(store, JSON.stringify(before)) });
  };

  const add = () => chooseFiles().then((m) => m && update((d) => ({ ...d, items: [...d.items, ...itemsFrom(m)] })), (err) => toast(errorToast(err)));

  return (
    <>
      <div className="head drag">
        <Button variant="ghost" icon="back" className="nodrag" onClick={() => go({ to: "posts", view: "all" })}>
          {t("compose.posts")}
        </Button>
        <h1>{t("compose.newBatch")}</h1>
        <span className="chipp num">
          {t("compose.fileCount", { count: draft.items.length })}
        </span>
        <span className="grow" />
        <button className="link small nodrag" onClick={() => setImporting(true)}>
          {t("compose.importJsonOrFolder")}
        </button>
      </div>
      <div className="cmp bcmp doodle">
        <section className="said" aria-label={t("compose.items")}>
          <div className="sec">
            <h2>{t("compose.sayEachOnce")}</h2>
            <span className="small muted">{t("compose.oneRowPerFile")}</span>
          </div>
          <div className="ball">
            <span className="eyebrow">{t("compose.sameForEvery")}</span>
            <Field label={t("compose.batchName")} htmlFor="bname">
              <Input id="bname" value={draft.name} placeholder={t("compose.batchNamePlaceholder")} onChange={(e) => update((d) => ({ ...d, name: e.target.value }))} />
            </Field>
            <div className="two">
              <Field label={t("compose.description")} htmlFor="bsdesc">
                <Input id="bsdesc" value={draft.description} placeholder={t("compose.batchDescriptionPlaceholder")} onChange={(e) => update((d) => ({ ...d, description: e.target.value }))} />
              </Field>
              <Field label={t("compose.tags")} htmlFor="bstags">
                <Tags id="bstags" tags={draft.tags} onChange={(tags) => update((d) => ({ ...d, tags }))} />
              </Field>
            </div>
            <span className="small muted">{t("compose.sharedHelp")}</span>
          </div>
          <ol className="blist">
            {draft.items.slice(from, to).map((it, n) => (
              <BatchRow key={it.key} item={it} index={from + n} last={from + n === draft.items.length - 1} shared={draft.description} problems={itemProblems[from + n]} fields={rowFields[from + n] ?? []} time={draft.mode === "manual" ? (draft.manual[it.key] ?? null) : undefined} onTime={setTime} change={change} move={move} remove={remove} />
            ))}
          </ol>
          {pages > 1 ? (
            <div className="row pager">
              <span className="small muted num grow">
                {t("compose.itemsRange", { from: from + 1, to, total: draft.items.length })}
              </span>
              <Button size="sm" disabled={from === 0} onClick={() => setPage(page - 1)}>
                {t("compose.previousPage", { count: pageSize })}
              </Button>
              <Button size="sm" disabled={to >= draft.items.length} onClick={() => setPage(page + 1)}>
                {t("compose.nextPage", { count: pageSize })}
              </Button>
            </div>
          ) : null}
          <button className="addfollow" onClick={add}>
            <Icon name="plus" size={16} />
            <span className="grow">
              <b>{t("compose.addMoreFiles")}</b>
            </span>
          </button>
        </section>
        <section className="echoes" aria-label={t("compose.accountsAndTimes")}>
          <div className="sec">
            <h2>{t("compose.postTo")}</h2>
            <span className="small muted">{t("compose.chosenOnce")}</span>
          </div>
          <AccountChips accounts={accounts} platforms={platforms} selected={draft.dests} toggle={toggle} why={(p) => batchProblem(p, draft.items.map((i) => i.media))} />
          <div className="sec">
            <h2>{t("compose.when")}</h2>
            <span className="small muted">{t("compose.tableShowsEvery")}</span>
          </div>
          <BatchWhen draft={draft} update={update} ctx={ctx} times={times} busy={previewing} error={previewError} from={from} to={to} />
        </section>
      </div>
      <div className="foot">
        <span className="sum">
          <Icon name="layers" size={18} />
          <span className="clip num">{batchSummary(draft, times)}</span>
        </span>
        {issueLines.length ? (
          <Button className="fix" icon="warn" aria-expanded={showIssues} onClick={() => setShowIssues((s) => !s)}>
            {t("compose.toFix", { count: issueLines.length })}
          </Button>
        ) : null}
        <Button variant="ghost" onClick={discard}>
          {t("compose.discard")}
        </Button>
        <Button variant="primary" size="xl" busy={busy} onClick={publish} aria-disabled={issueLines.length > 0}>
          {busy ? t("compose.scheduling") : t("compose.scheduleCount", { count: draft.items.length })}
        </Button>
        {showIssues && issueLines.length ? (
          <div className="issues" role="alert">
            {issueLines.map((line) => (
              <button key={line} onClick={() => setShowIssues(false)}>
                <span className="danger-text">
                  <Icon name="warn" size={16} />
                </span>
                <span>{line}</span>
              </button>
            ))}
          </div>
        ) : null}
      </div>
      <LockLine />
      {importing ? <ImportDialog dests={draft.dests} onClose={() => setImporting(false)} /> : null}
    </>
  );
}
