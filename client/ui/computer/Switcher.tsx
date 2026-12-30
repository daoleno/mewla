import { cleanup, createMotion, effect, keymap, Overlay, platform, reduceMotion, safeArea, signal, Text, untracked, View, windowSize, type GestureResponderEvent, type JSX, type StyleProp, type ViewProps, type ViewRef, type ViewStyle } from "nsh";
import { HOLD, LAST_COMPUTER_BACK_KEY, LAST_COMPUTER_KEY, type SwitchTarget } from "../../core/computer/quickSwitch";
import { motion } from "../../core/motion/tokens";
import { Icon } from "../kit/Icon";
import { curve } from "../kit/moves";
import { PRESS, PRESSED } from "../kit/press";
import { RowTile } from "../kit/RowTile";
import { arrived, canSwitch, cancelHold, computerByNumber, endHold, endWalk, hold, HOLD_MS, moveHold, numberKey, numberLabel, quickSwitch, startHold, systemOf, targets, walkComputers, walking } from "./quickSwitch";
import { systemLead } from "./SystemMark";

const finger = (e: GestureResponderEvent) => ({ x: e.nativeEvent.pageX, y: e.nativeEvent.pageY });

/**
 * A header's leading control that a hold turns into the list of computers (core/computer/quickSwitch.ts): a tap does
 * what it did, a press held brings the list up under the finger, which slides to one and lets go. The touch stays this
 * view's while the list is over it. A mouse has the name's menu instead, and a right-click here opens it. With one
 * computer it is a plain button.
 */
export function HoldToSwitch(props: { testID?: string; label: string; hint?: string; onPress: () => void; class?: string; style?: StyleProp<ViewStyle>; hitSlop?: ViewProps["hitSlop"]; ref?: (ref: ViewRef) => void; expanded?: () => boolean; children: JSX.Element }) {
  const touch = !platform.desktop;
  let node: ViewRef | null = null;
  // Gone while held (its capsule folded, its page left): the list goes with it.
  let mine = false;
  cleanup(() => mine && cancelHold());
  return (
    <View ref={(ref) => {
      node = ref;
      props.ref?.(ref);
    }} testID={props.testID} role="button" accessible accessibilityLabel={props.label} accessibilityHint={props.hint} accessibilityState={props.expanded ? { expanded: props.expanded() } : undefined}
      hitSlop={props.hitSlop} onPress={() => props.onPress()} delayLongPress={HOLD_MS}
      onLongPress={touch && canSwitch() ? (e) => {
        mine = true;
        const inset = safeArea();
        startHold({ x: e.pagePosition.x, y: e.pagePosition.y }, { ...windowSize(), top: inset.top, bottom: inset.bottom });
      } : undefined}
      onTouchMove={(e) => mine && moveHold(finger(e))}
      onTouchEnd={() => {
        if (mine) endHold();
        mine = false;
      }}
      onTouchCancel={() => {
        if (mine) cancelHold();
        mine = false;
      }}
      onContextMenu={!touch && canSwitch() ? () => nameMenu.set(node) : undefined}
      style={[PRESS, props.style]} activeStyle={PRESSED} class={`${props.class ?? ""} focus-visible:ring-2 focus-visible:ring-ring`}>
      {props.children}
    </View>
  );
}

/** One computer in any of the lists: its system's mark, its name, the dot while something there waits; dim while it is away. */
function ComputerRow(props: { row: SwitchTarget; on: boolean; big?: boolean; keys?: boolean; testID: string; onPress?: () => void; onHover?: () => void }) {
  const row = () => props.row;
  const system = () => systemOf(row().id);
  return (
    <View testID={props.testID} role="menuitem" accessible accessibilityState={{ selected: props.on }}
      accessibilityLabel={[row().name, row().needsYou ? "needs you" : "", row().away ? "offline" : ""].filter(Boolean).join(", ")}
      onPress={props.onPress} onMouseEnter={props.onHover}
      class={`flex-row items-center ${props.big ? "gap-3 rounded-xl px-2.5" : "gap-2 rounded-md px-2"} ${props.on ? "bg-foreground/12" : ""}`} style={{ height: props.big ? HOLD.row : 32 }}>
      <View style={{ opacity: row().away ? 0.4 : 1 }} class="min-w-0 flex-1 flex-row items-center gap-3">
        <If when={props.big} else={<View class={`size-[7px] rounded-full ${row().away ? "border-[1.5px] border-muted-foreground" : "bg-ok"}`} />}>
          <RowTile lead={systemLead(system().os, system().distro, "desktop")} />
        </If>
        <Text class={`min-w-0 flex-1 line-clamp-1 ${props.big ? "text-body font-semibold" : "text-mac-row"}`}>{row().name}</Text>
      </View>
      <If when={row().needsYou}><View testID={`${props.testID}-dot`} class={`${props.big ? "size-2.5" : "size-[7px]"} rounded-full bg-seal`} /></If>
      <If when={props.keys && numberLabel(row().number)}><Text class="text-mac-small text-muted-foreground" style={{ fontVariant: ["tabular-nums"] }}>{numberLabel(row().number)}</Text></If>
    </View>
  );
}

