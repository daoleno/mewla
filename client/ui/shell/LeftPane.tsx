import { computed, keymap, PanResponder, Text, untracked, View, type ViewRef } from "nsh";
import { OneLine } from "../kit/OneLine";
import { Button } from "nsh/base";
import { brainRowLine, paneSelection, paneStateLine } from "../../core/tray/pane";
import { thisMacSays } from "../../core/mac/thisMac";
import { stepPaneWidth } from "../../core/web/places";
import { currentDiagnosis, offlineSince } from "../computer/computers";
import { feedOn } from "../feed/state";
import { ComputerMark, HomeCat } from "../home/Cat";
import { ComputerName } from "../computer/Switcher";
import { openBrainHost, showAsk, showRequestCard } from "../home/Home";
import { Icon } from "../kit/Icon";
import { newSessionOpen } from "../screens/NewSession";
import { brain, brainThread, current } from "../session";
import { StateDotMark } from "../tray/StateControl";
import { tray } from "../tray/state";
import { SelectedWell } from "../tray/SelectedWell";
import { homeHeaderInset, TrayBody, type TrayOpeners } from "../tray/Tray";
import { currentBrain } from "../brain";
import { isMacApp, isThisMac, localProblem, macLightsRow } from "../mac/local";
import { DevBadge } from "../mac/DevBadge";
import { paletteOpen } from "./desktop/Overlays";
import { denseSidebar, dragPaneWidth, paneRange, paneWidth, resetPaneWidth, setPaneWidth } from "./layout";
import { closeBeside, goHome, nav, openPage, shown } from "./nav";
import { MaterialTint } from "../mac/materials";
import { UpdateButton } from "../update/UpdateButton";
import { openCatPage } from "../update/hint";
import { ShortcutKey } from "./ShortcutKey";
import { paneHeaderToggleRoom } from "./PaneToggles";
import { MacDock } from "./MacRail";
import { STRIP, stripCorner } from "../../core/mac/strip";

/** A left-pane row replaces the right pane's page above Brain (SPEC §14.1): Brain › that page › what it pushed. */
const REPLACE: TrayOpeners = {
  session: (workerId) => openPage({ name: "session", workerId }),
  work: (workId) => openPage({ name: "workDetail", workId }),
  thing: (thing) => openPage({ name: "workThing", thing }),
  item: (id) => openPage({ name: "item", id }),
  trigger: (id) => openPage({ name: "trigger", id }),
  calendar: () => openPage({ name: "calendar" }),
  allSessions: () => openPage({ name: "allSessions" }),
  computer: () => openPage({ name: "computer" }),
};

/**
 * Mewla for Mac's density (DESIGN-MAC.md §2.3): the pane's parts at the Mac's sizes, 10 pt from its sides; on a desktop
 * browser too (`denseSidebar`). Read when a part is made: the pane stands where the window is a desktop window or not.
 */

/** Which row's page is in the right pane. */
const selected = computed(() => paneSelection(shown() as readonly { name: string }[]));

/** The pane header (68): the cat (the computer page), the computer's name (the menu of the others) and its state line. */
/**
 * The left pane's toggle (a browser, a Mac's full screen: no traffic lights) stands at the pane header's far end, on the
 * top bar's centre line, apart from the computer's cat and name (owner 12-17: in front of the avatar it read as part of
 * the identity, and a bar of its own above pushed the cat down). Hidden, it moves to the window's left edge, in the
 * main stack's header (Notion's and Linear's way). The header leaves its end clear of it; the computer's name sits on
 * that line (the text below it lowered, twice the 2 pt it was off); on the Mac the row is the strip's height.
 */
const besideToggle = () => ({ paddingRight: paneHeaderToggleRoom() + STRIP.group, height: STRIP.height });

