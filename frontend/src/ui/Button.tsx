// SPDX-License-Identifier: AGPL-3.0-only

import { forwardRef, useEffect, useLayoutEffect, useRef, useState, type ButtonHTMLAttributes, type CSSProperties, type KeyboardEvent as ReactKeyboardEvent } from "react";
import { Icon, type IconName } from "@/ui/icons";

type Variant = "default" | "primary" | "ghost" | "outline" | "danger" | "dark";
type Size = "sm" | "md" | "lg" | "xl";

interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: Variant;
  size?: Size;
  icon?: IconName;
  wide?: boolean;
  busy?: boolean;
}

export const Button = forwardRef<HTMLButtonElement, ButtonProps>(function Button({ variant = "default", size = "md", icon, wide, busy, className = "", children, type = "button", disabled, ...rest }, ref) {
  const cls = ["btn", variant !== "default" && variant, size !== "md" && size, wide && "wide", busy && "busy", className].filter(Boolean).join(" ");
  return (
    <button ref={ref} type={type} className={cls} disabled={disabled} aria-busy={busy || undefined} {...rest}>
      {icon ? <Icon name={icon} size={size === "sm" ? 16 : size === "xl" ? 20 : 18} /> : null}
      {children}
    </button>
  );
});

interface IconButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  icon: IconName;
  label: string;
  small?: boolean;
  quiet?: boolean;
  badge?: number;
  pressed?: boolean;
}

export function IconButton({ icon, label, small, quiet, badge, pressed, className = "", ...rest }: IconButtonProps) {
  const cls = ["ibtn", small && "sm", quiet && "quiet", className].filter(Boolean).join(" ");
  return (
    <button type="button" className={cls} aria-label={label} title={label} aria-pressed={pressed} {...rest}>
      <Icon name={icon} size={small ? 20 : 22} />
      {badge ? <span className="badge" aria-hidden="true">{badge}</span> : null}
    </button>
  );
}

export interface MenuItem {
  label: string;
  icon: IconName;
  onSelect: () => void;
  keys?: string;
  danger?: boolean;
}

export function SplitButton({ label, icon, onClick, items, id, menuLabel }: { label: string; icon?: IconName; onClick: () => void; items: MenuItem[]; id?: string; menuLabel: string }) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent | KeyboardEvent) => {
      if (e instanceof KeyboardEvent ? e.key === "Escape" : !ref.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", close);
    document.addEventListener("keydown", close);
    return () => {
      document.removeEventListener("mousedown", close);
      document.removeEventListener("keydown", close);
    };
  }, [open]);
  return (
    <span className="split menu-anchor" ref={ref}>
      <Button variant="primary" size="lg" icon={icon} onClick={onClick} id={id}>
        {label}
      </Button>
      <Button variant="primary" size="lg" aria-label={menuLabel} aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen((o) => !o)}>
        <Icon name="down" size={18} />
      </Button>
      {open ? <Menu items={items} onDone={() => setOpen(false)} /> : null}
    </span>
  );
}

export function Menu({ items, onDone, style }: { items: MenuItem[]; onDone: () => void; style?: CSSProperties }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    ref.current?.querySelector("button")?.focus();
  }, []);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    el.style.translate = "";
    const r = el.getBoundingClientRect();
    const dx = Math.min(0, window.innerWidth - 8 - r.right);
    const dy = Math.min(0, window.innerHeight - 8 - r.bottom);
    if (dx || dy) el.style.translate = `${dx}px ${dy}px`;
  }, [style?.left, style?.top]);
  const move = (e: ReactKeyboardEvent) => {
    if (e.key === "Escape") return onDone();
    if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
    e.preventDefault();
    const all = [...(ref.current?.querySelectorAll("button") ?? [])];
    const i = all.indexOf(document.activeElement as HTMLButtonElement);
    all[(i + (e.key === "ArrowDown" ? 1 : -1) + all.length) % all.length]?.focus();
  };
  return (
    <div className="menu" role="menu" ref={ref} onKeyDown={move} style={style}>
      {items.map((m) => (
        <button
          key={m.label}
          role="menuitem"
          className={m.danger ? "danger" : undefined}
          onClick={() => {
            onDone();
            m.onSelect();
          }}
        >
          <Icon name={m.icon} size={18} />
          <span className="grow">{m.label}</span>
          {m.keys ? <kbd>{m.keys}</kbd> : null}
        </button>
      ))}
    </div>
  );
}

