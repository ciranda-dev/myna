// SPDX-License-Identifier: AGPL-3.0-only

import { useId, type ReactNode } from "react";
import { CirandaSymbol, MynaHead } from "@/ui/icons";
import { useT } from "@/i18n/index";

let seed = 3;
const rnd = () => (seed = (seed * 1103515245 + 12345) & 0x7fffffff) / 0x7fffffff;
const stars = Array.from({ length: 46 }, () => ({ cx: +(rnd() * 960).toFixed(0), cy: +(rnd() * 300).toFixed(0), r: +(rnd() * 1.3 + 0.5).toFixed(1), d: (rnd() * 4).toFixed(1) + "s" }));
const flies = Array.from({ length: 12 }, () => ({ cx: +(120 + rnd() * 720).toFixed(0), cy: +(260 + rnd() * 220).toFixed(0), d: (rnd() * 5).toFixed(1) + "s" }));

export function Bird() {
  const g = useId().replace(/:/g, "");
  return (
    <g className="bird">
      <defs>
        <linearGradient id={g + "b"} x1="0" y1="-47" x2="0" y2="3" gradientUnits="userSpaceOnUse">
          <stop offset="0" stopColor="#2459C2" />
          <stop offset=".55" stopColor="#16388A" />
          <stop offset="1" stopColor="#0C1B46" />
        </linearGradient>
      </defs>
      <path d="M-6 -12C-9 4 -12 22 -10 36C-4 40 4 40 10 36C12 22 9 4 6 -12Z" fill="#0F2259" />
      <path d="M0 2V37" stroke="#2A57B8" strokeWidth="1.2" opacity=".6" />
      <ellipse cx="0" cy="-22" rx="20" ry="25" fill={`url(#${g}b)`} />
      <ellipse cx="0" cy="-15" rx="11" ry="15" fill="#5C9BF0" opacity=".25" />
      <ellipse cx="-16" cy="-21" rx="7" ry="17" fill="#132E73" transform="rotate(10 -16 -21)" />
      <ellipse cx="16" cy="-21" rx="7" ry="17" fill="#132E73" transform="rotate(-10 16 -21)" />
      <path d="M-7 -4V0M7 -4V0M-11 2.5Q-7 -2 -3 2.5M3 2.5Q7 -2 11 2.5" fill="none" stroke="#F5A800" strokeWidth="2.6" strokeLinecap="round" />
      <g transform="translate(0 -60) scale(.155) translate(-256 -258)">
        <MynaHead />
      </g>
    </g>
  );
}

export function Ghost({ x, y, color, opacity }: { x: number; y: number; color: string; opacity: number }) {
  return (
    <g transform={`translate(${x} ${y})`} fill={color} opacity={opacity}>
      <ellipse cx="0" cy="-22" rx="20" ry="25" />
      <circle cx="0" cy="-60" r="23" />
    </g>
  );
}

export function Firefly({ x, y }: { x: number; y: number }) {
  return (
    <g transform={`translate(${x} ${y})`}>
      <g className="fly">
        <circle r="13" fill="var(--sc-glow)" opacity=".16" />
        <circle r="5.5" fill="var(--sc-glow)" />
      </g>
    </g>
  );
}

export function Branch({ x, y, w }: { x: number; y: number; w: number }) {
  return (
    <g transform={`translate(${x} ${y})`}>
      <rect x={-w / 2} y="0" width={w} height="9" rx="4.5" fill="var(--sc-wood-0)" />
      <rect x={-w / 2} y="0" width={w} height="3" rx="1.5" fill="var(--sc-wood-1)" />
      <ellipse cx={w / 2 - 8} cy="-4" rx="16" ry="7" fill="var(--sc-leaf-0)" transform={`rotate(-24 ${w / 2 - 8} -4)`} />
      <ellipse cx={-w / 2 + 10} cy="12" rx="14" ry="6" fill="var(--sc-leaf-1)" transform={`rotate(18 ${-w / 2 + 10} 12)`} />
    </g>
  );
}

export const Leaf = ({ x, y, r, s, c }: { x: number; y: number; r: number; s: number; c: string }) => <ellipse cx={x} cy={y} rx={26 * s} ry={10 * s} fill={c} transform={`rotate(${r} ${x} ${y})`} />;

export function Scene({ children }: { children: ReactNode }) {
  const g = useId().replace(/:/g, "");
  return (
    <svg className="scene" viewBox="0 0 960 540" preserveAspectRatio="xMidYMid slice" aria-hidden="true">
      <defs>
        <linearGradient id={g + "sky"} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="var(--sc-sky-0)" />
          <stop offset=".6" stopColor="var(--sc-sky-1)" />
          <stop offset="1" stopColor="var(--sc-sky-2)" />
        </linearGradient>
        <radialGradient id={g + "glow"} cx=".5" cy=".5" r=".5">
          <stop offset="0" stopColor="var(--sc-sun)" stopOpacity="var(--sc-sun-a)" />
          <stop offset="1" stopColor="var(--sc-sun)" stopOpacity="0" />
        </radialGradient>
      </defs>
      <rect width="960" height="540" fill={`url(#${g}sky)`} />
      <g fill="var(--sc-star)">
        {stars.map((s, i) => (
          <circle key={i} className="star" cx={s.cx} cy={s.cy} r={s.r} style={{ animationDelay: s.d }} />
        ))}
      </g>
      <circle cx="560" cy="250" r="260" fill={`url(#${g}glow)`} />
      <g className="rings" fill="none" stroke="var(--sc-ring)">
        {[60, 110, 160, 210, 260, 310].map((q, i) => (
          <circle key={q} cx="560" cy="250" r={q} strokeOpacity={(0.16 - i * 0.022).toFixed(3)} strokeWidth="1.5" style={{ animationDelay: i * 0.5 + "s" }} />
        ))}
      </g>
      <g fill="var(--sc-far-0)">
        <ellipse cx="60" cy="40" rx="190" ry="90" />
        <ellipse cx="260" cy="-10" rx="170" ry="70" />
        <ellipse cx="900" cy="20" rx="210" ry="96" />
      </g>
      <g fill="var(--sc-far-1)">
        <ellipse cx="120" cy="80" rx="110" ry="46" transform="rotate(-12 120 80)" />
        <ellipse cx="840" cy="76" rx="120" ry="44" transform="rotate(10 840 76)" />
      </g>
      <g className="mist" fill="var(--sc-mist)">
        {[180, 420, 760].map((x, i) => (
          <ellipse key={x} cx={x} cy="430" rx="26" ry="150" opacity=".05" style={{ animationDelay: i * 1.3 + "s" }} />
        ))}
      </g>
      {children}
      <g fill="var(--sc-fly)">
        {flies.map((f, i) => (
          <circle key={i} className="fly" cx={f.cx} cy={f.cy} r="2.2" style={{ animationDelay: f.d }} />
        ))}
      </g>
      <g fill="var(--sc-ground)">
        <ellipse cx="100" cy="560" rx="260" ry="80" />
        <ellipse cx="520" cy="580" rx="300" ry="70" />
        <ellipse cx="900" cy="560" rx="240" ry="84" />
      </g>
    </svg>
  );
}

export function Credit() {
  const t = useT();
  return (
    <div className="credit">
      <CirandaSymbol size={36} />
      <span>{t("scenes.madeByCiranda")}</span>
    </div>
  );
}
