// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from "react";
import * as PlatformService from "@bindings/platformservice";
import { Browser } from "@wailsio/runtime";
import type { Account, Creator, Field as FieldDef, Hint, Option } from "@bindings/models";
import { chars, tagsLength, type Draft } from "@/lib/compose";
import { hints, offReason, optionOff, type Options } from "@/lib/schema";
import { clock, size } from "@/lib/format";
import { errorToast } from "@/lib/errors";
import { Count, Input, Select, Textarea, Toggle } from "@/ui/Field";
import { Skeleton } from "@/ui/Bits";
import type { LoadState } from "@/lib/load";
import { Button } from "@/ui/Button";
import { useToast } from "@/ui/Toast";
import { chooseFiles } from "@/screens/compose/media";
import { Tags } from "@/screens/compose/SharedFields";
import { joinAnd } from "@/lib/fit";
import { useT } from "@/i18n/index";
import { goText } from "@/i18n/go";

const choices = new Map<string, Promise<Option[]>>();

function useChoices(account: string, field: FieldDef, fetch: boolean): { list: Option[]; state: LoadState; retry: () => void } {
  const [list, setList] = useState<Option[]>(field.options ?? []);
  const [state, setState] = useState<LoadState>("loading");
  const [round, setRound] = useState(0);
  useEffect(() => {
    if (!field.dynamic || !fetch) return;
    const k = account + "/" + field.key;
    if (!choices.has(k)) {
      const p = PlatformService.Choices(account, field.key).then((o) => o ?? []);
      p.catch(() => choices.delete(k));
      choices.set(k, p);
    }
    let live = true;
    choices.get(k)!.then(
      (o) => {
        if (!live) return;
        setList(o);
        setState("ready");
      },
      () => live && setState("error"),
    );
    return () => {
      live = false;
    };
  }, [account, field.key, field.dynamic, fetch, round]);
  const retry = () => {
    setState("loading");
    setRound((r) => r + 1);
  };
  return { list, state: field.dynamic && fetch ? state : "ready", retry };
}

export function HintText({ hint }: { hint: Hint }) {
  useT();
  const parts: (string | { text: string; url: string })[] = [goText(hint.text)];
  for (const link of hint.links ?? []) {
    const l = { text: goText(link.text), url: link.url };
    const i = parts.findIndex((p) => typeof p === "string" && p.includes(l.text));
    if (i < 0) continue;
    const [before, after] = (parts[i] as string).split(l.text);
    parts.splice(i, 1, before, l, after);
  }
  return (
    <>
      {parts.map((p, i) =>
        typeof p === "string" ? (
          p
        ) : (
          <button key={i} type="button" className="link" onClick={() => Browser.OpenURL(p.url)}>
            {p.text}
          </button>
        ),
      )}
    </>
  );
}

interface Props {
  field: FieldDef;
  account: Account;
  draft: Draft;
  update: (fn: (d: Draft) => Draft) => void;
  privateUntil: Date | null;
  opts: Options;
  creator?: Creator | null;
  waiting?: boolean;
}

