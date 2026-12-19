// SPDX-License-Identifier: AGPL-3.0-only

import { platformName } from "@/lib/format";
import { useId, type ReactNode } from "react";

const paths = {
  posts: "M3 5h9M6 10h9M9 15h8",
  plus: "M10 4v12M4 10h12",
  search: "M9 15A6 6 0 1 0 9 3a6 6 0 0 0 0 12zM13.5 13.5 17 17",
  cal: "M3.5 5h13v11.5h-13zM3.5 8.5h13M7 3v3M13 3v3",
  clock: "M10 17a7 7 0 1 0 0-14 7 7 0 0 0 0 14zM10 6v4l2.5 2",
  chev: "M7.5 5l5 5-5 5",
  down: "M5 7.5l5 5 5-5",
  up: "M5 12.5l5-5 5 5",
  grip: "M7.5 5h.01M7.5 10h.01M7.5 15h.01M12.5 5h.01M12.5 10h.01M12.5 15h.01",
  user: "M10 10a3.2 3.2 0 1 0 0-6.4 3.2 3.2 0 0 0 0 6.4zM4 16.5c.9-2.5 3.2-4 6-4s5.1 1.5 6 4",
  globe: "M10 17a7 7 0 1 0 0-14 7 7 0 0 0 0 14zM3 10h14M10 3c2.3 2 2.3 12 0 14M10 3c-2.3 2-2.3 12 0 14",
  palette: "M10 3a7 7 0 1 0 0 14c1.2 0 1.5-1 1-2-.6-1.3.3-2.5 1.7-2.5H14a3 3 0 0 0 3-3C17 6 13.9 3 10 3zM6.5 9.5h.01M8.5 6.5h.01M12 6.5h.01",
  sound: "M4 8v4h2.5L10 15V5L6.5 8zM13 7.5a3.5 3.5 0 0 1 0 5M15 5.5a6.5 6.5 0 0 1 0 9",
  heart: "M10 16.5S3.5 12.6 3.5 8A3.5 3.5 0 0 1 10 6.1 3.5 3.5 0 0 1 16.5 8c0 4.6-6.5 8.5-6.5 8.5z",
  keyboard: "M2.5 5.5h15v9h-15zM5.5 8.5h.01M8.5 8.5h.01M11.5 8.5h.01M14.5 8.5h.01M6.5 11.5h7",
  pause: "M7 5v10M13 5v10",
  check: "M4.5 10.5l3.5 3.5 7.5-8",
  x: "M5 5l10 10M15 5L5 15",
  retry: "M4 10a6 6 0 1 0 2-4.5M4 3.5v3h3",
  out: "M8 4H4.5v11.5H16V12M11 4h5v5M16 4l-7 7",
  copy: "M7 7h9v9H7zM4 13V4h9",
  upload: "M10 13V4M6.5 7.5 10 4l3.5 3.5M4 13v3h12v-3",
  film: "M3.5 4h13v12h-13zM8.5 7.5v5l4-2.5z",
  image: "M3.5 4h13v12h-13zM3.5 13l4-4 3.5 3.5 2-2 3.5 3.5M13 8h.01",
  more: "M5 10h.01M10 10h.01M15 10h.01",
  bell: "M5 14V9a5 5 0 0 1 10 0v5l1.5 2h-13zM8.5 17.5h3",
  key: "M13 11a4 4 0 1 0-3.8-2.8L3 14.4V17h3v-2h2v-2l1.8-1.8c1 .5 2.1.8 3.2.8zM14 7h.01",
  eye: "M2 10s3-5.5 8-5.5S18 10 18 10s-3 5.5-8 5.5S2 10 2 10zM10 12.5a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5z",
  then: "M5 4v5a3 3 0 0 0 3 3h8M13 9l3 3-3 3",
  info: "M10 17a7 7 0 1 0 0-14 7 7 0 0 0 0 14zM10 9v4.5M10 6.5h.01",
  warn: "M10 3.5 17.5 16h-15zM10 8.5v3.5M10 14h.01",
  back: "M12.5 5l-5 5 5 5",
  list: "M3.5 5.5h13M3.5 10h13M3.5 14.5h13",
  pen: "M4 16l1-4 8.5-8.5 3 3L8 15z",
  trash: "M4.5 6h11M8 6V4h4v2M6 6l.7 10.5h6.6L14 6",
  lock: "M5.5 9h9v7.5h-9zM7.5 9V6.5a2.5 2.5 0 0 1 5 0V9",
  finger: "M6 9a4 4 0 0 1 8 0v2M8.5 16c.8-1.5 1.5-3.5 1.5-7M12 11.5c0 2-.4 3.6-1 5M6 12c0 1.2-.2 2.3-.7 3.2M14 13.5c-.1 1-.3 1.9-.6 2.8",
  laptop: "M4 5h12v8H4zM2 15.5h16",
  gear: "M7.87 4.07L8.62 2.12L11.38 2.12L12.13 4.07L12.68 4.30L14.60 3.45L16.55 5.40L15.70 7.32L15.93 7.87L17.88 8.62L17.88 11.38L15.93 12.13L15.70 12.68L16.55 14.60L14.60 16.55L12.68 15.70L12.13 15.93L11.38 17.88L8.62 17.88L7.87 15.93L7.32 15.70L5.40 16.55L3.45 14.60L4.30 12.68L4.07 12.13L2.12 11.38L2.12 8.62L4.07 7.87L4.30 7.32L3.45 5.40L5.40 3.45L7.32 4.30zM10 12.6a2.6 2.6 0 1 0 0-5.2 2.6 2.6 0 0 0 0 5.2z",
  sidebar: "M3 4.5h14v11H3zM8 4.5v11M5.8 8.5l-1 1.5 1 1.5",
  shield: "M10 3l6 2v4.5c0 3.5-2.5 6-6 7.5-3.5-1.5-6-4-6-7.5V5z",
  logout: "M8 4H4.5v12H8M12.5 6.5 16 10l-3.5 3.5M16 10H8",
  spark: "M10 3v4M10 13v4M3 10h4M13 10h4M5.2 5.2l2.5 2.5M12.3 12.3l2.5 2.5M5.2 14.8l2.5-2.5M12.3 7.7l2.5-2.5",
  layers: "M10 3l7 3.5-7 3.5-7-3.5zM3.5 10 10 13.3l6.5-3.3M3.5 13.3 10 16.6l6.5-3.3",
  sync: "M4.5 8.5a6 6 0 0 1 10.6-2.7M15.5 11.5a6 6 0 0 1-10.6 2.7M15.5 3v3.5H12M4.5 17v-3.5H8",
  inbox: "M3 11l2-6.5h10L17 11v4.5H3zM3 11h4l1 2h4l1-2h4",
  send: "M17 3 8.5 11.5M17 3l-5 14-3.5-5.5L3 8z",
  link: "M8.5 11.5a3 3 0 0 0 4.2 0l2.8-2.8a3 3 0 0 0-4.2-4.2l-1 1M11.5 8.5a3 3 0 0 0-4.2 0l-2.8 2.8a3 3 0 0 0 4.2 4.2l1-1",
  download: "M10 4v8.5M6.5 9.5 10 13l3.5-3.5M4 16h12",
  density: "M3.5 5h13M3.5 8.3h13M3.5 11.7h13M3.5 15h13",
  panel: "M3 4.5h14v11H3zM12 4.5v11",
  doc: "M6 3h6l3 3v11H6zM12 3v3h3M8.5 10h4M8.5 13h4",
  chart: "M3.5 16.5h13M6 13.5V10M10 13.5V4.5M14 13.5V7.5",
  play: "M7 4.5v11l9-5.5z",
};

