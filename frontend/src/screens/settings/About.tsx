// SPDX-License-Identifier: AGPL-3.0-only

import { useState, type ReactNode } from "react";
import { Browser, Clipboard } from "@wailsio/runtime";
import type { Info } from "@bindings/models";
import { retryLive, useLive, versionLabel } from "@/lib/live";
import { useNav } from "@/lib/route";
import { shortcuts } from "@/lib/shortcuts";
import { networkName, shortPath, systemName } from "@/lib/format";
import { errorToast } from "@/lib/errors";
import { updateView } from "@/lib/update";
import { afterRestart, checkForUpdates, restartToUpdate, useUpdate } from "@/lib/updatelive";
import { useToast } from "@/ui/Toast";
import { Button } from "@/ui/Button";
import { Card, Item, KeyChip, Pill, Skeleton } from "@/ui/Bits";
import { Dialog } from "@/ui/Dialog";
import { CirandaSymbol, Icon, Mark, type IconName } from "@/ui/icons";
import { goText } from "@/i18n/go";
import { useT, type Key } from "@/i18n/index";

const licenses: [name: Key, license: string, by: Key][] = [
  ["settings.licMyna", "AGPL-3.0", "settings.byMyna"],
  ["settings.licNunito", "SIL Open Font License 1.1", "settings.byNunito"],
  ["settings.licKolo", "MIT or Apache-2.0", "settings.byKolo"],
  ["settings.licWails", "MIT", "settings.byWails"],
  ["settings.licReact", "MIT", "settings.byReact"],
  ["settings.licGo", "BSD-3-Clause", "settings.byGo"],
];

