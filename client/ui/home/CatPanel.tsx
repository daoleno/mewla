import { cleanup, createMotion, effect, platform, reduceMotion, signal, untracked, View, windowSize } from "nsh";
import { createNavStack, NavStack } from "nsh/base";
import { BackHandler } from "nsh/mobile";
import { motion } from "../../core/motion/tokens";
import { ComputerPage } from "../computer/ComputerPage";
import { curve } from "../kit/moves";
import { catOpen, homeShown, pageNav } from "../shell/nav";
import { PageStack } from "../shell/NavPage";
import { createSideDismiss } from "./SideDismiss";

/** Android's Back while the panel lives; a browser has its own back (NSH's web runtime has no `BackHandler.on`), and the panel's own Back closes it there. */
function onAndroidBack(listener: () => boolean): void {
  if (platform.os === "web") return;
  cleanup(BackHandler.on("press", listener));
}

/**
 * The cat's page on a phone (owner 12-17, round 2): the computer page comes in from the left, where the cat is, as a
 * finger moving right on Brain's thread (the native apps) or a tap on the cat (a phone's browser too) brings it, and goes back there (a finger moving left,
 * Android's Back, its own Back). It is Home's own overlay, like the tray: a page of its own stack, so the pages it
 * opens (Settings, Screen, Pair…) push on the shell's stack over Brain, and Back from them lands on it again.
 */
export function CatPanel(props: { onSwitchExecutor: () => void }) {
  const opened = catOpen;
  // Back closes it only while home is the page shown: a pushed page's Back is its stack's. A browser has its own back (NSH's
  // web runtime has no `BackHandler.on`): the panel's Back closes it there.
  onAndroidBack(() => {
    if (!untracked(opened) || !untracked(homeShown)) return false;
    opened.set(false);
    return true;
  });
  const shown = signal(untracked(opened));
  const leaving = signal(false);
  effect(() => {
    const open = opened();
    untracked(() => {
      if (open) {
        leaving.set(false);
        shown.set(true);
      } else if (shown()) {
        if (reduceMotion()) shown.set(false);
        else leaving.set(true);
      }
    });
  });
  const gone = () => {
    if (untracked(opened)) return;
    leaving.set(false);
    shown.set(false);
  };
  return <><If when={shown()}><View testID="cat-overlay" class="absolute inset-0" style={{ pointerEvents: leaving() ? "none" : "auto" }}>
    <CatPage onSwitchExecutor={props.onSwitchExecutor} leaving={leaving} onGone={gone} />
  </View></If></>;
}

function CatPage(props: { onSwitchExecutor: () => void; leaving: () => boolean; onGone: () => void }) {
  const close = () => catOpen.set(false);
  const across = () => windowSize().width;
  const dismiss = createSideDismiss({ from: "left", onClose: close });
  const slide = createMotion({ enter: { keyframes: { translateX: [-untracked(across), 0] }, spring: motion.spring } });
  // Opened again while it goes: it comes back from where it is (a touch interrupts, never restarts, SPEC §16.3).
  let went = false;
  effect(() => {
    const going = props.leaving();
    untracked(() => {
      if (going) {
        went = true;
        void slide.play({ keyframes: { translateX: [0, -across()] }, duration: motion.dur.base, easing: curve("exit") }).then(({ finished }) => finished && props.onGone());
      } else if (went) {
        went = false;
        dismiss.rest();
        void slide.play({ keyframes: { translateX: [-across(), 0] }, spring: motion.spring });
      }
    });
  });
  // The page's own stack: one page, whose Back is this panel's way out.
  const stack = createNavStack<{ name: "computer" }>([{ name: "computer" }]);
  return (
    <View testID="cat-panel" class="absolute inset-0 bg-background" style={{ transform: [...slide.transform, { translateX: dismiss.offset }] }}>
      <dismiss.Pan testID="cat-pan">
        <PageStack.Provider value={{ canGoBack: () => true, back: close }}>
          <NavStack state={stack} style={{ flex: 1 }}>{() => <ComputerPage nav={pageNav} onSwitchExecutor={props.onSwitchExecutor} />}</NavStack>
        </PageStack.Provider>
      </dismiss.Pan>
    </View>
  );
}
