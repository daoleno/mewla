// A message being written with files (client/scripts/shots/attachments.js, with --entry): the composer with its files in
// every state, beside a sent message with pictures and files, and Mewla for Mac's terminal chips. The states are pinned: nothing
// uploads. The pictures are drawn here and the video is a few frames of a gradient; all of it is made up.
// Never bundled: App.tsx is the app's entry and does not import this.
import { mount, signal, Text, View } from "nsh";
import { Button } from "nsh/base";
import type { AttachmentQueueItem } from "../../core/files/attachmentUploadQueue";
import { installPlatform } from "../../core/platform";
import type { MessageTimelineItem } from "../../core/timeline/types";
import { Composer, createComposerText } from "../chat/Composer";
import { TimelineRow } from "../chat/Timeline";
import { createExpansion } from "../chat/TimelineRows";
import { keepAppFiles } from "../more/files/appFiles";
import type { AttachmentUploads } from "../more/files/upload";
import { nshPlatform } from "../platform";
import { MacAttachChips } from "../terminal/MacAttachChips";

installPlatform(nshPlatform());

const picture = (sky: string, hill: string, sun: number) =>
  `<svg xmlns="http://www.w3.org/2000/svg" width="400" height="400" viewBox="0 0 400 400"><rect width="400" height="400" fill="${sky}"/><circle cx="${sun}" cy="120" r="52" fill="#fff4d6"/><path d="M0 290 Q120 190 230 270 T400 240 V400 H0Z" fill="${hill}"/></svg>`;