function PaneHeader() {
  const MAC = denseSidebar();
  const line = () => paneStateLine({ kind: tray().state.kind, diagnosis: currentDiagnosis() || undefined, since: offlineSince() });
  return (
    <View testID="pane-header" class={MAC ? "mb-2 h-[48px] flex-row items-center gap-2 px-2.5" : "h-[68px] flex-row items-center gap-2 px-2"}
      style={paneHeaderToggleRoom() ? besideToggle() : undefined}>
      {/* The cat lies on Brain's message box while the Feed is on (ui/home/BoxCat.tsx): the name opens the computer page. */}
      <If when={!feedOn()}><View class="overflow-hidden rounded-full">
        <If when={selected() === "computer"}><SelectedWell /></If>
        <HomeCat onPress={openCatPage} size={MAC ? 40 : undefined} box={MAC ? 44 : undefined} />
      </View></If>
      <View class={`min-w-0 flex-1 ${feedOn() ? (MAC ? "pl-1.5" : "pl-3") : ""}`}>
        <ComputerName onOpen={feedOn() ? openCatPage : undefined} mark={<ComputerMark />} testID="pane-computer" header name={current()?.name || "Mewla"} class={MAC ? "text-sub font-bold" : "text-title font-bold tracking-title"} />
        <If when={line().words}><View class="flex-row items-center gap-1.5">
            {/* On the Mac, online is the 6 pt `ok` dot (win.css `.lp .who span i`); the other states keep theirs. */}
            <If when={MAC && line().dot === "ok"} else={<StateDotMark dot={line().dot} small={MAC} />}><View testID="state-dot-ok" class="size-1.5 rounded-full bg-ok" /></If>
            {/* On the Mac it is this Mac: "This Mac · Online", 12 (RESULT-DESIGN-PAIRS #6). */}
            <Text testID="pane-state" class={`${MAC ? "text-mac-sub" : "text-sub"} line-clamp-1 ${line().ink ? "font-semibold text-foreground" : "text-muted-foreground"}`}>{MAC && isThisMac(current()) ? `This Mac · ${thisMacSays({ problem: localProblem(), state: { entry: "current", kind: tray().state.kind, diagnosis: currentDiagnosis() || undefined }, words: line().words })}` : line().words}</Text>
          </View></If>
      </View>
      <If when={macLightsRow() === 0}><DevBadge /><UpdateButton /></If>
    </View>
  );
}

/** "Search or run" (44, surface, radius 14) with the palette's key cap. */
function SearchOrRun() {
  const MAC = denseSidebar();
  return (
    <Button testID="pane-search" accessibilityLabel="Search or run" onPress={() => paletteOpen.set(true)}
      class={`${MAC ? "mx-2.5 mb-2 h-[30px] rounded-lg bg-card/70 px-2.5" : "mx-4 mb-2 h-[44px] rounded-(--radius-control) bg-card px-3"} flex-row items-center gap-2 hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2`}>
      <Icon name="search" size={MAC ? 15 : 18} tone="soft" />
      <Text class={`flex-1 text-muted-foreground line-clamp-1 ${MAC ? "text-mac-row" : "text-body"}`}>Search or run</Text>
      <ShortcutKey testID="pane-search-key" size={MAC ? "text-mac-small" : "text-caption"} text={keymap.label("mod+k")} />
    </Button>
  );
}

/** The Brain row: Brain's mark, "Brain", the last thing Brain said; a live dot while its turn runs. It returns the right pane to Brain. */
function BrainRow() {
  const MAC = false;
  // Brain's thread, or its host's own Session (Brain's terminal): w-session selects the row of the Session in front.
  const on = () => selected() === "brain" || (Boolean(brain()?.host_worker?.id) && selected() === `session:${brain()?.host_worker?.id}`);
  const running = () => brainThread().conversation?.activity?.status === "running";
  const line = () => brainRowLine(brainThread().conversation?.events);
  return (
    <View class={MAC ? "mx-2.5 overflow-hidden rounded-lg" : "mx-4 overflow-hidden rounded-(--radius-group) bg-sheet-surface"}>
      <Button testID="pane-brain" accessibilityLabel={line() ? `Brain, ${line()}` : "Brain"} selected={on()} onPress={() => {
        closeBeside();
        goHome();
      }}
        class={`${MAC ? "min-h-[44px] gap-2.5 px-2.5 py-1.5" : "min-h-[68px] gap-3.5 px-4 py-3"} flex-row items-center hover:bg-accent active:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2`}>
        <If when={on()}><SelectedWell /></If>
        {/* The mock's plain outline mark; an ink tile was the pane's heaviest object (designer, wave 3). The Mac window keeps its tile. */}
        <If when={MAC} else={<View class="size-[28px] items-center justify-center"><Icon name="brain" size={22} tone="ink" /></View>}>
          <View class="size-[26px] items-center justify-center rounded-md bg-foreground"><Icon name="brain" size={16} tone="canvas" /></View>
        </If>
        <View class="min-w-0 flex-1">
          <Text class={MAC ? "text-mac-row font-semibold line-clamp-1" : "text-body font-semibold line-clamp-1"}>Brain</Text>
          <If when={line()}><OneLine testID="pane-brain-line" size={MAC ? "small" : "sub"} class={MAC ? "text-mac-sub text-muted-foreground" : "text-sub text-muted-foreground"} text={() => line() ?? ""} /></If>
        </View>
        <If when={running()}><View testID="pane-brain-live" accessibilityLabel="Working" class="size-1.5 rounded-full bg-foreground" /></If>
      </Button>
    </View>
  );
}

