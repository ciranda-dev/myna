// SPDX-License-Identifier: AGPL-3.0-only

import { useState, type ReactNode } from "react";
import type { Account, PlatformInfo, Post, Target } from "@bindings/models";
import { postTime, targetTime } from "@/lib/status";
import { clock, dateInput, fromInputs, when, zoneLine } from "@/lib/format";
import { Dialog } from "@/ui/Dialog";
import { Button } from "@/ui/Button";
import { Field, Input, Select } from "@/ui/Field";
import { Note } from "@/ui/Bits";
import { Icon, PlatformIcon } from "@/ui/icons";
import { useT, type Key } from "@/i18n/index";

const units: Record<"minutes" | "hours" | "days", Key> = { minutes: "posts.unitMinutes", hours: "posts.unitHours", days: "posts.unitDays" };

const pad = (n: number) => String(n).padStart(2, "0");

export function RescheduleOne({ post, target, account, onSave, onClose }: { post: Post; target: Target; account?: Account; onSave: (at: Date) => Promise<void>; onClose: () => void }) {
  const t = useT();
  const start = targetTime(target, post) ?? new Date(Date.now() + 3600e3);
  const [date, setDate] = useState(dateInput(start));
  const [time, setTime] = useState(pad(start.getHours()) + ":" + pad(start.getMinutes()));
  const [busy, setBusy] = useState(false);
  const at = fromInputs(date, time);
  const bad = !at || at.getTime() < Date.now() + 60e3;
  return (
    <Dialog label={t("posts.reschedule")} onClose={onClose}>
      <h2>{t("posts.rescheduleOne", { name: account?.name ?? t("posts.thisSend") })}</h2>
      <div className="two">
        <Field label={t("posts.date")} htmlFor="rd">
          <Input id="rd" type="date" className="num" value={date} onChange={(e) => setDate(e.target.value)} />
        </Field>
        <Field label={t("posts.time")} htmlFor="rt">
          <Input id="rt" type="time" className="num" value={time} onChange={(e) => setTime(e.target.value)} />
        </Field>
      </div>
      <span className="small muted">{t("posts.onlyThisMoves", { zone: zoneLine() })}</span>
      {at && bad ? <Note tone="err">{t("posts.atLeastAMinute")}</Note> : null}
      <div className="acts">
        <Button onClick={onClose} data-autofocus>
          {t("common.cancel")}
        </Button>
        <Button variant="primary" busy={busy} disabled={bad} onClick={async () => { setBusy(true); await onSave(at!); }}>
          {t("posts.saveTime")}
        </Button>
      </div>
    </Dialog>
  );
}

export function Confirm({ title, children, keep, go, danger, onGo, onClose }: { title: string; children: ReactNode; keep: string; go: string; danger?: boolean; onGo: () => Promise<void> | void; onClose: () => void }) {
  const [busy, setBusy] = useState(false);
  return (
    <Dialog label={title} onClose={onClose} alert>
      <h2>{title}</h2>
      <div className="muted">{children}</div>
      <div className="acts">
        <Button onClick={onClose} data-autofocus>
          {keep}
        </Button>
        <Button variant={danger ? "danger" : "primary"} busy={busy} onClick={async () => { setBusy(true); await onGo(); }}>
          {go}
        </Button>
      </div>
    </Dialog>
  );
}

export type Bulk = { mode: "shift"; minutes: number } | { mode: "to"; kind: "interval" | "daily" | "slots"; start: Date; every: number; times: string[] };

function nextDaily(from: Date, times: string[], n: number): Date | null {
  const sorted = times.toSorted();
  if (!sorted.length) return null;
  let k = 0;
  for (let d = 0; d < 366; d++) {
    for (const t of sorted) {
      const [h, m] = t.split(":").map(Number);
      const at = new Date(from.getFullYear(), from.getMonth(), from.getDate() + d, h, m);
      if (at < from) continue;
      if (k++ === n) return at;
    }
  }
  return null;
}