const PICTURES = [picture("#7fb2e5", "#2f6b4f", 290), picture("#f4a37a", "#6a3d5e", 110), picture("#232a4d", "#111528", 300), picture("#f5f5f2", "#c9c9c2", 200)];
const CLIP = "AAAAIGZ0eXBpc29tAAACAGlzb21pc28yYXZjMW1wNDEAAAAIZnJlZQAABQFtZGF0AAACrgYF//+q3EXpvebZSLeWLNgg2SPu73gyNjQgLSBjb3JlIDE2NSByMzIyMiBiMzU2MDVhIC0gSC4yNjQvTVBFRy00IEFWQyBjb2RlYyAtIENvcHlsZWZ0IDIwMDMtMjAyNSAtIGh0dHA6Ly93d3cudmlkZW9sYW4ub3JnL3gyNjQuaHRtbCAtIG9wdGlvbnM6IGNhYmFjPTEgcmVmPTMgZGVibG9jaz0xOjA6MCBhbmFseXNlPTB4MzoweDExMyBtZT1oZXggc3VibWU9NyBwc3k9MSBwc3lfcmQ9MS4wMDowLjAwIG1peGVkX3JlZj0xIG1lX3JhbmdlPTE2IGNocm9tYV9tZT0xIHRyZWxsaXM9MSA4eDhkY3Q9MSBjcW09MCBkZWFkem9uZT0yMSwxMSBmYXN0X3Bza2lwPTEgY2hyb21hX3FwX29mZnNldD0tMiB0aHJlYWRzPTUgbG9va2FoZWFkX3RocmVhZHM9MSBzbGljZWRfdGhyZWFkcz0wIG5yPTAgZGVjaW1hdGU9MSBpbnRlcmxhY2VkPTAgYmx1cmF5X2NvbXBhdD0wIGNvbnN0cmFpbmVkX2ludHJhPTAgYmZyYW1lcz0zIGJfcHlyYW1pZD0yIGJfYWRhcHQ9MSBiX2JpYXM9MCBkaXJlY3Q9MSB3ZWlnaHRiPTEgb3Blbl9nb3A9MCB3ZWlnaHRwPTIga2V5aW50PTI1MCBrZXlpbnRfbWluPTEwIHNjZW5lY3V0PTQwIGludHJhX3JlZnJlc2g9MCByY19sb29rYWhlYWQ9NDAgcmM9Y3JmIG1idHJlZT0xIGNyZj0zMi4wIHFjb21wPTAuNjAgcXBtaW49MCBxcG1heD02OSBxcHN0ZXA9NCBpcF9yYXRpbz0xLjQwIGFxPTE6MS4wMACAAAAA9mWIhAA7//6nL+BS2uUUhAaMmlgwja/2doaXmmpQ3HJpajyiNpX4LjamYk0oknAZCMM3kz5m36BXd09v3mgDy0qNM0d8nx9YbckLWzXZGi/xpyoMg6drhIZqSahzbAeTXhCEU7JHU5/kSUhBZfhG/fFLqLWdNqYqoMmCghuiyrGkx66dRkqLY4tyNsLGOP3HsnWbJfqggcMGQ5kpebksKaiOSGd8TjocL4VYWxJYB/vY84eYvFcqdCpUprquwgJJEuDMc9vOMOUM9Fba2YzUf1bVUTZEE7f1+juHNZk3DeQWZLKv6+WhSbwDJQwtG1w2GMtu6SsumQAAAEVBmiRsQ7/6WcGLm53fW5hkJmcZo2h8g/CbhztUiXMnjM3eds8H7P6GJ4hrr4xzzOiAZcJhW5u8X/bczBOjGN8qkhqyWMAAAAATQZ5CeId/AzouNE3c5/UX1zmcIQAAABEBnmF0Q38DkjfMGUTuNRLmiAAAAAoBnmNqQ38ClYtVAAAAUkGaaEmoQWiZTAhv//MjnKYEF223Hq/ROKYzOrGSaypR/8IGUqRQgEpPObqFB8WbUpsozhqfzhAGeLl4gzig0pBGJ0uIeyLdNgNesLh9KU8sR/UAAAATQZ6GRREsO/8ZSS9ydLZnIbn4QQAAABABnqV0Q38cRJ2BqidIixFRAAAADgGep2pDfxyYanGjFErgAAAAM0GaqUmoQWyZTAhv//MjnKYFHQhESm/DeJQTh1BcYnWvE9JiP+afya2ZUCt4pOkf+inxrwAAA7Ftb292AAAAbG12aGQAAAAAAAAAAAAAAAAAAAPoAAAD6AABAAABAAAAAAAAAAAAAAAAAQAAAAAAAAAAAAAAAAAAAAEAAAAAAAAAAAAAAAAAAEAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAACAAAC3HRyYWsAAABcdGtoZAAAAAMAAAAAAAAAAAAAAAEAAAAAAAAD6AAAAAAAAAAAAAAAAAAAAAAAAQAAAAAAAAAAAAAAAAAAAAEAAAAAAAAAAAAAAAAAAEAAAAAAoAAAAKAAAAAAACRlZHRzAAAAHGVsc3QAAAAAAAAAAQAAA+gAAAgAAAEAAAAAAlRtZGlhAAAAIG1kaGQAAAAAAAAAAAAAAAAAACgAAAAoAFXEAAAAAAAtaGRscgAAAAAAAAAAdmlkZQAAAAAAAAAAAAAAAFZpZGVvSGFuZGxlcgAAAAH/bWluZgAAABR2bWhkAAAAAQAAAAAAAAAAAAAAJGRpbmYAAAAcZHJlZgAAAAAAAAABAAAADHVybCAAAAABAAABv3N0YmwAAAC/c3RzZAAAAAAAAAABAAAAr2F2YzEAAAAAAAAAAQAAAAAAAAAAAAAAAAAAAAAAoACgAEgAAABIAAAAAAAAAAEUTGF2YzYzLjEuMTAyIGxpYngyNjQAAAAAAAAAAAAAAAAY//8AAAA1YXZjQwFkAAv/4QAYZ2QAC6zZQoVsBEAAAAMAQAAABQPFCmWAAQAGaOvhksiw/fj4AAAAABBwYXNwAAAAAQAAAAEAAAAUYnRydAAAAAAAACfIAAAAAAAAABhzdHRzAAAAAAAAAAEAAAAKAAAEAAAAABRzdHNzAAAAAAAAAAEAAAABAAAAYGN0dHMAAAAAAAAACgAAAAEAAAgAAAAAAQAAFAAAAAABAAAIAAAAAAEAAAAAAAAAAQAABAAAAAABAAAUAAAAAAEAAAgAAAAAAQAAAAAAAAABAAAEAAAAAAEAAAgAAAAAHHN0c2MAAAAAAAAAAQAAAAEAAAAKAAAAAQAAADxzdHN6AAAAAAAAAAAAAAAKAAADrAAAAEkAAAAXAAAAFQAAAA4AAABWAAAAFwAAABQAAAASAAAANwAAABRzdGNvAAAAAAAAAAEAAAAwAAAAYXVkdGEAAABZbWV0YQAAAAAAAAAhaGRscgAAAAAAAAAAbWRpcmFwcGwAAAAAAAAAAAAAAAAsaWxzdAAAACSpdG9vAAAAHGRhdGEAAAABAAAAAExhdmY2My4xLjEwMg==";

