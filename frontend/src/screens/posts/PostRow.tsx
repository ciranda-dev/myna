// SPDX-License-Identifier: AGPL-3.0-only

import { memo } from "react";
import type { Post } from "@bindings/models";
import { useLive } from "@/lib/live";
import { postStatus, postTime } from "@/lib/status";
import { originOf } from "@/lib/posts";
import { matchHint } from "@/lib/search";
import { clock } from "@/lib/format";
import { Checkbox } from "@/ui/Field";
import { Highlight, Status } from "@/ui/Bits";
import { Icon, PlatformIcon } from "@/ui/icons";
import { Poster } from "@/screens/posts/Poster";
import { useT } from "@/i18n/index";

interface RowProps {
  post: Post;
  open: boolean;
  checked: boolean;
  names: Map<string, string>;
  terms: readonly string[];
  onOpen: (id: string) => void;
  onCheck: (id: string, checked: boolean, shift: boolean) => void;
  onMenu: (id: string, x: number, y: number) => void;
}

export const PostRow = memo(function PostRow({ post, open, checked, names, terms, onOpen, onCheck, onMenu }: RowProps) {
  const t = useT();
  const targets = post.targets ?? [];
  const platforms = [...new Set(targets.map((x) => x.platform))];
  const accounts = [...new Set(targets.map((x) => names.get(x.accountId) ?? t("posts.removedAccount")))].join(", ");
  const origin = originOf(post);
  const media = post.media?.[0];
  const thumb = targets.find((x) => x.thumbnail)?.thumbnail;
  const paused = useLive((s) => s.queuePaused);
  const title = post.title || media?.name || t("posts.untitled");
  const hint = terms.length ? matchHint(post, terms, title + " " + accounts) : undefined;
  return (
    <div
      className="prow"
      role="row"
      tabIndex={open ? 0 : -1}
      data-post={post.id}
      aria-selected={open}
      onClick={(e) => (e.shiftKey ? onCheck(post.id, !checked, true) : onOpen(post.id))}
      onContextMenu={(e) => {
        e.preventDefault();
        onMenu(post.id, e.clientX, e.clientY);
      }}
    >
      <Checkbox checked={checked} onChange={(c, shift) => onCheck(post.id, c, shift)} label={t("posts.selectPost", { title: post.title || t("posts.thisPost") })} />
      <Poster id={post.id} w={44} h={44} src={thumb} photo={media?.kind === "image"} />
      <span className="tt" role="gridcell">
        <b className="clip">
          <Highlight text={title} terms={terms} />
        </b>
        <span className="sub">
          {platforms.map((p) => (
            <PlatformIcon key={p} id={p} size={16} />
          ))}
          <span className="clip">
            <Highlight text={accounts} terms={terms} />
          </span>
          <span aria-hidden="true">·</span>
          {hint ? (
            <span className="clip hint">
              <Highlight text={hint} terms={terms} />
            </span>
          ) : (
            <span className="origin">
              <Icon name={origin.icon} size={14} />
              {origin.label}
            </span>
          )}
        </span>
      </span>
      <Status view={postStatus(post, paused)} />
      <span className="when">{clock(postTime(post))}</span>
    </div>
  );
});
