import { cleanup, colorScheme, effect, keymap, signal, Text, untracked, View } from "nsh";
import { Button } from "nsh/base";
import { createNavStack, NavStack } from "nsh/base";
import { currentWindow, displays, Window } from "nsh/desktop";
import { PERCH as FRAME, perchOrigin } from "../../core/mac/menuBar";
import { PERCH_EDGE, PERCH_RIM } from "../../core/mac/materials";
import { HomeCat } from "../home/Cat";
import { DensityContext } from "../kit/density";
import { zoomedFrame } from "../../core/mac/zoom";
import { windowZoom } from "./zoom";
import { Icon } from "../kit/Icon";
import { MaterialTint } from "./materials";
import { StateControl } from "../tray/StateControl";
import { Home } from "../home/Home";
import { personHere } from "../person";
import { brainChat, current } from "../session";
import { showMainWindow } from "./local";
import { goHome, openPage, shown } from "../shell/nav";
import { newSessionOpen } from "../screens/NewSession";
import { dropGlance, glanceNow, quickRun, stopBrainOnScreen } from "./glance";

/** The perch's id among the app's windows (DESIGN-MAC.md §2.2). */
export const PERCH = "perch";
/** The window: the panel and, above it, the pet's overhang. */
const SIZE = { width: FRAME.width, height: FRAME.height + FRAME.overhang };
const MIN_SIZE = { width: FRAME.minWidth, height: FRAME.minHeight + FRAME.overhang };

type Bounds = { origin: { x: number; y: number }; size: { width: number; height: number } };

/** Where the menu bar item was last clicked: the perch opens under it (the shortcut gives no item frame). */
let lastItem: Bounds | null = null;

/**
 * Detached (DESIGN-MAC.md §2.2): dragged away from the menu bar by its header, or Window › Detach Quick Chat, the
 * perch stays as a floating window (on top, on every Space) until closed, with × in ⤢'s place.
 */
export const perchDetached = signal(false);

export function detachPerch(): void {
  const perch = untracked(() => Window.get(PERCH));
  if (!perch || untracked(perchDetached)) return;
  perchDetached.set(true);
  perch.set({ closeOnBlur: false });
}

/** ⌘O and ⤢: the window on Brain's thread, where the perch was (one thread, one draft); the perch closes. */
export function openInWindow(): void {
  goHome();
  toWindow();
}

/** The window in front, on whatever it shows now (a page the perch opened there); the perch closes. */
function toWindow(): void {
  untracked(() => Window.get(PERCH))?.close();
  showMainWindow();
}

/**
 * The perch's tray: its own, opened by its header's state control ("2 need you"), so the window's (its overlay under
 * 1024 pt) stays as it was.
 */
export const perchTrayOpen = signal(false);

/** A page opened in the window: anything over Brain's home, on the stack or beside it. */
const opensPage = (routes: readonly { name: string }[]) => routes.some((route) => route.name !== "home");

/** The perch's header (50, the popover material, a hairline under it): "Brain" and the computer, the state control, ⤢. */
function PerchHeader() {
  return (
    <View testID="perch-header" class="flex-row items-center border-b-[0.5px] border-border" style={{ height: FRAME.header, paddingLeft: 60, paddingRight: 10, gap: 8 }}
      macos={{ backdrop: { material: "popover", blending: "behindWindow" } }} desktop={{ windowDrag: true }}>
      {/* The material blurs; this tint gives it the popover's colour (bare, it read as a grey bar). */}
      <MaterialTint material="popover" />
      <View class="min-w-0 shrink flex-row items-baseline">
        <Text role="header" class="text-mac-body font-semibold text-foreground">Brain</Text>
        <If when={current()?.name}><Text testID="perch-computer" class="shrink text-mac-sub text-muted-foreground line-clamp-1" style={{ marginLeft: 6 }}>{current()!.name}</Text></If>
      </View>
      <View class="flex-1" />
      {/* The words with their dot, no pill (as in the phone's capsule header). */}
      <StateControl capsule={{ short: () => false }} opened={perchTrayOpen} onPairAgain={() => { openInWindow(); openPage({ name: "computer" }, { name: "pair" }); }} />
      <If when={perchDetached()} else={<Button testID="perch-open-window" accessibilityLabel="Open in window" onPress={openInWindow}
          class="items-center justify-center rounded-md hover:bg-accent active:bg-accent" style={{ width: 26, height: 26 }}>
          <Icon name="expand" size={16} tone="ink" />
        </Button>}><Button testID="perch-close" accessibilityLabel="Close" onPress={() => untracked(() => Window.get(PERCH))?.close()}
          class="items-center justify-center rounded-md hover:bg-accent active:bg-accent" style={{ width: 26, height: 26 }}>
          <Icon name="close" size={16} tone="ink" />
        </Button></If>
    </View>
  );
}

