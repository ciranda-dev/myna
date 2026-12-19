// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState, type FormEvent } from "react";
import { Events } from "@wailsio/runtime";
import * as DeviceService from "@bindings/deviceservice";
import type { Device, Identity, LinkRequest, Reconnect } from "@bindings/models";
import { useLive } from "@/lib/live";
import { useNav } from "@/lib/route";
import { errorToast, toAppError } from "@/lib/errors";
import { Button } from "@/ui/Button";
import { Card, Item, LoadError, LockLine, Note, Pill, Skeleton, skelWidth } from "@/ui/Bits";
import { Dialog } from "@/ui/Dialog";
import { Input } from "@/ui/Field";
import { Icon, PlatformIcon } from "@/ui/icons";
import { useToast } from "@/ui/Toast";
import { useAsksSystem } from "@/lib/system";
import { Hero } from "@/screens/settings/Settings";
import { AddDevice } from "@/screens/devices/AddDevice";
import { Request } from "@/screens/devices/Request";
import { deviceTag, deviceTitle, seen } from "@/screens/devices/state";
import { RelayCard, RelayDialog, useRelay } from "@/screens/devices/Relay";
import { goText } from "@/i18n/go";
import { list as listOf, useT } from "@/i18n/index";
import { rich } from "@/i18n/rich";

const mac = navigator.userAgent.includes("Mac");

export function useDevices(): [Device[] | null, () => void, string] {
  const sync = useLive((s) => s.sync);
  const [list, setList] = useState<Device[] | null>(null);
  const [error, setError] = useState("");
  const [tick, setTick] = useState(0);
  useEffect(() => {
    DeviceService.Devices().then(
      (l) => {
        setList(l ?? []);
        setError("");
      },
      (err) => setError(toAppError(err).message),
    );
  }, [sync, tick]);
  return [list, () => setTick((t) => t + 1), error];
}

