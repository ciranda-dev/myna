// SPDX-License-Identifier: AGPL-3.0-only

import { forwardRef, type ClipboardEvent, type InputHTMLAttributes, type ReactNode, type SelectHTMLAttributes, type TextareaHTMLAttributes } from "react";
import { pinDigits, pinLength } from "@/lib/lock";
import { Icon } from "@/ui/icons";
import { useT } from "@/i18n/index";

export function Field({ label, htmlFor, count, hint, error, children }: { label: ReactNode; htmlFor?: string; count?: ReactNode; hint?: ReactNode; error?: string; children: ReactNode }) {
  return (
    <div className="field">
      <div className="top">
        {htmlFor ? <label htmlFor={htmlFor}>{label}</label> : <span className="lab">{label}</span>}
        {count ?? (hint ? <span className="hint">{hint}</span> : null)}
      </div>
      {children}
      {error ? <span className="err-line" role="alert">{error}</span> : null}
    </div>
  );
}

export function Count({ n, max }: { n: number; max?: number }) {
  return <span className={"count" + (max && n > max ? " over" : "")}>{max ? `${n} / ${max}` : n}</span>;
}

export function Input({ bad, className = "", ...rest }: InputHTMLAttributes<HTMLInputElement> & { bad?: boolean }) {
  return <input className={["input", bad && "bad", className].filter(Boolean).join(" ")} aria-invalid={bad || undefined} {...rest} />;
}

export const PinInput = forwardRef<HTMLInputElement, Omit<InputHTMLAttributes<HTMLInputElement>, "value" | "onChange"> & { value: string; onChange: (pin: string) => void; bad?: boolean }>(function PinInput({ value, onChange, bad, ...rest }, ref) {
  return <input ref={ref} className={"input digits pin num" + (bad ? " bad" : "")} type="password" inputMode="numeric" autoComplete="off" maxLength={pinLength} placeholder="••••••" value={value} onChange={(e) => onChange(pinDigits(e.target.value))} aria-invalid={bad || undefined} {...rest} />;
});

export function WordsGrid({ words, onChange }: { words: string[]; onChange: (words: string[]) => void }) {
  const t = useT();
  const paste = (i: number) => (e: ClipboardEvent<HTMLInputElement>) => {
    const many = e.clipboardData.getData("text").trim().toLowerCase().split(/\s+/).filter(Boolean);
    if (many.length < 2) return;
    e.preventDefault();
    onChange(words.map((x, j) => (j >= i && j - i < many.length ? many[j - i] : x)));
  };
  return (
    <div className="wgrid">
      {words.map((w, i) => (
        <label key={i}>
          <span>{i + 1}</span>
          <input className="input" value={w} onChange={(e) => onChange(words.map((x, j) => (j === i ? e.target.value.trim().toLowerCase() : x)))} onPaste={paste(i)} autoComplete="off" autoCapitalize="off" spellCheck={false} aria-label={t("common.wordN", { n: i + 1 })} />
        </label>
      ))}
    </div>
  );
}

export const emptyWords = () => Array<string>(24).fill("");

export const Textarea = forwardRef<HTMLTextAreaElement, TextareaHTMLAttributes<HTMLTextAreaElement> & { bad?: boolean }>(function Textarea({ bad, className = "", ...rest }, ref) {
  return <textarea ref={ref} className={["area", bad && "bad", className].filter(Boolean).join(" ")} aria-invalid={bad || undefined} {...rest} />;
});

export function Select({ className = "", ...rest }: SelectHTMLAttributes<HTMLSelectElement>) {
  return <select className={"select " + className} {...rest} />;
}

export function Toggle({ on, onChange, label, disabled }: { on: boolean; onChange: (on: boolean) => void; label: string; disabled?: boolean }) {
  return <button type="button" className="switch" role="switch" aria-checked={on} aria-label={label} disabled={disabled} onClick={() => onChange(!on)} />;
}

export function Checkbox({ checked, onChange, label, visible }: { checked: boolean; onChange: (checked: boolean, shift: boolean) => void; label: string; visible?: boolean }) {
  return (
    <button
      type="button"
      className={"ck2" + (visible ? " shown" : "")}
      role="checkbox"
      aria-checked={checked}
      aria-label={label}
      onClick={(e) => {
        e.stopPropagation();
        onChange(!checked, e.shiftKey);
      }}
    >
      <Icon name="check" size={12} />
    </button>
  );
}
