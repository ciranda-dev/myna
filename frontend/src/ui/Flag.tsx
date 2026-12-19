// SPDX-License-Identifier: AGPL-3.0-only

import type { Lang } from "@/i18n/index";

// Each language's flag, drawn here: emoji flags show as letters on Windows.
export function Flag({ lang, size = 20 }: { lang: Lang; size?: number }) {
  return (
    <svg aria-hidden="true" className="flag" width={size} height={(size * 14) / 20} viewBox="0 0 20 14">
      {flags[lang]()}
    </svg>
  );
}

const flags: Record<Lang, () => JSX.Element> = { en: UnitedStates, "pt-BR": Brazil, es: Spain };

function UnitedStates() {
  return (
    <>
      <rect fill="#ffffff" height="14" width="20" />
      {[0, 2, 4, 6, 8, 10, 12].map((i) => (
        <rect fill="#b22234" height={14 / 13} key={i} width="20" y={(i * 14) / 13} />
      ))}
      <rect fill="#3c3b6e" height={(14 * 7) / 13} width="8" />
      {[1.3, 3.2, 5.1].flatMap((y) => [1.3, 3.3, 5.3, 7].map((x) => <circle cx={x - 0.3} cy={y} fill="#ffffff" key={`${x}-${y}`} r="0.42" />))}
    </>
  );
}

function Spain() {
  return (
    <>
      <rect fill="#aa151b" height="14" width="20" />
      <rect fill="#f1bf00" height="7" width="20" y="3.5" />
    </>
  );
}

function Brazil() {
  return (
    <>
      <rect fill="#009b3a" height="14" width="20" />
      <path d="M10 1.6 18.2 7 10 12.4 1.8 7z" fill="#fedf00" />
      <circle cx="10" cy="7" fill="#002776" r="3.2" />
      <path d="M6.9 6.3c2-.6 4.3-.4 6.2.6" fill="none" stroke="#ffffff" strokeWidth="0.7" />
    </>
  );
}
