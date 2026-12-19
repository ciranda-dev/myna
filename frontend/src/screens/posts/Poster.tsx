// SPDX-License-Identifier: AGPL-3.0-only

import { memo, useState, type CSSProperties } from "react";
import { Img, Skeleton } from "@/ui/Bits";

function seed(id: string) {
  let h = 7;
  for (const c of id) h = (h * 31 + c.charCodeAt(0)) >>> 0;
  return h;
}

export const Poster = memo(function Poster({ id, w, h, src, photo, dur, wait }: { id: string; w: number; h: number; src?: string; photo?: boolean; dur?: string; wait?: boolean }) {
  const [bad, setBad] = useState("");
  if (wait) return <Skeleton w={w} h={h} r={10} className="poster-skel" />;
  if (src && bad !== src && /^(https:|data:image\/|\/preview\/)/.test(src)) {
    return (
      <span className="poster img" style={{ width: w, height: h }}>
        <Img src={src} onFail={() => setBad(src)} />
        {dur ? <span className="dur">{dur}</span> : null}
      </span>
    );
  }
  const s = seed(id);
  const vars = { width: w, height: h, "--px": `${30 + (s % 40)}%`, "--py": `${6 + ((s >> 4) % 24)}%`, "--rot": `${-14 + ((s >> 8) % 24)}deg` } as CSSProperties;
  return (
    <span className={"poster" + (photo ? " photo" : "")} style={vars} aria-hidden="true">
      {dur ? <span className="dur">{dur}</span> : null}
    </span>
  );
});