export function SchemaField({ field, account, draft, update, privateUntil, opts, creator, waiting }: Props) {
  const t = useT();
  const toast = useToast();
  const { list: fetched, state: choiceState, retry } = useChoices(account.id, field, creator === undefined);
  const options = field.dynamic && creator !== undefined ? (creator?.choices?.[field.key] ?? []) : fetched;
  const off = offReason(field, opts, creator);
  const raw = draft.options[account.id]?.[field.key];
  const set = (v: unknown) =>
    update((d) => {
      const mine = { ...d.options[account.id] };
      if (v === undefined) delete mine[field.key];
      else mine[field.key] = v;
      return { ...d, options: { ...d.options, [account.id]: mine } };
    });
  const id = "f-" + account.id + "-" + field.key;
  const value = raw ?? field.default;
  let control = null;
  const label = goText(field.label);
  let note = goText(field.help);
  let warn = false;

  switch (field.type) {
    case "toggle":
      control = <Toggle on={!!value && !creator?.off?.[field.key]} onChange={set} label={label} disabled={!!off && !(value && !creator?.off?.[field.key])} />;
      if (off) {
        note = off;
        warn = !!value && !creator?.off?.[field.key];
      }
      break;
    case "select": {
      const fromShared = field.from === "language" && raw === undefined;
      const sel = typeof value === "string" ? value : "";
      const why = (o: Option) => optionOff(field, o, opts);
      control = (field.dynamic && !options.length && (choiceState === "loading" || waiting)) ? (
        <Skeleton w={230} h={40} r={14} className="select-skel" />
      ) : field.dynamic && !options.length && choiceState === "error" ? (
        <span className="small danger-text">
          {t("compose.couldNotLoad")}{" "}
          <button type="button" className="link" onClick={retry}>
            {t("common.tryAgain")}
          </button>
        </span>
      ) : (
        <Select id={id} value={fromShared ? "" : sel} onChange={(e) => set(e.target.value || undefined)} aria-invalid={field.required && !sel ? true : undefined}>
          {field.required ? (
            <option value="" disabled>
              {t(options.length ? "compose.choose" : "compose.nothingToChoose")}
            </option>
          ) : fromShared || !field.default ? (
            <option value="">{t(field.from === "language" ? "compose.sameAsPost" : "compose.none")}</option>
          ) : null}
          {options.map((o) => (
            <option key={o.value} value={o.value} disabled={!!why(o)} title={why(o) || undefined}>
              {goText(o.label)}
            </option>
          ))}
          {sel && !options.some((o) => o.value === sel) ? <option value={sel}>{sel}</option> : null}
        </Select>
      );
      const blocked = [...new Set(options.map(why).filter(Boolean))];
      const chosen = options.find((o) => o.value === sel);
      if (blocked.length) note = [note, ...blocked].filter(Boolean).join(" ");
      warn = !!chosen && !!why(chosen);
      if (privateUntil) {
        const chosenLabel = chosen ? goText(chosen.label) : sel;
        note = chosen?.private ? t("compose.privateAfter", { time: clock(privateUntil) }) : t("compose.privateUntil", { time: clock(privateUntil), label: chosenLabel });
      }
      break;
    }
    case "text":
    case "number":
      control = <Input id={id} type={field.type === "number" ? "number" : "text"} value={typeof raw === "string" || typeof raw === "number" ? raw : ""} onChange={(e) => set(e.target.value === "" ? undefined : field.type === "number" ? +e.target.value : e.target.value)} />;
      break;
    case "longtext":
      control = <Textarea id={id} rows={3} value={typeof raw === "string" ? raw : ""} onChange={(e) => set(e.target.value || undefined)} />;
      break;
    case "datetime":
      control = <Input id={id} type="date" className="num" value={typeof raw === "string" ? raw.slice(0, 10) : ""} onChange={(e) => set(e.target.value ? e.target.value + "T00:00:00Z" : undefined)} />;
      break;
    case "tags": {
      const tags = Array.isArray(raw) ? (raw as string[]) : null;
      const n = tagsLength(tags ?? (field.from === "tags" ? draft.tags : []));
      return (
        <div className="opt stack">
          <span className="t">
            {label} {field.max ? <Count n={n} max={field.max} /> : null}
            <small>{tags ? t("compose.onlyFor", { account: account.name }) : t("compose.samePostTags")}</small>
          </span>
          <div className="row tight wide">
            <Tags id={id} tags={tags ?? (field.from === "tags" ? draft.tags : [])} onChange={(list) => set(list)} />
            {tags ? (
              <button className="link quiet small" onClick={() => set(undefined)}>
                {t("compose.usePostTags")}
              </button>
            ) : null}
          </div>
        </div>
      );
    }
    case "image": {
      const own = typeof raw === "string" ? raw : "";
      const pick = async () => {
        try {
          const m = (await chooseFiles())?.[0];
          if (!m) return;
          if (field.accept?.length && !field.accept.includes(m.type)) return toast({ text: t("compose.fieldTakes", { field: label, types: joinAnd(field.accept.map((x) => x.split("/")[1].toUpperCase()), true) }), error: true });
          if (field.max && m.size > field.max) return toast({ text: t("compose.fieldUpTo", { field: label, max: size(field.max), size: size(m.size) }), error: true });
          set(m.path);
        } catch (err) {
          toast(errorToast(err));
        }
      };
      control = (
        <span className="row tight">
          <span className="small muted">{own ? own.split(/[\\/]/).pop() : t(draft.thumb ? "compose.postThumbnail" : "compose.none")}</span>
          {own ? (
            <button className="link quiet small" onClick={() => set(undefined)}>
              {t("compose.usePosts")}
            </button>
          ) : null}
          <Button size="sm" onClick={pick}>
            {t("compose.choosePicture")}
          </Button>
        </span>
      );
      break;
    }
    default:
      control = <span className="small muted">{t("compose.setIn", { field: label })}</span>;
  }
  const over = field.type === "text" && field.max && typeof raw === "string" && chars(raw) > field.max;
  const sub = field.when?.split(",").some((c) => c.endsWith("=true"));
  return (
    <div className={"opt" + (sub ? " sub" : "") + (off ? " off" : "") + (field.type === "longtext" ? " stack" : "")}>
      <label className="t" htmlFor={id}>
        {label}
        {field.type === "text" && field.max && typeof raw === "string" ? <> <Count n={chars(raw)} max={field.max} /></> : null}
        {note ? <small className={over || warn ? "danger-text" : undefined}>{note}</small> : null}
        {hints(field.notes, opts).map((h) => (
          <small key={h.text} className={h.stop ? "hint stop" : "hint"}>
            <HintText hint={h} />
          </small>
        ))}
      </label>
      {control}
    </div>
  );
}
