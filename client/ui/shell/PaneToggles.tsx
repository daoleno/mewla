import { computed, effect, keymap, platform, signal, Text, untracked, View, type ViewRef } from "nsh";
import { DevBadge } from "../mac/DevBadge";
import { Button, Tooltip } from "nsh/base";
import { headerEdge, leftToggleX, paneKey, paneToggleY, paneToggleLabel, type PaneSide } from "../../core/shell/panes";
import { isMacApp } from "../mac/app";
import { Icon } from "../kit/Icon";
import { afterLights, STRIP, stripCorner } from "../../core/mac/strip";
import { macLightsRow } from "../mac/local";
import { windowZoom } from "../mac/zoom";
import { tray } from "../tray/state";
import { floatWidth, inspectorFloats, leftShown, MAC_RAIL_WIDTH, macRail, paneWidth, previewWidths, stackWidth, usableWidth } from "./layout";
import { besideShown, shown } from "./nav";
import { focusToggle, paneState, rightHolds, toggleFocused, togglePane, toolbarHeight } from "./panes";
import { shortcutHint } from "./ShortcutKey";
import { screenAsking, screenSlot, screenTucked } from "./screenSlot";
import { SCREEN_SLOT } from "../../core/screen/dock";

/** Where a row starts after the Mac's traffic lights, from the window's left edge (core/mac/strip.ts `afterLights`). */
const pastLights = () => afterLights(windowZoom());

/**
 * The toggle's size and its margin from the window's edge: on the Mac a control of the strip (core/mac/strip.ts, client/
 * DESIGN.md "The strip"), its well in the corner as far from the window's side as from its top, a group of its own (the
 * strip's gap between groups before it); else a 36, 12 from the edge.
 */
const MAC = platform.os === "macos";
const SIZE = MAC ? STRIP.well : 36;
const ICON = MAC ? 16 : 20;
const MARGIN = MAC ? stripCorner() : 12;
const GAP = MAC ? STRIP.group : undefined;

/**
 * A test copy's mark (mac/DevBadge.tsx) stands in the strip after the left toggle (after the lights while there is no
 * toggle, a window under 1024), whatever the panes show; its width as laid out, which a header it reaches gives way to.
 */
const devMarkWidth = signal(0);
const devMarkX = computed(() => pastLights() + (paneState().leftToggle ? SIZE + (GAP ?? 8) : 0));

/** The left pane is hidden and its toggle stands in the main stack's header (with the traffic lights, on a Mac window). */
const leftInHeader = computed(() => paneState().leftToggle && !leftShown());
/** The right toggle stands in the header of the main stack: the right column is hidden. */
const rightInMain = computed(() => paneState().rightToggle && !paneState().right);

/**
 * The room the toggles drawn over the top of a stack take from its edges (core/shell/panes.ts `headerEdge`): the main
 * stack has the left toggle while the left pane is hidden, and the right toggle while the right column is hidden; the
 * beside pane has the right toggle while it shows.
 */
export function paneHeaderEdges(stack: "main" | "beside"): { left: number; right: number } {
  const left = stack === "main" && leftInHeader();
  const right = stack === "main" ? rightInMain() : paneState().rightToggle && paneState().right && rightHolds() === "preview";
  const lights = macLightsRow() > 0;
  const zoom = windowZoom();
  const edge = (l: boolean, r: boolean) => Math.max(headerEdge({ left: l, right: false, lights, zoom, size: SIZE, margin: MARGIN, gap: GAP }), headerEdge({ left: false, right: r, lights, zoom, size: SIZE, margin: MARGIN, gap: GAP }));
  // The Mac's rail with no left toggle (a window under 1024): the traffic lights still reach past the rail into the
  // main stack's top bar, so its row starts after them, where the one-column header starts.
  const pastRail = stack === "main" && lights && !left && macRail() ? pastLights() : 0;
  // The test copy's mark after them, while the left pane does not hold it.
  const pastMark = stack === "main" && lights && devMarkWidth() > 0 && !leftShown() ? devMarkX() + devMarkWidth() + (GAP ?? 8) : 0;
  return { left: Math.max(edge(left, false), pastRail, pastMark), right: edge(false, right) };
}

/** What an agent's screen in its strip (beside the thread, no preview) takes from the main stack: its handle and its width. */
function screenStripRoom(): number {
  const slot = screenSlot();
  return slot?.kind === "strip" ? SCREEN_SLOT.handle + slot.width : 0;
}

/**
 * What a header's row adds at each end so the toggles stay clear of it. The row is a column of `column` (null: the
 * stack's whole width) centred in the stack, with `pad` around it: outside the column (a page's header, whose bar
 * pads the column) or inside it (Brain's, which sits in the thread's column). Nothing while the column's margins
 * already clear them, so a centred row stays over its content; only where it reaches a toggle does it give way.
 */
export function paneRowInsets(stack: "main" | "beside", column: number | null, pad: { left: number; right: number; inside: boolean }): { left: number; right: number } {
  const room = paneHeaderEdges(stack);
  if (room.left === 0 && room.right === 0) return room;
  // The floating inspector leaves the thread the whole pane; the Mac's rail stands between the window's edge and the stack.
  const width = stack === "main" ? (besideShown() && !inspectorFloats() ? previewWidths().thread : stackWidth() - screenStripRoom()) : inspectorFloats() ? floatWidth() : previewWidths().preview;
  const outer = pad.inside ? 0 : pad.left + pad.right;
  const margin = column === null ? 0 : Math.max(0, (width - outer - column) / 2);
  const rail = stack === "main" && macRail() ? MAC_RAIL_WIDTH : 0;
  const at = { left: margin + pad.left + rail, right: margin + pad.right };
  return { left: Math.max(0, room.left - at.left), right: Math.max(0, room.right - at.right) };
}

