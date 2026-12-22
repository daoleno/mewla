import { cleanup, effect, Image, signal, untracked, View } from "nsh";
import { Button } from "nsh/base";
import { motion } from "../../core/motion/tokens";
import { isDirectPicture } from "../../core/files/pictureSave";
import { pictureRetry } from "../../core/timeline/pictureRetry";
import { sentPictureBox, toolPictureBox } from "../../core/timeline/threadPictures";
import { Icon } from "../icons/Icon";
import { delayed, linkState, SlowLine } from "../kit/wait";
import { pictureMenu } from "./pictureActions";

/**
 * Reads a path on the computer as a data URL (`codex_asset` through the chat's Session). It resolves null
 * when the computer says it is no picture it can show, and throws when no answer came (offline, the link
 * dropped, timed out): that read is asked again.
 */
export type PictureLoader = (path: string, full?: boolean) => Promise<string | null>;

/**
 * A picture's source made showable, following `src` (a recycled row's next picture loads its own):
 * a web or data URL as it is, a path read through `load`. A read that did not answer is no failure
 * (SPEC §16.2): with the link down it waits for the link, with the link up it reads again after 1, 2, 4
 * and 8 s (core/timeline/pictureRetry.ts); only then, or when the computer says it is no picture, has it
 * `failed`. The link coming back reads again whatever was waiting or went unanswered. `retry` asks again at once.
 */
