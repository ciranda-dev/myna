// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState, type FormEvent } from "react";
import { Browser, Clipboard, Events } from "@wailsio/runtime";
import * as DeviceService from "@bindings/deviceservice";
import type { RelayInfo, RelayTest } from "@bindings/models";
import { errorToast, toAppError } from "@/lib/errors";
import { Button } from "@/ui/Button";
import { Card, Item, LoadError, Note, Skeleton } from "@/ui/Bits";
import { Dialog } from "@/ui/Dialog";
import { Field, Input } from "@/ui/Field";
import { Icon } from "@/ui/icons";
import { useToast } from "@/ui/Toast";
import { goText } from "@/i18n/go";
import { useT } from "@/i18n/index";

export function useRelay(): [RelayInfo | null, () => void, boolean] {
  const [info, setInfo] = useState<RelayInfo | null>(null);
  const [failed, setFailed] = useState(false);
  const load = () => {
    DeviceService.Relay().then(
      (i) => {
        setInfo(i);
        setFailed(false);
      },
      () => setFailed(true),
    );
  };
  useEffect(() => {
    load();
    return Events.On("devices:status", load);
  }, []);
  return [info, load, failed];
}

const relayGuide = "https://github.com/ciranda-dev/myna-relay";

const tone = (s: string) => (s === "ok" ? "ok" : s === "warn" || s === "fail" ? "warn" : "");

/** The person's own relay in Settings > Devices: what it is, how it is doing, test, change, remove. */
export function RelayCard({ info, failed, reload, onEdit }: { info: RelayInfo | null; failed?: boolean; reload: () => void; onEdit: () => void }) {
  const t = useT();
  const toast = useToast();
  const [test, setTest] = useState<RelayTest | null>(null);
  const [busy, setBusy] = useState("");
  const [keys, setKeys] = useState(false);
  const run = async (what: string, f: () => Promise<unknown>) => {
    if (busy) return;
    setBusy(what);
    try {
      await f();
    } catch (err) {
      toast(errorToast(err));
    }
    setBusy("");
  };
  const testIt = () => run("test", async () => setTest(await DeviceService.TestRelay("", "")));
  const remove = () =>
    run("remove", async () => {
      await DeviceService.RemoveRelay();
      setTest(null);
      reload();
      toast({ text: t("devices.relayRemoved") });
    });
  const copyKeys = () => {
    const lines = (info?.devices ?? []).flatMap((d) => ["# " + (d.name || d.label), d.key]);
    Clipboard.SetText(lines.join("\n")).then(() => toast({ text: t("devices.keysCopied") }), (err) => toast(errorToast(err)));
  };
  return (
    <Card title={t("devices.yourRelay")} desc={goText(info?.sees)}>
      <div className="rows">
        {!info && failed ? (
          <LoadError inline what={t("devices.yourRelay")} onRetry={reload} />
        ) : !info ? (
          <div className="item" aria-busy="true">
            <Skeleton w={44} h={44} r={12} />
            <span className="t skel-lines">
              <Skeleton w={180} h={15} />
            </span>
          </div>
        ) : info.relay ? (
          <Item icon="sync" title={<span className="num clip">{info.relay.address}</span>} desc={<span className={tone(info.status)}>{goText(info.text)}</span>}>
            <Button variant="ghost" busy={busy === "test"} onClick={testIt}>
              {t("devices.test")}
            </Button>
            <Button variant="ghost" onClick={onEdit}>
              {t("devices.change")}
            </Button>
            <Button variant="ghost" className="red" busy={busy === "remove"} onClick={remove}>
              {t("common.remove")}
            </Button>
          </Item>
        ) : (
          <Item icon="sync" title={t("devices.noRelay")} desc={goText(info.text)}>
            <Button icon="plus" onClick={onEdit}>
              {t("devices.addRelay")}
            </Button>
          </Item>
        )}
      </div>
      {test ? <Note tone={test.ok && test.status === "ok" ? "info" : "warn"} icon={test.ok && test.status === "ok" ? "check" : undefined}>{goText(test.text)}</Note> : null}
      {info?.relay && info.devices?.length ? (
        <div className="relaykeys">
          <button type="button" className="link small" aria-expanded={keys} onClick={() => setKeys((k) => !k)}>
            {keys ? t("devices.hideKeys") : t("devices.showKeys")}
          </button>
          {keys ? (
            <>
              <ul>
                {(info.devices ?? []).map((d) => (
                  <li key={d.key}>
                    <span>{d.this ? t("devices.keyThisDevice", { name: d.name || d.label }) : d.name || d.label}</span>
                    <code className="num">{d.key}</code>
                  </li>
                ))}
              </ul>
              <Button size="sm" icon="copy" onClick={copyKeys}>
                {t("devices.copyKeys")}
              </Button>
            </>
          ) : null}
        </div>
      ) : null}
    </Card>
  );
}