export function BulkReschedule({ count, sample, onRun, onClose }: { count: number; sample: { label: string; platform: string; at: Date | null; movable: boolean }[]; onRun: (b: Bulk) => Promise<void>; onClose: () => void }) {
  const t = useT();
  const [mode, setMode] = useState<"shift" | "to">("shift");
  const [dir, setDir] = useState(1);
  const [n, setN] = useState(1);
  const [unit, setUnit] = useState<"minutes" | "hours" | "days">("hours");
  const soon = new Date(Date.now() + 3600e3);
  const [date, setDate] = useState(dateInput(soon));
  const [time, setTime] = useState(pad(soon.getHours()) + ":00");
  const [every, setEvery] = useState(4);
  const [kind, setKind] = useState<"interval" | "daily" | "slots">("interval");
  const [times, setTimes] = useState(["09:00", "18:00"]);
  const [addTime, setAddTime] = useState("12:00");
  const [busy, setBusy] = useState(false);
  const minutes = dir * Math.max(1, n) * { minutes: 1, hours: 60, days: 1440 }[unit];
  const start = fromInputs(date, time);
  let movable = 0;
  const preview = sample.map((s) => {
    if (!s.movable || !s.at) return { ...s, text: t("posts.willBeSkipped") };
    if (mode === "to" && kind === "slots") return { ...s, text: t("posts.toNextSlot", { time: clock(s.at) }) };
    const to = mode === "shift" ? new Date(s.at.getTime() + minutes * 60e3) : !start ? null : kind === "daily" ? nextDaily(new Date(Math.max(Date.now(), new Date(start.getFullYear(), start.getMonth(), start.getDate()).getTime())), times, movable) : new Date(start.getTime() + movable * every * 3600e3);
    movable++;
    return { ...s, text: to ? t("posts.timeTo", { time: clock(s.at), when: when(to) }) : "" };
  });
  const run = async () => {
    if (mode === "to" && !start) return;
    setBusy(true);
    await onRun(mode === "shift" ? { mode, minutes } : { mode, kind, start: start!, every, times });
  };
  return (
    <Dialog label={t("posts.reschedule")} onClose={onClose} className="mid">
      <h2>{t("posts.rescheduleCount", { count })}</h2>
      <div className="seg full" role="group" aria-label={t("posts.how")}>
        <button aria-pressed={mode === "shift"} onClick={() => setMode("shift")}>
          {t("posts.shiftEach")}
        </button>
        <button aria-pressed={mode === "to"} onClick={() => setMode("to")}>
          {t("posts.giveNewTimes")}
        </button>
      </div>
      {mode === "shift" ? (
        <div className="bctl">
          <Field label={t("posts.move")} htmlFor="bkd">
            <Select id="bkd" value={dir} onChange={(e) => setDir(+e.target.value)}>
              <option value={1}>{t("posts.laterBy")}</option>
              <option value={-1}>{t("posts.earlierBy")}</option>
            </Select>
          </Field>
          <Field label={t("posts.amount")} htmlFor="bkn">
            <Input id="bkn" type="number" min={1} className="num w90" value={n} onChange={(e) => setN(+e.target.value)} />
          </Field>
          <Field label={t("posts.unit")} htmlFor="bku">
            <Select id="bku" value={unit} onChange={(e) => setUnit(e.target.value as typeof unit)}>
              {(["minutes", "hours", "days"] as const).map((u) => (
                <option key={u} value={u}>
                  {t(units[u])}
                </option>
              ))}
            </Select>
          </Field>
        </div>
      ) : (
        <>
        <div className="seg" role="group" aria-label={t("posts.strategy")}>
          <button aria-pressed={kind === "interval"} onClick={() => setKind("interval")}>
            {t("posts.everyNHours")}
          </button>
          <button aria-pressed={kind === "daily"} onClick={() => setKind("daily")}>
            {t("posts.nPerDay")}
          </button>
          <button aria-pressed={kind === "slots"} onClick={() => setKind("slots")}>
            {t("posts.addToQueue")}
          </button>
        </div>
        {kind === "slots" ? (
          <span className="small muted">{t("posts.slotsHint")}</span>
        ) : (
        <div className="bctl">
          <Field label={t("posts.firstOneOn")} htmlFor="bkdate">
            <Input id="bkdate" type="date" className="num" value={date} onChange={(e) => setDate(e.target.value)} />
          </Field>
          {kind === "interval" ? (
            <>
              <Field label={t("posts.at")} htmlFor="bkt">
                <Input id="bkt" type="time" className="num" value={time} onChange={(e) => setTime(e.target.value)} />
              </Field>
              <Field label={t("posts.thenEvery")} htmlFor="bke">
                <div className="row tight">
                  <Input id="bke" type="number" min={1} className="num w80" value={every} onChange={(e) => setEvery(Math.max(1, +e.target.value))} />
                  <span className="muted">{t("posts.hoursInOrder")}</span>
                </div>
              </Field>
            </>
          ) : (
            <Field label={t("posts.timesEachDay")} htmlFor="bkadd">
              <div className="row tight wrap">
                {times.map((time) => (
                  <span className="tag num" key={time}>
                    {time}
                    <button type="button" aria-label={t("posts.removeTime", { time })} onClick={() => setTimes(times.filter((x) => x !== time))}>
                      ×
                    </button>
                  </span>
                ))}
                <Input id="bkadd" type="time" className="num w120" value={addTime} onChange={(e) => setAddTime(e.target.value)} />
                <Button size="sm" onClick={() => addTime && !times.includes(addTime) && setTimes([...times, addTime].toSorted())}>
                  {t("posts.add")}
                </Button>
              </div>
            </Field>
          )}
        </div>
        )}
        </>
      )}
      <div className="ptable">
        {preview.map((s, i) => (
          <div className="pr c1" key={i}>
            <span>
              <PlatformIcon id={s.platform} size={16} />
            </span>
            <span className="clip">{s.label}</span>
            <span className={s.movable ? "" : "muted"}>{s.text}</span>
          </div>
        ))}
        {count > sample.length ? (
          <div className="pr c1">
            <span />
            <span className="muted">{t("posts.andMore", { count: count - sample.length })}</span>
            <span />
          </div>
        ) : null}
      </div>
      <span className="small muted">{t("posts.bulkHint", { zone: zoneLine() })}</span>
      <div className="acts">
        <Button onClick={onClose} data-autofocus>
          {t("common.cancel")}
        </Button>
        <Button variant="primary" busy={busy} onClick={run}>
          {t("posts.reschedule")}
        </Button>
      </div>
    </Dialog>
  );
}