const CARD = "overflow-hidden rounded-(--radius-menu) border border-border bg-popover shadow-float";

/** The list under the finger. A press on it or beside it is for a touch that never reported its end. */
function HoldList() {
  const pop = createMotion({ enter: { keyframes: { opacity: [0, 1], scale: [0.92, 1] }, duration: untracked(reduceMotion) ? 0 : motion.dur.fast, easing: curve("enter") } });
  const at = untracked(hold)!;
  return (
    <View testID="computer-hold" class="absolute inset-0" onPress={cancelHold}>
      <View role="menu" accessibilityLabel="Computers" class={CARD} style={[{ position: "absolute", left: at.frame.left, top: at.frame.top, width: at.frame.width, padding: HOLD.padding, transformOrigin: "top left" }, pop.style]}>
        {at.rows.map((row, i) => <ComputerRow big testID={`hold-${row.id}`} row={row} on={hold()?.at === i} onPress={() => {
          cancelHold();
          quickSwitch(row.id);
        }} />)}
      </View>
    </View>
  );
}

/**
 * The held key's switcher (⌘Tab's way). What hears the modifier let go is `WalkKeys`, always there, so it has the
 * keyboard in the turn the key was pressed: a quick press's release came before a view made for it could hear it. Where
 * the release is not heard as a key, the pointer over the window says the modifiers held, and Return or a click goes.
 */
function WalkPanel() {
  const rows = untracked(walking)!.rows;
  keymap.bind({
    escape: () => endWalk(null), "ctrl+escape": () => endWalk(null),
    enter: () => endWalk(), "ctrl+enter": () => endWalk(),
    down: () => walkComputers(1), "ctrl+down": () => walkComputers(1),
    up: () => walkComputers(-1), "ctrl+up": () => walkComputers(-1),
  }, { when: "always", overFocused: true });
  return (
    <View testID="computer-walk" class="absolute inset-0 items-center justify-center"
      onMouseMove={(e) => {
        if (!e.modifiers.control) endWalk();
      }}>
      <View class="absolute inset-0" focusable={false} onPress={() => endWalk(null)} />
      <If when={walking()?.shown}><View testID="computer-walk-list" role="menu" accessibilityLabel="Computers" class={`${CARD} p-1.5`} style={{ width: 300 }}>
        {rows.map((row, i) => <ComputerRow big keys testID={`walk-${row.id}`} row={row} on={walking()?.at === i} onPress={() => endWalk(i)} />)}
      </View></If>
    </View>
  );
}

function WalkKeys() {
  let node: ViewRef | null = null;
  const keys = (
    <View ref={(ref) => void (node = ref)} testID="computer-walk-keys" class="absolute size-px" focusable={walking() !== null} captureKeys={walking() ? "all" : "none"}
      onKeyUp={(e) => {
        if (e.key === "Control" || !e.modifiers.control) endWalk();
      }} />
  );
  // After the view: it can be focused only once it has been told it is focusable.
  effect(() => {
    if (walking()) node?.focus();
  });
  return keys;
}

/** The name's menu is open at this view (the name, or the cat a right-click was on). */
const nameMenu = signal<ViewRef | null>(null);

function NameMenu() {
  const rows = untracked(targets);
  const at = signal(-1);
  const close = () => nameMenu.set(null);
  const go = (row: SwitchTarget | undefined) => {
    close();
    if (row) quickSwitch(row.id);
  };
  const step = (by: 1 | -1) => at.set(untracked(at) < 0 ? (by > 0 ? 0 : rows.length - 1) : (untracked(at) + by + rows.length) % rows.length);
  keymap.bind({ down: () => step(1), up: () => step(-1), enter: () => go(rows[untracked(at)]) }, { when: "always", overFocused: true });
  return (
    <Overlay anchor={untracked(nameMenu)} placement="bottom" align="start" offset={4} margin={8} onPressOutside={close} onCancel={close}>
      <View testID="computer-menu" role="menu" accessibilityLabel="Computers" class={`${CARD} p-1.5`} style={{ width: 256 }}>
        {rows.map((row, i) => <ComputerRow keys big={!platform.desktop} testID={`menu-${row.id}`} row={row} on={at() === i} onHover={() => at.set(i)} onPress={() => go(row)} />)}
      </View>
    </Overlay>
  );
}

