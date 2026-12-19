// SPDX-License-Identifier: AGPL-3.0-only

import * as PostService from "@bindings/postservice";
import type { Media } from "@bindings/models";
import { isCancelled } from "@/lib/errors";

export async function chooseFiles(): Promise<Media[] | null> {
  try {
    const m = await PostService.ChooseMedia();
    return m?.length ? m : null;
  } catch (err) {
    if (isCancelled(err)) return null;
    throw err;
  }
}

const maxWidth = 1280;

export function captureFrames(url: string, count = 3): Promise<string[]> {
  return new Promise((resolve, reject) => {
    const video = document.createElement("video");
    video.muted = true;
    video.preload = "auto";
    video.playsInline = true;
    const frames: string[] = [];
    let stops: number[] = [];
    const fail = () => {
      cleanup();
      reject(new Error("cannot decode"));
    };
    const cleanup = () => {
      video.removeAttribute("src");
      video.load();
    };
    video.onerror = fail;
    video.onloadedmetadata = () => {
      if (!video.videoWidth || !isFinite(video.duration)) return fail();
      stops = Array.from({ length: count }, (_, i) => video.duration * (0.1 + (0.8 * i) / Math.max(1, count - 1)));
      video.currentTime = stops[0];
    };
    video.onseeked = () => {
      const scale = Math.min(1, maxWidth / video.videoWidth);
      const canvas = document.createElement("canvas");
      canvas.width = Math.round(video.videoWidth * scale);
      canvas.height = Math.round(video.videoHeight * scale);
      canvas.getContext("2d")?.drawImage(video, 0, 0, canvas.width, canvas.height);
      try {
        frames.push(canvas.toDataURL("image/jpeg", 0.85));
      } catch {
        return fail();
      }
      if (frames.length < stops.length) video.currentTime = stops[frames.length];
      else {
        cleanup();
        resolve(frames);
      }
    };
    video.src = url;
  });
}
