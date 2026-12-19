// SPDX-License-Identifier: AGPL-3.0-only

import { Fragment, type ReactNode } from "react";

// rich turns the <tag>words</tag> of a translated text into elements, so a translation can move them.
export function rich(text: string, tags: Record<string, (children: string) => ReactNode>): ReactNode {
  const out: ReactNode[] = [];
  const rx = /<(\w+)>(.*?)<\/\1>/g;
  let last = 0;
  for (let m = rx.exec(text); m; m = rx.exec(text)) {
    out.push(text.slice(last, m.index));
    const make = tags[m[1]];
    out.push(<Fragment key={m.index}>{make ? make(m[2]) : m[2]}</Fragment>);
    last = rx.lastIndex;
  }
  out.push(text.slice(last));
  return out;
}
