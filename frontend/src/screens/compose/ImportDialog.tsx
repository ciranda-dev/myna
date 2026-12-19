// SPDX-License-Identifier: AGPL-3.0-only

import { useState } from "react";
import { Dialogs } from "@wailsio/runtime";
import * as PostService from "@bindings/postservice";
import type { ImportItem } from "@bindings/models";
import { useLive } from "@/lib/live";
import { useNav } from "@/lib/route";
import { errorToast, isCancelled, toAppError } from "@/lib/errors";
import { when } from "@/lib/format";
import { Button } from "@/ui/Button";
import { Dialog } from "@/ui/Dialog";
import { Input } from "@/ui/Field";
import { Note, Skeleton, skelWidth } from "@/ui/Bits";
import { Icon, PlatformIcon } from "@/ui/icons";
import { useToast } from "@/ui/Toast";
import { t, useT } from "@/i18n/index";
import { goText } from "@/i18n/go";

function notFound(message: string, from: string): string {
  const m = /^(?:myna: )?open (.+): no such file or directory$/.exec(message);
  if (!m) return goText(message.replace(/^myna: /, ""));
  const folder = from.replace(/[\\/][^\\/]*\.json$/i, "");
  return t("compose.fileNotFound", { path: m[1].startsWith(folder) ? m[1].slice(folder.length + 1) : m[1] });
}

const base = (p: string) => p.split(/[\\/]/).filter(Boolean).pop() ?? p;

export function ImportDialog({ dests, onClose }: { dests: string[]; onClose: () => void }) {
  const t = useT();
  const { go } = useNav();
  const toast = useToast();
  const accounts = useLive((s) => s.accounts);
  const [path, setPath] = useState("");
  const [items, setItems] = useState<ImportItem[] | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const names = new Map(accounts.map((a) => [a.id, a]));

  const read = async (p: string) => {
    if (!p.trim()) return;
    setPath(p);
    setBusy(true);
    setError("");
    try {
      setItems((await PostService.ImportBatch(p.trim(), dests))?.items ?? []);
    } catch (err) {
      setItems(null);
      setError(toAppError(err).message);
    }
    setBusy(false);
  };

  const choose = async (folder: boolean) => {
    try {
      const p = await Dialogs.OpenFile({ CanChooseFiles: !folder, CanChooseDirectories: folder, Title: t(folder ? "compose.chooseFolderOfVideos" : "compose.chooseJsonFile"), Filters: folder ? [] : [{ DisplayName: "JSON", Pattern: "*.json" }] });
      if (typeof p === "string" && p) read(p);
    } catch (err) {
      if (!isCancelled(err)) setError(t("compose.noFilePicker"));
    }
  };

  const ready = (items ?? []).filter((i) => !i.problems?.length);
  const bad = (items?.length ?? 0) - ready.length;

  const create = async () => {
    setBusy(true);
    try {
      const b = await PostService.PublishBatch({ name: base(path).replace(/\.json$/i, ""), items: ready.map((i) => i.post), schedule: null });
      toast({ text: t("compose.createdItems", { count: ready.length }) });
      onClose();
      go({ to: "posts", view: "all", batch: b?.id });
    } catch (err) {
      toast(errorToast(err));
      setBusy(false);
    }
  };

  return (
    <Dialog label={t("compose.importBatch")} onClose={onClose} kind="wide">
      <h2>{t("compose.importBatch")}</h2>
      <p className="muted">{t("compose.importHelp")}</p>
      <div className="row tight">
        <Button icon="doc" onClick={() => choose(false)}>
          {t("compose.jsonFile")}
        </Button>
        <Button icon="layers" onClick={() => choose(true)}>
          {t("compose.folder")}
        </Button>
        <form
          className="grow row tight"
          onSubmit={(e) => {
            e.preventDefault();
            read(path);
          }}
        >
          <Input className="grow" aria-label={t("compose.pathOfFile")} placeholder={t("compose.orTypePath")} value={path} onChange={(e) => setPath(e.target.value)} />
          <Button type="submit" busy={busy && !items} disabled={!path.trim()}>
            {t("compose.read")}
          </Button>
        </form>
      </div>
      {error ? <Note tone="err">{goText(error)}</Note> : null}
      {!dests.length ? <Note>{t("compose.noAccountItems")}</Note> : null}
      {busy && !items ? (
        <div className="ptable itable" role="status" aria-busy="true" aria-label={t("compose.readingFile")}>
          <div className="pr ph">
            <span>#</span>
            <span>{t("compose.file")}</span>
            <span>{t("compose.title")}</span>
            <span>{t("compose.accountsAndTime")}</span>
          </div>
          {[0, 1, 2].map((i) => (
            <div className="irow" key={i}>
              <div className="pr">
                <Skeleton w={14} h={12} />
                <Skeleton w={skelWidth(i, 1.1)} h={13} />
                <Skeleton w={skelWidth(i + 2, 1.1)} h={13} />
                <Skeleton w={skelWidth(i + 4, 1.2)} h={13} />
              </div>
            </div>
          ))}
        </div>
      ) : null}
      {items ? (
        items.length ? (
          <div className="ptable itable" role="table" aria-label={t("compose.itemsInFile")}>
            <div className="pr ph" role="row">
              <span>#</span>
              <span>{t("compose.file")}</span>
              <span>{t("compose.title")}</span>
              <span>{t("compose.accountsAndTime")}</span>
            </div>
            {items.map((it) => (
              <div key={it.index} className={"irow" + (it.problems?.length ? " bad" : "")} role="row">
                <div className="pr">
                  <span className="num muted">{it.index + 1}</span>
                  <span className="clip">{base(it.post.media?.[0] ?? it.source)}</span>
                  <span className="clip strong">{it.post.title || t("compose.noTitle")}</span>
                  <span className="row tight clip">
                    {(it.post.targets ?? []).map((x) => {
                      const a = names.get(x.accountId);
                      return a ? <PlatformIcon key={x.id} id={a.platform} size={16} /> : null;
                    })}
                    <span className="clip">{(it.post.targets ?? []).map((x) => names.get(x.accountId)?.name ?? x.accountId).join(", ") || t("compose.noAccount")}</span>
                    <span className="muted num">{it.post.scheduleAt ? when(new Date(it.post.scheduleAt)) : t("compose.now")}</span>
                  </span>
                </div>
                {(it.problems ?? []).map((p, i) => (
                  <p className="iprob" key={i}>
                    <Icon name="warn" size={14} />
                    {notFound(p.message, path)}
                  </p>
                ))}
                {it.unused?.length ? <p className="iunused small muted">{t("compose.notUsed", { fields: it.unused.join("; ") })}</p> : null}
              </div>
            ))}
          </div>
        ) : (
          <Note tone="warn">{t("compose.foundNothing")}</Note>
        )
      ) : null}
      <div className="acts">
        {items?.length ? (
          <span className="small muted grow">
            {bad ? t("compose.readyWithProblems", { ready: ready.length, count: bad }) : t("compose.readyCount", { count: ready.length })}
          </span>
        ) : null}
        <Button onClick={onClose} data-autofocus>
          {t("common.cancel")}
        </Button>
        <Button variant="primary" busy={busy && !!items} disabled={!ready.length} onClick={create}>
          {t("compose.createItems", { count: ready.length })}
        </Button>
      </div>
    </Dialog>
  );
}
