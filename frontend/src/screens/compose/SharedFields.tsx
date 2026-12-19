// SPDX-License-Identifier: AGPL-3.0-only

import { useState } from "react";
import type { Account, PlatformInfo } from "@bindings/models";
import { chars, type Draft } from "@/lib/compose";
import { fromInputs, zoneLine } from "@/lib/format";
import { Count, Field, Input, Select, Textarea } from "@/ui/Field";
import { Icon } from "@/ui/icons";
import { joinAnd } from "@/lib/fit";
import { useLang, useT } from "@/i18n/index";

const languages = ["en", "pt-BR", "es", "fr", "de", "it", "nl", "pl", "ru", "tr", "ar", "hi", "id", "th", "vi", "ja", "ko", "zh-Hans"];

interface Props {
  draft: Draft;
  update: (fn: (d: Draft) => Draft) => void;
  platforms: PlatformInfo[];
  accounts: Map<string, Account>;
}

export function SharedFields({ draft, update, platforms, accounts }: Props) {
  const t = useT();
  const lang = useLang();
  const names = new Intl.DisplayNames([lang], { type: "language" });
  const set = <K extends keyof Draft>(k: K, v: Draft[K]) => update((d) => ({ ...d, [k]: v }));
  const used = new Set(draft.dests.map((a) => accounts.get(a)?.platform));
  const chosen = platforms.filter((p) => used.has(p.id));
  const tagNames = chosen.filter((p) => p.fields?.some((f) => f.from === "tags")).map((p) => p.name);
  const hashNames = chosen.filter((p) => p.hashtags).map((p) => p.name);
  const tags = joinAnd(tagNames);
  const hashtags = joinAnd(hashNames);
  const hint = tags && hashtags ? t("compose.tagsAndHashtagsOn", { tags, hashtags }) : tags ? t("compose.tagsOn", { platforms: tags }) : hashtags ? t("compose.hashtagsOn", { platforms: hashtags }) : "";
  const at = draft.when === "later" ? fromInputs(draft.date, draft.time) : null;
  const video = draft.media.some((m) => m.kind === "video");
  const titled = chosen.filter((p) => p.title.max > 0 || (video && p.fields?.some((f) => f.from === "title"))).map((p) => p.name);
  const titleHint = !chosen.length ? undefined : titled.length ? t("compose.shownOn", { platforms: joinAnd(titled) }) : t("compose.noTitleShown");
  return (
    <>
      <Field label={t("compose.title")} htmlFor="ctitle" count={<Count n={chars(draft.title)} />}>
        <Input id="ctitle" value={draft.title} placeholder={t(video ? "compose.titlePlaceholderVideo" : "compose.titlePlaceholder")} onChange={(e) => set("title", e.target.value)} />
        {titleHint ? <span className="small muted">{titleHint}</span> : null}
      </Field>
      <Field label={t("compose.description")} htmlFor="cdesc" count={<Count n={chars(draft.description)} />}>
        <Textarea id="cdesc" rows={5} value={draft.description} placeholder={t("compose.descriptionPlaceholder")} onChange={(e) => set("description", e.target.value)} />
      </Field>
      <Field label={t("compose.tags")} htmlFor="tagin" hint={hint || undefined}>
        <Tags tags={draft.tags} onChange={(list) => set("tags", list)} id="tagin" />
      </Field>
      <div className="two">
        <Field label={t("compose.language")} htmlFor="clang">
          <Select id="clang" value={draft.language} onChange={(e) => set("language", e.target.value)}>
            <option value="">{t("compose.notSet")}</option>
            {languages.map((l) => (
              <option key={l} value={l}>
                {names.of(l)}
              </option>
            ))}
          </Select>
        </Field>
        <Field label={t("compose.when")}>
          <div className="seg full" role="group" aria-label={t("compose.when")}>
            <button aria-pressed={draft.when === "now"} onClick={() => set("when", "now")}>
              {t("compose.now")}
            </button>
            <button aria-pressed={draft.when === "later"} onClick={() => set("when", "later")}>
              {t("compose.schedule")}
            </button>
          </div>
        </Field>
      </div>
      {draft.when === "later" ? (
        <>
          <div className="two">
            <Input type="date" className="num" aria-label={t("compose.date")} value={draft.date} onChange={(e) => set("date", e.target.value)} />
            <Input type="time" className="num" aria-label={t("compose.time")} value={draft.time} onChange={(e) => set("time", e.target.value)} />
          </div>
          <span className="small muted num">{at ? t("compose.scheduleHow", { zone: zoneLine() }) : t("compose.pickDateTime")}</span>
        </>
      ) : null}
    </>
  );
}

export function Tags({ tags, onChange, id, placeholder }: { tags: string[]; onChange: (t: string[]) => void; id: string; placeholder?: string }) {
  const t = useT();
  const [text, setText] = useState("");
  const add = () => {
    const v = text.trim().replace(/^#/, "");
    if (v && !tags.includes(v)) onChange([...tags, v]);
    setText("");
  };
  return (
    <div className="tags">
      {tags.map((tag) => (
        <span className="tag" key={tag} title={tag}>
          <span className="clip">{tag}</span>
          <button type="button" aria-label={t("compose.removeNamed", { name: tag })} onClick={() => onChange(tags.filter((x) => x !== tag))}>
            <Icon name="x" size={12} />
          </button>
        </span>
      ))}
      <input
        id={id}
        placeholder={placeholder ?? t("compose.addTag")}
        value={text}
        onChange={(e) => setText(e.target.value)}
        onBlur={add}
        onKeyDown={(e) => {
          if (e.key === "Enter" || e.key === ",") {
            e.preventDefault();
            add();
          } else if (e.key === "Backspace" && !text && tags.length) onChange(tags.slice(0, -1));
        }}
      />
    </div>
  );
}
