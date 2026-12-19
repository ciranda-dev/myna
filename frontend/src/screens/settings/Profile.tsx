// SPDX-License-Identifier: AGPL-3.0-only

import { useMemo, useState } from "react";
import * as AccountService from "@bindings/accountservice";
import type { Identity } from "@bindings/models";
import { setIdentity, useLive, versionLabel } from "@/lib/live";
import { useNav } from "@/lib/route";
import { usePrefValue } from "@/lib/prefs";
import { errorToast, isCancelled } from "@/lib/errors";
import { postStatus } from "@/lib/status";
import { Avatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { Card, Item, Pill, Skeleton, Status } from "@/ui/Bits";
import { Field, Input } from "@/ui/Field";
import { PlatformIcon } from "@/ui/icons";
import { useToast } from "@/ui/Toast";
import { Poster } from "@/screens/posts/Poster";
import { WordsPill } from "@/screens/settings/Recovery";
import { list, useT } from "@/i18n/index";

const looks = [0, 1, 2, 3, 4];

export function Profile({ identity }: { identity: Identity }) {
  const t = useT();
  const { go } = useNav();
  const toast = useToast();
  const accounts = useLive((s) => s.accounts);
  const posts = useLive((s) => s.posts);
  const info = useLive((s) => s.info);
  const load = useLive((s) => s.load);
  const waiting = load.posts === "loading" || load.accounts === "loading";
  const [look, setLook] = usePrefValue("look", "0");
  const [name, setName] = useState(identity.name ?? "");
  const ring = `var(--look-${look})`;
  const latest = useMemo(() => [...posts.values()].toSorted((a, b) => b.createdAt.localeCompare(a.createdAt))[0], [posts]);
  const names = accounts.map((a) => a.name);
  const run = (fn: () => Promise<Identity | null>) =>
    fn().then(
      (i) => i && setIdentity(i),
      (err) => !isCancelled(err) && toast(errorToast(err)),
    );
  const save = () => {
    const n = name.trim();
    if (n && n !== identity.name) run(() => AccountService.SetName(n)).then(() => toast({ text: t("settings.nameSaved") }));
  };
  const paused = useLive((s) => s.queuePaused);
  const title = latest ? latest.title || latest.media?.[0]?.name || t("settings.untitled") : t("settings.sampleTitle");
  const inPost = latest ? [...new Set((latest.targets ?? []).map((x) => x.accountId))].map((id) => accounts.find((a) => a.id === id)).filter((a) => !!a) : [];
  const follow = useMemo(() => {
    for (const p of [...posts.values()].toSorted((a, b) => b.createdAt.localeCompare(a.createdAt))) {
      for (const target of p.targets ?? []) {
        const parent = target.after ? p.targets?.find((x) => x.id === target.after) : undefined;
        if (target.platform.startsWith("linkedin") && target.status === "published" && parent?.url) return { post: p, text: target.text.replaceAll("{link}", parent.url), url: parent.url, accountId: target.accountId };
      }
    }
  }, [posts]);
  const author = accounts.find((a) => a.id === follow?.accountId);
  const host = (url: string) => {
    try {
      return new URL(url).host.replace(/^www\./, "");
    } catch {
      return url;
    }
  };
  return (
    <>
      <div className="hero-card">
        <Avatar name={identity.name || "?"} id={identity.person} photo={identity.photo} size={140} ring={ring} />
        <div className="grow">
          <span className="eyebrow">{t("settings.heroEyebrow", { section: t("settings.profile") })}</span>
          <h1 className="clip">{identity.name}</h1>
          {load.accounts === "loading" ? (
            <div className="lede-s skel-line">
              <Skeleton w="56%" h={17} />
            </div>
          ) : (
            <div className="muted lede-s clip">{names.length ? list(names) : load.accounts === "error" ? t("settings.accountsFailed") : t("settings.noAccounts")}</div>
          )}
          <div className="row wrap tight pills">
            <WordsPill state={identity.words} />
            {info ? <Pill tone="ver">{versionLabel(info.version)}</Pill> : load.info === "loading" ? <Skeleton w={64} h={26} r={999} /> : null}
          </div>
        </div>
      </div>
      <Card title={t("settings.yourLook")} desc={t("settings.yourLookDesc")}>
        <div className="row looks" role="group" aria-label={t("settings.ringColor")}>
          {looks.map((i) => (
            <button key={i} className="lookbtn" aria-pressed={look === String(i)} aria-label={t("settings.ringColorN", { n: i + 1 })} onClick={() => setLook(String(i))}>
              <Avatar name={identity.name || "?"} id={identity.person} photo={identity.photo} size={64} ring={`var(--look-${i})`} />
            </button>
          ))}
        </div>
        <div className="rows">
          <Item icon="upload" title={t("settings.photoInstead")} desc={t("settings.photoInsteadDesc")}>
            {identity.photo ? (
              <Button variant="ghost" onClick={() => run(AccountService.RemovePhoto)}>
                {t("settings.removePhoto")}
              </Button>
            ) : null}
            <Button variant="outline" icon="upload" onClick={() => run(AccountService.ChangePhoto)}>
              {identity.photo ? t("settings.changePhoto") : t("settings.choosePhoto")}
            </Button>
          </Item>
        </div>
      </Card>
      <Card title={t("settings.signInName")}>
        <Field label={t("settings.signInName")} htmlFor="pname">
          <Input id="pname" value={name} maxLength={40} onChange={(e) => setName(e.target.value)} onBlur={save} onKeyDown={(e) => e.key === "Enter" && save()} />
        </Field>
        <span className="small muted">{t("settings.nameWho")}</span>
      </Card>
      <Card title={t("settings.postsLook")} desc={follow ? t("settings.postsLookLatest") : t("settings.postsLookSample")} accent>
        <div className="previews">
          <div className="pv">
            <span className="row tight">
              <span className="caps">{t("settings.inMyna")}</span>
              {waiting || latest ? null : <Pill>{t("settings.example")}</Pill>}
            </span>
            <div className="pvc">
              <div className="row">
                <Poster id={latest?.id ?? "sample"} w={44} h={44} wait={waiting} />
                {waiting ? (
                  <span className="grow t2 skel-lines">
                    <Skeleton w="72%" h={15} />
                    <Skeleton w="44%" h={13} />
                  </span>
                ) : (
                <span className="grow t2">
                  <b className="clip">{title}</b>
                  <span className="small muted row tight">
                    {[...new Set(inPost.map((a) => a.platform))].map((p) => (
                      <PlatformIcon key={p} id={p} size={16} />
                    ))}
                    <span className="clip">{latest ? inPost.map((a) => a.name).join(", ") || t("settings.removedAccount") : t("settings.yourAccount")}</span>
                  </span>
                </span>
                )}
              </div>
              {waiting ? <Skeleton w={96} h={17} /> : latest ? <Status view={postStatus(latest, paused)} /> : null}
            </div>
          </div>
          <div className="pv">
            <span className="row tight">
              <span className="caps">{t("settings.onLinkedIn")}</span>
              {waiting || follow ? null : <Pill>{t("settings.example")}</Pill>}
            </span>
            <div className="pvc">
              <div className="row tight">
                {follow ? <Avatar name={author?.name ?? "?"} id={follow.accountId} photo={author?.photo} size={36} /> : null}
                <b className="clip">{follow ? (author?.name ?? t("settings.removedAccount")) : t("settings.linkedInName")}</b>
              </div>
              <div className="pvtext">{follow ? follow.text : t("settings.sampleFollow")}</div>
              <div className="linkcard">
                <Poster id={follow?.post.id ?? "sample"} w={96} h={54} wait={waiting} />
                <span className="t">
                  {waiting ? <Skeleton w="80%" h={15} /> : <b className="clip">{follow ? follow.post.title || t("settings.untitled") : t("settings.sampleVideoTitle")}</b>}
                  <span className="small muted">{follow ? host(follow.url) : t("settings.sampleHost")}</span>
                </span>
              </div>
            </div>
          </div>
        </div>
      </Card>
      <Card>
        <div className="rows">
          <Item icon="key" title={<span className="row tight">{t("settings.wordsAccount")} <WordsPill state={identity.words} /></span>} desc={identity.words === "checked" ? t("settings.youChecked") : t("settings.noReset")}>
            <Button onClick={() => go({ to: "settings", page: "recovery" })}>{t("settings.seeWords")}</Button>
          </Item>
        </div>
      </Card>
    </>
  );
}
