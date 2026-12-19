// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useMemo, useState } from "react";
import * as PostService from "@bindings/postservice";
import type { Account, PostingSlot } from "@bindings/models";
import { errorToast } from "@/lib/errors";
import { Avatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { Input, Select } from "@/ui/Field";
import { Icon } from "@/ui/icons";
import { LoadError, Skeleton } from "@/ui/Bits";
import type { LoadState } from "@/lib/load";
import { useToast } from "@/ui/Toast";
import { dateTime, useT } from "@/i18n/index";

const days = [1, 2, 3, 4, 5, 6, 0];

// 2024-01-01 was a Monday, so day n of that week is the nth of January (Sunday the 7th).
const dayName = (day: number) => dateTime(new Date(2024, 0, day || 7), { weekday: "short" });

const here = Intl.DateTimeFormat().resolvedOptions().timeZone;

export function Slots({ accounts, onDone }: { accounts: Account[]; onDone: () => void }) {
  const t = useT();
  const toast = useToast();
  const [acc, setAcc] = useState(accounts[0]?.id ?? "");
  const [zone, setZone] = useState(here);
  const [slots, setSlots] = useState<PostingSlot[]>([]);
  const [adding, setAdding] = useState<Record<number, string>>({});
  const [state, setState] = useState<LoadState>("loading");
  const [round, setRound] = useState(0);
  const zones = useMemo(() => (typeof Intl.supportedValuesOf === "function" ? Intl.supportedValuesOf("timeZone") : [here]), []);

  useEffect(() => {
    let live = true;
    setState("loading");
    PostService.Slots(acc).then(
      (s) => {
        if (!live) return;
        setZone(s.zone || here);
        setSlots(s.slots ?? []);
        setState("ready");
      },
      () => live && setState("error"),
    );
    return () => {
      live = false;
    };
  }, [acc, round]);

  const save = (next: PostingSlot[], z = zone) => {
    setSlots(next);
    setZone(z);
    PostService.SetSlots(acc, { zone: z, slots: next }).catch((err) => toast(errorToast(err)));
  };
  const add = (day: number) => {
    const time = adding[day] || "18:00";
    if (slots.some((s) => s.day === day && s.time === time)) return;
    save([...slots, { day, time }].sort((a, b) => a.day - b.day || a.time.localeCompare(b.time)));
  };
  const copyMonday = () => {
    const mon = slots.filter((s) => s.day === 1);
    save([...slots.filter((s) => s.day < 2 || s.day > 5), ...[2, 3, 4, 5].flatMap((day) => mon.map((s) => ({ day, time: s.time })))].sort((a, b) => a.day - b.day || a.time.localeCompare(b.time)));
  };
  return (
    <div className="col" id="slots">
      <div className="row">
        <b className="grow">
          {t("settings.postingSlots")} {state === "ready" ? <span className="muted num">· {t("settings.slotsPerWeek", { count: slots.length })}</span> : null}
        </b>
        <Button variant="ghost" size="sm" onClick={onDone}>
          {t("common.done")}
        </Button>
      </div>
      <div className="row wrap tight">
        {accounts.map((a) => (
          <button key={a.id} className="chip" aria-pressed={acc === a.id} onClick={() => setAcc(a.id)}>
            <Avatar name={a.name} id={a.id} photo={a.photo} size={28} />
            <span>{a.name}</span>
          </button>
        ))}
        <span className="grow" />
        <label className="row tight small muted">
          {t("settings.timeZone")}
          <Select value={zone} onChange={(e) => save(slots, e.target.value)} className="auto">
            {zones.map((z) => (
              <option key={z} value={z}>
                {z.replace(/_/g, " ")}
              </option>
            ))}
          </Select>
        </label>
      </div>
      {state === "error" ? <LoadError inline what={t("settings.theSlots")} onRetry={() => setRound((r) => r + 1)} /> : null}
      <div className="slots" aria-busy={state === "loading" || undefined}>
        {days.map((day) => {
          const name = dayName(day);
          const mine = slots.filter((s) => s.day === day);
          return (
            <div className="sday" key={day}>
              <b>{name}</b>
              <span className="stimes">
                {state === "loading" ? (
                  <Skeleton w={day % 3 ? 64 : 132} h={28} r={8} />
                ) : state === "error" ? null : mine.length ? (
                  mine.map((s) => (
                    <span className="tag num" key={s.time}>
                      {s.time}
                      <button aria-label={t("settings.removeSlot", { day: name, time: s.time })} onClick={() => save(slots.filter((x) => x !== s))}>
                        <Icon name="x" size={12} />
                      </button>
                    </span>
                  ))
                ) : (
                  <span className="small muted">{t("settings.noPosts")}</span>
                )}
              </span>
              <Input type="time" className="num" aria-label={t("settings.newTimeFor", { day: name })} value={adding[day] ?? "18:00"} onChange={(e) => setAdding({ ...adding, [day]: e.target.value })} />
              <Button variant="ghost" size="sm" icon="plus" onClick={() => add(day)}>
                {t("settings.add")}
              </Button>
            </div>
          );
        })}
      </div>
      <div className="row">
        <button className="link small" onClick={copyMonday}>
          {t("settings.copyMonday")}
        </button>
        <span className="grow" />
        <span className="small muted">{t("settings.slotSkipped")}</span>
      </div>
    </div>
  );
}