/**
 * Quick Chat while Brain is on the person's screen (⌥Space during a run, DIRECTIONS A · Glance): Stop first, the
 * default button (⏎), with what Brain works on; the chat a press away. The run ending brings the chat back.
 */
function RunPanel(props: { onChat: () => void }) {
  const stopping = signal(false);
  const stop = () => {
    if (untracked(stopping) || !untracked(quickRun)) return;
    stopping.set(true);
    void stopBrainOnScreen().catch((error) => console.warn("stop:", error)).finally(() => stopping.set(false));
  };
  keymap.bind({ enter: stop });
  return (
    <View testID="perch-run" class="flex-1">
      <PerchHeader />
      <View class="flex-1 items-center justify-center" style={{ gap: 10, paddingLeft: 28, paddingRight: 28, paddingBottom: 24 }}>
        <Text role="header" class="text-sub font-semibold text-foreground">Brain is on your screen</Text>
        <If when={quickRun()?.task}>
          <Text testID="perch-run-task" class="text-mac-row text-muted-foreground text-center line-clamp-2">{quickRun()?.task ?? ""}</Text>
        </If>
        <Button testID="perch-run-stop" accessibilityLabel="Stop Brain on your screen" disabled={stopping()} onPress={stop}
          class="flex-row items-center justify-center rounded-full bg-primary active:opacity-80" style={{ height: 36, paddingLeft: 18, paddingRight: 16, gap: 8, marginTop: 8 }}>
          <View class="bg-primary-foreground" style={{ width: 10, height: 10, borderRadius: 2 }} />
          <Text class="text-mac-body font-semibold text-primary-foreground">Stop</Text>
          <Text class="text-mac-row text-primary-foreground" style={{ opacity: 0.7 }}>⏎</Text>
        </Button>
        <Button testID="perch-run-chat" onPress={props.onChat} class="items-center justify-center rounded-md hover:bg-accent active:bg-accent" style={{ height: 28, paddingLeft: 10, paddingRight: 10 }}>
          <Text class="text-mac-row text-muted-foreground">Show chat</Text>
        </Button>
      </View>
    </View>
  );
}

/**
 * The perch (DESIGN-MAC.md §2.2): the phone's Brain home in a panel under the menu bar cat, with its own header, the
 * end of the thread and the composer, and the person's pet perched on its top edge. The window is transparent: the
 * panel draws the Mac's edge and rim, the system its shadow. Esc closes the tray when it is open, else the perch; a
 * click outside closes it.
 */
function Perch() {
  const stack = createNavStack<{ name: "home" }>([{ name: "home" }]);
  const self = currentWindow();
  // A perch opens under the cat; moved more than a few points by its header, it is detached.
  perchDetached.set(false);
  let opened: { x: number; y: number } | null = null;
  effect(() => {
    const at = currentWindow().state()?.bounds.origin;
    if (!at) return;
    if (!opened) return void (opened = at);
    if (Math.abs(at.x - opened.x) + Math.abs(at.y - opened.y) > 8) untracked(detachPerch);
  });
  // Zoomed while it is open, the panel takes the zoom's size where it stands, as large to its layout as before.
  let drawnAt = untracked(windowZoom);
  effect(() => {
    const zoom = windowZoom();
    untracked(() => {
      const size = self.state()?.bounds.size;
      if (zoom === drawnAt || !size) return;
      const now = { width: size.width / drawnAt, height: size.height / drawnAt };
      drawnAt = zoom;
      self.set({ minSize: perchSize(MIN_SIZE) });
      self.setBounds({ size: perchSize(now) });
    });
  });
  // What a press in the perch opens in the window (a tray row, a request card's Open, a Work card: the pages live in
  // the window's stack) brings the window up on it, and the perch closes (owner 12-02: "2 needs you" did nothing).
  // Only while the perch has the focus, so it is the person's press here: a detached perch stays beside the window
  // they use; a computer switch going back to Brain's home opens nothing.
  perchTrayOpen.set(false);
  let before = JSON.stringify(untracked(shown));
  effect(() => {
    const now = shown();
    const key = JSON.stringify(now);
    if (key === before) return;
    before = key;
    if (opensPage(now) && untracked(() => self.state()?.focused)) untracked(toWindow);
  });
  // Screen in Quick Chat (mac/glance.ts): the window it came up over, read once each time it comes up (opened, or
  // a detached one focused again); gone when it closes.
  let wasFocused = false;
  effect(() => {
    const focused = Boolean(self.state()?.focused);
    if (focused && !wasFocused) untracked(glanceNow);
    wasFocused = focused;
  });
  cleanup(() => dropGlance());
  // During a run Quick Chat opens on Stop; "Show chat" shows the thread for the rest of it.
  const chatDuringRun = signal(false);
  keymap.bind({
    "mod+o": openInWindow,
    escape: () => (untracked(perchTrayOpen) ? perchTrayOpen.set(false) : untracked(() => Window.get(PERCH))?.close()),
  });
  const dark = () => colorScheme() === "dark";
  return (
    <View testID="perch" class="flex-1">
      <View testID="perch-panel" class="flex-1 overflow-hidden bg-background"
        style={{ marginTop: FRAME.overhang, borderRadius: FRAME.radius, borderWidth: 0.5, borderColor: dark() ? PERCH_EDGE.dark : PERCH_EDGE.light }}>
        <DensityContext.Provider value="perch">
          <If when={quickRun() !== null && !chatDuringRun()} else={
            <NavStack state={stack} style={{ flex: 1 }}>{() => <Home perch={{ header: () => <PerchHeader />, tray: perchTrayOpen, trayTop: FRAME.header,
              onNewSession: () => { perchTrayOpen.set(false); newSessionOpen.set(true); toWindow(); } }} />}</NavStack>}>
            <RunPanel onChat={() => chatDuringRun.set(true)} />
          </If>
        </DensityContext.Provider>
        <View class="absolute inset-0"
          style={{ pointerEvents: "none", borderRadius: FRAME.radius - 0.5, borderWidth: 1, borderColor: dark() ? PERCH_RIM.dark : PERCH_RIM.light }} />
      </View>
      <View testID="perch-cat" class="absolute" style={{ left: FRAME.catX, top: 0, width: FRAME.cat, height: FRAME.cat }}>
        <HomeCat size={FRAME.cat} box={FRAME.cat} />
      </View>
    </View>
  );
}

