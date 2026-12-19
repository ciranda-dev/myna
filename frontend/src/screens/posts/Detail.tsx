// SPDX-License-Identifier: AGPL-3.0-only

import { useMemo, useState, type ReactNode } from "react";
import { Browser, Clipboard } from "@wailsio/runtime";
import * as PostService from "@bindings/postservice";
import type { Account, PlatformInfo, Post, Target } from "@bindings/models";
import { originOf, readOnly } from "@/lib/posts";
import { useLive } from "@/lib/live";
import { pct, targetLine, targetStatus, targetTime } from "@/lib/status";
import { ago, clock, duration, platformName, readable, speedEta, weekdayTime, when } from "@/lib/format";
import { errorToast } from "@/lib/errors";
import { useNav } from "@/lib/route";
import { usePrefValue } from "@/lib/prefs";
import { Avatar } from "@/ui/Avatar";
import { Button, IconButton } from "@/ui/Button";
import { Checkbox } from "@/ui/Field";
import { EmptyState, Note, Pill, Skeleton, Status, skelWidth } from "@/ui/Bits";
import { Icon } from "@/ui/icons";
import { useToast } from "@/ui/Toast";
import { useLang, useT } from "@/i18n/index";
import { goText } from "@/i18n/go";

export type DestAction = "reschedule" | "cancel" | "delete" | "publishNow" | "retry" | "remove";

interface DetailProps {
  post?: Post;
  loading?: boolean;
  accounts: Map<string, Account>;
  platforms: Map<string, PlatformInfo>;
  selected: ReadonlySet<string>;
  onSelect: (ref: string, on: boolean) => void;
  onClose: () => void;
  page?: boolean;
  onAsk: (action: DestAction, post: Post, target: Target) => void;
  onApprove: (post: Post) => void;
  onReject: (post: Post) => void;
}

export function Detail({ post, loading, accounts, platforms, selected, onSelect, onClose, page, onAsk, onApprove, onReject }: DetailProps) {
  const t = useT();
  const { go } = useNav();
  if (!post && loading) return <DetailSkeleton />;
  if (!post) {
    return (
      <aside className="detail" id="detail" aria-label={t("posts.detailsLabel")}>
        <EmptyState icon="panel">
          <p>{t("posts.pickPost")}</p>
        </EmptyState>
      </aside>
    );
  }
  const origin = originOf(post);
  const media = post.media?.[0];
  const targets = post.targets ?? [];
  const roots = targets.filter((t) => !t.after || !targets.some((x) => x.id === t.after));
  const followers = (id: string) => targets.filter((t) => t.after === id);
  const awaiting = post.approval?.state === "awaiting";
  const late = awaiting && targets.some((t) => {
    const at = targetTime(t, post);
    return at && at.getTime() < Date.now();
  });
  const planned = targets.map((t) => targetTime(t, post)).find(Boolean);
  return (
    <aside className={"detail" + (page ? " page" : "")} id="detail" aria-label={t("posts.detailsLabel")}>
      <div className="row">
        <h2 className="grow">{page ? post.title || media?.name || t("posts.untitled") : t("posts.post")}</h2>
        <Pill>
          <Icon name={origin.icon} size={14} />
          {origin.label}
        </Pill>
        {page ? null : <IconButton icon="x" label={t("posts.closeDetails")} small quiet onClick={onClose} />}
      </div>
      <div className="fcard">
        <span className="ftile">{post.media && post.media.length > 1 ? "×" + post.media.length : media?.kind === "image" ? "JPG" : (media?.type.split("/")[1] ?? "MP4").toUpperCase().slice(0, 4)}</span>
        <span className="t">
          <b className="clip">{post.title || media?.name || t("posts.untitled")}</b>
          <span className="clip">{[duration(media?.duration), when(new Date(post.createdAt))].filter(Boolean).join(" · ")}</span>
        </span>
        {readOnly(post) ? null : (
          <Button variant="dark" size="sm" onClick={() => go({ to: "compose", from: post })}>
            {t("posts.useAgain")}
          </Button>
        )}
      </div>
      {readOnly(post) ? (
        <Note icon="out">
          {t("posts.madeOutside", { platform: platformName(targets[0]?.platform ?? "") })}
        </Note>
      ) : null}
      {awaiting ? (
        <div className="card accent approval">
          <div>
            <b>{origin.agent ? t("posts.agentCreated", { ago: ago(new Date(post.createdAt)) }) : t("posts.someoneCreated", { who: origin.label, ago: ago(new Date(post.createdAt)) })}</b>
            <div className="small muted">{t("posts.readItOver")}</div>
          </div>
          {late && planned ? (
            <Note tone="warn" icon="clock">
              {t("posts.plannedPassed", { time: clock(planned) })}
            </Note>
          ) : null}
          <div className="row tight">
            <Button variant="primary" icon="check" className="grow" onClick={() => onApprove(post)} title={t("posts.approve")}>
              {t("posts.approve")}
            </Button>
            <Button variant="ghost" onClick={() => onReject(post)}>
              {t("posts.reject")}
            </Button>
          </div>
        </div>
      ) : null}
      <span className="caps">{t("posts.whereItGoes")}</span>
      {roots.map((t) => (
        <DestChain key={t.id} t={t} post={post} followers={followers} accounts={accounts} platforms={platforms} selected={selected} onSelect={onSelect} onAsk={onAsk} />
      ))}
      <span className="caps">{t("posts.history")}</span>
      <History post={post} accounts={accounts} all={page} />
    </aside>
  );
}

