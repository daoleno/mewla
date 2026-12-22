import { cleanup, effect, Image, lifecycle, signal, untracked, View } from "nsh";
import { Button } from "nsh/base";
import { NEAR_STALL_MS, NEAR_WHOLE_MS, nearFirst, nextTry, pictureAddress, PICTURE_STALL_MS, restNear, type PictureState } from "../../../core/friends/picture";
import { motion } from "../../../core/motion/tokens";
import { platform } from "../../../core/platform";
import { Icon } from "../../kit/Icon";
import { delayed, SlowLine } from "../../kit/wait";

/** How long the preview stays under a picture that arrived: Android fades the picture in over 300 ms. */
const PREVIEW_AFTER_MS = 400;

/**
 * A picture of a post, filling its frame, that always shows where it stands: its tiny preview (or a placeholder
 * block) while it loads, with the slow line once that takes long; then the picture; or, when its tries are
 * used up (core/friends/picture.ts), a refresh glyph that a tap answers. Back in the app, one that was still
 * loading or had failed starts again: its connection may not have outlived the time away. One with a `fallback`
 * is read at `src` first, a copy near the reader, and from there on at the other address. A `poster` lies under a
 * video's Play, which is what a tap means there: one that failed leaves its preview and asks for nothing.
 */
export function FriendsPicture(props: { src: string; fallback?: string; preview?: string; label?: string; poster?: boolean }) {
  const state = signal<PictureState>("loading");
  const attempt = signal(0);
  const under = signal(true);
  let failures = 0;
  let near = false;
  let started = 0;
  let timer: ReturnType<typeof setTimeout> | undefined;
  // A browser reports no progress, so there a slow picture cannot be told from a stopped one.
  const tellsProgress = platform().os !== "web";

  const after = (ms: number, run: () => void) => {
    clearTimeout(timer);
    timer = setTimeout(run, ms);
  };
  const start = () => {
    state.set("loading");
    under.set(true);
    attempt.set(untracked(attempt) + 1);
    started = Date.now();
    watch();
  };
  const watch = () => {
    clearTimeout(timer);
    if (near) after(Math.max(0, Math.min(tellsProgress ? NEAR_STALL_MS : NEAR_WHOLE_MS, started + NEAR_WHOLE_MS - Date.now())), tooSlow);
    else if (tellsProgress) after(PICTURE_STALL_MS, failed);
  };
  const tooSlow = () => {
    restNear(props.src);
    failed();
  };
  const failed = () => {
    if (untracked(state) !== "loading") return;
    if (near) {
      near = false;
      start();
      return;
    }
    const wait = nextTry(++failures);
    if (wait === null) {
      clearTimeout(timer);
      state.set("failed");
    } else after(wait, start);
  };
  const again = () => {
    failures = 0;
    near = nearFirst({ url: props.src, fallback: props.fallback });
    start();
  };

  // A recycled row's next picture is a new one.
  effect(() => {
    void props.src;
    untracked(again);
  });
  // Inactive is no time away: a desktop window without the focus, a phone's notification shade. Its tries go on.
  let away = false;
  effect(() => {
    const background = lifecycle() === "background";
    untracked(() => {
      if (state() !== "shown") {
        if (background) clearTimeout(timer);
        else if (away) again();
      }
      away = background;
    });
  });
  cleanup(() => clearTimeout(timer));

  const slow = delayed(() => state() === "loading", motion.wait.slow);
  // Each try is an image of its own: the one before is taken away, and its connection with it.
  const picture = (n: number) => (
    <Image
      src={pictureAddress(near ? props.src : props.fallback ?? props.src, n, platform().os)}
      class="absolute inset-0"
      style={{ objectFit: "cover" }}
      accessibilityLabel={props.label}
      onProgress={() => n === attempt() && state() === "loading" && watch()}
      onLoad={() => {
        if (n !== attempt()) return;
        state.set("shown");
        after(PREVIEW_AFTER_MS, () => under.set(false));
      }}
      onError={() => n === attempt() && failed()}
    />
  );
  return (
    <View class="absolute inset-0 overflow-hidden">
      <If when={under()}><View testID={state() === "loading" ? "friends-picture-loading" : undefined} class="absolute inset-0 bg-ph">
        <If when={props.preview}>{(preview) => <Image src={preview()} class="absolute inset-0" style={{ objectFit: "cover" }} fadeDuration={0} accessibilityElementsHidden />}</If>
      </View></If>
      <If when={state() !== "failed"} else={<If when={!props.poster}><Button testID="friends-picture-retry" accessibilityLabel={`Load ${props.label ?? "the picture"} again`} onPress={again} class="absolute inset-0 items-center justify-center p-0 active:opacity-70">
          <View class="size-11 items-center justify-center rounded-full bg-primary/70"><Icon name="refresh" size={22} tone="canvas" /></View>
        </Button></If>}>{((n) => untracked(() => picture(n)))(attempt())}</If>
      <SlowLine on={slow()} testID="friends-picture-slow" />
    </View>
  );
}
