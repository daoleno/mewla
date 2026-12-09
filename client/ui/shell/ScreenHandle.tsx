import { keymap, PanResponder, untracked, View, type ViewRef } from "nsh";
import { SCREEN_SLOT, screenShareOf, stripMost, stripWidth } from "../../core/screen/dock";
import { rightPaneHeight, stackWidth } from "./layout";
import { keepScreenShare, keepScreenWidth, screenShare, screenSlot, screenWidth } from "./screenSlot";

/**
 * The line between an agent's screen and what it stands beside (core/screen/dock.ts): left of the strip (`x`), or
 * above the screen below a preview (`y`). Drag it, or step it by 16 with the arrow keys while it has the focus (or a
 * screen reader's increment and decrement), to give the screen more or less room; a double click or double tap gives
 * it the default again. What it is moved to is kept on this device. Pointer and touch alike, as the preview's handle.
 */
export function ScreenHandle(props: { axis: "x" | "y" }) {
  const strip = props.axis === "x";
  /** The screen's size along the handle's axis now: the strip's width, or the height below the preview. */
  const size = () => {
    const slot = screenSlot();
    if (!slot) return 0;
    return slot.kind === "strip" ? slot.width : slot.height;
  };
  /** The screen made `value` points wide or tall, held to what the slot allows: shown, and kept when `keep`. */
  const resize = (value: number, keep: boolean) => {
    if (strip) {
      const width = stripWidth(untracked(stackWidth), value);
      return keep ? keepScreenWidth(width) : screenWidth.set(width);
    }
    const share = screenShareOf(untracked(rightPaneHeight), value);
    return keep ? keepScreenShare(share) : screenShare.set(share);
  };
  const reset = () => (strip ? keepScreenWidth(null) : keepScreenShare(SCREEN_SLOT.share));
  // The screen is right of or below the line: moving it left or up gives the screen more.
  const grown = (start: number, dx: number, dy: number) => start - (strip ? dx : dy);
  let start = 0;
  let lastTap = 0;
  let node: ViewRef | null = null;
  const drag = PanResponder.create({
    onStartShouldSetPanResponder: () => true,
    onPanResponderTerminationRequest: () => false,
    onPanResponderGrant: () => {
      start = untracked(size);
      node?.focus();
    },
    onPanResponderMove: (_e, g) => resize(grown(start, g.dx, g.dy), false),
    onPanResponderRelease: (_e, g) => {
      if (Math.abs(g.dx) < 3 && Math.abs(g.dy) < 3) {
        const now = Date.now();
        if (now - lastTap < 400) {
          lastTap = 0;
          return reset();
        }
        lastTap = now;
      }
      resize(grown(start, g.dx, g.dy), true);
    },
    onPanResponderTerminate: () => resize(untracked(size), true),
  });
  const step = (more: 1 | -1) => resize(untracked(size) + more * SCREEN_SLOT.step, true);
  const bindArrows = () => keymap.bind(strip ? { left: () => step(1), right: () => step(-1) } : { up: () => step(1), down: () => step(-1) });
  let unbind: (() => void) | null = null;
  const range = () => (strip
    ? { min: SCREEN_SLOT.stripMin, max: Math.max(SCREEN_SLOT.stripMin, stripMost(stackWidth())) }
    : { min: SCREEN_SLOT.belowMin, max: Math.max(SCREEN_SLOT.belowMin, rightPaneHeight() - SCREEN_SLOT.handle - SCREEN_SLOT.previewMin) });
  return (
    <View {...drag.panHandlers} ref={(ref) => void (node = ref)} testID={strip ? "screen-handle-x" : "screen-handle-y"} role="adjustable" accessibilityLabel="Resize the screen" focusable
      accessibilityValue={{ ...range(), now: Math.round(size()) }}
      accessibilityActions={[{ name: "increment" }, { name: "decrement" }]}
      onAccessibilityAction={(e) => (e.actionName === "increment" ? step(1) : e.actionName === "decrement" ? step(-1) : undefined)}
      onPress={(e) => {
        if (e.clickCount === 2) reset();
      }}
      onFocus={() => {
        unbind?.();
        unbind = bindArrows();
      }}
      onBlur={() => {
        unbind?.();
        unbind = null;
      }}
      class={`group items-center justify-center bg-background focus-visible:bg-accent ${strip ? "h-full" : "w-full"}`}
      style={strip ? { width: SCREEN_SLOT.handle, cursor: "col-resize" } : { height: SCREEN_SLOT.handle, cursor: "row-resize" }}>
      <View class={`bg-border group-hover:bg-ring ${strip ? "h-full w-px" : "h-px w-full"}`} />
    </View>
  );
}
