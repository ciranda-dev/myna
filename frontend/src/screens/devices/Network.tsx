// SPDX-License-Identifier: AGPL-3.0-only

import { Clipboard } from "@wailsio/runtime";
import { retryLive, useLive, versionLabel } from "@/lib/live";
import { networkName, systemName } from "@/lib/format";
import { Button } from "@/ui/Button";
import { Card, LockLine, Skeleton } from "@/ui/Bits";
import { useToast } from "@/ui/Toast";
import { Hero } from "@/screens/settings/Settings";
import { useDevices } from "@/screens/devices/Devices";
import { awayLine, deviceTitle, lastSync, networkView } from "@/screens/devices/state";
import { useRelay } from "@/screens/devices/Relay";
import { goText } from "@/i18n/go";
import { useT } from "@/i18n/index";

export function Network() {
  const t = useT();
  const toast = useToast();
  const sync = useLive((s) => s.sync);
  const info = useLive((s) => s.info);
  const [list, reload, listError] = useDevices();
  const [relay] = useRelay();
  const load = useLive((s) => s.load);
  const wait = (w: number, failed: boolean, retry: () => void) =>
    failed ? (
      <button className="link small" onClick={retry}>
        {t("devices.couldNotRead")}
      </button>
    ) : (
      <Skeleton w={w} h={14} />
    );
  const noSync = !sync ? wait(180, load.sync === "error", retryLive) : null;
  const noInfo = !info ? wait(150, load.info === "error", retryLive) : null;
  const noList = !list ? wait(200, !!listError, reload) : null;
  const net = networkView(sync);
  const me = list?.find((d) => d.this);
  const others = (list ?? []).filter((d) => !d.this);
  const online = others.filter((d) => d.online);
  const away = others.filter((d) => !d.online);
  const waiting = sync?.waiting ?? 0;
  const copy = () => {
    const lines = [
      "Myna " + (info ? versionLabel(info.version) : ""),
      info ? t("devices.copySystem", { system: systemName(info.os, info.arch) }) : "",
      info ? (info.nodes?.length ? t("devices.copyNetworkNodes", { network: networkName(info.network), nodes: info.nodes.join(", ") }) : t("devices.copyNetwork", { network: networkName(info.network) })) : "",
      info ? (info.sync ? t("devices.copySyncOn") : t("devices.copySyncOff")) : "",
      sync?.text ? t("devices.copyStatusText", { status: net.label, text: goText(sync.text) }) : t("devices.copyStatus", { status: net.label }),
      t("devices.copyDevices", { devices: t("devices.deviceCount", { count: sync?.devices ?? list?.length ?? 0 }), peers: t("devices.peerCount", { count: sync?.peers ?? 0 }) }),
      t("devices.copyWaiting", { count: waiting }),
      me ? t("devices.copyThisDevice", { name: me.label }) : "",
      relay?.relay ? t("devices.copyRelay", { address: relay.relay.address, text: goText(relay.text) }) : t("devices.copyNoRelay"),
      sync?.hint ? t("devices.copyProblem", { hint: goText(sync.hint) }) : "",
    ];
    Clipboard.SetText(lines.filter(Boolean).join("\n")).then(() => toast({ text: t("devices.detailsCopied") }));
  };
  return (
    <>
      <Hero
        eyebrow={t("devices.network")}
        title={t("devices.network")}
        lede={t("devices.networkLede")}
        extra={
          <Button size="lg" icon="copy" onClick={copy}>
            {t("devices.copyDetails")}
          </Button>
        }
      />
      <Card title={t("devices.yourDevices")}>
        <dl className="kv">
          <dt>{t("devices.status")}</dt>
          <dd className={"netstate " + net.tone}>
            {noSync ?? (
              <>
                <span className="row tight">
                  <i className={"dot" + (net.tone === "ok" ? " on" : net.tone === "wait" ? " wait pulse" : "")} aria-hidden="true" />
                  {net.label}
                </span>
                {sync?.text && sync.network !== "offline" ? <small>{goText(sync.text)}</small> : null}
                {sync?.hint ? <small className="warn-text">{goText(sync.hint)}</small> : null}
              </>
            )}
          </dd>
          <dt>{t("devices.thisDeviceLabel")}</dt>
          <dd className="num">{noList ?? (me ? deviceTitle(me) + " · " + me.label.split(" · ").pop() : "")}</dd>
          <dt>{t("devices.reachable")}</dt>
          <dd>
            {noList}
            {!list ? null : online.length ? online.map((d) => deviceTitle(d)).join(", ") : list && others.length ? t("devices.noneReachable") : t("devices.noOther")}
            {away.map((d) => (
              <small key={d.id}>
                {awayLine(d)}
              </small>
            ))}
          </dd>
          <dt>{t("devices.peers")}</dt>
          <dd className="num">{noSync ?? (sync?.peers ? t("devices.syncingWith", { count: sync.peers }) : t("devices.nobody"))}</dd>
          <dt>{t("devices.changesWaitingLabel")}</dt>
          <dd className="num">
            {noSync ?? (waiting ? t("devices.changesWaiting", { count: waiting }) : t("devices.allSent"))}
            {waiting && !sync?.peers ? <small>{t("devices.goOut")}</small> : null}
          </dd>
          <dt>{t("devices.lastSync")}</dt>
          <dd className="num">{noList ?? lastSync(others)}</dd>
        </dl>
      </Card>
      <Card title={t("devices.connection")}>
        <dl className="kv">
          <dt>{t("devices.network")}</dt>
          <dd>{info ? networkName(info.network) : noInfo}</dd>
          <dt>{t("devices.entryNodes")}</dt>
          <dd className="num">{noInfo}{!info ? null : info.nodes?.length ? info.nodes.map((n) => <span className="block" key={n}>{n}</span>) : info?.network === "local" ? t("devices.localPort", { port: "7462" }) : t("devices.publicNodes")}</dd>
          <dt>{t("devices.relay")}</dt>
          <dd>
            {relay?.relay ? <span className="num">{relay.relay.address}</span> : t("devices.none")}
            {relay ? <small>{goText(relay.text)}</small> : null}
          </dd>
          <dt>{t("devices.sync")}</dt>
          <dd className={info?.sync ? "ok" : ""}>{info ? (info.sync ? t("common.on") : t("devices.syncOffRun")) : noInfo}</dd>
          <dt>{t("devices.thisCopy")}</dt>
          <dd>{info ? versionLabel(info.version) + " · " + systemName(info.os, info.arch) : noInfo}</dd>
        </dl>
      </Card>
      <LockLine />
    </>
  );
}