export type IconName = keyof typeof paths;

export function Icon({ name, size = 20 }: { name: IconName; size?: number }) {
  return (
    <svg className="i" width={size} height={size} viewBox="0 0 20 20" aria-hidden="true">
      <path d={paths[name]} />
    </svg>
  );
}

const tiktok = "M27 11h5c.4 3.4 2.6 5.6 6 6v5c-2.3 0-4.3-.7-6-1.9V29a8 8 0 1 1-8-8h1v5h-1a3 3 0 1 0 3 3z";

const platformArt: Record<string, ReactNode> = {
  youtube: (
    <>
      <rect width="48" height="48" rx="12" fill="#ff0033" />
      <path d="M20 16.5v15l12.5-7.5z" fill="#fff" />
    </>
  ),
  tiktok: (
    <>
      <rect width="48" height="48" rx="12" fill="#000" />
      <path d={tiktok} fill="#25f4ee" transform="translate(-1.2 -1)" />
      <path d={tiktok} fill="#fe2c55" transform="translate(1.2 1)" />
      <path d={tiktok} fill="#fff" />
    </>
  ),
  linkedin: (
    <>
      <rect width="48" height="48" rx="12" fill="#0a66c2" />
      <rect x="12" y="20" width="5" height="16" fill="#fff" />
      <circle cx="14.5" cy="14.5" r="3" fill="#fff" />
      <path d="M22 20h5v2.4c.9-1.6 2.7-2.8 5.2-2.8 4 0 5.8 2.4 5.8 6.6V36h-5v-8.8c0-2-.7-3.3-2.6-3.3-2 0-3.4 1.4-3.4 3.6V36h-5z" fill="#fff" />
    </>
  ),
  "linkedin-pages": (
    <>
      <rect width="48" height="48" rx="12" fill="#0a66c2" />
      <rect x="9" y="17" width="5" height="16" fill="#fff" />
      <circle cx="11.5" cy="11.5" r="3" fill="#fff" />
      <path d="M19 17h5v2.4c.9-1.6 2.7-2.8 5.2-2.8 4 0 5.8 2.4 5.8 6.6V33h-5v-8.8c0-2-.7-3.3-2.6-3.3-2 0-3.4 1.4-3.4 3.6V33h-5z" fill="#fff" />
      <circle cx="37" cy="37" r="10" fill="#fff" />
      <path d="M32 43V32.5l5-2.5v13M37 34h5v9h-10" fill="none" stroke="#0a66c2" strokeWidth="2" strokeLinejoin="round" />
      <path d="M34.5 35h.01M34.5 38h.01M34.5 41h.01M39.5 37h.01M39.5 40h.01" stroke="#0a66c2" strokeWidth="1.8" strokeLinecap="round" />
    </>
  ),
  instagram: (
    <>
      <rect width="48" height="48" rx="12" fill="#d62976" />
      <rect x="12" y="12" width="24" height="24" rx="7" fill="none" stroke="#fff" strokeWidth="3" />
      <circle cx="24" cy="24" r="5.5" fill="none" stroke="#fff" strokeWidth="3" />
      <circle cx="31" cy="17" r="1.8" fill="#fff" />
    </>
  ),
  facebook: (
    <>
      <rect width="48" height="48" rx="12" fill="#0866ff" />
      <path d="M22.5 37V23h4.7l.7-5.5h-5.4V14c0-1.6.4-2.7 2.7-2.7h2.9V6.4c-.5-.1-2.2-.2-4.2-.2-4.2 0-7 2.5-7 7.2v4.1h-4.7V23h4.7v14z" fill="#fff" />
      <circle cx="37" cy="37" r="10" fill="#fff" />
      <path d="M32 43V32.5l5-2.5v13M37 34h5v9h-10" fill="none" stroke="#0866ff" strokeWidth="2" strokeLinejoin="round" />
      <path d="M34.5 35h.01M34.5 38h.01M34.5 41h.01M39.5 37h.01M39.5 40h.01" stroke="#0866ff" strokeWidth="1.8" strokeLinecap="round" />
    </>
  ),
  x: (
    <>
      <rect width="48" height="48" rx="12" fill="#000" />
      <path d="M13 13h7l15 22h-7zM34 13l-8.5 9.7M14 35l8.6-9.8" stroke="#fff" strokeWidth="2.6" fill="none" strokeLinecap="round" />
    </>
  ),
  bluesky: (
    <>
      <rect width="48" height="48" rx="12" fill="#1185fe" />
      <path d="M15 14c3.6 2.7 7.5 8.2 9 11.1 1.5-2.9 5.4-8.4 9-11.1 2.6-1.9 6.8-3.4 6.8 1.3 0 .9-.5 7.9-.8 9-1 3.9-5 4.9-8.5 4.3 6.1 1 7.7 4.5 4.3 8-6.4 6.6-9.2-1.7-9.9-3.8L24 31.6l-.9 1.2c-.7 2.1-3.5 10.4-9.9 3.8-3.4-3.5-1.8-7 4.3-8-3.5.6-7.5-.4-8.5-4.3-.3-1.1-.8-8.1-.8-9 0-4.7 4.2-3.2 6.8-1.3z" fill="#fff" />
    </>
  ),
};

