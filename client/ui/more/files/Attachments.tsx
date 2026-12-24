import { Canvas, cleanup, Image, platform, Scroll, signal, Text, Video, View } from "nsh";
import { Button, Dialog } from "nsh/base";
import type { AttachmentQueueItem } from "../../../core/files/attachmentUploadQueue";
import { buildAttachmentUploadPresentation } from "../../../core/files/attachmentUploadPresentation";
import { isImageAttachment, isVideoAttachment } from "../../../core/files/imageSource";
import { motion } from "../../../core/motion/tokens";
import { color, withAlpha } from "../../kit/colors";
import { FileName } from "../../kit/FileName";
import { fileGlyph } from "../../kit/fileGlyph";
import { Icon } from "../../kit/Icon";
import { sidewaysScroller } from "../../kit/sideways";
import { Spinner } from "../../kit/kit";
import { appFileVideoUrl } from "./appFiles";
import { ZoomImage } from "./FilePreview";
import { thumbnail } from "./host";
import { attachmentLabel, type AttachmentUploads } from "./upload";

/** How big a tile's picture is read (64 points on a dense screen), and the viewer's. */
const TILE_PIXELS = 192;
const VIEWER_PIXELS = 2048;
const RING = 32;

/**
 * The files of a message being written: one row that scrolls sideways, a tile each (`AttachmentTile`). A picture tapped
 * opens whole; a failed upload's reason is said under the row once its tile is tapped.
 */
export function AttachmentTray(props: { uploads: AttachmentUploads }) {
  const viewing = signal<{ uri: string; name: string } | null>(null);
  const why = createWhy(() => props.uploads.items());
  return (
    <View testID="attachment-tray">
      <Scroll horizontal ref={sidewaysScroller()} keyboardShouldPersistTaps="always" scrollbar={false}
        class="h-[82px] grow-0" contentClass="flex-row items-start px-1.5 pt-2.5">
        <Each of={props.uploads.items()} key={(item: AttachmentQueueItem) => item.id}>{(item: () => AttachmentQueueItem) => (
          <AttachmentTile item={item} uploads={props.uploads} onWhy={why.tell} onOpen={() => viewing.set({ uri: item().asset.uri, name: item().asset.name })} />
        )}</Each>
      </Scroll>
      <If when={why.text()}><View class="px-3 pb-0.5 pt-1.5"><Text testID="attachment-reason" class="text-caption text-muted-foreground line-clamp-2">{why.text()}</Text></View></If>
      <Dialog testID="attachment-viewer" open={!!viewing()} animation="fade" onOpenChange={({ open }) => !open && viewing.set(null)} class="flex-1 bg-background">
        <If when={viewing()}><Viewer uri={viewing()!.uri} name={viewing()!.name} onClose={() => viewing.set(null)} /></If>
      </Dialog>
    </View>
  );
}

/**
 * Why a file failed, said only once it is asked (its tile tapped): the line stays while the file is tried again, shows
 * the newest reason if it fails again, and goes when the file is up or gone, or after a toast's time.
 */
export function createWhy(items: () => readonly AttachmentQueueItem[]) {
  const asked = signal<{ id: string; said: string } | null>(null);
  let timer: ReturnType<typeof setTimeout> | undefined;
  cleanup(() => clearTimeout(timer));
  return {
    tell(item: AttachmentQueueItem) {
      clearTimeout(timer);
      asked.set({ id: item.id, said: attachmentLabel(item) });
      timer = setTimeout(() => asked.set(null), motion.toast);
    },
    text(): string {
      const now = asked();
      const item = now && items().find((item) => item.id === now.id);
      if (!now || !item || item.status === "ready") return "";
      return item.status === "failed" ? attachmentLabel(item) : now.said;
    },
  };
}

