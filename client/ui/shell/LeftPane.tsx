import { computed, effect, keymap, PanResponder, Text, untracked, View, type ViewRef } from "nsh";
import { OneLine } from "../kit/OneLine";
import { Button } from "nsh/base";
import { brainRowLine, paneSelection, paneStateLine } from "../../core/tray/pane";
import { thisMacSays } from "../../core/mac/thisMac";
import { stepPaneWidth } from "../../core/web/places";
import { currentDiagnosis, offlineSince } from "../computer/computers";
import { HomeCat } from "../home/Cat";
import { openBrainHost, showRequestCard } from "../home/Home";
import { Icon } from "../kit/Icon";
import { newSessionOpen } from "../screens/NewSession";
import { brain, brainThread, current } from "../session";
import { StateDotMark } from "../tray/StateControl";
import { refreshOpened, tray } from "../tray/state";
import { homeHeaderInset, SelectedWell, TrayBody, type TrayOpeners } from "../tray/Tray";
import { currentBrain } from "../brain";
import { isMacApp, isThisMac, localProblem, macLightsRow } from "../mac/local";
import { DevBadge } from "../mac/DevBadge";
import { paletteOpen } from "./desktop/Overlays";
import { dragPaneWidth, paneRange, paneWidth, resetPaneWidth, setPaneWidth } from "./layout";
import { closeBeside, goHome, nav, openPage, shown } from "./nav";
import { MaterialTint } from "../mac/materials";
import { UpdateButton } from "../update/UpdateButton";
import { openCatPage } from "../update/hint";
import { ShortcutKey } from "./ShortcutKey";
import { paneHeaderToggleRoom } from "./PaneToggles";
import { toolbarHeight } from "./panes";
import { MacDock } from "./MacRail";
import { STRIP, stripCorner } from "../../core/mac/strip";

/** A left-pane row replaces the right pane's page above Brain (SPEC §14.1): Brain › that page › what it pushed. */
const REPLACE: TrayOpeners = {
  session: (workerId) => openPage({ name: "session", workerId }),
  work: (workId) => openPage({ name: "workDetail", workId }),
  item: (id) => openPage({ name: "item", id }),
  trigger: (id) => openPage({ name: "trigger", id }),
  calendar: () => openPage({ name: "calendar" }),
  allSessions: () => openPage({ name: "allSessions" }),
  computer: () => openPage({ name: "computer" }),
};

/** Mewla for Mac's density (DESIGN-MAC.md §2.3): the pane's parts at the Mac's sizes, 10 pt from its sides. */
const MAC = isMacApp();

/** Which row's page is in the right pane. */
const selected = computed(() => paneSelection(shown() as readonly { name: string }[]));

/**
 * The toggle's own bar (a browser, a Mac's full screen: no traffic lights; owner 12-17, "the collapse button is jammed in
 * front of the computer's avatar"): the window's top bar, the top bar's 52 (the pages' titles stand on its middle line, and
 * so does the toggle, which `PaneToggles` draws at the window's left edge), above the computer's identity, which stays a
 * row of its own. It is the Mac window's strip with the toggle after the lights, as Finder's and Notes' sidebars have it,
 * and the toggle stays at the same place when the pane is hidden. The Update button and a test copy's mark wait at its end.
 */
function PaneBar() {
  return (
    <View testID="pane-bar" class="flex-row items-center justify-end gap-2" style={{ height: toolbarHeight(), paddingRight: MAC ? stripCorner() : 12 }}>
      <DevBadge /><UpdateButton />
    </View>
  );
}

/** The pane header (68): the cat (the computer page), the computer's name and its state line, under the toggle's bar when there is one. */
function PaneHeader() {
  const line = () => paneStateLine({ kind: tray().state.kind, diagnosis: currentDiagnosis() || undefined, since: offlineSince() });
  return (
    <View testID="pane-header" class={MAC ? "mb-2 h-[48px] flex-row items-center gap-2 px-2.5" : "h-[68px] flex-row items-center gap-2 px-2"}>
      <View class="overflow-hidden rounded-full">
        <If when={selected() === "computer"}><SelectedWell /></If>
        <HomeCat onPress={openCatPage} size={MAC ? 40 : undefined} box={MAC ? 44 : undefined} />
      </View>
      <View class="min-w-0 flex-1">
        <Text testID="pane-computer" role="header" class={MAC ? "text-sub font-bold line-clamp-1" : "text-title font-bold tracking-title line-clamp-1"}>{current()?.name || "Mewla"}</Text>
        <If when={line().words}><View class="flex-row items-center gap-1.5">
            {/* On the Mac, online is the 6 pt `ok` dot (win.css `.lp .who span i`); the other states keep theirs. */}
            <If when={MAC && line().dot === "ok"} else={<StateDotMark dot={line().dot} small={MAC} />}><View testID="state-dot-ok" class="size-1.5 rounded-full bg-ok" /></If>
            {/* On the Mac it is this Mac: "This Mac · Online", 12 (RESULT-DESIGN-PAIRS #6). */}
            <Text testID="pane-state" class={`${MAC ? "text-mac-sub" : "text-sub"} line-clamp-1 ${line().ink ? "font-semibold text-foreground" : "text-muted-foreground"}`}>{MAC && isThisMac(current()) ? `This Mac · ${thisMacSays({ problem: localProblem(), state: { entry: "current", kind: tray().state.kind, diagnosis: currentDiagnosis() || undefined }, words: line().words })}` : line().words}</Text>
          </View></If>
      </View>
      <If when={macLightsRow() === 0 && !paneHeaderToggleRoom()}><DevBadge /><UpdateButton /></If>
    </View>
  );
}

/** "Search or run" (44, surface, radius 14) with the palette's key cap. */
function SearchOrRun() {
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
export function LeftPane() {
  // Sort › Last opened reads when each Session was opened here: the pane never "opens", so read as pages change.
  effect(() => {
    shown();
    untracked(refreshOpened);
  });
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
      <If when={paneHeaderToggleRoom() > 0}><PaneBar /></If>
      <PaneHeader />
      <SearchOrRun />
      {/* On the Mac the thread is always in the middle: Brain is the dock's first button, not a row. */}
      <If when={!isMacApp()}><BrainRow /></If>
      <View class="flex-1">
        <TrayBody pane open={REPLACE} selected={selected}
          onShowCard={showRequestCard}
          onPairAgain={() => openPage({ name: "computer" }, { name: "pair" })}
          onNewSession={() => newSessionOpen.set(true)}
          onUseExecutor={(id) => {
            const executor = (brain()?.executors ?? []).find((ref) => ref.id === id);
            if (executor) void currentBrain.hostSwitch.switchTo(executor);
          }}
          onSwitchExecutor={openBrainHost} />
      </View>
      <If when={isMacApp()}><MacDock selected={selected} /></If>
    </View>
  );
}