export function createPicture(src: () => string, load?: PictureLoader) {
  const url = signal<string | null>(null);
  const failed = signal(false);
  const attempt = signal(0);
  // A read waiting for the link, or one that failed because its reads went unanswered: the link back reads again.
  let linkBound = false;
  effect(() => {
    const source = src();
    attempt();
    let live = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let failures = 0;
    linkBound = false;
    failed.set(false);
    url.set(null);
    const read = (path: string, loader: PictureLoader) => {
      void loader(path).then(
        (found) => live && (found ? url.set(found) : failed.set(true)),
        () => {
          if (!live) return;
          const next = pictureRetry(++failures, untracked(linkState) === "up");
          if ("after" in next) timer = setTimeout(() => live && read(path, loader), next.after);
          else {
            linkBound = true;
            if ("fail" in next) failed.set(true);
          }
        },
      );
    };
    if (isDirectPicture(source)) url.set(source);
    else if (!load) failed.set(true);
    else read(source.replace(/^file:\/\//i, ""), load);
    cleanup(() => {
      live = false;
      clearTimeout(timer);
    });
  });
  effect(() => {
    if (linkState() === "up" && untracked(() => linkBound)) attempt.set(untracked(attempt) + 1);
  });
  return {
    url: () => url(),
    failed: () => failed(),
    /** A picture that loaded but would not draw. */
    fail: () => failed.set(true),
    retry: () => attempt.set(untracked(attempt) + 1),
  };
}

/** Where a picture sits outside a reply, which sets its frame (SPEC §1.7, §11): one sent alone, one of several sent, a tool call's. */
export type PictureFrame = "sent" | "sent-tile" | "tool";


/** Known natural dimensions of sent pictures by source: a remount (pending → echo, recycled row) draws at its shape at once. */
const sentSizes = new Map<string, { width: number; height: number }>();
/** Whether a tool call's picture is tall, by source: a redraw (a recycled row, the thread again) is at its shape at once. */
const toolTall = new Map<string, boolean>();

/**
 * A picture in a chat (SPEC §1.7): a reply's (the default: the text's width, 4:3), a sent one (by its shape, `sentPictureBox`), or a
 * tool call's thumbnail (96 × 170 tall, 200 × 125 wide, by the picture). A tap opens the viewer
 * (`onOpen`); a hold offers Save and Share of the original (pictureMenu). While it reads, its frame is a placeholder block (`ph`, SPEC §16.2 pattern 3); one that failed
 * to load (see createPicture) keeps its frame with a refresh glyph, and a tap loads it again.
 */
export function ChatImage(props: { src: string; alt?: string; load?: PictureLoader; frame?: PictureFrame; width?: () => number; onOpen?: () => void; onResize?: () => void; /** Makes a comic of it (Brain's thread, comics on). */ onComic?: () => void }) {
  const picture = createPicture(() => props.src, props.load);
  const tall = signal<boolean | undefined>(props.frame === "tool" ? toolTall.get(props.src) : undefined);
  const natural = signal<{ width: number; height: number } | null>(props.frame === "sent" ? sentSizes.get(props.src) ?? null : null);
  // A recycled row's next picture has a shape of its own.
  effect(() => {
    natural.set(props.frame === "sent" ? sentSizes.get(props.src) ?? null : null);
  });
  const box = () => {
    if (props.frame === "sent") return sentPictureBox(natural());
    if (props.frame === "sent-tile") return { width: 120, height: 120 };
    if (props.frame === "tool") return toolPictureBox(tall());
    // A text view sizes what renderImage gives it to its content, so the picture's 100% alone came out
    // 0 wide (as K9's SKILL.md pictures): it takes the text's width, measured by the page.
    return { width: props.width?.() || undefined, aspectRatio: 4 / 3 };
  };
  const label = () => props.alt || "Picture";
  // Still reading at `wait.slow`: the slow line runs along the top of the picture's box (SPEC §16.2 pattern 6).
  const slow = delayed(() => !picture.url() && !picture.failed(), motion.wait.slow);
  return (
    // A sent or tool picture is a radius-16 thumbnail on the canvas (FIDELITY-AUDIT item 18): no padding round it;
    // only a picture still loading or failed shows a quiet tint in its frame. A sent one has a hairline edge: a
    // screenshot of this chat on the canvas otherwise reads as the chat itself, drawn again small (owner 12-05).
    <View testID="chat-image" class={`overflow-hidden ${props.frame ? "rounded-2xl" : "my-1 rounded-xl"} ${props.frame?.startsWith("sent") ? "border border-border" : ""}`} style={box()}>
      <If when={picture.failed()} else={<If when={picture.url()} else={<View testID="chat-image-loading" class="h-full w-full bg-ph"><SlowLine on={slow()} testID="chat-image-slow" /></View>}><View testID="chat-image-open" role="button" accessible accessibilityLabel={label()} onPress={() => props.onOpen?.()}
          onLongPress={() => void pictureMenu({ src: props.src, alt: props.alt }, props.load, untracked(() => props.onComic))} class="h-full w-full p-0 active:opacity-80">
          <Image src={picture.url()!} accessibilityLabel={label()} onError={picture.fail}
            onLoad={({ size }) => {
              if (props.frame === "tool" && size.width > 0 && size.height > 0) {
                if (toolTall.size >= 200) toolTall.delete(toolTall.keys().next().value!);
                toolTall.set(props.src, size.height > size.width);
                tall.set(size.height > size.width);
              }
              if (props.frame === "sent" && size.width > 0 && size.height > 0) {
                const before = sentPictureBox(untracked(natural));
                const next = { width: size.width, height: size.height };
                if (sentSizes.size >= 200) sentSizes.delete(sentSizes.keys().next().value!);
                sentSizes.set(props.src, next);
                natural.set(next);
                if (sentPictureBox(next).height !== before.height) props.onResize?.();
              } else {
                natural.set({ width: size.width, height: size.height });
              }
            }}
            style={{ width: "100%", height: "100%", objectFit: props.frame ? "cover" : "contain" }} />
        </View></If>}><Button testID="chat-image-retry" accessibilityLabel={`Load ${label()} again`} onPress={picture.retry} class="h-full w-full items-center justify-center bg-accent p-0 active:opacity-70">
          <Icon name="refresh" size={22} />
        </Button></If>
    </View>
  );
}