/** A picked picture at its size, zoomable, with Close. */
function Viewer(props: { uri: string; name: string; onClose: () => void }) {
  const src = signal<string | null>(null);
  const failed = signal(false);
  thumbnail(props.uri, VIEWER_PIXELS).then((url) => (url ? src.set(url) : failed.set(true)), () => failed.set(true));
  return (
    <View class="flex-1 bg-background pt-10">
      <View class="flex-row items-center px-3">
        <Text class="min-w-0 flex-1 text-body font-semibold line-clamp-1">{props.name}</Text>
        <Button hitSlop={2} testID="attachment-viewer-close" accessibilityLabel="Close" onPress={props.onClose} class="size-10 items-center justify-center rounded-full active:bg-accent">
          <Icon name="close" size={20} tone="ink" />
        </Button>
      </View>
      <View class="flex-1">
        <If when={src()} else={<If when={failed()} else={<View class="flex-1 items-center justify-center"><Spinner size={20} /></View>}><View class="flex-1 items-center justify-center px-6"><Text class="text-center text-sub text-muted-foreground">This picture can't be shown here.</Text></View></If>}><ZoomImage testID="attachment-viewer-image" src={src()!} name={props.name} /></If>
      </View>
    </View>
  );
}

/**
 * One file of a message being written, with no words about its state: what it is and how far it is are drawn. A picture
 * or a video is its own thumbnail (a video with a play mark); any other file is its kind's glyph and its name on one
 * line. Uploading: a ring that fills. Ready: nothing more. Failed: a retry mark, and a tap tries again. The × at its
 * corner takes it out, cancelling the upload. A screen reader hears the name and the state.
 */
export function AttachmentTile(props: {
  item: () => AttachmentQueueItem;
  uploads: AttachmentUploads;
  onWhy: (item: AttachmentQueueItem) => void;
  /** A tap on a picture; without it a tap on one does nothing. */
  onOpen?: () => void;
}) {
  const item = () => props.item();
  // Read once: a tile is one file for as long as it lives.
  const asset = item().asset;
  const name = asset.name;
  const type = { mimeType: asset.mimeType ?? undefined, name };
  const picture = isImageAttachment(type);
  const video = !picture && isVideoAttachment(type);
  const failed = () => item().status === "failed";
  const uploading = () => item().status === "uploading";
  const retries = () => failed() && item().asset.selectionRetryable !== false;
  const said = () => (uploading() ? buildAttachmentUploadPresentation(name, item().progress).accessibilityLabel : `${name}, ${attachmentLabel(item())}`);
  const opens = () => !failed() && picture && Boolean(props.onOpen);
  const press = () => {
    const now = item();
    if (now.status !== "failed") return props.onOpen?.();
    props.onWhy(now);
    if (now.asset.selectionRetryable !== false) props.uploads.retry(now.id);
  };
  return (
    // The label is the file and its state, for a screen reader and for the phone flows (scripts/flows/attach-sheet.sh).
    <View testID={`attachment-${item().id}`} accessibilityLabel={said()} class="pr-2 pt-2">
      <View testID={`attachment-state-${item().status}`}>
        <If when={picture || video} else={<FileFace name={name} mimeType={type.mimeType} item={item} />}>
          <MediaFace uri={asset.uri} name={name} video={video} item={item} />
        </If>
        {/* The whole tile is the press, under the ×: open a picture, or try a failed one again. */}
        <If when={failed() || opens()}><Button
            testID={`attachment-${item().id}-${retries() ? "retry" : failed() ? "why" : "open"}`}
            accessibilityLabel={retries() ? `Retry upload of ${name}` : failed() ? said() : `Open ${name}`}
            accessibilityHint={retries() ? attachmentLabel(item()) : failed() ? "Says why" : "Opens the picture"}
            onPress={press}
            class="absolute inset-0 rounded-2xl active:bg-black/10"
          /></If>
      </View>
      {/* A 20 pt circle in the tile's corner, 44 pt to the finger. */}
      <Button
        testID={`attachment-${item().id}-remove`}
        accessibilityLabel={uploading() ? buildAttachmentUploadPresentation(name, item().progress).cancelAccessibilityLabel : `Remove ${name}`}
        onPress={() => props.uploads.remove(item().id)}
        hitSlop={8}
        class="absolute right-0 top-0 size-7 items-end active:opacity-60"
      >
        <View class="mr-0.5 mt-0.5 size-5 items-center justify-center rounded-full border border-card bg-foreground">
          <Icon name="close" size={12} tone="surface" />
        </View>
      </Button>
    </View>
  );
}

/** A picture's or a video's square: itself, dimmed under its ring while it goes up and under the retry mark if it failed. */
function MediaFace(props: { uri: string; name: string; video: boolean; item: () => AttachmentQueueItem }) {
  const src = signal<string | null>(null);
  // The host reads a picture of what it decodes; a video it does not is a dark tile under the play mark.
  thumbnail(props.uri, TILE_PIXELS).then((url) => src.set(url), () => {});
  // On a desktop or in a browser a dropped or pasted video shows its first frame.
  const frame = props.video && platform.desktop ? appFileVideoUrl(props.uri) : null;
  const unready = () => props.item().status !== "ready";
  const failed = () => props.item().status === "failed";
  return (
    <View class={`size-16 items-center justify-center overflow-hidden rounded-2xl border border-border ${props.video && !src() ? "bg-black/80" : "bg-accent"}`}>
      <If when={src()} else={<If when={frame} else={<If when={!props.video}><Icon name="image" size={20} tone="soft" /></If>}>
          <Video src={frame!} paused muted class="absolute inset-0" accessibilityLabel={props.name} />
        </If>}>
        <Image testID={`attachment-${props.item().id}-thumbnail`} src={src()!} class="absolute inset-0" style={{ width: "100%", height: "100%", objectFit: "cover" }} accessibilityLabel={props.name} />
      </If>
      <If when={props.video && !unready()}><View testID="attachment-video-mark" class="size-7 items-center justify-center rounded-full bg-black/55">
          <Icon name="play" size={14} tone="onBlack" />
        </View></If>
      <If when={unready()}><View class="absolute inset-0 items-center justify-center bg-black/45">
          <If when={failed()} else={<UploadRing item={props.item} onPicture />}>
            <View class="size-8 items-center justify-center rounded-full bg-black/55"><Icon name="refresh" size={18} tone="onBlack" /></View>
          </If>
        </View></If>
    </View>
  );
}

/** Any other file: its kind's glyph, the ring round it while it goes up, and its name on one line. */
function FileFace(props: { name: string; mimeType?: string; item: () => AttachmentQueueItem }) {
  const failed = () => props.item().status === "failed";
  const going = () => props.item().status === "uploading" || props.item().status === "queued";
  return (
    <View class="h-16 max-w-[216px] flex-row items-center gap-2 rounded-2xl bg-accent pl-2 pr-4">
      <View class="size-10 items-center justify-center">
        <Icon name={failed() ? "refresh" : fileGlyph({ name: props.name, mimeType: props.mimeType })} size={going() ? 16 : 22} tone={failed() ? "sealInk" : "ink"} />
        <If when={going()}><View class="absolute inset-0 items-center justify-center"><UploadRing item={props.item} /></View></If>
      </View>
      <FileName name={props.name} class="text-sub font-medium text-foreground" />
    </View>
  );
}

/**
 * How far an upload is: a ring filling from twelve o'clock, an empty one while it waits its turn. With no fraction to
 * show (a size not known; a browser or a desktop, which counts nothing until the whole is sent) it turns instead.
 */
function UploadRing(props: { item: () => AttachmentQueueItem; onPicture?: boolean }) {
  const fraction = () => (props.item().status === "uploading" ? props.item().progress?.fraction ?? 0 : 0);
  const turns = () => props.item().status === "uploading" && !fraction();
  const now = () => Math.floor(fraction() * 100);
  return (
    <If when={turns()} else={<View testID="attachment-ring" role="progressbar" accessibilityLabel={props.item().status === "queued" ? "Waiting" : "Uploading"}
        accessibilityValue={props.item().status === "uploading" ? { min: 0, max: 100, now: now() } : undefined} style={{ width: RING, height: RING }}>
        <Canvas style={{ width: RING, height: RING }} draw={(cx, s) => {
          const r = (Math.min(s.width, s.height) - 3) / 2;
          if (r <= 0) return;
          cx.lineWidth = 3;
          cx.strokeStyle = props.onPicture ? withAlpha(color("onBlack"), 0.35) : color("track");
          cx.beginPath();
          cx.arc(s.width / 2, s.height / 2, r, 0, Math.PI * 2);
          cx.stroke();
          const done = fraction();
          if (done <= 0) return;
          cx.lineCap = "round";
          cx.strokeStyle = color(props.onPicture ? "onBlack" : "ink");
          cx.beginPath();
          cx.arc(s.width / 2, s.height / 2, r, -Math.PI / 2, -Math.PI / 2 + Math.PI * 2 * Math.min(1, done));
          cx.stroke();
        }} />
      </View>}>
      <Spinner size={RING} tone={props.onPicture ? "onBlack" : "ink"} label="Uploading" />
    </If>
  );
}
