import { cleanup, keymap, View } from "nsh";
import { PRESS, PRESSED } from "./press";
import type { JSX, ViewRef } from "nsh";
import { RING } from "../../core/motion/tokens";
import { Icon } from "./Icon";
import { Spinner } from "./wait";

/**
 * The rows of a question (Brain asks, a request card, Work detail): one list, so one way to read as buttons.
 *
 * Pointer: the pointer cursor, a hover well over the whole row, a pressed well a step darker, the circle's edge going
 * dark under the pointer. Keyboard: every row is a Tab stop with an inset ring; with the focus on one, ↑ and ↓ move
 * through the list, 1–9 choose that row, Enter and Space press it (the platform's own). Touch keeps its press well.
 */
const ROW = "group flex-row items-center gap-3 border-t border-border px-4 py-2 hover:bg-accent active:bg-foreground/10 focus-visible:bg-accent focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring disabled:opacity-40";

interface Entry {
  node: ViewRef | null;
  press: () => void;
  off: () => boolean;
}

/** The rows of one question, in the order they were made; ↑ ↓ and the digits work across them. */
export function choiceList() {
  const entries: Entry[] = [];
  let at: Entry | null = null;
  const live = () => entries.filter((entry) => entry.node && !entry.off());
  const step = (by: number) => {
    const rows = live();
    if (!rows.length) return;
    const here = at ? rows.indexOf(at) : -1;
    const next = rows[Math.min(rows.length - 1, Math.max(0, here < 0 ? (by > 0 ? 0 : rows.length - 1) : here + by))]!;
    next.node!.focus();
  };
  const digit = (n: number) => {
    const target = entries[n - 1];
    if (target && !target.off()) target.press();
  };
  return {
    add(entry: Entry) {
      entries.push(entry);
      cleanup(() => void entries.splice(entries.indexOf(entry), 1));
      return entry;
    },
    focused(entry: Entry) {
      at = entry;
    },
    bind() {
      const keys: Record<string, () => void> = { up: () => step(-1), down: () => step(1) };
      for (let n = 1; n <= 9; n++) keys[String(n)] = () => digit(n);
      return keymap.bind(keys, { when: "notEditing" });
    },
  };
}

export type ChoiceList = ReturnType<typeof choiceList>;

/** One row of a list of choices: the whole row presses; `class` sets its height and what else it needs. */
export function ChoiceRow(props: {
  list?: ChoiceList;
  testID?: string;
  accessibilityLabel?: string;
  disabled?: boolean;
  /** Its press is the one in flight: the row stays at full strength while the others dim. */
  busy?: boolean;
  class?: string;
  onPress: () => void;
  children: JSX.Element;
}) {
  const entry = props.list?.add({ node: null, press: () => props.onPress(), off: () => Boolean(props.disabled) });
  let unbind: (() => void) | null = null;
  // A focused row made away is never blurred: its keys go with it.
  cleanup(() => {
    unbind?.();
    unbind = null;
  });
  return (
    <View role="button" testID={props.testID} accessibilityLabel={props.accessibilityLabel} disabled={props.disabled} accessibilityState={{ disabled: Boolean(props.disabled) }} onPress={() => props.onPress()}
      ref={(node) => { if (entry) entry.node = node; }}
      onFocus={() => {
        if (!props.list || !entry) return;
        props.list.focused(entry);
        unbind?.();
        unbind = props.list.bind();
      }}
      onBlur={() => {
        unbind?.();
        unbind = null;
      }}
      style={{ ...PRESS, cursor: props.disabled ? "default" : "pointer" }}
      activeStyle={PRESSED}
      class={`${ROW} ${props.busy ? "bg-accent disabled:opacity-100" : ""} ${props.class ?? ""} hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring`}>
      {props.children}
    </View>
  );
}

/**
 * A row's circle: empty (dark-edged under the pointer, filled while pressed; Brain's pick starts with a darker edge),
 * a ring of its own while the answer is on its way, a check once it is chosen.
 */
export function ChoiceMark(props: { selected?: boolean; busy?: boolean; pick?: boolean; label?: string }) {
  return (
    <View class="size-[22px] items-center justify-center">
      <If when={props.busy} else={<If when={props.selected} else={<View class={`size-[22px] rounded-full border-2 group-hover:border-foreground group-active:bg-foreground/15 ${props.pick ? "border-muted-foreground" : "border-faint"}`} />}>
          <View class="size-[22px] items-center justify-center rounded-full bg-primary"><Icon name="check" size={14} tone="canvas" /></View>
        </If>}>
        <Spinner size={RING.button} label={props.label} />
      </If>
    </View>
  );
}
