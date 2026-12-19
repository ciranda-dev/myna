// SPDX-License-Identifier: AGPL-3.0-only

import { Bird, Branch, Credit, Leaf, Scene } from "@/screens/scenes/art";
import { useT } from "@/i18n/index";

function Flyer({ x, y, c, s, cls }: { x: number; y: number; c: string; s: number; cls: string }) {
  return <path className={"flyer " + cls} d="M-14 0Q-7 -10 0 0Q7 -10 14 0" fill="none" stroke={c} strokeWidth={4 * s} strokeLinecap="round" transform={`translate(${x} ${y}) scale(${s})`} />;
}

function Feather({ c, d, cls }: { c: string; d: string; cls: string }) {
  return (
    <g className={"feather " + cls}>
      <path d="M0 -16C7 -9 7 8 0 16C-7 8 -7 -9 0 -16Z" fill={c} />
      <path d="M0 -14V19" stroke={d} strokeWidth="1.2" />
    </g>
  );
}

const fruits: [number, number, string, number][] = [
  [150, 500, "#FFC21A", 9],
  [330, 516, "#F0A000", 7],
  [560, 506, "#FFC21A", 8],
  [640, 524, "#F08A2A", 6],
];

function Picture() {
  return (
    <Scene>
      <g className="par1">
        <Flyer x={250} y={120} c="#2F7DE1" s={0.8} cls="a" />
        <Flyer x={282} y={104} c="#5AA0F2" s={0.7} cls="b" />
        <Flyer x={430} y={82} c="#5AA0F2" s={0.5} cls="c" />
        <Flyer x={452} y={92} c="#2F7DE1" s={0.45} cls="a" />
      </g>
      <g className="par2">
        <path d="M690 560V262Q704 206 770 196Q846 176 980 208V560Z" fill="var(--sc-bark-0)" />
        <path d="M690 560V262Q704 206 770 196Q796 262 752 332Q786 424 734 560Z" fill="var(--sc-bark-1)" />
        <path d="M770 196Q846 176 980 208V236Q860 204 784 222Z" fill="var(--sc-bark-2)" />
        <g fill="var(--sc-hole)">
          <ellipse cx="806" cy="296" rx="24" ry="12" />
          <ellipse cx="872" cy="352" rx="28" ry="13" />
          <ellipse cx="796" cy="412" rx="22" ry="11" />
          <ellipse cx="900" cy="446" rx="24" ry="11" />
          <ellipse cx="930" cy="286" rx="18" ry="9" />
        </g>
        <g transform="translate(846 334) scale(.36)">
          <Bird />
        </g>
        <g transform="translate(884 338) scale(.3)">
          <Bird />
        </g>
        <g transform="translate(790 398) scale(.3)">
          <Bird />
        </g>
        <Leaf x={716} y={214} r={-30} s={1} c="var(--sc-leaf-2)" />
        <Leaf x={742} y={198} r={-10} s={0.9} c="var(--sc-leaf-3)" />
        <Leaf x={912} y={196} r={14} s={1.1} c="var(--sc-leaf-3)" />
        <path d="M760 210q-6 40 4 80M930 212q8 36 -2 70" fill="none" stroke="var(--sc-leaf-0)" strokeWidth="3" strokeLinecap="round" />
      </g>
      <g className="par2">
        <path d="M96 560V250Q100 190 150 150" fill="none" stroke="var(--sc-trunk-0)" strokeWidth="22" strokeLinecap="round" />
        <path d="M110 330Q200 300 300 318" fill="none" stroke="var(--sc-trunk-1)" strokeWidth="12" strokeLinecap="round" />
        <Leaf x={150} y={140} r={-30} s={1.5} c="var(--sc-leaf-4)" />
        <Leaf x={190} y={160} r={10} s={1.2} c="var(--sc-leaf-2)" />
        <Leaf x={120} y={180} r={-60} s={1.2} c="var(--sc-leaf-3)" />
        <Leaf x={300} y={306} r={-18} s={1} c="var(--sc-leaf-2)" />
        <Leaf x={262} y={326} r={24} s={0.9} c="var(--sc-leaf-4)" />
        <circle cx="232" cy="330" r="7" fill="#FFC21A" />
        <circle cx="246" cy="336" r="6" fill="#F0A000" />
        <path d="M170 170q-8 60 6 110M210 168q6 44 -4 84" fill="none" stroke="var(--sc-leaf-0)" strokeWidth="3" strokeLinecap="round" />
      </g>
      <g className="water">
        <path d="M0 470Q240 452 480 468T960 462V560H0Z" fill="var(--sc-water-0)" />
        <path d="M0 492Q240 478 480 490T960 486V560H0Z" fill="var(--sc-water-1)" />
        {fruits.map(([x, y, c, r], i) => (
          <g key={x} className="bob" style={{ animationDelay: i * 0.7 + "s" }}>
            <ellipse className="rip" cx={x} cy={y + r - 1} rx={r * 2.4} ry={r * 0.7} fill="none" stroke="var(--sc-ripple)" strokeOpacity=".28" strokeWidth="1.2" style={{ animationDelay: i * 0.9 + "s" }} />
            <ellipse cx={x} cy={y + r - 1} rx={r * 1.5} ry={r * 0.45} fill="none" stroke="var(--sc-ripple)" strokeOpacity=".4" strokeWidth="1.2" />
            <circle cx={x} cy={y} r={r} fill={c} />
            <path d={`M${x} ${y - r}q3 -6 8 -5`} fill="none" stroke="#2B6B4A" strokeWidth="2" strokeLinecap="round" />
          </g>
        ))}
        <g fill="var(--sc-pad)">
          {[
            [80, 476],
            [250, 484],
            [440, 478],
            [610, 486],
          ].map(([x, y]) => (
            <ellipse key={x} cx={x} cy={y} rx="24" ry="6" />
          ))}
        </g>
      </g>
      <g className="settle">
        <Branch x={486} y={360} w={300} />
        <path d="M360 364Q330 420 350 470" fill="none" stroke="var(--sc-trunk-1)" strokeWidth="8" strokeLinecap="round" />
        <circle cx="408" cy="372" r="7" fill="#FFC21A" />
        <circle cx="598" cy="374" r="6" fill="#F08A2A" />
        <Leaf x={372} y={350} r={-24} s={1} c="var(--sc-leaf-2)" />
        <Leaf x={612} y={352} r={20} s={1} c="var(--sc-leaf-4)" />
        <g className="nod" transform="translate(458 360)">
          <Bird />
        </g>
        <g className="nod n2" transform="translate(512 360) scale(.92)">
          <Bird />
        </g>
      </g>
      <Feather c="#7DB8FF" d="#2F7DE1" cls="f1" />
      <Feather c="#2F7DE1" d="#1F5FC4" cls="f2" />
      <Feather c="#5AA0F2" d="#2468CC" cls="f3" />
      <g className="par3" fill="var(--sc-front-0)">
        <Leaf x={40} y={430} r={-40} s={3} c="var(--sc-front-0)" />
        <Leaf x={120} y={452} r={-12} s={2.6} c="var(--sc-front-1)" />
        <Leaf x={900} y={440} r={34} s={3} c="var(--sc-front-0)" />
        <Leaf x={820} y={458} r={8} s={2.4} c="var(--sc-front-1)" />
        <path d="M0 0h70q-30 120 -70 170zM960 0h-80q30 100 80 150z" />
      </g>
    </Scene>
  );
}

export function QuitScene({ line, slow }: { line: string; slow?: boolean }) {
  const t = useT();
  return (
    <div className="splash quit" role="status" aria-live="polite">
      <Picture />
      <div className="splash__txt">
        <h1>{t("scenes.resting")}</h1>
        <p>{line}</p>
        <span className={"bar qbar" + (slow ? " on" : "")} aria-hidden="true">
          <i />
        </span>
      </div>
      <Credit />
    </div>
  );
}