/** The display an item is on, else the primary one. */
function displayOf(item: Bounds | null) {
  const screens = displays();
  const inside = (b: Bounds, p: { x: number; y: number }) =>
    p.x >= b.origin.x && p.x < b.origin.x + b.size.width && p.y >= b.origin.y && p.y < b.origin.y + b.size.height;
  return (item && screens.find((d) => inside(d.bounds, item.origin))) ?? screens.find((d) => d.primary) ?? screens[0];
}

/** A size of the perch at the zoom, in the screen's points, inside the display it opens on (8 pt left at the edges). */
function perchSize(size: { width: number; height: number }, item: Bounds | null = lastItem) {
  const area = displayOf(item)?.visibleBounds.size;
  return zoomedFrame(size, windowZoom(), area && { width: area.width - 16, height: area.height - 16 });
}

function origin(item: Bounds | null): { x: number; y: number } | "center" {
  const display = displayOf(item);
  if (!display) return "center";
  const area = display.visibleBounds;
  // Without a click, under the right end of the menu bar, where the item sits.
  const at = item ?? { origin: { x: area.origin.x + area.size.width - 120, y: display.bounds.origin.y }, size: { width: 24, height: area.origin.y - display.bounds.origin.y } };
  return perchOrigin(
    { x: at.origin.x, y: at.origin.y, width: at.size.width, height: at.size.height },
    { x: area.origin.x, y: area.origin.y, width: area.size.width, height: area.size.height },
    perchSize(SIZE, item).width,
    windowZoom(),
  );
}

/**
 * A popover hanging from the menu bar item (the shortcut offer, DESIGN-MAC.md §2.4): its left edge at the item's,
 * 6 pt under the bar, inside the screen. The stock host gives no item frame: the last click's, else the bar's right end.
 */
export function underItem(width: number): { x: number; y: number } | "center" {
  const display = displayOf(lastItem);
  if (!display) return "center";
  const area = display.visibleBounds;
  const x = lastItem ? lastItem.origin.x : area.origin.x + area.size.width - 120;
  return { x: Math.round(Math.max(area.origin.x + 8, Math.min(x, area.origin.x + area.size.width - width - 8))), y: area.origin.y + 6 };
}

/** Opens the perch under the item (`item`: the click's frame), or closes it when it is open: the shortcut toggles. */
export function togglePerch(item?: Bounds | null): void {
  if (item) lastItem = item;
  const open = untracked(() => Window.get(PERCH));
  if (open) return void open.close();
  openPerch();
}

export function openPerch(): void {
  personHere();
  Window.open(Perch, {
    id: PERCH,
    kind: "popup",
    // A panel that takes the keyboard without making Mewla the active app (as Spotlight's): activating the app brought
    // its every window forward, the main window behind the person's apps with the perch (owner 12-02). `focus()` below
    // still makes it key; the main window stays where it was, behind, hidden or closed.
    activate: false,
    title: "Mewla",
    defaultSize: untracked(() => perchSize(SIZE)),
    defaultPosition: untracked(() => origin(lastItem)),
    minSize: untracked(() => perchSize(MIN_SIZE)),
    resizable: true,
    workspaces: "all",
    level: "floating",
    closeOnBlur: true,
    closeOnEscape: false,
    transparent: true,
    shadow: true,
  }).focus();
}

/** Sends a line to Brain as the perch's composer does; false while Brain's chat is not open. */
export function sendToBrain(text: string): boolean {
  const value = text.trim();
  const chat = untracked(brainChat);
  if (!value || !chat) return false;
  chat.send(value);
  return true;
}