function DetailSkeleton() {
  const t = useT();
  return (
    <aside className="detail" id="detail" aria-label={t("posts.detailsLabel")} aria-busy="true">
      <div className="row">
        <span className="grow skel-line">
          <Skeleton w={64} h={22} />
        </span>
        <Skeleton w={92} h={26} r={999} />
        <Skeleton w={36} h={36} r={10} />
      </div>
      <div className="fcard">
        <Skeleton w={52} h={52} r={12} />
        <span className="t skel-lines">
          <Skeleton w="72%" h={15} />
          <Skeleton w="44%" h={12} />
        </span>
        <Skeleton w={92} h={32} r={10} />
      </div>
      <span className="caps">{t("posts.whereItGoes")}</span>
      {[0, 1].map((i) => (
        <div className="dest dest-skel" key={i}>
          <div className="dh">
            <Skeleton w={40} h={40} circle />
            <span className="t">
              <Skeleton w={skelWidth(i + 2)} h={15} />
              <Skeleton w={skelWidth(i + 4, 0.8)} h={13} />
            </span>
            <Skeleton w={64} h={13} />
          </div>
          <div className="acts">
            <Skeleton w={118} h={32} r={10} />
            <Skeleton w={104} h={32} r={10} />
          </div>
        </div>
      ))}
      <span className="caps">{t("posts.history")}</span>
      <dl className="hist">
        {[0, 1, 2].map((i) => (
          <div className="hrow" key={i}>
            <dt className="skel-line">
              <Skeleton w={44} h={12} />
            </dt>
            <dd className="skel-line">
              <Skeleton w={skelWidth(i + 1)} h={12} />
            </dd>
          </div>
        ))}
      </dl>
    </aside>
  );
}

interface DestProps {
  t: Target;
  post: Post;
  accounts: Map<string, Account>;
  platforms: Map<string, PlatformInfo>;
  selected: ReadonlySet<string>;
  onSelect: (ref: string, on: boolean) => void;
  onAsk: (action: DestAction, post: Post, target: Target) => void;
}

function DestChain(props: DestProps & { followers: (id: string) => Target[] }) {
  const { t, followers } = props;
  return (
    <>
      <Dest {...props} />
      {followers(t.id).map((f) => (
        <div className="then" key={f.id}>
          <DestChain {...props} t={f} />
        </div>
      ))}
    </>
  );
}

function Dest({ t: x, post, accounts, platforms, selected, onSelect, onAsk }: DestProps) {
  const t = useT();
  const toast = useToast();
  const a = accounts.get(x.accountId);
  const p = platforms.get(x.platform);
  const paused = useLive((s) => s.queuePaused);
  const s = targetStatus(x, post, p, paused);
  const ref = post.id + ":" + x.id;
  const at = targetTime(x, post);
  const line = targetLine(x, post, p, paused);
  const bad = s.tone === "failed" || s.tone === "missed";
  const name = a?.name ?? t("posts.removedAccount");
  const act = async (fn: () => Promise<void>, done: string) => {
    try {
      await fn();
      toast({ text: done });
  } catch (err) {
      toast(errorToast(err));
  }
  };
  const awaiting = s.tone === "approval";
  const [kept, setKept] = usePrefValue("kept-removed", "");
  return (
    <div className={"dest" + (x.status === "removed" ? " removed" : "")}>
      <div className="dh">
        {!x.after ? <Checkbox checked={selected.has(ref)} onChange={(on) => onSelect(ref, on)} label={t("posts.selectSend", { name })} /> : null}
        <Avatar name={name} id={x.accountId} photo={a?.photo} platform={x.platform} platformName={p?.name} size={40} />
        <span className="t">
          <b className="clip">
            {x.after ? <span className="muted then-word">{t("posts.then") + " "}</span> : null}
            {name}
          </b>
          <Status view={s} />
        </span>
        <span className="num muted">{at && (x.status === "scheduled" || x.status === "published" || awaiting) ? weekdayTime(at) : ""}</span>
      </div>
      {x.status === "uploading" || x.status === "posting" ? (
        <div className="up">
          <span className="bar" role="progressbar" aria-valuenow={pct(x.progress)} aria-valuemin={0} aria-valuemax={100} aria-label={t("posts.uploadTo", { name })}>
            <i style={{ width: pct(x.progress) + "%" }} />
          </span>
          <span className="pct">{pct(x.progress)}%</span>
          <span className="eta">{speedEta(x.speed, x.eta)}</span>
        </div>
      ) : null}
      {line && x.status !== "uploading" ? <span className={"why" + (bad ? " bad" : "")}>{line}</span> : null}
      {x.status === "removed" ? (
        <div className="acts">
          <Button size="sm" icon="trash" onClick={() => onAsk("remove", post, x)}>
            {t("posts.removeFromList")}
          </Button>
          {kept.split(" ").includes(ref) ? null : (
            <Button size="sm" variant="ghost" onClick={() => setKept((kept + " " + ref).trim())}>
              {t("posts.keep")}
            </Button>
          )}
        </div>
      ) : (
        <DestActions t={x} s={readOnly(post) ? "" : s.tone} p={p} onAsk={(action) => onAsk(action, post, x)} onPublishNow={() => act(() => PostService.PublishNow(post.id, x.id), t("posts.publishingNow"))} toastCopy={() => toast({ text: t("common.copied") })} />
      )}
    </div>
  );
}

