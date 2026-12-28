import { computed, effect, keyboardFrame, signal, untracked, View } from "nsh";
import { brainSurface } from "../../core/brain";
import { atLaptop, catState, deliveredSince } from "../../core/pets/cat";
import type { PetState } from "../../core/settings/petPreview";
import { workOfSnapshot } from "../../core/work/brainWork";
import { PetSprite } from "../pets/PetSprite";
import { scrolling } from "../pets/hold";
import { brain, brainThread, connection, current } from "../session";
import { sheetsOpen } from "../shell/AppSheet";
import { catOpen, homeShown, trayOpen } from "../shell/nav";
import { tray } from "../tray/state";
import { catNeedsYou } from "../computer/ComputerPage";
import { catUpdateHint } from "../update/hint";
import { HoldToSwitch } from "../computer/Switcher";

/** The cat is the computer (SPEC §1.3, §5), from the same model as the state control: the header cat, the Mac's menu bar cat. */
export const catNow = computed(() => {
  const t = tray();
  return catState({
    kind: t.state.kind,
    starting: brainSurface({ hasServer: Boolean(current()), connected: connection() === "connected", snapshot: brain() }) === "waking",
    needs: t.needs.length,
    brainTurn: brainThread().conversation?.activity?.status === "running",
    // The count the state control says: what waits or is stuck doesn't wake it.
    running: t.progress.length,
  });
});

/** Each Work that came back done since the last look plays `delivered` once; a computer switch only takes stock. */
const delivered = signal(0);
let unreadSeen: Set<string> | null = null;
let seenServer: string | null = null;
effect(() => {
  const snapshot = brain() as Record<string, unknown> | null;
  const server = current()?.id ?? null;
  const work = workOfSnapshot(snapshot);
  const unread = new Set(work.current.filter((w) => w.unread_result).map((w) => w.work_id));
  untracked(() => {
    if (server !== seenServer || !snapshot) unreadSeen = null;
    seenServer = server;
    if (deliveredSince(unreadSeen, unread)) delivered.set(delivered() + 1);
    if (snapshot) unreadSeen = unread;
  });
});

/** The cat's drawing alone, as it is now; `state` is the pose it takes where it is (ui/home/BoxCat.tsx). */
export function CatSprite(props: { state: () => PetState; size: number; canMove?: () => boolean; testID?: string }) {
  return <PetSprite testID={props.testID} state={props.state} size={props.size} mode="once" delivered={delivered}
    canMove={() => homeShown() && !scrolling() && keyboardFrame().height === 0 && !trayOpen() && !catOpen() && sheetsOpen() === 0 && (props.canMove?.() ?? true)} />;
}

/**
 * The header's cat: 40 pt in a 48 pt round target that opens the computer page (held on a phone, the list of computers to
 * switch to: ui/computer/Switcher.tsx), a red dot when
 * something behind it needs you, else, on a phone, a smaller ink dot while this app's update waits unseen (its tap
 * then opens Settings, the update first: update/hint). A change of state plays its clip once, then the still holds; it
 * holds still while the person scrolls or types and while a page is pushed over home. The bleed
 * clips rise above the 40 pt box: nothing here clips them, and the header keeps its height.
 *
 * `laptop` (the phone's header): while Brain or a Worker works it sits behind its laptop and goes on moving, slowly, as
 * long as it can be seen: not while scrolling or typing, with a page, the tray, the computer page, a sheet or a
 * dialog (a picture shown full screen) over home, or with the app away.
 */
export function HomeCat(props: { onPress?: () => void; /** The still's size (40) and its round target's (48); the capsule's are 36 and 44. */ size?: number; box?: number; /** The needs-you dot on it (default); a header that says it in words has none. */ dot?: boolean; laptop?: boolean }) {
  const canMove = () => homeShown() && !scrolling() && keyboardFrame().height === 0 && !(props.laptop && (trayOpen() || catOpen() || sheetsOpen() > 0));
  const state = () => (props.laptop ? atLaptop(catNow()) : catNow());
  const box = props.box ?? 48;
  const mark = () => (
    <>
      <PetSprite testID="home-cat-sprite" state={state} size={props.size ?? 40} mode="once" canMove={canMove} delivered={delivered} />
      <If when={props.dot !== false && catNeedsYou()} else={<If when={props.dot !== false && catUpdateHint()}><View testID="home-cat-update" accessibilityLabel="Update available" class="absolute right-1 top-1 size-3 rounded-full border-2 border-background bg-primary" /></If>}><View testID="home-cat-dot" accessibilityLabel="Needs you" class="absolute right-1 top-1 size-[14px] rounded-full border-2 border-background bg-seal" /></If>
    </>
  );
  // Without onPress it is part of a larger target (the home header's left block), not a button of its own.
  return <If when={props.onPress} else={<View testID="home-cat-mark" class="items-center justify-center" style={{ overflow: "visible", width: box, height: box }}>{mark()}</View>}>{(onPressValue) => <HoldToSwitch testID="home-cat" label="Computer" onPress={() => onPressValue()()} class="items-center justify-center rounded-full active:bg-accent" style={{ overflow: "visible", width: box, height: box }}>
      {mark()}
    </HoldToSwitch>}</If>;
}

/**
 * The header cat's dots where no cat stands (it lies on the message box: Labs, Feed), beside the name that opens the
 * computer page: red while something there needs the person, else, on a phone, ink while this app's update waits unseen.
 */
export function ComputerMark() {
  return (
    <If when={catNeedsYou()} else={<If when={catUpdateHint()}><View testID="home-cat-update" accessibilityLabel="Update available" class="size-2 rounded-full bg-primary" /></If>}>
      <View testID="home-cat-dot" accessibilityLabel="Needs you" class="size-2 rounded-full bg-seal" />
    </If>
  );
}
