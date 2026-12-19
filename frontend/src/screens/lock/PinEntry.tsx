// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import type { LockState } from "@bindings/models";
import { loadLock } from "@/lib/guard";
import { errorCode, isCancelled, toAppError } from "@/lib/errors";
import { pinReady, waitLine } from "@/lib/lock";
import { Note } from "@/ui/Bits";
import { Field, PinInput } from "@/ui/Field";
import { useNow } from "@/screens/devices/clock";
import { useT } from "@/i18n/index";

export function PinEntry({ id, label, run, disabled }: { id: string; label: ReactNode; run: (pin: string) => Promise<void>; disabled?: boolean }) {
  const [pin, setPin] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const input = useRef<HTMLInputElement>(null);
  const off = busy || !!disabled;
  useEffect(() => {
    if (!off) input.current?.focus();
  }, [off]);
  const change = async (next: string) => {
    setPin(next);
    setError("");
    if (!pinReady(next)) return;
    setBusy(true);
    try {
      await run(next);
    } catch (err) {
      if (!isCancelled(err)) setError(toAppError(err).message);
    }
    setPin("");
    setBusy(false);
  };
  return (
    <Field label={label} htmlFor={id} error={disabled ? "" : error}>
      <PinInput ref={input} id={id} value={pin} onChange={change} bad={!!error && !disabled} disabled={off} data-autofocus />
    </Field>
  );
}

export function PinTry({ lock, id, label, prove }: { lock: LockState; id: string; label: ReactNode; prove: (pin: string) => Promise<void> }) {
  useT();
  const until = useMemo(() => Date.now() + lock.wait * 1000, [lock]);
  const now = useNow(lock.wait > 0);
  const left = Math.min(lock.wait, Math.max(0, Math.ceil((until - now) / 1000)));
  const done = lock.wait > 0 && left === 0;
  useEffect(() => {
    if (done) loadLock();
  }, [done]);
  const run = async (pin: string) => {
    try {
      await prove(pin);
    } catch (err) {
      await loadLock();
      if (errorCode(err) !== "pin_wait") throw err;
    }
  };
  return (
    <>
      <PinEntry id={id} label={label} run={run} disabled={lock.wait > 0} />
      {lock.wait > 0 ? (
        <Note tone="warn" icon="clock">
          <span className="num">{waitLine(left)}</span>
        </Note>
      ) : null}
    </>
  );
}
