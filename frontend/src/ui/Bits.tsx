// SPDX-License-Identifier: AGPL-3.0-only

import { Fragment, useState, type ReactNode } from "react";
import { Icon, type IconName } from "@/ui/icons";
import { Button } from "@/ui/Button";
import type { StatusView } from "@/lib/status";
import { matchRanges } from "@/lib/search";
import { useT } from "@/i18n/index";

export function Status({ view }: { view: StatusView }) {
  return (
    <span className={"stt s-" + view.tone}>
      <i aria-hidden="true" />
      {view.label}
    </span>
  );
}

export function Pill({ tone = "", children }: { tone?: "" | "ok" | "warn" | "bad" | "you" | "ver"; children: ReactNode }) {
  return <span className={"chipp " + tone}>{children}</span>;
}

export function Dot({ on }: { on?: boolean }) {
  return <i className={"dot" + (on ? " on" : "")} aria-hidden="true" />;
}

export function KeyChip({ keys }: { keys: string[] }) {
  return (
    <>
      {keys.map((k) => (
        <kbd key={k}>{k}</kbd>
      ))}
    </>
  );
}

export { mod } from "@/lib/shortcuts";

export function Skeleton({ w, h, r, circle, className }: { w: number | string; h: number; r?: number; circle?: boolean; className?: string }) {
  return <span className={"skel" + (className ? " " + className : "")} aria-hidden="true" style={{ width: w, height: h, borderRadius: circle ? "50%" : r }} />;
}

const widths = [62, 44, 78, 52, 36, 70, 58];

export const skelWidth = (i: number, scale = 1) => Math.round(widths[i % widths.length] * scale) + "%";

export function SkeletonRows({ count, label, row }: { count: number; label: string; row: (i: number) => ReactNode }) {
  return (
    <div className="skel-rows" role="status" aria-busy="true" aria-label={label}>
      {Array.from({ length: count }, (_, i) => (
        <Fragment key={i}>{row(i)}</Fragment>
      ))}
    </div>
  );
}

export function LoadError({ what, onRetry, inline, children }: { what: string; onRetry: () => void; inline?: boolean; children?: ReactNode }) {
  const t = useT();
  if (inline) {
    return (
      <Note tone="err">
        {t("common.couldNotLoad", { what })}{" "}
        <button type="button" className="link" onClick={onRetry}>
          {t("common.tryAgain")}
        </button>
      </Note>
    );
  }
  return (
    <EmptyState icon="warn" title={t("common.couldNotLoadTitle", { what })} action={<Button icon="retry" onClick={onRetry}>{t("common.tryAgain")}</Button>}>
      <p>{children ?? t("common.couldNotRead")}</p>
    </EmptyState>
  );
}

export function Img({ src, fallback, className, onFail }: { src: string; fallback?: ReactNode; className?: string; onFail?: () => void }) {
  return <Picture key={src} src={src} fallback={fallback} className={className} onFail={onFail} />;
}

function Picture({ src, fallback, className, onFail }: { src: string; fallback?: ReactNode; className?: string; onFail?: () => void }) {
  const [state, setState] = useState<"wait" | "ok" | "bad">("wait");
  if (state === "bad") return <>{fallback ?? null}</>;
  return (
    <>
      {state === "wait" ? <span className="skel over" aria-hidden="true" /> : null}
      <img
        src={src}
        alt=""
        className={className}
        data-wait={state === "wait" || undefined}
        ref={(el) => {
          if (el?.complete && el.naturalWidth) setState("ok");
        }}
        onLoad={() => setState("ok")}
        onError={() => {
          setState("bad");
          onFail?.();
        }}
      />
    </>
  );
}

export function Note({ tone = "info", icon, children }: { tone?: "info" | "warn" | "err"; icon?: IconName; children: ReactNode }) {
  return (
    <div className={"note" + (tone === "info" ? "" : " " + tone)} role={tone === "err" ? "alert" : undefined}>
      <Icon name={icon ?? (tone === "info" ? "info" : "warn")} size={16} />
      <span>{children}</span>
    </div>
  );
}

export function Card({ title, desc, accent, children, className = "" }: { title?: ReactNode; desc?: ReactNode; accent?: boolean; children: ReactNode; className?: string }) {
  return (
    <section className={["set-card", accent && "accent", className].filter(Boolean).join(" ")}>
      {title ? (
        <header>
          <h2>{title}</h2>
          {desc ? <p>{desc}</p> : null}
        </header>
      ) : null}
      {children}
    </section>
  );
}

export function EmptyState({ icon, title, children, action }: { icon?: IconName; title?: string; children?: ReactNode; action?: ReactNode }) {
  return (
    <div className="empty">
      {icon ? (
        <span className="tile">
          <Icon name={icon} size={22} />
        </span>
      ) : null}
      {title ? <h2>{title}</h2> : null}
      {children}
      {action}
    </div>
  );
}

export function Tooltip({ tip, children }: { tip: string; children: ReactNode }) {
  return (
    <span className="tip" data-tip={tip}>
      {children}
    </span>
  );
}

export function LockLine() {
  const t = useT();
  return (
    <p className="lockline">
      <Icon name="lock" size={15} />
      {t("common.lockLine")}
    </p>
  );
}

export function Item({ icon, tile, title, desc, children, danger }: { icon?: IconName; tile?: ReactNode; title: ReactNode; desc?: ReactNode; children?: ReactNode; danger?: boolean }) {
  return (
    <div className="item">
      {tile ?? (icon ? <span className={"tile" + (danger ? " danger" : "")}><Icon name={icon} size={22} /></span> : null)}
      <span className="t">
        <b>{title}</b>
        {desc ? <span>{desc}</span> : null}
      </span>
      {children ? <span className="iacts">{children}</span> : null}
    </div>
  );
}

export function Highlight({ text, terms }: { text: string; terms: readonly string[] }) {
  const ranges = matchRanges(text, terms);
  if (!ranges.length) return <>{text}</>;
  const out: ReactNode[] = [];
  let at = 0;
  ranges.forEach(([s, e], i) => {
    out.push(text.slice(at, s), <mark key={i} className="hl">{text.slice(s, e)}</mark>);
    at = e;
  });
  out.push(text.slice(at));
  return <>{out}</>;
}
