// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from "react";
import type { Account, Length, Plan, PlatformInfo, Preview } from "@bindings/models";
import { planHint, textFor, timeFor, type CreatorState, type Draft } from "@/lib/compose";
import { clock, dateInput, duration } from "@/lib/format";
import { effective, hints, needsCreator, shown, withHashtags } from "@/lib/schema";
import { Avatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { Count, Field, Input, Textarea } from "@/ui/Field";
import { Note, Pill, Skeleton } from "@/ui/Bits";
import { Icon } from "@/ui/icons";
import { HintText, SchemaField } from "@/screens/compose/SchemaField";
import { FollowUp } from "@/screens/compose/FollowUp";
import { Poster } from "@/screens/posts/Poster";
import { useT } from "@/i18n/index";
import { goText } from "@/i18n/go";
import { rich } from "@/i18n/rich";

interface Props {
  account: string;
  draft: Draft;
  update: (fn: (d: Draft) => Draft) => void;
  ctx: { accounts: Map<string, Account>; platforms: Map<string, PlatformInfo>; creators?: Record<string, CreatorState | undefined>; loadCreator?: (account: string) => void };
  plan?: Plan;
  length?: Length;
  planning?: boolean;
  setPreview: (acc: string, p: Preview | undefined) => void;
}

const pad = (n: number) => String(n).padStart(2, "0");

export function DestPanel({ account, draft, update, ctx, plan, length, planning, setPreview }: Props) {
  const t = useT();
  const [advanced, setAdvanced] = useState(false);
  const a = ctx.accounts.get(account);
  const p = ctx.platforms.get(a?.platform ?? "");
  const { loadCreator } = ctx;
  const wantsCreator = !!p?.creator;
  useEffect(() => {
    if (wantsCreator) loadCreator?.(account);
  }, [account, wantsCreator, loadCreator]);
  if (!a || !p) return <Note tone="err">{t("compose.accountGone")}</Note>;
  const at = timeFor(draft, account);
  const own = draft.own[account];
  const fields = p.fields ?? [];
  const opts = effective(fields, draft.options[account]);
  const basic = shown(fields, opts).filter((f) => !f.advanced);
  const extra = shown(fields, opts).filter((f) => f.advanced);
  const cs = ctx.creators?.[account];
  const creator = p.creator ? (cs?.info ?? null) : undefined;
  const asksCreator = needsCreator(p, opts);
  const notices = hints(p.notices, opts).filter((h) => !h.links?.length);
  const caption = (s: string) => (p.hashtags ? withHashtags(s, draft.tags) : s);
  const word = t(p.text ? "compose.wordText" : p.title.max ? "compose.description" : "compose.wordCaption");
  const takesText = p.title.max > 0 || p.description.max > 0;
  const custom = draft.custom[account];
  const text = textFor(draft, account);
  const setOwn = (o: { date: string; time: string } | null) =>
    update((d) => {
      const next = { ...d.own };
      if (o) next[account] = o;
      else delete next[account];
      return { ...d, own: next };
    });
  const setCustom = (c: { title: string; description: string } | null) =>
    update((d) => {
      const next = { ...d.custom };
      if (c) next[account] = c;
      else delete next[account];
      return { ...d, custom: next };
    });
  const startOwn = () => {
    const base = at ?? new Date(Date.now() + 2 * 3600e3);
    setOwn({ date: dateInput(base), time: pad(base.getHours()) + ":" + pad(base.getMinutes()) });
  };
  const privateOpt = basic.find((f) => f.type === "select" && f.options?.some((o) => o.private));

  return (
    <div className="panel" role="tabpanel" aria-label={p.name + " · " + a.name}>
      <div className="whenline">
        <Icon name={at ? "cal" : "clock"} size={18} />
        <div className="t">
          {!plan && planning ? (
            <span className="skel-line">
              <Skeleton w="62%" h={15} />
            </span>
          ) : (
            <b>{plan ? goText(plan.text) : at ? t("compose.scheduledFor", { time: clock(at) }) : t("compose.goesOutOnPublish")}</b>
          )}
          <small>{planHint(plan?.mode ?? p.schedule, !!at, draft.media[0]?.name ?? "", p)}</small>
          {own ? (
            <div className="ov">
              <Input type="date" className="num" aria-label={t("compose.dateFor", { account: a.name })} value={own.date} onChange={(e) => setOwn({ ...own, date: e.target.value })} />
              <Input type="time" className="num" aria-label={t("compose.timeFor", { account: a.name })} value={own.time} onChange={(e) => setOwn({ ...own, time: e.target.value })} />
              <button className="link quiet small" onClick={() => setOwn(null)}>
                {t("compose.usePostTime")}
              </button>
            </div>
          ) : null}
        </div>
        {own ? (
          <Pill>{t("compose.ownTime")}</Pill>
        ) : p.schedule !== "none" ? (
          <button className="link quiet small" onClick={startOwn}>
            {t(draft.when === "later" ? "compose.setDifferentTime" : "compose.scheduleOnlyThis")}
          </button>
        ) : null}
      </div>

      {!takesText ? (
        <Note>{goText(p.note) || t("compose.takesNoText", { platform: p.name })}</Note>
      ) : custom ? (
        <div className="col">
          <div className="row">
            <Pill tone="ok">{t("compose.customizedFor", { account: a.name })}</Pill>
            <span className="grow" />
            <button className="link quiet small" onClick={() => setCustom(null)}>
              {t("compose.resetToShared")}
            </button>
          </div>
          {p.title.max ? (
            <Field label={t("compose.title")} htmlFor="ct" count={length ? <Count n={length.title} max={p.title.max} /> : undefined}>
              <Input id="ct" value={custom.title} bad={!!length && length.title > p.title.max} onChange={(e) => setCustom({ ...custom, title: e.target.value })} />
            </Field>
          ) : null}
          {p.description.max ? (
            <Field label={p.text ? t("compose.postText") : word} htmlFor="cb" count={length ? <Count n={length.description} max={p.description.max} /> : undefined}>
              <Textarea id="cb" rows={4} value={custom.description} bad={!!length && length.description > p.description.max} onChange={(e) => setCustom({ ...custom, description: e.target.value })} />
            </Field>
          ) : null}
          {p.hashtags && draft.tags.length ? <div className="txt pre small">{caption(custom.description)}</div> : null}
        </div>
      ) : (
        <div className="inherit">
          <div className="row">
            <Pill>{t("compose.usingShared")}</Pill>
            <span className="grow" />
            {p.title.max && length ? (
              <>
                <span className="small muted">{t("compose.title")}</span>
                <Count n={length.title} max={p.title.max} />
              </>
            ) : null}
            {p.description.max && length ? (
              <>
                <span className="small muted">{word}</span>
                <Count n={length.description} max={p.description.max} />
              </>
            ) : null}
            <Button size="sm" onClick={() => setCustom({ title: draft.title, description: draft.description })}>
              {t("compose.customize")}
            </Button>
          </div>
          {p.creator ? (
            <div className="look">
              <Poster id={draft.media[0]?.path ?? account} w={54} h={96} src={draft.thumb.startsWith("data:") ? draft.thumb : undefined} />
              <div className="txt">{caption(text.description).trim() || <span className="muted">{t("compose.noCaption", { account: a.name })}</span>}</div>
            </div>
          ) : (
            <div className="txt">
              {p.title.max ? <b>{text.title || t("compose.noTitleYet")}</b> : null}
              {p.title.max ? "\n" : null}
              {caption(text.description)}
            </div>
          )}
        </div>
      )}

      {p.creator && asksCreator ? (
        cs?.error ? (
          <Note tone="err">
            {goText(cs.error)}{" "}
            <button className="link" onClick={() => loadCreator?.(account)}>
              {t("common.tryAgain")}
            </button>
          </Note>
        ) : creator ? (
          <div className="creator">
            <Avatar name={creator.name || a.name} id={a.id} photo={creator.photo || a.photo} size={32} />
            <span className="grow">
              {rich(t("compose.postsToCreator", { name: creator.name || a.name }), { b: (s) => <b>{s}</b> })}
              {creator.username ? <span className="muted"> @{creator.username}</span> : null}
            </span>
            {creator.maxDuration ? <span className={"small " + ((draft.media[0]?.duration ?? 0) > creator.maxDuration ? "danger-text" : "muted")}>{t("compose.videosUpTo", { length: duration(creator.maxDuration) })}</span> : null}
          </div>
        ) : (
          <div className="creator" role="status" aria-busy="true" aria-label={t("compose.readingSettingsFrom", { platform: p.name })}>
            <Skeleton w={32} h={32} circle />
            <span className="grow skel-line">
              <Skeleton w="46%" h={15} />
            </span>
            <Skeleton w={120} h={13} />
          </div>
        )
      ) : null}

      {basic.length ? (
        <div>
          {basic.map((f) => (
            <SchemaField key={f.key} field={f} account={a} draft={draft} update={update} opts={opts} creator={creator} waiting={!!p.creator && !cs?.info && !cs?.error} privateUntil={f === privateOpt && at && p.schedule === "native" ? at : null} />
          ))}
        </div>
      ) : null}

      {extra.length ? (
        <div className="adv" data-open={advanced}>
          <button onClick={() => setAdvanced(!advanced)} aria-expanded={advanced}>
            <Icon name="chev" size={16} />
            {t("compose.advanced")}
            <span className="small muted">{t("compose.more", { count: extra.length })}</span>
          </button>
          {advanced ? (
            <div className="in">
              {extra.map((f) => (
                <SchemaField key={f.key} field={f} account={a} draft={draft} update={update} opts={opts} creator={creator} privateUntil={null} />
              ))}
            </div>
          ) : null}
        </div>
      ) : null}

      {notices.length ? (
        <div className="notices">
          {notices.map((h) => (
            <p key={h.text}>
              <HintText hint={h} />
            </p>
          ))}
        </div>
      ) : null}

      {p.links ? <FollowUp account={a} platform={p} draft={draft} update={update} ctx={ctx} setPreview={setPreview} /> : null}
    </div>
  );
}