export function ApproveAll({ posts, accounts, platforms, onRun, onClose }: { posts: Post[]; accounts: Map<string, Account>; platforms: Map<string, PlatformInfo>; onRun: () => Promise<void>; onClose: () => void }) {
  const t = useT();
  const [busy, setBusy] = useState(false);
  const now = Date.now();
  const past = (p: Post) => postTime(p).getTime() < now && !!p.scheduleAt;
  return (
    <Dialog label={t("posts.approveAllLabel")} onClose={onClose} kind="wide">
      <h2>{t("posts.approveCount", { count: posts.length })}</h2>
      <p className="muted">{t("posts.approveAllBody")}</p>
      <div className="ptable">
        <div className="pr ph">
          <span />
          <span>{t("posts.post")}</span>
          <span>{t("posts.accounts")}</span>
          <span>{t("posts.when")}</span>
        </div>
        {posts.map((p) => (
          <div className="pr tall" key={p.id}>
            <span>
              <Icon name="spark" size={16} />
            </span>
            <span className="clip">
              <b className="strong">{p.title || t("posts.untitled")}</b>
            </span>
            <span className="row wrap tight">
              {(p.targets ?? []).filter((x) => !x.after).map((x) => (
                <span className="row tight" key={x.id}>
                  <PlatformIcon id={x.platform} name={platforms.get(x.platform)?.name} size={16} />
                  {accounts.get(x.accountId)?.name}
                </span>
              ))}
            </span>
            <span className={past(p) ? "warn-text" : ""}>
              {p.scheduleAt ? when(postTime(p)) : t("posts.now")}
              {past(p) ? (
                <>
                  <br />
                  {t("posts.alreadyPassed")}
                </>
              ) : null}
            </span>
          </div>
        ))}
      </div>
      {posts.some(past) ? (
        <Note tone="warn" icon="clock">
          {t("posts.pastWarning")}
        </Note>
      ) : null}
      <div className="acts">
        <Button onClick={onClose} data-autofocus>
          {t("posts.notNow")}
        </Button>
        <Button variant="primary" icon="check" busy={busy} onClick={async () => { setBusy(true); await onRun(); }}>
          {t("posts.approveN", { count: posts.length })}
        </Button>
      </div>
    </Dialog>
  );
}

