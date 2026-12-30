import { computed, effect, keymap, signal, Text, untracked, View } from "nsh";
import { Button, Tooltip } from "nsh/base";
import { feedNew } from "../../core/feed/feed";
import { screenRoute } from "../../core/screen/float";
import { feed, feedOn } from "../feed/state";
import { Icon, type IconName } from "../kit/Icon";
import { macLightsRow } from "../mac/local";
import { MaterialTint } from "../mac/materials";
import { brainTurn, tray } from "../tray/state";
import { personHere } from "../person";
import { brain } from "../session";
import { MAC_RAIL_WIDTH } from "./layout";
import { isMacApp } from "../mac/app";
import { closeBeside, goHome, openPage, shown } from "./nav";

/**
 * Mewla for Mac's places (owner 12-16, the Mac redesign's option 1): Brain, the Feed while it is on (owner 12-30), All Sessions, Calendar, Screen and Settings
 * have one home each, the dock under the left pane and the foot of the rail when the pane is folded, never behind the
 * cat. Settings is the computer page, the cat's (owner 12-17: the button a desktop person sees goes where the cat
 * does, the page with Computers, whichever computer is in use); its Settings row opens the one Settings, where ⌘, goes too. A place's
 * button has the pressed well while its page is the one shown.
 */
type Place = { key: string; icon: IconName; label: string; open: () => void };

const ALL: readonly Place[] = [
  // On the Mac the inspector stays beside the thread; a browser's preview beside Brain closes, as the Brain row did (it returns the right pane to Brain).
  { key: "brain", icon: "brain", label: "Brain", open: () => { if (!isMacApp()) closeBeside(); goHome(); } },
  { key: "feed", icon: "reader", label: "Feed", open: () => { personHere(); openPage({ name: "feed" }); } },
  { key: "all", icon: "sessions", label: "All Sessions", open: () => openPage({ name: "allSessions" }) },
  { key: "calendar", icon: "calendar", label: "Calendar", open: () => openPage({ name: "calendar" }) },
  { key: "screen", icon: "desktop", label: "Screen", open: () => openPage(screenRoute(null)) },
  { key: "settings", icon: "settings", label: "Settings", open: () => openPage({ name: "computer" }) },
];
/** The Feed has its place while it is on. */
const places = () => ALL.filter((place) => place.key !== "feed" || feedOn());
/** Brain works, or something in the Feed is unread. */
const dotOf = (key: string) => (key === "brain" ? brainTurn : key === "feed" ? () => Boolean(feedNew(feed())) : undefined);

function TipText(props: { text: string }) {
  return <Tooltip class="rounded-md border border-border bg-popover px-2 py-1 shadow-float"><Text class="text-caption text-foreground">{props.text}</Text></Tooltip>;
}

/**
 * A 30 toolbar button with its glyph, its well while its page shows, and its name in the tooltip. The well is a soft
 * wash of ink (12 %) with the glyph in ink, the sidebar rows' own selected language and no solid block (owner 12-18:
 * the solid ink chip was too heavy; owner 12-17: the plain `accent` well, #EDEDEE on the pane's #F2F3F5, could not be
 * seen). The glyph in ink keeps its 16:1 against the pane in light and dark; the wash only marks the place.
 */
function PlaceButton(props: { place: Place; on: () => boolean; dot?: () => boolean }) {
  return (
    <Button testID={`mac-place-${props.place.key}`} accessibilityLabel={props.place.label} selected={props.on()} onPress={props.place.open}
      tooltip={<TipText text={props.place.label} />}
      class={`group size-[30px] items-center justify-center overflow-hidden rounded-md ${props.on() ? "" : "hover:bg-accent active:bg-accent"} focus-visible:ring-2 focus-visible:ring-ring`}>
      <If when={props.on()}><View testID="selected-well" class="absolute inset-0 bg-foreground/12" /></If>
      <Icon name={props.place.icon} size={17} tone={props.on() ? "ink" : "soft"} />
      <If when={props.dot?.()}><View testID={`mac-place-${props.place.key}-dot`} class="absolute right-[5px] top-[5px] size-1.5 rounded-full bg-foreground" /></If>
    </Button>
  );
}

