// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useRef, useState } from "react";
import * as PostService from "@bindings/postservice";
import type { Account, PlatformInfo, Preview } from "@bindings/models";
import { followTiming, insertVar, linkParts, textFor, timeFor, type Draft } from "@/lib/compose";
import { useNav } from "@/lib/route";
import { Count, Field, Select, Textarea } from "@/ui/Field";
import { Pill, Skeleton } from "@/ui/Bits";
import { Icon } from "@/ui/icons";
import { Poster } from "@/screens/posts/Poster";
import { followChoices, joinAnd, type FollowChoice } from "@/lib/fit";
import { useT } from "@/i18n/index";

const vars = ["{link}", "{title}", "{account}", "{platform}"];

interface Props {
  account: Account;
  platform: PlatformInfo;
  draft: Draft;
  update: (fn: (d: Draft) => Draft) => void;
  ctx: { accounts: Map<string, Account>; platforms: Map<string, PlatformInfo> };
  setPreview: (acc: string, p: Preview | undefined) => void;
}

export function FollowUp({ account, platform, draft, update, ctx, setPreview }: Props) {
  const t = useT();
  const { go } = useNav();
  const [demo, setDemo] = useState(false);
  const { choices, usable, connect, why } = followChoices(account.id, ctx.accounts, ctx.platforms);
  const textPlatforms = [...ctx.platforms.values()].filter((p) => p.text);
  const picture = !draft.media.some((m) => m.kind === "video");
  const f = draft.follow[account.id];
  const set = (v: { to: string; text: string } | null) =>
    update((d) => {
      const follow = { ...d.follow };
      if (v) follow[account.id] = v;
      else delete follow[account.id];
      return { ...d, follow };
    });
  if (!textPlatforms.length) return null;
  const names = joinAnd((connect.length ? connect : textPlatforms).map((p) => p.name), true);
  const dead = choices.find((c) => c.disabled);
  const deadPlatform = dead ? ctx.accounts.get(dead.value)?.platform : undefined;

  if (!usable.length && !f) {
    return (
      <>
        <div className="hintline">
          <Icon name="then" size={18} />
          <span className="grow">
            <b className="strong">{t(connect.length ? (/^[aeiou]/i.test(names) ? "compose.followNeedsAn" : "compose.followNeedsA") : "compose.followNeedsAnother", { platforms: names })}</b>{" "}
            {t(dead ? (picture ? "compose.reconnectPostLink" : "compose.reconnectVideoLink") : picture ? "compose.connectPostLink" : "compose.connectVideoLink")}
          </span>
          {dead && deadPlatform ? (
            <button className="link small" onClick={() => go({ to: "settings", page: "accounts", platform: deadPlatform })}>
              {t("compose.reconnectPlatform", { platform: ctx.platforms.get(deadPlatform)?.name ?? "" })}
            </button>
          ) : connect.length ? (
            <button className="link small" onClick={() => go({ to: "settings", page: "accounts", platform: connect[0].id })}>
              {t("compose.connectPlatform", { platform: connect[0].name })}
            </button>
          ) : null}
          <button className="link quiet small" onClick={() => setDemo(!demo)}>
            {t(demo ? "compose.hidePreview" : "compose.seeHow")}
          </button>
        </div>
        {demo ? (
          <div className="follow preview" aria-hidden="true">
            <div className="ft">
              <Icon name="then" size={18} />
              <b>{t("compose.alsoPostTo")}</b>
              <span className="pill">{(connect[0] ?? textPlatforms[0]).name}</span>
              <span className="grow" />
              <Pill>{t("compose.preview")}</Pill>
            </div>
            <div className="pre">{t(picture ? "compose.newPostLink" : "compose.newVideoLink", { link: platform.linkExample || "https://…" })}</div>
          </div>
        ) : null}
      </>
    );
  }

  if (!f) {
    return (
      <button className="addfollow" onClick={() => set({ to: usable[0].value, text: t(picture ? "compose.newPostLink" : "compose.newVideoLink", { link: "{link}" }) })}>
        <Icon name="then" size={18} />
        <span className="grow">
          <b>{t("compose.addFollowUp")}</b>
          <span className="small muted block">{t("compose.postLinkOn", { platforms: names })}</span>
        </span>
        <Icon name="plus" size={16} />
      </button>
    );
  }
  return <Open account={account} platform={platform} draft={draft} f={f} set={set} choices={choices} connect={connect} why={why} ctx={ctx} setPreview={setPreview} />;
}

interface OpenProps extends Omit<Props, "update"> {
  f: { to: string; text: string };
  set: (v: { to: string; text: string } | null) => void;
  choices: FollowChoice[];
  connect: PlatformInfo[];
  why: string;
}