export function About() {
  const t = useT();
  const { go } = useNav();
  const info = useLive((s) => s.info);
  const failed = useLive((s) => s.load.info === "error");
  const [open, setOpen] = useState(false);
  const [update, updateFailed] = useUpdate();
  const [acting, setActing] = useState(false);
  const toast = useToast();
  const uv = updateView(update);
  const act = async () => {
    setActing(true);
    try {
      const st = uv.action === "restart" ? await restartToUpdate() : await checkForUpdates();
      const after = uv.action === "restart" ? afterRestart(st) : null;
      if (after) toast(after);
    } catch (err) {
      toast(errorToast(err));
    } finally {
      setActing(false);
    }
  };
  const val = (w: number, v: (i: Info) => ReactNode) =>
    info ? v(info) : failed ? <button className="link small" onClick={retryLive}>{t("devices.couldNotRead")}</button> : <Skeleton w={w} h={14} />;
  const links: [IconName, Key, Key, () => void][] = [
    ["key", "settings.yourWords", "settings.linkWordsDesc", () => go({ to: "settings", page: "recovery" })],
    ["spark", "settings.agents", "settings.agentsDesc", () => go({ to: "settings", page: "agents" })],
    ["play", "settings.tourAgain", "settings.tourDesc", () => {
      go({ to: "posts", view: "all" });
      setTimeout(() => window.dispatchEvent(new Event("myna-tour")), 0);
    }],
    ["lock", "settings.howPrivate", "settings.howPrivateLinkDesc", () => go({ to: "settings", page: "privacy" })],
    ["globe", "settings.koloDocs", "settings.koloDocsDesc", () => Browser.OpenURL("https://docs.kolo.ciranda.dev/")],
    ["heart", "settings.licenses", "settings.licensesDesc", () => setOpen(true)],
  ];
  return (
    <>
      <header className="set-hero about-hero">
        <Mark size={112} />
        <div>
          <span className="eyebrow">{t("settings.heroEyebrow", { section: t("settings.about") })}</span>
          <div className="row tight">
            <h1>Myna</h1>
            {info ? <Pill tone="ver">{versionLabel(info.version)}</Pill> : failed ? null : <Skeleton w={64} h={26} r={999} />}
          </div>
          <p className="lede">{t("settings.aboutLede")}</p>
        </div>
      </header>
      <Card>
        <div className="rows">
          <Item icon="download" title={uv.title} desc={updateFailed ? <button className="link small" onClick={() => location.reload()}>{t("devices.couldNotRead")}</button> : update ? uv.desc : <Skeleton w={260} h={13} />}>
            {uv.action && update ? (
              <Button size="sm" variant={uv.action === "restart" ? "primary" : "default"} busy={uv.busy || acting} disabled={uv.busy || acting} onClick={act}>
                {uv.label}
              </Button>
            ) : null}
          </Item>
        </div>
        {uv.command ? (
          <div className="field">
            <div className="cmdline">
              <span className="num" title={uv.command}>{uv.command}</span>
              <Button size="sm" icon="copy" onClick={() => Clipboard.SetText(uv.command).then(() => toast({ text: t("common.copied") }), (err) => toast(errorToast(err)))}>
                {t("common.copy")}
              </Button>
            </div>
          </div>
        ) : null}
        <dl className="kv">
          <dt>{t("settings.thisVersion")}</dt>
          <dd>{val(90, (i) => versionLabel(i.version))}</dd>
          <dt>{t("settings.installedAs")}</dt>
          <dd>{update ? goText(update.install.name) : updateFailed ? t("settings.unknown") : <Skeleton w={110} h={14} />}</dd>
          <dt>{t("settings.lastChecked")}</dt>
          <dd>{update ? uv.checked : updateFailed ? t("settings.unknown") : <Skeleton w={90} h={14} />}</dd>
          <dt>{t("settings.system")}</dt>
          <dd>{val(130, (i) => systemName(i.os, i.arch))}</dd>
          <dt>{t("settings.dataFolder")}</dt>
          <dd className="clip num" title={info?.dataFolder}>{val(260, (i) => shortPath(i.dataFolder))}</dd>
          <dt>{t("settings.syncNetwork")}</dt>
          <dd>
            {val(150, (i) => networkName(i.network))}
            {info?.nodes?.length ? <small>{info.nodes.join(", ")}</small> : null}
          </dd>
          <dt>{t("devices.sync")}</dt>
          <dd className={info?.sync ? "ok" : ""}>{val(40, (i) => (i.sync ? t("common.on") : t("devices.syncOffRun")))}</dd>
          <dt>{t("settings.license")}</dt>
          <dd>{t("settings.licenseValue")}</dd>
        </dl>
      </Card>
      <Card title={t("settings.getAround")}>
        <div className="helpgrid">
          {links.map(([icon, title, desc, run]) => (
            <button key={title} className="help" onClick={run}>
              <span className="tile">
                <Icon name={icon} size={22} />
              </span>
              <span className="grow t2">
                <b>{t(title)}</b>
                <span className="small muted">{t(desc)}</span>
              </span>
              <Icon name="chev" size={18} />
            </button>
          ))}
        </div>
      </Card>
      <Card title={t("settings.shortcuts")}>
        <div className="rows keys-card">
          {shortcuts().map(([title, desc, keys]) => (
            <Item key={title} title={title} desc={desc}>
              <span className="row tight">
                <KeyChip keys={keys} />
              </span>
            </Item>
          ))}
        </div>
      </Card>
      <p className="made">
        <button type="button" className="link madelink" onClick={() => Browser.OpenURL("https://ciranda.dev/")} title="ciranda.dev">
          <CirandaSymbol size={18} />
          {t("settings.madeBy")}
        </button>
      </p>
      <p className="legal">
        <button type="button" className="link" onClick={() => Browser.OpenURL("https://myna.ciranda.dev/terms")}>
          {t("settings.terms")}
        </button>
        <span aria-hidden="true">·</span>
        <button type="button" className="link" onClick={() => Browser.OpenURL("https://myna.ciranda.dev/privacy")}>
          {t("settings.privacyPolicy")}
        </button>
        <span aria-hidden="true">·</span>
        <button type="button" className="link" onClick={() => Browser.OpenURL("https://www.gnu.org/licenses/agpl-3.0.html")}>
          {t("settings.licenseLink")}
        </button>
      </p>
      {open ? (
        <Dialog label={t("settings.licenses")} onClose={() => setOpen(false)} kind="wide" closeButton>
          <h2>{t("settings.licenses")}</h2>
          <div className="ptable">
            {licenses.map(([name, license, by]) => (
              <div className="pr lic" key={name}>
                <Icon name="heart" size={16} />
                <b className="clip">{t(name)}</b>
                <span>{license}</span>
                <span className="muted clip">{t(by)}</span>
              </div>
            ))}
          </div>
          <div className="acts">
            <Button variant="primary" onClick={() => setOpen(false)} data-autofocus>
              {t("common.done")}
            </Button>
          </div>
        </Dialog>
      ) : null}
    </>
  );
}
