// SPDX-License-Identifier: AGPL-3.0-only

import { PlatformIcon } from "@/ui/icons";
import { Img } from "@/ui/Bits";

const rings = ["var(--look-0)", "var(--look-1)", "var(--look-2)", "var(--look-3)", "var(--look-4)"];

export function ringOf(id: string) {
  let h = 0;
  for (const c of id) h = (h * 31 + c.charCodeAt(0)) >>> 0;
  return rings[h % rings.length];
}

export function initials(name: string) {
  const words = name.replace(/^@/, "").split(/[\s._-]+/).filter(Boolean);
  if (!words.length) return "?";
  const first = (w: string) => [...w][0];
  return (words.length > 1 ? first(words[0]) + first(words[1]) : first(words[0])).toUpperCase();
}

interface AvatarProps {
  name: string;
  id?: string;
  size?: number;
  platform?: string;
  platformName?: string;
  presence?: boolean;
  photo?: string;
  ring?: string;
}

export function Avatar({ name, id, size = 44, platform, platformName, presence, photo, ring }: AvatarProps) {
  const src = photo && /^(data:image\/|https:)/.test(photo) ? photo : "";
  return (
    <span className="rav" style={{ width: size, height: size, padding: size > 30 ? 3 : 2, ["--ring" as string]: ring ?? ringOf(id ?? name) }}>
      <span className="av" style={{ fontSize: Math.round(size * (name.length > 1 ? 0.34 : 0.4)) }}>
        {src ? <Img src={src} fallback={initials(name)} /> : initials(name)}
      </span>
      {platform ? <PlatformIcon id={platform} name={platformName} size={Math.round(size * 0.44)} className="pi pb2" /> : null}
      {presence ? <i className="on" aria-hidden="true" /> : null}
    </span>
  );
}