const file = (data: BlobPart, name: string, type: string) => keepAppFiles([new File([data], name, { type })])[0]!;
const photo = (at: number) => file(PICTURES[at]!, `Photo 2026-12-24 13.32.0${at}.jpg`, "image/svg+xml");
const pdf = () => file("%PDF-1.7", "Q4 pricing review — final draft for Nora.pdf", "application/pdf");
const clip = () => file(Uint8Array.from(atob(CLIP), (c) => c.charCodeAt(0)), "screen.mp4", "video/mp4");

/** The pictures and files as a message the person sent; a picture's name ends in its number. */
const SENT: MessageTimelineItem = {
  type: "message", id: "u1", role: "user", body: "The photos and the files for Nora.", pending: false,
  attachments: [
    { name: "p0.png", path: "/state/uploads/p0.png", mimeType: "image/png" },
    { name: "p1.png", path: "/state/uploads/p1.png", mimeType: "image/png" },
    { name: "Q4 pricing review — final draft for Nora.pdf", path: "/state/uploads/q4.pdf", mimeType: "application/pdf" },
    { name: "server-errors-2026-12-24.log", path: "/state/uploads/e.log", mimeType: "text/plain" },
  ],
} as MessageTimelineItem;

let sequence = 0;
const chip = (asset: AttachmentQueueItem["asset"], status: AttachmentQueueItem["status"], fraction?: number, error?: string): AttachmentQueueItem => ({
  id: `upload-${(sequence += 1)}`,
  asset,
  status,
  error,
  progress: fraction === undefined ? null : { fraction, transferredBytes: fraction * 1000, totalBytes: 1000 },
});

const STATES: Record<string, () => AttachmentQueueItem[]> = {
  uploading: () => [chip(photo(0), "uploading", 0.62)],
  ready: () => [chip(photo(0), "ready")],
  failed: () => [chip(photo(0), "failed", undefined, "Upload could not reach Mewla. Check the connection and retry.")],
  four: () => [chip(photo(0), "ready"), chip(photo(1), "ready"), chip(photo(2), "uploading", 0.3), chip(photo(3), "queued")],
  mixed: () => [chip(photo(1), "ready"), chip(pdf(), "ready")],
  files: () => [chip(clip(), "ready"), chip(pdf(), "uploading", 0.45), chip(file("x", "server-errors-2026-12-24.log", "text/plain"), "failed", undefined, "disk full"), chip(photo(2), "uploading")],
  none: () => [],
};

mount(() => {
  const items = signal<readonly AttachmentQueueItem[]>([]);
  const uploads = {
    items: () => items(),
    canAttach: () => true,
    retry: () => {},
    remove: (id: string) => items.set(items().filter((item) => item.id !== id)),
    ready: () => [],
  } as unknown as AttachmentUploads;
  const text = createComposerText(() => null);
  const mac = signal(false);
  const sent = signal(false);
  const expansion = createExpansion();
  return (
    <View class="flex-1 justify-end bg-background text-foreground">
      <View class="flex-row flex-wrap gap-2 px-3 py-2">
        {Object.keys(STATES).map((state) => (
          <Button testID={`state-${state}`} onPress={() => items.set(STATES[state]!())} class="min-h-[44px] justify-center px-1"><Text class="text-caption text-faint">{state}</Text></Button>
        ))}
        <Button testID="state-sent" onPress={() => sent.set(!sent())} class="min-h-[44px] justify-center px-1"><Text class="text-caption text-faint">sent</Text></Button>
        <Button testID="state-mac" onPress={() => mac.set(!mac())} class="min-h-[44px] justify-center px-1"><Text class="text-caption text-faint">mac</Text></Button>
      </View>
      <View class="relative flex-1">
        <If when={mac()}><MacAttachChips attach={{ uploads, problem: () => "", dismissProblem: () => {}, attach: () => {} }} /></If>
      </View>
      <If when={sent()}><View testID="sent" class="px-4 pb-2">
          <TimelineRow item={() => SENT} expansion={expansion} handlers={{ loadImage: async (path) => `data:image/svg+xml;utf8,${encodeURIComponent(PICTURES[Number(path.at(-5))]!)}` }} />
        </View></If>
      <Composer text={text} placeholder="Tell Brain" canSend={() => true} attached={() => items().some((item) => item.status === "ready")} running={() => false} stopping={() => false} canStop={() => false} onStop={() => {}}
        onSend={() => {}} attach={{ uploads, enabled: () => true, onError: () => {} }} />
    </View>
  );
});
