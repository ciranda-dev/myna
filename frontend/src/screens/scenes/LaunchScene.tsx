// SPDX-License-Identifier: AGPL-3.0-only

import { CirandaSymbol } from "@/ui/icons";
import { Bird, Branch, Firefly, Ghost, Scene } from "@/screens/scenes/art";
import { useT, type Key } from "@/i18n/index";

const hops: [number, number][] = [
  [250, 410],
  [470, 330],
  [690, 250],
];

export const launchStages: Key[] = ["scenes.openingAccount", "scenes.checkingConnections", "scenes.ready"];

export function LaunchScene({ stage, label, leaving }: { stage: number; label?: string; leaving?: boolean }) {
  const t = useT();
  const st = Math.max(0, Math.min(2, stage));
  const [x, y] = hops[st];
  return (
    <div className={"splash launch" + (leaving ? " out" : "")} role="status" aria-live="polite">
      <Scene>
        {hops.map(([hx, hy], i) => (
          <Branch key={i} x={hx} y={hy} w={150 + i * 10} />
        ))}
        {st > 0 ? <Ghost x={hops[0][0]} y={hops[0][1]} color="#2F7DE1" opacity={0.12} /> : null}
        {st > 1 ? <Ghost x={hops[1][0]} y={hops[1][1]} color="#2F7DE1" opacity={0.2} /> : null}
        <Firefly x={748} y={168} />
        <g className="hopper" style={{ transform: `translate(${x}px, ${y}px)` }}>
          <g key={st} className={st ? "hopin hop" : "hopin"}>
            <Bird />
          </g>
        </g>
      </Scene>
      <div className="splash__txt">
        <h1>{t("scenes.warmingUp")}</h1>
        <p>{label ?? t(launchStages[st])}</p>
        <span className="dots" aria-hidden="true">
          {launchStages.map((s, i) => (
            <i key={s} className={i <= st ? "on" : ""} />
          ))}
        </span>
        <div className="lock">
          <span className="tile">
            <CirandaSymbol size={34} />
          </span>
          <span className="lt">
            <b>Myna</b>
            <span>{t("scenes.madeByCiranda")}</span>
          </span>
        </div>
      </div>
    </div>
  );
}