/**
 * The handle on the pane's right edge: drag to resize (280–420), double-click or double-tap to
 * reset to the window's default (320 to 400, `defaultPaneWidth`), ← and → in steps of 16 while it has the focus. Pointer and touch alike.
 */
export function PaneHandle() {
  let start = 0;
  let lastTap = 0;
  let node: ViewRef | null = null;
  const drag = PanResponder.create({
    onStartShouldSetPanResponder: () => true,
    onPanResponderGrant: () => {
      start = untracked(paneWidth);
      // Pressed, it has the focus, as a browser gives it to what is clicked: the arrows are its.
      node?.focus();
    },
    onPanResponderMove: (_e, g) => dragPaneWidth(start + g.dx),
    onPanResponderRelease: (_e, g) => {
      if (Math.abs(g.dx) < 3 && Math.abs(g.dy) < 3) {
        const now = Date.now();
        if (now - lastTap < 400) {
          lastTap = 0;
          return resetPaneWidth();
        }
        lastTap = now;
      }
      setPaneWidth(untracked(paneWidth));
    },
    onPanResponderTerminate: () => setPaneWidth(untracked(paneWidth)),
  });
  const bindArrows = () => keymap.bind({
    left: () => setPaneWidth(stepPaneWidth(untracked(paneWidth), -1, paneRange)),
    right: () => setPaneWidth(stepPaneWidth(untracked(paneWidth), 1, paneRange)),
  });
  let unbind: (() => void) | null = null;
  return (
    <View {...drag.panHandlers} ref={(ref) => void (node = ref)} testID="pane-handle" role="adjustable" accessibilityLabel="Resize the left pane" focusable
      accessibilityValue={{ min: paneRange.min, max: paneRange.max, now: paneWidth() }}
      onPress={(e) => {
        if (e.clickCount === 2) resetPaneWidth();
      }}
      onFocus={() => {
        unbind?.();
        unbind = bindArrows();
      }}
      onBlur={() => {
        unbind?.();
        unbind = null;
      }}
      class="group w-2 items-center bg-background focus-visible:bg-accent" style={{ cursor: "col-resize" }}>
      <View class="h-full w-px bg-border group-hover:bg-ring" />
    </View>
  );
}

/**
 * The wide layout's left pane (soft-final SPEC §14.1): the tray, always open. The pane header,
 * Search or run, the Brain row, then the tray unchanged. A row replaces the right pane's page
 * above Brain; the row whose page is shown has the pressed well.
 */
export function LeftPane(props: { /** On screen: not hidden, or peeking over the page from the rail. */ shown: () => boolean }) {
  return (
    // Below the status bar on a touch screen (an Android foldable, a tablet), as Brain's header beside it is; on the
    // Mac below the traffic lights' row.
    // On the Mac the sidebar material, the desktop showing through (P2), with a hairline at its right.
    <View testID="left-pane" accessibilityLabel="Tray" role="navigation" class={isMacApp() ? "border-r-[0.5px] border-border" : "bg-background"}
      macos={isMacApp() ? { backdrop: { material: "sidebar", blending: "behindWindow" } } : undefined}
      style={{ width: paneWidth(), paddingTop: homeHeaderInset() + macLightsRow() }}>
      <If when={isMacApp()}><MaterialTint material="sidebar" /></If>
      {/* The Mac's strip, a corner from the pane's right edge: the one place the Update button waits (full screen has no such row: the
          pane header's). A test copy's mark is the window's (PaneToggles `DevMark`), after the left toggle. */}
      <If when={macLightsRow() > 0}><View testID="title-bar-update" class="absolute flex-row items-center" style={{ top: homeHeaderInset(), height: macLightsRow(), right: stripCorner() }}><UpdateButton /></View></If>
      <PaneHeader />
      <SearchOrRun />
      {/* On the Mac the thread is always in the middle: Brain is the dock's first button, not a row. */}
      <If when={!denseSidebar()}><BrainRow /></If>
      <View class="flex-1">
        <TrayBody pane opened={props.shown} open={REPLACE} selected={selected}
          onShowCard={showRequestCard}
          onShowAsk={showAsk}
          onPairAgain={() => openPage({ name: "computer" }, { name: "pair" })}
          onNewSession={() => newSessionOpen.set(true)}
          onUseExecutor={(id) => {
            const executor = (brain()?.executors ?? []).find((ref) => ref.id === id);
            if (executor) void currentBrain.hostSwitch.switchTo(executor);
          }}
          onSwitchExecutor={openBrainHost} />
      </View>
      <If when={denseSidebar()}><MacDock selected={selected} /></If>
    </View>
  );
}