export function PlatformIcon({ id, name, size = 20, className = "pi" }: { id: string; name?: string; size?: number; className?: string }) {
  return (
    <svg className={className} width={size} height={size} viewBox="0 0 48 48" role="img" aria-label={name ?? platformName(id)}>
      {platformArt[id] ?? (
        <>
          <rect width="48" height="48" rx="12" fill="#36435F" />
          <text x="24" y="31" textAnchor="middle" fontSize="22" fontWeight="800" fill="#fff">
            {(name ?? platformName(id)).charAt(0)}
          </text>
        </>
      )}
    </svg>
  );
}

export function CirandaSymbol({ size = 16 }: { size?: number }) {
  return (
    <svg className="ciranda" width={size} height={size} viewBox="0 0 64 64" role="img" aria-label="Ciranda">
      <path d="M47.56 16.44A22 22 0 1 0 47.56 47.56" fill="none" stroke="currentColor" strokeWidth="2.4" />
      <g fill="currentColor">
        <circle cx="47.56" cy="16.44" r="4.6" />
        <circle cx="32" cy="10" r="4.6" />
        <circle cx="16.44" cy="16.44" r="4.6" />
        <circle cx="10" cy="32" r="4.6" />
        <circle cx="16.44" cy="47.56" r="4.6" />
        <circle cx="32" cy="54" r="4.6" />
        <circle cx="47.56" cy="47.56" r="4.6" />
      </g>
    </svg>
  );
}