export function Devices({ identity }: { identity: Identity }) {
  const t = useT();
  const { go } = useNav();
  const toast = useToast();
  const [list, reload, listError] = useDevices();
  const [requests, setRequests] = useState<LinkRequest[]>([]);
  const [adding, setAdding] = useState(false);
  const [renaming, setRenaming] = useState("");
  const [name, setName] = useState("");
  const [removing, setRemoving] = useState<Device | null>(null);
  const [reconnect, setReconnect] = useState<Reconnect | null>(null);
  const [relay, reloadRelay, relayFailed] = useRelay();
  const [editingRelay, setEditingRelay] = useState(false);
  const sync = useLive((s) => s.sync);
  useEffect(() => {
    DeviceService.Pending().then((r) => setRequests(r ?? []), () => {});
    const offs = [
      Events.On("devices:requests", (e) => setRequests(e.data ?? [])),
      Events.On("devices:reconnect", (e) => e.data && setReconnect(e.data)),
      Events.On("devices:link", (e) => e.data?.step === "joined" && reload()),
    ];
    return () => offs.forEach((off) => off());
  }, []);
  const me = list?.find((d) => d.this);
  const canAdd = !me || me.approver;
  const approvers = (list ?? []).filter((d) => d.approver).map((d) => deviceTitle(d));
  const rename = async (e: FormEvent, d: Device) => {
    e.preventDefault();
    if (!name.trim()) return setRenaming("");
    try {
      await DeviceService.Rename(d.id, name.trim());
      setRenaming("");
      reload();
      toast({ text: t("devices.renamed", { name: name.trim() }) });
    } catch (err) {
      toast(errorToast(err));
    }
  };
  return (
    <>
      <Hero
        eyebrow={t("devices.title")}
        title={t("devices.title")}
        lede={t("devices.lede")}
        extra={
          <Button variant="primary" size="lg" icon="plus" onClick={() => setAdding(true)} disabled={!canAdd}>
            {t("devices.add")}
          </Button>
        }
      />
      {adding ? null : requests.map((r) => <Request key={r.id} request={r} />)}
      {reconnect?.accounts?.length ? (
        <Card className="reconnect" accent>
          <Note tone="warn">{goText(reconnect.text)}</Note>
          <ul className="reconn">
              {reconnect.accounts.map((a) => {
                const [platform, account] = a.split(": ");
                return (
                  <li key={a}>
                    <PlatformIcon id={platform.toLowerCase()} size={18} />
                    {rich(t("devices.accountOn", { account: account ?? platform, platform }), { b: (s) => <b>{s}</b>, m: (s) => <span className="muted">{s}</span> })}
                  </li>
                );
              })}
          </ul>
          <div className="row">
            <Button variant="primary" icon="link" onClick={() => go({ to: "settings", page: "accounts" })}>
              {t("devices.openAccounts")}
            </Button>
            <Button variant="ghost" onClick={() => setReconnect(null)}>
              {t("devices.dismiss")}
            </Button>
          </div>
        </Card>
      ) : null}
      {sync?.hint && sync.problem === "no_path" ? (
        <Card className="reach" accent>
          <Note tone="warn">{goText(sync.hint)}</Note>
          <div className="row">
            <Button variant="primary" icon="sync" onClick={() => setEditingRelay(true)}>
              {relay?.relay ? t("devices.changeRelay") : t("devices.addRelay")}
            </Button>
          </div>
        </Card>
      ) : null}
      <Card>
        <div className="rows devrows">
          {list === null && listError ? <LoadError inline what={t("devices.yourDevices")} onRetry={reload} /> : null}
          {list === null
            ? listError
              ? null
              : [0].map((i) => (
                <div className="item" key={i} aria-busy="true">
                  <Skeleton w={44} h={44} r={12} />
                  <span className="t skel-lines">
                    <Skeleton w={skelWidth(i + 2, 0.5)} h={15} />
                    <Skeleton w={skelWidth(i, 0.7)} h={13} />
                  </span>
                  <Skeleton w={88} h={40} r={12} />
                </div>
              ))
            : list.map((d) => {
                const s = seen(d);
                return renaming === d.id ? (
                  <form className="item" key={d.id} onSubmit={(e) => rename(e, d)}>
                    <span className="tile">
                      <Icon name="laptop" size={22} />
                    </span>
                    <Input className="rename" value={name} maxLength={40} placeholder={goText(d.kind)} aria-label={t("devices.deviceName")} onChange={(e) => setName(e.target.value)} autoFocus />
                    <span className="grow" />
                    <Button type="submit" variant="primary">
                      {t("common.save")}
                    </Button>
                    <Button variant="ghost" onClick={() => setRenaming("")}>
                      {t("common.cancel")}
                    </Button>
                  </form>
                ) : (
                  <Item
                    key={d.id}
                    tile={
                      <span className="tile devtile">
                        <Icon name="laptop" size={22} />
                        <i className={"dot" + (d.online ? " on" : "")} aria-hidden="true" />
                      </span>
                    }
                    title={
                      <span className="row tight">
                        <span className="clip">
                          {deviceTitle(d)} <span className="num muted devtag">· {deviceTag(d.label)}</span>
                        </span>
                        {d.this ? <Pill tone="you">{t("devices.thisDevice")}</Pill> : null}
                      </span>
                    }
                    desc={
                      <>
                        {goText(d.kind)} · {d.note ? <span className="warn">{goText(d.note)}</span> : <span className={s.tone === "ok" ? "ok" : ""}>{s.text}</span>}
                        {d.approver ? " · " + t("devices.canAdd") : ""}
                      </>
                    }
                  >
                    <Button
                      variant="ghost"
                      onClick={() => {
                        setName(d.name);
                        setRenaming(d.id);
                      }}
                    >
                      {t("devices.rename")}
                    </Button>
                    {d.this || (d.approver && !canAdd) ? null : (
                      <Button variant="ghost" className="red" onClick={() => setRemoving(d)}>
                        {t("common.remove")}
                      </Button>
                    )}
                  </Item>
                );
              })}
        </div>
      </Card>
      <RelayCard info={relay} failed={relayFailed} reload={reloadRelay} onEdit={() => setEditingRelay(true)} />
      {list?.length === 1 ? (
        <div className="hintline">
          <Icon name="laptop" size={20} />
          <span>{t("devices.onlyThis")}</span>
        </div>
      ) : null}
      {!canAdd ? (
        <div className="hintline">
          <Icon name="key" size={20} />
          <span>{approvers.length ? t("devices.addFrom", { devices: listOf(approvers, "disjunction") }) : t("devices.addFromFirst")}</span>
        </div>
      ) : null}
      <LockLine />
      {adding ? <AddDevice identity={identity} onClose={() => { setAdding(false); reload(); }} /> : null}
      {editingRelay ? <RelayDialog current={relay} onClose={() => setEditingRelay(false)} onSaved={reloadRelay} /> : null}
      {removing ? <Remove device={removing} onClose={() => setRemoving(null)} onDone={reload} /> : null}
    </>
  );
}

function Remove({ device, onClose, onDone }: { device: Device; onClose: () => void; onDone: () => void }) {
  const t = useT();
  const toast = useToast();
  const asks = useAsksSystem();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const remove = async () => {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      await DeviceService.Remove(device.id);
      onClose();
      onDone();
      toast({ text: t("devices.removed", { name: deviceTitle(device) }) });
    } catch (err) {
      const e = toAppError(err);
      if (e.code !== "cancelled") setError(e.code === "needs_words" ? t("devices.removeNeedsWords") : e.message);
      setBusy(false);
    }
  };
  return (
    <Dialog label={t("devices.removeLabel", { name: device.label })} onClose={onClose} alert>
      <h2>
        {rich(t("devices.removeTitle", { name: deviceTitle(device), id: deviceTag(device.label) }), { m: (s) => <span className="num muted">{s}</span> })}
      </h2>
      <p className="muted">{t("devices.removeBody")}</p>
      {device.approver && asks ? <Note>{mac ? t("devices.removeAsksMac") : t("devices.removeAsks")}</Note> : null}
      {error ? <Note tone="err">{error}</Note> : null}
      <div className="acts">
        <Button onClick={onClose} data-autofocus>
          {t("common.cancel")}
        </Button>
        <Button variant="danger" busy={busy} onClick={remove}>
          {busy ? t("devices.removing") : t("devices.removeDevice")}
        </Button>
      </div>
    </Dialog>
  );
}