/**
 * A computer's name that opens the menu of the others under it; a chevron only while the pointer is on it, which
 * is when it takes its room from the name. Under a
 * finger it is held as the cat is (`HoldToSwitch`), and a tap opens the same menu. With one computer, its name.
 *
 * `onOpen`: no cat stands beside it (it lies on the message box, the Feed being on), so the name opens the computer page, with the
 * cat's dot after it, and the chevron opens the menu.
 */
export function ComputerName(props: { testID: string; name: string; class: string; header?: boolean; onBlack?: boolean; onOpen?: () => void; mark?: JSX.Element }) {
  let node: ViewRef | null = null;
  const menu = () => nameMenu.set(untracked(nameMenu) ? null : node);
  const chevron = () => <Icon name="chevron-down" size={14} tone={props.onBlack ? "onBlack" : "soft"} />;
  return (
    <If when={props.onOpen} else={<If when={canSwitch()} else={<Text testID={props.testID} role={props.header ? "header" : undefined} class={`${props.class} line-clamp-1`}>{props.name}</Text>}>
      <HoldToSwitch ref={(ref) => void (node = ref)} testID={`${props.testID}-switch`} label={`${props.name}, switch computer`} expanded={() => nameMenu() !== null}
        onPress={menu}
        class="group max-w-full flex-row items-center gap-0.5 self-start rounded-md">
        <Text testID={props.testID} class={`${props.class} min-w-0 shrink line-clamp-1`}>{props.name}</Text>
        <If when={platform.desktop}><View class="hidden shrink-0 group-hover:flex">{chevron()}</View></If>
      </HoldToSwitch>
    </If>}>
      <View class="max-w-full flex-row items-center self-start">
        <HoldToSwitch ref={(ref) => void (node = ref)} testID={`${props.testID}-open`} label={`Computer, ${props.name}`} onPress={() => props.onOpen!()} class="min-w-0 shrink flex-row items-center gap-1.5 rounded-md active:opacity-70">
          <Text testID={props.testID} class={`${props.class} min-w-0 shrink line-clamp-1`}>{props.name}</Text>
          {props.mark ?? null}
        </HoldToSwitch>
        <If when={canSwitch()}><View testID={`${props.testID}-switch`} role="button" accessible accessibilityLabel="Switch computer" accessibilityState={{ expanded: nameMenu() !== null }} onPress={menu} hitSlop={{ top: 8, bottom: 8, right: 6 }}
          style={PRESS} activeStyle={PRESSED} class="shrink-0 items-center justify-center rounded-md p-1 hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring">{chevron()}</View></If>
      </View>
    </If>
  );
}

/** How long the name of the computer arrived at stays. */
const ARRIVED_MS = 900;

function ArrivedName() {
  const show = createMotion({ enter: { keyframes: { opacity: [0, 1] }, duration: motion.dur.fast, easing: curve("enter") } });
  effect(() => {
    const now = arrived();
    if (!now) return;
    const timer = setTimeout(() => arrived.set(null), ARRIVED_MS);
    return () => clearTimeout(timer);
  });
  return (
    <View class="absolute inset-0 items-center" style={{ pointerEvents: "none", paddingTop: Math.round(windowSize().height * 0.38) }}>
      <View testID="computer-arrived" accessibilityLiveRegion="polite" class="max-w-[80%] rounded-full bg-foreground px-5 py-3" style={show.style}>
        <Text class="text-body font-semibold text-background line-clamp-1">{arrived()?.name ?? ""}</Text>
      </View>
    </View>
  );
}

/** What the switch draws over the app, and its keys: they work wherever the focus is, a terminal and Screen included. */
export function SwitcherHost() {
  effect(() => {
    if (!canSwitch()) return;
    const numbers: Record<string, () => void> = {};
    for (let n = 1; n <= 9; n += 1) {
      const key = numberKey(n);
      if (key) numbers[key] = () => computerByNumber(n);
    }
    keymap.bind({ [LAST_COMPUTER_KEY]: () => walkComputers(1), [LAST_COMPUTER_BACK_KEY]: () => walkComputers(-1), ...numbers }, { when: "always", overFocused: true });
  });
  return (
    <>
      <If when={nameMenu()}><NameMenu /></If>
      <If when={arrived()}><ArrivedName /></If>
      <If when={hold()}><HoldList /></If>
      <If when={canSwitch()}><WalkKeys /></If>
      <If when={walking()}><WalkPanel /></If>
    </>
  );
}
