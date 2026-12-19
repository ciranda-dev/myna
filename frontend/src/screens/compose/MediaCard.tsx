// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from "react";
import * as PostService from "@bindings/postservice";
import { addVideos, type Draft } from "@/lib/compose";
import { duration, size } from "@/lib/format";
import { errorToast } from "@/lib/errors";
import { Icon } from "@/ui/icons";
import { useToast } from "@/ui/Toast";
import { useLive } from "@/lib/live";
import { Poster } from "@/screens/posts/Poster";
import { captureFrames, chooseFiles } from "@/screens/compose/media";
import { joinAnd } from "@/lib/fit";
import { useT } from "@/i18n/index";

interface Props {
  draft: Draft;
  update: (fn: (d: Draft) => Draft) => void;
  onReplace: () => void;
}

export function MediaCard({ draft, update, onReplace }: Props) {
  const t = useT();
  const toast = useToast();
  const m = draft.media[0];
  const video = m?.kind === "video";
  const [url, setUrl] = useState<string | null>(null);
  const [frames, setFrames] = useState<string[]>([]);
  const [failed, setFailed] = useState(false);
  const [imageUrl, setImageUrl] = useState("");
  const platforms = useLive((s) => s.platforms);
  const accounts = useLive((s) => s.accounts);
  const several = platforms.filter((p) => (p.videos ?? 0) > 1 && accounts.some((a) => a.platform === p.id)).map((p) => p.name);

  useEffect(() => {
    let live = true;
    setFrames([]);
    setFailed(false);
    setUrl(null);
    if (!m) return;
    PostService.PreviewURL(m.path).then((u) => {
      if (!live) return;
      setUrl(u);
      if (!u) return setFailed(video);
      if (!video) return;
      captureFrames(u).then(
        (f) => {
          if (!live) return;
          setFrames(f);
          update((d) => (d.thumb ? d : { ...d, thumb: f[0] }));
        },
        () => live && setFailed(true),
      );
    }, () => live && setFailed(true));
    return () => {
      live = false;
    };
  }, [m?.path, video]);

  useEffect(() => {
    if (!draft.thumb || draft.thumb.startsWith("data:")) return setImageUrl("");
    let live = true;
    PostService.PreviewURL(draft.thumb).then((u) => live && setImageUrl(u), () => {});
    return () => {
      live = false;
    };
  }, [draft.thumb]);

  if (!m) return null;
  const pickImage = async () => {
    try {
      const picked = await chooseFiles();
      const img = picked?.find((x) => x.kind === "image");
      if (picked && !img) return toast({ text: t("compose.pickThumbnailPicture"), error: true });
      if (img) update((d) => ({ ...d, thumb: img.path }));
    } catch (err) {
      toast(errorToast(err));
    }
  };
  const pickVideos = async () => {
    try {
      const picked = await chooseFiles();
      if (!picked) return;
      const added = addVideos(draft.media, picked);
      if (typeof added === "string") return toast({ text: added, error: true });
      if (added.already.length) toast({ text: t("compose.alreadyInPost", { count: added.already.length, names: added.already.map((x) => x.name).join(", ") }) });
      update((d) => ({ ...d, media: added.media }));
    } catch (err) {
      toast(errorToast(err));
    }
  };
  const remove = (path: string) =>
    update((d) => ({ ...d, media: d.media.filter((x) => x.path !== path), thumb: d.media[0]?.path === path && d.thumb.startsWith("data:") ? "" : d.thumb }));
  const shown = draft.thumb.startsWith("data:") ? draft.thumb : imageUrl || (video ? "" : (url ?? ""));
  const meta = [m.width && m.height ? `${m.width} × ${m.height}` : "", duration(m.duration), size(m.size)].filter(Boolean).join(" · ");
  const tall = !m.width || !m.height || m.height >= m.width;
  return (
    <div className="media">
      <Poster id={m.path} w={tall ? 90 : 160} h={tall ? 160 : 90} src={shown} photo={!video} dur={duration(m.duration)} wait={!shown && !failed && (video ? !frames.length : url === null)} />
      <div className="col tight10">
        <div>
          <b className="clip block">{draft.media.length > 1 ? t("compose.nameAndMore", { name: m.name, count: draft.media.length - 1 }) : m.name}</b>
          <span className="small muted num">{meta}</span>
        </div>
        {draft.media.length > 1 && video ? (
          <ol className="small carousel-list" aria-label={t("compose.videosInPost")}>
            {draft.media.map((x) => (
              <li key={x.path} className="row tight">
                <span className="clip">{x.name}</span>
                <span className="muted num">{duration(x.duration)}</span>
                <button className="link quiet small" aria-label={t("compose.removeNamed", { name: x.name })} onClick={() => remove(x.path)}>
                  {t("common.remove")}
                </button>
              </li>
            ))}
          </ol>
        ) : null}
        <span className="row tight">
          <button className="link small start" onClick={onReplace}>
            {t("compose.replaceFile")}
          </button>
          {video && several.length ? (
            <button className="link small start" onClick={pickVideos} title={t("compose.carouselTitle", { platforms: joinAnd(several, true) })}>
              {t("compose.addCarouselVideo", { platforms: joinAnd(several, true) })}
            </button>
          ) : null}
        </span>
        {video ? (
          <div className="field">
            <span className="lab">{t("compose.thumbnail")}</span>
            {failed ? <span className="small muted">{t("compose.cannotPlay")}</span> : null}
            <div className="frames" role="group" aria-label={t("compose.thumbnail")}>
              {!failed && !frames.length ? [0, 1, 2].map((i) => <span key={i} className="skel frame-skel" />) : null}
              {frames.map((f, i) => (
                <button key={i} aria-pressed={draft.thumb === f} aria-label={t("compose.frame", { n: i + 1 })} onClick={() => update((d) => ({ ...d, thumb: f }))}>
                  <img src={f} alt="" className="frame" />
                </button>
              ))}
              <button className={"up" + (imageUrl ? " has" : "")} aria-pressed={!!imageUrl} aria-label={t("compose.usePictureThumb")} title={t("compose.usePictureThumb")} onClick={pickImage}>
                {imageUrl ? <img src={imageUrl} alt="" className="frame" /> : <Icon name="image" size={16} />}
              </button>
            </div>
          </div>
        ) : null}
      </div>
    </div>
  );
}
