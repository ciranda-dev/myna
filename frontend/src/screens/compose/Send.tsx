// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useRef } from "react";
import type { Draft } from "@/lib/compose";
import { useLive } from "@/lib/live";
import { pct, targetLine, targetStatus } from "@/lib/status";
import { Button } from "@/ui/Button";
import { Skeleton, Status, skelWidth } from "@/ui/Bits";
import { Icon, PlatformIcon } from "@/ui/icons";
import { Poster } from "@/screens/posts/Poster";
import { useT } from "@/i18n/index";

const landed = (s: string) => s !== "uploading" && s !== "processing" && s !== "posting" && s !== "waiting";
const good = (s: string) => s === "published" || s === "draft" || s === "scheduled";

export function Send({ postId, draft, onLeave }: { postId: string; draft: Draft; onLeave: () => void }) {
  const t = useT();
  const post = useLive((s) => s.posts.get(postId));
  const accounts = useLive((s) => s.accounts);
  const platforms = useLive((s) => s.platforms);
  const paused = useLive((s) => s.queuePaused);
  const done = useRef<HTMLButtonElement>(null);
  const targets = post?.targets ?? [];
  const roots = targets.filter((t) => !t.after);
  const later = roots.some((t) => t.status === "scheduled" || !!(t.scheduleAt ?? post?.scheduleAt));
  const finished = !!post && roots.every((t) => landed(t.status) || (t.status === "waiting" && !!(t.scheduleAt ?? post.scheduleAt)));
  useEffect(() => {
    if (finished) done.current?.focus();
  }, [finished]);
  const failed = roots.filter((t) => t.status === "failed").length;
  const title = t(!finished ? (later ? "compose.scheduling" : "compose.publishing") : failed === roots.length ? "compose.nothingWentOut" : failed ? "compose.sentWithProblems" : later ? "compose.scheduled" : "compose.published");
  const order = roots.flatMap((t) => [t, ...targets.filter((f) => f.after === t.id)]);
  return (
    <div className="send" role="status" aria-live="polite">
      <div className="box">
        <div className="src">
          <Poster id={draft.media[0]?.path ?? postId} w={54} h={96} src={draft.thumb.startsWith("data:") ? draft.thumb : undefined} />
          <div>
            <h2>{title}</h2>
            <span className="muted">{post?.title || draft.title}</span>
          </div>
        </div>
        <ul className="stair" aria-busy={!post || undefined}>
          {!post
            ? draft.dests.map((id, i) => (
                <li key={id} className="step" style={{ ["--n" as string]: Math.min(i, 4), ["--i" as string]: i }}>
                  <Skeleton w={28} h={28} r={7} className="pi" />
                  <Skeleton w={skelWidth(i, 1.2)} h={15} />
                  <Skeleton w={96} h={14} />
                  <span />
                  <span className="ln">
                    <Skeleton w={skelWidth(i + 2, 0.6)} h={12} />
                  </span>
                </li>
              ))
            : null}
          {order.map((x, i) => {
            const a = accounts.find((acc) => acc.id === x.accountId);
            const p = platforms.find((pl) => pl.id === x.platform);
            const s = post ? targetStatus(x, post, p, paused) : { tone: "waiting" as const, label: t("compose.waiting") };
            const line = post ? targetLine(x, post, p, paused) : "";
            const step = Math.min(roots.findIndex((r) => r.id === (x.after || x.id)), 4);
            return (
              <li key={x.id} className={"step" + (x.after ? " then" : "") + (good(x.status) ? " land" : "")} style={{ ["--n" as string]: step, ["--i" as string]: i }}>
                <PlatformIcon id={x.platform} name={p?.name} size={28} />
                <b className="clip">
                  {x.after ? (
                    <span className="thn">
                      <Icon name="then" size={15} />
                      {t("compose.then")}
                    </span>
                  ) : null}
                  <span className="clip" title={a?.name}>{a?.name}</span>
                </b>
                <Status view={s} />
                <span />
                <span className="ln">
                  {x.status === "uploading" || x.status === "posting" ? (
                    <>
                      <span className="bar" role="progressbar" aria-valuenow={pct(x.progress)} aria-label={t("compose.uploadTo", { account: a?.name ?? "" })}>
                        <i style={{ width: pct(x.progress) + "%" }} />
                      </span>
                      <span className="num muted small pct">{pct(x.progress)}%</span>
                    </>
                  ) : (
                    <span className="small muted clip">{x.url ? x.url.replace(/^https:\/\//, "") : line}</span>
                  )}
                </span>
              </li>
            );
          })}
        </ul>
        <div className="row">
          <span className="small muted grow">{finished ? (failed ? t("compose.retryFromPosts") : "") : t("compose.canLeave")}</span>
          <Button ref={done} variant={finished ? "primary" : "default"} onClick={onLeave}>
            {t(finished ? "compose.seeInPosts" : "compose.keepGoingBackground")}
          </Button>
        </div>
      </div>
    </div>
  );
}