const crest =
  "M245.6 139.3L245.6 137.3L245.8 133.4L246.3 127.6L247.2 121.9L248.5 116.3L250.3 110.8L252.4 105.6L255 100.6L258 95.9L261.4 91.5L265.2 87.5L269.3 83.8L273.9 80.7L279 78.3L281.6 78.5A11 11 0 0 1 296.6 94.6L297 96.9L296.7 98.3L295.6 102.1L294.4 105.5L293.3 108.8L292.4 111.9L291.5 115L290.6 118L289.8 121.1L289.1 124.3L288.4 127.5L287.7 130.9L287.1 134.4L286.6 138.1L286.4 140.7ZM226.3 143.1L225.9 141.5L225.4 138.2L224.8 133.3L224.5 128.4L224.6 123.5L225.1 118.7L225.9 114L227.2 109.4L228.8 104.9L230.9 100.7L233.4 96.6L236.2 92.9L239.4 89.5L243.3 86.6L245.5 86.4A9.9 9.9 0 0 1 261.8 97.7L262.5 99.5L262.6 100.8L262.3 104.1L262 107L261.8 109.9L261.6 112.6L261.4 115.2L261.3 117.8L261.2 120.5L261.1 123.1L261.1 125.8L261.1 128.7L261.2 131.6L261.5 134.7L261.7 136.9ZM209.5 149.8L209 148.7L208 146.2L206.8 142.6L205.8 138.9L205 135.1L204.6 131.3L204.5 127.6L204.7 123.8L205.3 120.1L206.2 116.5L207.5 113L209.2 109.7L211.2 106.6L213.8 103.8L215.5 103.3A8.8 8.8 0 0 1 231.7 110.2L232.7 111.4L233 112.3L233.5 114.8L233.8 117L234.2 119L234.6 121L234.9 122.9L235.3 124.7L235.6 126.6L236 128.4L236.4 130.4L236.8 132.4L237.4 134.5L238 136.7L238.5 138.2Z";
