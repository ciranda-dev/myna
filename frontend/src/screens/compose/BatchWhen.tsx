// SPDX-License-Identifier: AGPL-3.0-only

import { useState } from "react";
import * as PostService from "@bindings/postservice";
import type { BatchTime, PostingSlots } from "@bindings/models";
import { cellText, timeTable, type BatchCtx, type BatchDraft, type Strategy } from "@/lib/batch";
import { useNav } from "@/lib/route";
import { when, zoneLine } from "@/lib/format";
import { joinAnd } from "@/lib/fit";
import { goText } from "@/i18n/go";
import { Avatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { Field, Input, Select } from "@/ui/Field";
import { LoadError, Note, Skeleton, skelWidth } from "@/ui/Bits";
import { useLoad } from "@/lib/load";
import { dateTime, useT, type Key } from "@/i18n/index";

const strategies: [Strategy, Key][] = [
  ["interval", "compose.strategyInterval"],
  ["daily", "compose.strategyDaily"],
  ["slots", "compose.strategySlots"],
  ["manual", "compose.strategyManual"],
];

// 2023-01-01 was a Sunday, so day 0 to 6 of a slot land on their weekday.
const weekday = (day: number) => dateTime(new Date(2023, 0, 1 + day), { weekday: "short" });

interface Props {
  draft: BatchDraft;
  update: (fn: (d: BatchDraft) => BatchDraft) => void;
  ctx: BatchCtx;
  times: BatchTime[];
  busy?: boolean;
  error: string;
  from: number;
  to: number;
}

export function BatchWhen({ draft, update, ctx, times, busy, error, from, to }: Props) {
  const t = useT();
  const set = <K extends keyof BatchDraft>(k: K, v: BatchDraft[K]) => update((d) => ({ ...d, [k]: v }));
  const now = new Date();
  const rows = timeTable(times, draft.items.length);
  const app = draft.dests.filter((id) => ctx.platforms.get(ctx.accounts.get(id)?.platform ?? "")?.schedule === "app");
  const lastApp = Math.max(0, ...rows.flatMap((r) => app.map((id) => r.get(id)?.getTime() ?? 0)));
  return (
    <>
      <div className="seg full" role="group" aria-label={t("compose.howToSpread")}>
        {strategies.map(([k, l]) => (
          <button key={k} aria-pressed={draft.mode === k} onClick={() => set("mode", k)}>
            {t(l)}
          </button>
        ))}
      </div>
      {draft.mode === "interval" ? (
        <div className="bctl">
          <Field label={t("compose.start")} htmlFor="bdate">
            <Input id="bdate" type="date" className="num" value={draft.date} onChange={(e) => set("date", e.target.value)} />
          </Field>
          <Field label={t("compose.at")} htmlFor="btime">
            <Input id="btime" type="time" className="num" value={draft.time} onChange={(e) => set("time", e.target.value)} />
          </Field>
          <Field label={t("compose.thenEvery")} htmlFor="bevery">
            <div className="row tight">
              <Input id="bevery" type="number" min={1} className="num w80" value={draft.every} onChange={(e) => set("every", Math.max(0, +e.target.value))} />
              <Select aria-label={t("compose.unit")} value={draft.unit} onChange={(e) => set("unit", e.target.value as BatchDraft["unit"])}>
                <option value="hours">{t("compose.unitHours")}</option>
                <option value="minutes">{t("compose.unitMinutes")}</option>
              </Select>
            </div>
          </Field>
        </div>
      ) : null}
      {draft.mode === "daily" ? <Daily draft={draft} set={set} /> : null}
      {draft.mode === "slots" ? <Slots dests={draft.dests} ctx={ctx} /> : null}
      {draft.mode === "manual" ? <span className="small muted">{t("compose.manualHelp")}</span> : null}
      <span className="small muted num">
        {t("compose.zoneForEvery", { zone: zoneLine() })}
      </span>
      {lastApp ? (
        <Note tone="warn" icon="clock">
          <b>{t("compose.keepAllFiles", { count: draft.items.length, when: when(new Date(lastApp), now) })}</b> {t("compose.mustBeOpenEach", { platforms: joinAnd([...new Set(app.map((id) => ctx.platforms.get(ctx.accounts.get(id)?.platform ?? "")?.name ?? ""))]) })}
        </Note>
      ) : null}
      {error ? <Note tone="err">{goText(error)}</Note> : null}
      {draft.dests.length && draft.items.length ? (
        <div className={"ptable btable" + (draft.mode === "manual" ? " manual" : "")} style={{ ["--c" as string]: draft.dests.length }} role="table" aria-label={t("compose.whenEachSend")}>
          <div className="pr ph" role="row">
            <span>#</span>
            <span>{t("compose.item")}</span>
            {draft.mode === "manual" ? (
              <span>{t("compose.timeForEvery")}</span>
            ) : (
              draft.dests.map((id) => {
                const a = ctx.accounts.get(id);
                return (
                  <span key={id} className="row tight clip">
                    <Avatar name={a?.name ?? "?"} id={id} photo={a?.photo} platform={a?.platform} size={22} />
                    <span className="clip">{a?.name}</span>
                  </span>
                );
              })
            )}
          </div>
          {draft.items.slice(from, to).map((it, n) => {
            const i = from + n;
            const m = draft.manual[it.key];
            return (
              <div className="pr" role="row" key={it.key}>
                <span className="num muted">{i + 1}</span>
                <span className="clip strong">{it.title || it.media.name}</span>
                {draft.mode === "manual" ? (
                  <Input
                    type="datetime-local"
                    className="num"
                    aria-label={t("compose.timeOfItem", { n: i + 1 })}
                    value={m ? m.date + "T" + m.time : ""}
                    onChange={(e) => {
                      const [date = "", time = ""] = e.target.value.split("T");
                      update((d) => ({ ...d, manual: { ...d.manual, [it.key]: { date, time } } }));
                    }}
                  />
                ) : (
                  draft.dests.map((id) => (
                    <span key={id} className="num clip">
                      {cellText(rows[i]?.get(id), now) || (busy ? <Skeleton w={skelWidth(i, 1.1)} h={12} /> : <span className="muted">{t("compose.notSet")}</span>)}
                    </span>
                  ))
                )}
              </div>
            );
          })}
        </div>
      ) : (
        <p className="small muted">{t("compose.pickAccountsTable")}</p>
      )}
    </>
  );
}

function Daily({ draft, set }: { draft: BatchDraft; set: <K extends keyof BatchDraft>(k: K, v: BatchDraft[K]) => void }) {
  const t = useT();
  const [time, setTime] = useState("12:00");
  return (
    <div className="bctl">
      <Field label={t("compose.firstDay")} htmlFor="bday">
        <Input id="bday" type="date" className="num" value={draft.date} onChange={(e) => set("date", e.target.value)} />
      </Field>
      <Field label={t("compose.timesEachDay")} htmlFor="btadd">
        <div className="row tight wrap">
          {draft.times.map((at) => (
            <span className="tag num" key={at}>
              {at}
              <button type="button" aria-label={t("compose.removeNamed", { name: at })} onClick={() => set("times", draft.times.filter((x) => x !== at))}>
                ×
              </button>
            </span>
          ))}
          <Input id="btadd" type="time" className="num w120" value={time} onChange={(e) => setTime(e.target.value)} />
          <Button size="sm" onClick={() => time && !draft.times.includes(time) && set("times", [...draft.times, time].toSorted())}>
            {t("compose.add")}
          </Button>
        </div>
      </Field>
    </div>
  );
}

function Slots({ dests, ctx }: { dests: string[]; ctx: BatchCtx }) {
  const t = useT();
  const { go } = useNav();
  const { data: slots, error, reload } = useLoad(async () => Object.fromEntries(await Promise.all(dests.map(async (id) => [id, await PostService.Slots(id)] as const))) as Record<string, PostingSlots>, [dests.join(",")]);
  return (
    <div className="col">
      <span className="small muted">{t("compose.slotsHelp")}</span>
      {error ? <LoadError inline what={t("compose.postingSlots")} onRetry={reload} /> : null}
      <div className="slotsum">
        {dests.map((id) => {
          const a = ctx.accounts.get(id);
          const list = slots?.[id]?.slots ?? [];
          return (
            <div className="row" key={id}>
              <Avatar name={a?.name ?? "?"} id={id} photo={a?.photo} platform={a?.platform} size={28} />
              <b className="clip">{a?.name}</b>
              {slots ? (
                <span className="grow small muted clip num">{list.length ? list.map((s) => t("compose.slot", { day: weekday(s.day), time: s.time })).join(", ") : t("compose.noSlots")}</span>
              ) : (
                <span className="grow skel-line">{error ? null : <Skeleton w="58%" h={12} />}</span>
              )}
              <button className="link small" onClick={() => go({ to: "settings", page: "accounts", platform: a?.platform })}>
                {t("compose.editSlots")}
              </button>
            </div>
          );
        })}
      </div>
    </div>
  );
}