/** A place is the page shown; Brain is too while its own terminal is in front (its Session's row is no row of the pane). */
function onPlace(key: string, selected: string | null): boolean {
  if (key === "brain") return selected === "brain" || (Boolean(brain()?.host_worker?.id) && selected === `session:${brain()?.host_worker?.id}`);
  if (key === "settings") return selected === "computer";
  return selected === key;
}

/** The dock at the left pane's foot: the places in one row. */
export function MacDock(props: { selected: () => string | null }) {
  return (
    <View testID="mac-dock" class="flex-row items-center justify-between border-t-[0.5px] border-border px-3" style={{ height: 44 }}>
      <Each of={places()} key={(place) => place.key}>{(place) => <PlaceButton place={untracked(place)} on={() => onPlace(place().key, props.selected())} dot={dotOf(untracked(place).key)} />}</Each>
    </View>
  );
}

/**
 * The folded left pane peeks over the page (a press on the rail's In progress, Waiting or Needs you): it closes when the
 * person opens something from it, presses outside it or presses Esc.
 */
export const railPeek = signal(false);

/** The counts the rail keeps in view while the pane is folded: how many rows each of its sections has. */
const counts = computed(() => {
  const m = tray();
  return { needs: m.needs.length, progress: m.progress.length, waiting: m.waiting.length };
});

function CountButton(props: { testID: string; icon: IconName; label: string; count: () => number; seal?: boolean; motion?: "spin" | "breathe" }) {
  return (
    <Button testID={props.testID} accessibilityLabel={`${props.label}, ${props.count()}`} onPress={() => railPeek.set(!untracked(railPeek))}
      tooltip={<TipText text={props.label} />}
      class="group w-[40px] items-center justify-center gap-0.5 rounded-md py-1.5 hover:bg-accent active:bg-accent focus-visible:ring-2 focus-visible:ring-ring">
      <Icon name={props.icon} size={17} tone={props.seal ? "seal" : "soft"} motion={props.motion} />
      <Text class={`text-mac-small font-semibold ${props.seal ? "text-seal" : "text-muted-foreground"}`} style={{ fontVariant: ["tabular-nums"] }}>{String(props.count())}</Text>
    </Button>
  );
}

/**
 * Mewla for Mac's icon rail (owner 12-16, option 1; client/DESIGN.md "The wide layout", the Mac's rail): where the left
 * pane stands when the person hides it or the window is under 1024, so what runs, what waits and what needs the person
 * stay in view. Its counts open the pane over the page; its foot has the places.
 */
export function MacRail() {
  // Whatever the person opens closes the peek: the page shown changes.
  let first = true;
  effect(() => {
    shown();
    if (first) {
      first = false;
      return;
    }
    untracked(() => railPeek.set(false));
  });
  effect(() => {
    if (!railPeek()) return;
    keymap.bind("escape", () => railPeek.set(false));
  });
  const selected = () => {
    const page = shown()[1] as { name?: string } | undefined;
    if (!page) return "brain";
    return page.name === "allSessions" ? "all" : page.name === "calendar" ? "calendar" : page.name === "screen" ? "screen" : page.name === "computer" ? "settings" : page.name === "feed" || page.name === "feedCard" ? "feed" : null;
  };
  return (
    <View testID="mac-rail" role="navigation" accessibilityLabel="Places" class="h-full items-center border-r-[0.5px] border-border"
      macos={{ backdrop: { material: "sidebar", blending: "behindWindow" } }} style={{ width: MAC_RAIL_WIDTH, paddingTop: macLightsRow() + 8, paddingBottom: 10 }}>
      <MaterialTint material="sidebar" />
      <View class="items-center gap-1">
        <If when={counts().needs}><CountButton testID="mac-rail-needs" icon="hand" label="Needs you" count={() => counts().needs} seal /></If>
        <If when={counts().progress} else={<CountButton testID="mac-rail-progress" icon="running" label="In progress" count={() => 0} />}><CountButton testID="mac-rail-progress" icon="running" label="In progress" count={() => counts().progress} motion="spin" /></If>
        <If when={counts().waiting}><CountButton testID="mac-rail-waiting" icon="waiting" label="Waiting" count={() => counts().waiting} motion="breathe" /></If>
      </View>
      <View class="flex-1" />
      <View class="items-center gap-1.5">
        <Each of={places()} key={(place) => place.key}>{(place) => <PlaceButton place={untracked(place)} on={() => selected() === place().key} dot={dotOf(untracked(place).key)} />}</Each>
      </View>
    </View>
  );
}