/** The room the left pane's header leaves at its end for the toggle (a desktop browser, a Mac's full screen: no traffic lights). */
export function paneHeaderToggleRoom(): number {
  return paneState().leftToggle && leftShown() && macLightsRow() === 0 ? MARGIN + SIZE : 0;
}

/**
 * Where each toggle stands in the window, the same whether its pane shows or not (core/shell/panes.ts `paneToggleY`):
 * the left one after the traffic lights on a Mac window, else at the left pane header's far end, and at the window's left edge once the pane is hidden; the right one at the window's right edge. Both on the top bar's centre line.
 */
const toggleY = () => paneToggleY({ lightsRow: macLightsRow(), toolbar: toolbarHeight(), size: SIZE });
// Shown on a browser (or in the Mac's full screen) it stands at the pane header's far end, MARGIN from the pane's edge; the
// pane hidden, at the window's left edge, in the main stack's header. On a Mac window it is after the lights either way.
const leftFrame = computed(() => ({ x: macLightsRow() === 0 && leftShown() ? paneWidth() - MARGIN - SIZE : leftToggleX(macLightsRow() > 0, MARGIN, windowZoom()), y: toggleY() }));
const rightFrame = computed(() => ({ x: usableWidth() - MARGIN - SIZE, y: toggleY() }));

/** Something waits for the person while the left pane is hidden: its toggle carries the seal dot, as the tray's count would. */
const leftNeeds = computed(() => leftInHeader() && tray().needs.length > 0);
/** A screen tucked in the hidden right column asks for the person: its toggle carries the dot (the column stays hidden). */
const rightNeeds = computed(() => rightInMain() && screenTucked() && screenAsking());

/** Over Screen's black header, the toggle is drawn in white. */
const onBlack = computed(() => leftInHeader() && (shown().at(-1) as { name?: string } | undefined)?.name === "screen");

function PaneToggle(props: { side: PaneSide; frame: () => { x: number; y: number } }) {
  let node: ViewRef | null = null;
  const hidden = () => (props.side === "left" ? !leftShown() : !paneState().right);
  const label = () => paneToggleLabel(props.side, hidden(), isMacApp());
  const keys = shortcutHint(keymap.label(paneKey(props.side, isMacApp())));
  const dot = () => (props.side === "left" ? leftNeeds() : rightNeeds());
  // Its pane went with the focus in it, or the toggle moved (between the pane and a header): the focus comes here.
  effect(() => {
    if (focusToggle() !== props.side) return;
    untracked(() => {
      focusToggle.set(null);
      setTimeout(() => node?.focus(), 0);
    });
  });
  const black = () => onBlack() && props.side === "left";
  return (
    // Placed over the window; the frame around the button hears the focus come and go (a Button has no onFocus).
    <View class="absolute" style={{ left: props.frame().x, top: props.frame().y, width: SIZE, height: SIZE, zIndex: 20 }}
      onFocusIn={() => toggleFocused[props.side].set(true)} onFocusOut={() => toggleFocused[props.side].set(false)}>
      <Button ref={(ref) => void (node = ref)} testID={`pane-toggle-${props.side}`} accessibilityLabel={dot() ? `${label()}, something needs you` : label()}
        accessibilityState={{ expanded: !hidden() }}
        tooltip={<Tooltip class="rounded-md border border-border bg-popover px-2 py-1 shadow-float"><Text class="text-caption text-foreground">{`${label()}  ${keys}`}</Text></Tooltip>}
        onPress={() => togglePane(props.side)}
        class={`group size-full items-center justify-center ${MAC ? "rounded-md" : "rounded-full"} ${black() ? "hover:bg-white/15 active:bg-white/25" : "hover:bg-accent active:bg-accent"} focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2`}>
        <Icon name={props.side === "left" ? "sidebar-left" : "sidebar-right"} size={ICON} tone={black() ? "onBlack" : hidden() && !MAC ? "ink" : "soft"} />
        <If when={dot()}><View testID={`pane-toggle-${props.side}-dot`} class={`absolute rounded-full bg-seal ${MAC ? "right-0.5 top-0.5 size-1.5" : "right-1 top-1 size-2"}`} /></If>
      </Button>
    </View>
  );
}

/**
 * The two pane toggles (client/DESIGN.md "The wide layout", Hiding the panes), drawn once over the window so each
 * stays where it is while its pane comes and goes and keeps the keyboard focus: the left one after the Mac's traffic
 * lights (at the left pane header's far end on a browser, the window's left edge once it is hidden), the right one at the window's top right. Only on a desktop
 * window or a desktop browser in the wide layout, and the right one only while the right column has something.
 */
export function PaneToggles() {
  return (
    <>
      {/* Mewla Dev's mark, on the strip's middle line after the left toggle (the window's, not a pane's: it never moves with them). */}
      <If when={isMacApp() && macLightsRow() > 0}>
        <View testID="dev-mark" class="absolute justify-center" style={{ left: devMarkX(), top: 0, height: macLightsRow(), zIndex: 20 }}>
          <DevBadge onWidth={(width) => devMarkWidth.set(width)} />
        </View>
      </If>
      <If when={paneState().leftToggle}><PaneToggle side="left" frame={leftFrame} /></If>
      <If when={paneState().rightToggle}><PaneToggle side="right" frame={rightFrame} /></If>
    </>
  );
}
