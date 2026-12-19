// SPDX-License-Identifier: AGPL-3.0-only

import { memo, useState, type DragEvent } from "react";
import type { BatchField, BatchItem } from "@/lib/batch";
import { size, duration } from "@/lib/format";
import { IconButton } from "@/ui/Button";
import { Input, Textarea } from "@/ui/Field";
import { Icon } from "@/ui/icons";
import { Poster } from "@/screens/posts/Poster";
import { Tags } from "@/screens/compose/SharedFields";
import { useT } from "@/i18n/index";

interface Props {
  item: BatchItem;
  index: number;
  last: boolean;
  shared: string;
  problems: string[];
  fields: BatchField[];
  time?: { date: string; time: string } | null;
  onTime: (key: string, date: string, time: string) => void;
  change: (key: string, patch: Partial<BatchItem>) => void;
  move: (key: string, to: number) => void;
  remove: (key: string) => void;
}

export const BatchRow = memo(function BatchRow({ item, index, last, shared, problems, fields, time, onTime, change, move, remove }: Props) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const own = item.description !== null || item.tags !== null;
  const drop = (e: DragEvent) => {
    e.preventDefault();
    const from = e.dataTransfer.getData("text/x-myna-item");
    if (from && from !== item.key) move(from, index);
  };
  return (
    <li className={"bitem" + (problems.length ? " bad" : "")} onDragOver={(e) => e.dataTransfer.types.includes("text/x-myna-item") && e.preventDefault()} onDrop={drop}>
      <div className="brow">
        <span className="hdl" draggable onDragStart={(e) => e.dataTransfer.setData("text/x-myna-item", item.key)} title={t("compose.dragToReorder")} aria-hidden="true">
          <Icon name="grip" size={18} />
        </span>
        <span className="num muted">{index + 1}</span>
        <Poster id={item.key} w={30} h={44} photo={item.media.kind === "image"} />
        <span className="bt">
          <Input value={item.title} aria-label={t("compose.titleOfItem", { n: index + 1 })} placeholder={t("compose.title")} onChange={(e) => change(item.key, { title: e.target.value })} bad={fields.includes("title")} />
          <span className="small muted clip num">
            {item.media.name} · {[duration(item.media.duration), size(item.media.size)].filter(Boolean).join(" · ")}
          </span>
        </span>
        <span className="bd">
          {own ? <i className="owndot" title={t("compose.ownText")} /> : null}
          <Input value={item.description ?? ""} aria-label={t("compose.descriptionOfItem", { n: index + 1 })} placeholder={shared || t("compose.description")} onChange={(e) => change(item.key, { description: e.target.value || null })} />
        </span>
        <span className="bacts">
          <IconButton icon="up" label={t("compose.moveUp")} small quiet disabled={index === 0} onClick={() => move(item.key, index - 1)} />
          <IconButton icon="down" label={t("compose.moveDown")} small quiet disabled={last} onClick={() => move(item.key, index + 1)} />
          <IconButton icon="pen" label={t("compose.customizeItem")} small quiet pressed={open} onClick={() => setOpen(!open)} />
          <IconButton icon="trash" label={t("compose.removeItem")} small quiet onClick={() => remove(item.key)} />
        </span>
      </div>
      {time !== undefined ? (
        <label className="bwhen">
          <Icon name="clock" size={16} />
          <span className="muted">{t("compose.publishAt")}</span>
          <Input
            type="datetime-local"
            className="num"
            aria-label={t("compose.timeOfItem", { n: index + 1 })}
            value={time ? time.date + "T" + time.time : ""}
            bad={fields.includes("scheduleAt")}
            onChange={(e) => {
              const [date = "", time = ""] = e.target.value.split("T");
              onTime(item.key, date, time);
            }}
          />
        </label>
      ) : null}
      {problems.length ? (
        <ul className="bprob" role="alert">
          {problems.map((p) => (
            <li key={p}>
              <Icon name="warn" size={14} />
              {p}
            </li>
          ))}
        </ul>
      ) : null}
      {open ? (
        <div className="bcustom">
          <div className="field">
            <div className="top">
              <label htmlFor={"bd-" + item.key}>{t("compose.descriptionForItem")}</label>
              {item.description !== null ? (
                <button className="link small" onClick={() => change(item.key, { description: null })}>
                  {t("compose.useShared")}
                </button>
              ) : null}
            </div>
            <Textarea id={"bd-" + item.key} rows={3} value={item.description ?? ""} placeholder={shared || t("compose.description")} onChange={(e) => change(item.key, { description: e.target.value || null })} />
          </div>
          <div className="field">
            <div className="top">
              <label htmlFor={"bt-" + item.key}>{t("compose.tagsForItem")}</label>
              {item.tags !== null ? (
                <button className="link small" onClick={() => change(item.key, { tags: null })}>
                  {t("compose.useShared")}
                </button>
              ) : null}
            </div>
            <Tags id={"bt-" + item.key} tags={item.tags ?? []} placeholder={item.tags === null ? t("compose.usesSharedTags") : t("compose.addTag")} onChange={(tags) => change(item.key, { tags })} />
          </div>
          <span className="small muted">{t("compose.emptyFollowShared", { label: t("compose.sameForEvery") })}</span>
        </div>
      ) : null}
    </li>
  );
});