function Open({ account, platform, draft, f, set, choices, connect, why, ctx, setPreview }: OpenProps) {
  const t = useT();
  const { go } = useNav();
  const area = useRef<HTMLTextAreaElement>(null);
  const [preview, setLocal] = useState<Preview | null>(null);
  const [failed, setFailed] = useState(false);
  const [round, setRound] = useState(0);
  const to = ctx.accounts.get(f.to);
  const tp = ctx.platforms.get(to?.platform ?? "");
  const title = textFor(draft, account.id).title;
  const tags = draft.tags.join(",");
  useEffect(() => {
    if (!tp) return;
    const timer = setTimeout(() => {
      PostService.Preview({ text: f.text, platform: tp.id, parentPlatform: platform.id, title, account: account.name, url: "", thumbnail: draft.thumb ? "1" : "", tags: tags ? tags.split(",") : [] })
        .then((p) => {
          setLocal(p);
          setFailed(false);
          setPreview(account.id, p);
        })
        .catch(() => setFailed(true));
    }, 200);
    return () => clearTimeout(timer);
  }, [f.text, tp, platform.id, title, account.id, account.name, draft.thumb, tags, setPreview, round]);
  useEffect(() => () => setPreview(account.id, undefined), [account.id, setPreview]);

  const insert = (v: string) => {
    const el = area.current;
    const r = insertVar(f.text, el?.selectionStart ?? f.text.length, el?.selectionEnd ?? f.text.length, v);
    set({ ...f, text: r.text });
    requestAnimationFrame(() => {
      el?.focus();
      el?.setSelectionRange(r.caret, r.caret);
    });
  };
  const host = (() => {
    try {
      return new URL(platform.linkExample).hostname.replace(/^www\./, "");
    } catch {
      return "";
    }
  })();
  return (
    <div className="follow" id="follow">
      <div className="ft">
        <Icon name="then" size={18} />
        <b>{t("compose.alsoPostTo")}</b>
        <Select
          aria-label={t("compose.followUpAccount")}
          value={f.to}
          onChange={(e) => {
            const v = e.target.value;
            if (v.startsWith("connect:")) go({ to: "settings", page: "accounts", platform: v.slice(8) });
            else set({ ...f, to: v });
          }}
        >
          {choices.some((c) => c.value === f.to) ? null : <option value={f.to}>{t("compose.chooseAccount")}</option>}
          {choices.map((c) => (
            <option key={c.value} value={c.value} disabled={c.disabled}>
              {c.label}
            </option>
          ))}
          {connect.map((p) => (
            <option key={p.id} value={"connect:" + p.id}>
              {t("compose.connectPlatformMore", { platform: p.name })}
            </option>
          ))}
        </Select>
        <span className="grow" />
        <button className="link quiet small" onClick={() => set(null)}>
          {t("common.remove")}
        </button>
      </div>
      {why ? <span className="small muted">{why}</span> : null}
      <Field label={t("compose.wordText")} htmlFor={"ftext-" + account.id} count={preview ? <Count n={preview.length} max={preview.limit || undefined} /> : undefined}>
        <Textarea id={"ftext-" + account.id} ref={area} rows={2} value={f.text} onChange={(e) => set({ ...f, text: e.target.value })} />
        <div className="vars">
          <span className="small muted">{t("compose.insert")}</span>
          {vars.map((v) => (
            <button key={v} className="var" onClick={() => insert(v)}>
              {v}
            </button>
          ))}
        </div>
      </Field>
      <Field label={tp ? t("compose.whatPlatformShows", { platform: tp.name }) : t("compose.whatItShows")}>
        <div className="pre">
          {preview || failed ? (
            linkParts(preview?.text ?? f.text).map((p, i) => (p.link ? <a key={i}>{p.text}</a> : <span key={i}>{p.text}</span>))
          ) : (
            <span className="skel-lines" role="status" aria-label={t("compose.loadingPreview")}>
              <Skeleton w="78%" h={14} />
              <Skeleton w="46%" h={14} />
            </span>
          )}
          <div className="linkcard">
            <Poster id={draft.media[0]?.path ?? "x"} w={96} h={54} src={draft.thumb.startsWith("data:") ? draft.thumb : undefined} />
            <span className="t">
              <b className="clip">{title || t(draft.media.some((m) => m.kind === "video") ? "compose.untitledVideo" : "compose.untitledPost")}</b>
              <span className="small muted">{host}</span>
            </span>
          </div>
        </div>
      </Field>
      {failed && !preview ? (
        <span className="small danger-text">
          {t("compose.previewFailed")}{" "}
          <button type="button" className="link" onClick={() => setRound((r) => r + 1)}>
            {t("common.tryAgain")}
          </button>
        </span>
      ) : null}
      <span className="small muted row tight">
        <Icon name="clock" size={14} />
        {followTiming(platform, account.name, timeFor(draft, account.id))}
      </span>
    </div>
  );
}