function DestActions({ t: x, s, p, onAsk, onPublishNow, toastCopy }: { t: Target; s: string; p?: PlatformInfo; onAsk: (a: DestAction) => void; onPublishNow: () => void; toastCopy: () => void }) {
  const t = useT();
  const out: ReactNode[] = [];
  if (s === "failed") out.push(<Button key="retry" size="sm" icon="retry" onClick={() => onAsk("retry")}>{t("posts.retry")}</Button>);
  if (s === "missed") out.push(<Button key="send" size="sm" icon="send" onClick={() => onAsk("retry")}>{t("posts.sendNow")}</Button>);
  if (s === "scheduled") {
    out.push(<Button key="res" size="sm" icon="cal" onClick={() => onAsk("reschedule")}>{t("posts.reschedule")}</Button>);
    out.push(<Button key="now" size="sm" variant="ghost" onClick={onPublishNow}>{t("posts.publishNow")}</Button>);
    out.push(<Button key="cancel" size="sm" variant="ghost" onClick={() => onAsk("cancel")}>{t("common.cancel")}</Button>);
  }
  if (s === "private") out.push(<button key="del" className="link danger small" onClick={() => onAsk("delete")}>{t("posts.deleteFrom", { platform: goText(p?.name) })}</button>);
  if (x.url) {
    out.push(<Button key="open" size="sm" icon="out" onClick={() => Browser.OpenURL(x.url)}>{t("common.open")}</Button>);
    out.push(<Button key="copy" size="sm" variant="ghost" icon="copy" onClick={() => Clipboard.SetText(x.url).then(toastCopy)}>{t("posts.copyLink")}</Button>);
  }
  return out.length ? <div className="acts">{out}</div> : null;
}

function created(post: Post, t: ReturnType<typeof useT>): string {
  if (post.origin === "window") return t("posts.createdInApp");
  if (post.origin === "import") return t("posts.imported");
  if (readOnly(post)) return t("posts.madeOutsideShort");
  const origin = originOf(post);
  return origin.agent ? t("posts.createdByAgent") : t("posts.createdBy", { who: origin.label.toLowerCase() });
}

function History({ post, accounts, all: wide }: { post: Post; accounts: Map<string, Account>; all?: boolean }) {
  const t = useT();
  const lang = useLang();
  const [more, setAll] = useState(false);
  const all = more || !!wide;
  const rows = useMemo(() => {
    const list: { at: Date; text: string }[] = [{ at: new Date(post.createdAt), text: created(post, t) }];
    for (const x of post.targets ?? []) {
      const who = accounts.get(x.accountId)?.name ?? t("posts.removedAccount");
      for (const h of x.history ?? []) list.push({ at: new Date(h.at), text: t("posts.historyLine", { who, text: readable(goText(h.text)) }) });
    }
    return list.sort((a, b) => a.at.getTime() - b.at.getTime());
    // lang: the lines are translated here
  }, [post, accounts, t, lang]);
  const shown = all ? rows : rows.slice(-8);
  return (
    <>
      {rows.length > shown.length ? (
        <button className="link small start" onClick={() => setAll(true)}>
          {t("posts.showEarlier", { count: rows.length - shown.length })}
        </button>
      ) : null}
      <dl className="hist">
        {shown.map((r, i) => (
          <div className="hrow" key={i}>
            <dt>{clock(r.at)}</dt>
            <dd>{r.text}</dd>
          </div>
        ))}
      </dl>
    </>
  );
}
