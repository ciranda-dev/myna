// SPDX-License-Identifier: AGPL-3.0-only

import { memo } from "react";
import type { BatchStatus, PlatformInfo, Post } from "@bindings/models";
import { useLive } from "@/lib/live";
import { pct, postStatus, resuming, targetLine } from "@/lib/status";
import { left, size, speedEta } from "@/lib/format";
import { Button } from "@/ui/Button";
import { Checkbox } from "@/ui/Field";
import { Status } from "@/ui/Bits";
import { Icon } from "@/ui/icons";
import { useT, type Key } from "@/i18n/index";
import { rich } from "@/i18n/rich";

export type BatchAction = "pause" | "resume" | "retry" | "cancel";

interface Props {
  batch: BatchStatus;
  posts: Post[];
  platforms: Map<string, PlatformInfo>;
  checked: boolean;
  openId?: string;
  onCheck: (batch: BatchStatus, on: boolean) => void;
  onOpen: (id: string) => void;
  onAct: (batch: BatchStatus, action: BatchAction) => void;
}

export function aggregate(b: BatchStatus) {
  const c = b.counts ?? {};
  const n = (...k: string[]) => k.reduce((s, x) => s + (c[x] ?? 0), 0);
  return { sent: n("published", "draft"), up: n("uploading", "processing", "posting"), line: n("waiting"), scheduled: n("scheduled"), failed: n("failed"), cancelled: n("cancelled", "blocked") };
}

export const BatchGroup = memo(function BatchGroup({ batch, posts, platforms, checked, openId, onCheck, onOpen, onAct }: Props) {
  const t = useT();
  const a = aggregate(batch);
  const done = batch.total ? batch.sent / batch.total : batch.status === "done" ? 1 : 0;
  const parts: [number, Key][] = [
    [a.sent, "posts.batchSent"],
    [a.up, batch.paused ? "posts.batchPausedCount" : "posts.batchUploading"],
    [a.line, "posts.batchInLine"],
    [a.scheduled, "posts.batchScheduled"],
    [a.cancelled, "posts.batchCancelled"],
  ];
  const open = batch.status !== "done" && batch.status !== "cancelled";
  return (
    <section className={"bgroup" + (batch.paused ? " paused" : "")} aria-label={t("posts.batchLabel", { name: batch.name })}>
      <div className="bh">
        <Checkbox checked={checked} visible onChange={(on) => onCheck(batch, on)} label={t("posts.selectBatch", { name: batch.name })} />
        <span className="tile sm">
          <Icon name="layers" size={18} />
        </span>
        <span className="grow t">
          <b className="clip">{batch.name}</b>
          <span className="small muted">{t("posts.batchCount", { count: posts.length })}</span>
        </span>
        {open ? (
          <Button size="sm" icon={batch.paused ? "play" : "pause"} onClick={() => onAct(batch, batch.paused ? "resume" : "pause")}>
            {batch.paused ? t("posts.resume") : t("posts.pause")}
          </Button>
        ) : null}
        {a.failed ? (
          <Button size="sm" icon="retry" onClick={() => onAct(batch, "retry")}>
            {t("posts.retryFailedOnly", { count: a.failed })}
          </Button>
        ) : null}
        {open ? (
          <Button size="sm" variant="ghost" className="danger-text" onClick={() => onAct(batch, "cancel")}>
            {t("posts.cancelAll")}
          </Button>
        ) : null}
      </div>
      <div className="bagg">
        <span className={"bar big" + (batch.paused ? " off" : "")} role="progressbar" aria-label={t("posts.batchProgress", { name: batch.name })} aria-valuenow={pct(done)} aria-valuemin={0} aria-valuemax={100}>
          <i style={{ width: pct(done) + "%" }} />
        </span>
        <span className="num">
          {parts
            .filter(([k]) => k)
            .map(([k, l], i) => (
              <span key={l}>
                {i ? " · " : ""}
                {rich(t(l, { count: k }), { b: (s) => <b>{s}</b> })}
              </span>
            ))}
          {a.failed ? (
            <b className="danger-text">
              {parts.some(([k]) => k) ? " · " : ""}
              {t("posts.batchFailed", { count: a.failed })}
            </b>
          ) : null}
        </span>
        <span className="grow" />
        {batch.total ? (
          <span className="muted num">
            {t("posts.sizeOf", { sent: size(batch.sent), total: size(batch.total) })}
            {batch.paused ? " · " + t("posts.batchPaused") : batch.eta ? " · " + left(batch.eta) : ""}
          </span>
        ) : null}
      </div>
      {posts.map((p, i) => (
        <BatchItemRow key={p.id} post={p} index={i} paused={batch.paused} platforms={platforms} open={openId === p.id} onOpen={onOpen} />
      ))}
    </section>
  );
});

function BatchItemRow({ post, index, paused, platforms, open, onOpen }: { post: Post; index: number; paused: boolean; platforms: Map<string, PlatformInfo>; open: boolean; onOpen: (id: string) => void }) {
  const t = useT();
  const roots = (post.targets ?? []).filter((x) => !x.after);
  const live = roots.find((x) => x.status === "uploading");
  const back = roots.find(resuming);
  const held = useLive((s) => s.queuePaused);
  const said = roots.map((x) => targetLine(x, post, platforms.get(x.platform), held)).find(Boolean) ?? "";
  const failed = roots.some((x) => x.status === "failed");
  return (
    <button className="bi" aria-current={open || undefined} onClick={() => onOpen(post.id)}>
      <span className="num muted">{index + 1}</span>
      <span className="clip strong">{post.title || post.media?.[0]?.name || t("posts.untitled")}</span>
      <Status view={paused && (live || back) ? { tone: "queued", label: t("posts.statusPaused") } : postStatus(post, held)} />
      <span className="binfo">
        {live && !paused ? (
          <>
            <span className="bar">
              <i style={{ width: pct(live.progress) + "%" }} />
            </span>
            <span className="num pct">{pct(live.progress)}%</span>
            <span className="clip num muted">{speedEta(live.speed, live.eta)}</span>
          </>
        ) : (
          <span className={"clip" + (failed ? " danger-text" : " muted")}>{paused && (live || back) ? t("posts.pausedHere") : said}</span>
        )}
      </span>
    </button>
  );
}