const crescent = "M-39.47 26.36A42 42 0 0 0 38.37 -5.08A54 54 0 0 1 -39.47 26.36Z";
const lowerBill = "M-22.32 14C-11.16 18 11.16 18 22.32 14C20.088 30 8.928 40 2.5 44C0.8 44.8 -0.8 44.8 -2.5 44C-8.928 40 -20.088 30 -22.32 14Z";
const upperBill = "M-36 0C-36 -10 -26 -14 0 -14C26 -14 36 -10 36 0C36 14 15.12 26 4 31C1.5 32.5 -1.5 32.5 -4 31C-15.12 26 -36 14 -36 0Z";

export function MynaHead() {
  const g = useId().replace(/:/g, "");
  const url = (n: string) => `url(#${g}${n})`;
  return (
    <>
      <defs>
        <linearGradient id={g + "head"} x1="140" y1="100" x2="360" y2="410" gradientUnits="userSpaceOnUse">
          <stop offset="0" stopColor="#3282E6" />
          <stop offset=".5" stopColor="#1A3F96" />
          <stop offset="1" stopColor="#0C1B46" />
        </linearGradient>
        <linearGradient id={g + "eye"} x1="0" y1="-10" x2="0" y2="44" gradientUnits="userSpaceOnUse">
          <stop offset="0" stopColor="#FFD866" />
          <stop offset="1" stopColor="#F5A800" />
        </linearGradient>
        <linearGradient id={g + "up"} x1="0" y1="-14" x2="0" y2="40" gradientUnits="userSpaceOnUse">
          <stop offset="0" stopColor="#FFDB6E" />
          <stop offset=".5" stopColor="#FFC21A" />
          <stop offset="1" stopColor="#F39A00" />
        </linearGradient>
        <linearGradient id={g + "lo"} x1="0" y1="20" x2="0" y2="52" gradientUnits="userSpaceOnUse">
          <stop offset="0" stopColor="#F7A800" />
          <stop offset="1" stopColor="#E07F00" />
        </linearGradient>
        <radialGradient id={g + "sheen"} cx="196" cy="152" r="160" gradientUnits="userSpaceOnUse">
          <stop offset="0" stopColor="#fff" stopOpacity=".2" />
          <stop offset="1" stopColor="#fff" stopOpacity="0" />
        </radialGradient>
        <radialGradient id={g + "belly"} cx="256" cy="372" r="120" gradientUnits="userSpaceOnUse">
          <stop offset="0" stopColor="#5C9BF0" stopOpacity=".42" />
          <stop offset="1" stopColor="#5C9BF0" stopOpacity="0" />
        </radialGradient>
        <radialGradient id={g + "vol"} cx="226" cy="208" r="178" gradientUnits="userSpaceOnUse">
          <stop offset=".72" stopColor="#040817" stopOpacity="0" />
          <stop offset="1" stopColor="#040817" stopOpacity=".38" />
        </radialGradient>
        <linearGradient id={g + "rimL"} x1="108" y1="110" x2="315" y2="347" gradientUnits="userSpaceOnUse">
          <stop offset="0" stopColor="#A8D1FF" stopOpacity=".8" />
          <stop offset=".5" stopColor="#7DB8FF" stopOpacity="0" />
        </linearGradient>
        <linearGradient id={g + "rimB"} x1="380" y1="400" x2="250" y2="250" gradientUnits="userSpaceOnUse">
          <stop offset="0" stopColor="#7DB8FF" stopOpacity=".45" />
          <stop offset=".45" stopColor="#7DB8FF" stopOpacity="0" />
        </linearGradient>
        <clipPath id={g + "clip"}>
          <circle cx="256" cy="258" r="148" />
        </clipPath>
      </defs>
      <path d={"M256 110A148 148 0 1 1 255.9 110Z" + crest} fill={url("head")} />
      <g clipPath={url("clip")}>
        <circle cx="256" cy="258" r="148" fill={url("belly")} />
        <circle cx="256" cy="258" r="148" fill={url("vol")} />
        <circle cx="256" cy="258" r="148" fill={url("sheen")} />
        <circle cx="256" cy="258" r="145.5" fill="none" stroke={url("rimL")} strokeWidth="5" />
        <circle cx="256" cy="258" r="146" fill="none" stroke={url("rimB")} strokeWidth="4" />
      </g>
      <g transform="translate(194 236) scale(-1 1)">
        <path d={crescent} fill={url("eye")} />
        <circle cx="-4" cy="-4" r="25" fill="#070B15" />
        <circle cx="-11" cy="-13" r="9.5" fill="#fff" />
      </g>
      <g transform="translate(318 236)">
        <path d={crescent} fill={url("eye")} />
        <circle cx="4" cy="-4" r="25" fill="#070B15" />
        <circle cx="11" cy="-13" r="9.5" fill="#fff" />
      </g>
      <g transform="translate(256 266)">
        <g fill="#17388A" stroke="#17388A" strokeWidth="18" strokeLinejoin="round">
          <path d={lowerBill} />
          <path d={upperBill} />
        </g>
        <path d={lowerBill} fill={url("lo")} />
        <path d={upperBill} transform="translate(0 6)" fill="#5A2600" />
        <path d={upperBill} fill={url("up")} />
        <path d="M-24 -4C-22 -9 -14 -10 -6 -10" stroke="#fff" strokeOpacity=".7" strokeWidth="6" strokeLinecap="round" fill="none" />
      </g>
    </>
  );
}

