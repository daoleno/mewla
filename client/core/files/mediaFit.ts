/** The size of a thing, in points or pixels. */
export type MediaSize = { width: number; height: number };

/**
 * Where a video sits in the viewer's area: its own aspect ratio, the largest that fits (contain), never scaled past
 * the area. The native controls are drawn over the player's own box, so the box is the picture, not a 16:9 frame
 * around it (owner 12-18: a portrait 1272x2772 recording showed a quarter of the width inside a wide black box).
 * Until the video's size is known (before `onLoad`) the box is the whole area.
 */
export function fitVideo(area: MediaSize, video: MediaSize | null): MediaSize {
  if (!(area.width > 0) || !(area.height > 0)) return { width: 0, height: 0 };
  if (!video || !(video.width > 0) || !(video.height > 0)) return { width: area.width, height: area.height };
  const scale = Math.min(area.width / video.width, area.height / video.height);
  return { width: Math.floor(video.width * scale), height: Math.floor(video.height * scale) };
}