/** Adds or changes the relay; a new device uses it from the link screen too. */
export function RelayDialog({ current, onClose, onSaved }: { current?: RelayInfo | null; onClose: () => void; onSaved?: () => void }) {
  const t = useT();
  const toast = useToast();
  const [address, setAddress] = useState(current?.relay?.address ?? "");
  const [key, setKey] = useState(current?.relay?.key ?? "");
  const [error, setError] = useState("");
  const [test, setTest] = useState<RelayTest | null>(null);
  const [busy, setBusy] = useState("");
  const testIt = async () => {
    if (busy) return;
    setBusy("test");
    setError("");
    setTest(null);
    try {
      setTest(await DeviceService.TestRelay(address, key));
    } catch (err) {
      setError(toAppError(err).message);
    }
    setBusy("");
  };
  const save = async (e: FormEvent) => {
    e.preventDefault();
    // the dialog is portaled, but React still bubbles its submit to a form around it
    e.stopPropagation();
    if (busy) return;
    setBusy("save");
    setError("");
    try {
      await DeviceService.SetRelay(address, key);
      toast({ text: t("devices.relaySaved") });
      onSaved?.();
      onClose();
    } catch (err) {
      setError(toAppError(err).message);
      setBusy("");
    }
  };
  return (
    <Dialog label={t("devices.addRelay")} onClose={onClose} closeButton className="relaydlg">
      <form className="formcol" onSubmit={save}>
        <h2>{current?.relay ? t("devices.changeRelay") : t("devices.addRelay")}</h2>
        <p className="muted">{t("devices.relayWhy")}</p>
        <Note>
          {t("devices.relaySees")}{" "}
          <button type="button" className="link" onClick={() => Browser.OpenURL(relayGuide)}>
            {t("devices.relayGuide")}
          </button>
        </Note>
        <Field label={t("devices.address")} htmlFor="raddr" hint={t("devices.addressHint")}>
          <Input id="raddr" className="num" placeholder="relay.example.org:7448" value={address} onChange={(e) => setAddress(e.target.value)} spellCheck={false} autoComplete="off" bad={!!error} data-autofocus />
        </Field>
        <Field label={t("devices.key")} htmlFor="rkey" hint={t("devices.keyHint")} error={error}>
          <Input id="rkey" className="num" placeholder="3f9a…" value={key} onChange={(e) => setKey(e.target.value)} spellCheck={false} autoComplete="off" bad={!!error} />
        </Field>
        {test ? <Note tone={test.ok && test.status === "ok" ? "info" : "warn"} icon={test.ok && test.status === "ok" ? "check" : undefined}>{goText(test.text)}</Note> : null}
        <p className="small muted">
          <Icon name="laptop" size={14} /> {t("devices.relayEach")}
        </p>
        <div className="acts">
          <Button onClick={testIt} busy={busy === "test"} disabled={!address.trim()}>
            {t("devices.test")}
          </Button>
          <Button type="submit" variant="primary" busy={busy === "save"} disabled={!address.trim()}>
            {t("devices.saveRelay")}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