export function Mark({ size = 28, variant }: { size?: number; variant?: "small" }) {
  const g = useId().replace(/:/g, "");
  if (variant === "small" || size < 48) {
    return (
      <svg width={size} height={size} viewBox="84 68 344 344" role="img" aria-label="Myna">
        <MynaHead />
      </svg>
    );
  }
  return (
    <svg width={size} height={size} viewBox="57 61.5 398 398" role="img" aria-label="Myna">
      <defs>
        <linearGradient id={g + "r1"} x1="108" y1="110" x2="404" y2="406" gradientUnits="userSpaceOnUse">
          <stop offset="0" stopColor="#7DB8FF" stopOpacity=".85" />
          <stop offset="1" stopColor="#2F7DE1" stopOpacity=".35" />
        </linearGradient>
        <linearGradient id={g + "r2"} x1="108" y1="110" x2="404" y2="406" gradientUnits="userSpaceOnUse">
          <stop offset="0" stopColor="#7DB8FF" stopOpacity=".5" />
          <stop offset="1" stopColor="#2F7DE1" stopOpacity=".15" />
        </linearGradient>
        <mask id={g + "cut"} maskUnits="userSpaceOnUse" x="0" y="0" width="512" height="512">
          <rect width="512" height="512" fill="#fff" />
          <path d={crest} stroke="#000" strokeWidth="18" strokeLinejoin="round" />
          <circle cx="378.93" cy="111.49" r="24" />
        </mask>
      </defs>
      <g mask={`url(#${g}cut)`}>
        <path d="M256 87A174.5 174.5 0 0 1 256 436A174.5 174.5 0 0 1 256 87ZM256 92A166 166 0 0 0 256 424A166 166 0 0 0 256 92Z" fill={`url(#${g}r1)`} fillRule="evenodd" />
        <path d="M256 66.5A194 194 0 0 1 256 454.5A194 194 0 0 1 256 66.5ZM256 69.5A188.5 188.5 0 0 0 256 446.5A188.5 188.5 0 0 0 256 69.5Z" fill={`url(#${g}r2)`} fillRule="evenodd" />
      </g>
      <circle cx="378.93" cy="111.49" r="15" fill="#FFC21A" />
      <circle cx="374.43" cy="106.99" r="5.25" fill="#FFE7A0" />
      <MynaHead />
    </svg>
  );
}
