import { computed, effect, host, platform, safeArea, signal, untracked, View, windowSize } from "nsh";
import { DevWaitChip } from "./DevWait";
import type { JSX } from "nsh";
import { createNavStack, NavStack, type NavStackState } from "nsh/base";
import { isAvailable as mobile } from "nsh/mobile";
import { NavPage, PageStack } from "./NavPage";
import { reuseRoutes, type PoppedPage } from "../../core/web/history";
import type { WebPlace } from "../../core/web/places";
import { placeOfRoutes, routesOfPlace } from "./routePlaces";
import { DesktopOverlays } from "./desktop/Overlays";
import { LeftPane, PaneHandle } from "./LeftPane";
import { SplitHandle } from "./SplitHandle";
import { Rail } from "./Rail";
import { beside, floatWidth, inspector, inspectorFloats, leftShown, loadPaneChoices, loadPaneWidth, loadPreviewShare, MAC_RAIL_WIDTH, macRail, paneWidth, previewWidths, rightPaneHeight, rightPaneWidth, wide } from "./layout";
import { MacRail, railPeek } from "./MacRail";
import { focusIn, screenFocused } from "./panes";
import { PaneToggles } from "./PaneToggles";
import { loadScreenSlot, screenAsking, screensUp, screenSlot, screenTucked } from "./screenSlot";
import { ScreenHandle } from "./ScreenHandle";
import { allBeside, crossBeside } from "../../core/web/beside";
import { MenuHost } from "../kit/Menu";
import { syncWebLocation, type PageSnapshot } from "./webLocation";
import { setOpenPhoneData } from "../phone/data";
import { Onboarding, PairPage } from "../screens/Onboarding";
import { MorePageView } from "../more/Pages";
import { Home, openBrainHost } from "../home/Home";
import { ComputerPage } from "../computer/ComputerPage";
import { ComputerDetail } from "../computer/ComputerDetail";
import { SwitcherHost } from "../computer/Switcher";
import { proxiesRemote } from "../computer/computers";
import { calendarRoute } from "../calendar/routes";
import { WorkThing } from "../work/ThingPage";
import { WorkDetail } from "../work/WorkPage";
import { workLinks } from "../work/links";
import { Session } from "../screens/Session";
import { ElsewhereSession, elsewhereOf, SessionLooking, SessionNotListed } from "../screens/ElsewhereSession";
import { threadIsHere, workerForRoute } from "../../core/sessions/workers";
import { AllSessions } from "../sessions/AllSessions";
import { CardPage } from "../feed/CardPage";
import { FeedPage } from "../feed/FeedPage";
import { NewSession } from "../screens/NewSession";
import { WhatsNewSheet } from "../whatsnew/WhatsNewSheet";
import { ServicesSheet } from "../sessions/ServicesSheet";
import { AddBrowser } from "../enrollment/AddBrowser";
import { DeviceAdded } from "../enrollment/DeviceAdded";
import { CalendarAlertCard } from "../calendar/AlertCard";
import { BrowserJoin } from "../enrollment/BrowserJoin";
import { isMacApp } from "../mac/local";
import { MacStarting } from "../mac/Starting";
import { brain, connection, current, onTransport, workers, workersHydrated } from "../session";
import { askSessionWork, sessionWorkOf } from "../computer/sessionWorks";
import { endedSessionHint } from "../../core/session/endedSessions";
import { adoptNameWhenConnected } from "../more/settings/computers";
import { routeOwner, screenRoute } from "../../core/screen/float";
import { sessionChat } from "../screenfloat/agentDisplays";
import { ScreenFloatHost } from "../screenfloat/ScreenFloatHost";
import { workFiles } from "../work/state";
import { settingsLinkRoutes } from "../../core/settings/settingsLink";
import { setOpenExtensions } from "../more/extensions/plugins";
import { sessionRowModel } from "../../core/sessions/listRow";
import { AgentViewHost } from "../screenview/AgentView";
import { workLinkOf } from "../sessions/workLinks";
import { asRestore, besideNav, besidePages, besideShown, closeBeside, enlargeInspector, goHome, inspectorEnlarged, isBesideTop, isTop, nav, openPage, openSession, pageNav, push, replaceSession, restoreInspector, setBesidePages, catOpen, shown, trayOpen, type BesideRoute } from "./nav";
import type { PageNav } from "../more/routes";
import type { Route } from "./routes";
import { belowSections, paneBottom } from "./below";

export { belowSections } from "./below";

// A computer switch: sheets close first (they listen to the switch themselves), then the stack
// returns to the new computer's home (SPEC §3.8).
onTransport(() => () => {
  closeBeside();
  goHome();
});

/** `mewla://settings…` (not a pairing link): the Settings page it names, under the computer page. True when it was one. */
export function openSettingsLink(url: string): boolean {
  const routes = settingsLinkRoutes(url);
  if (!routes) return false;
  // `addServer`: Pair a computer, which lives on the computer page.
  if (routes.at(-1)?.name === "pair") openPage({ name: "computer" }, { name: "pair" });
  else openPage({ name: "computer" }, ...routes);
  return true;
}

// A Plugins sign-in that came back (a browser tab, a phone's link) opens Extensions, where its card finishes it.
setOpenExtensions(() => openPage({ name: "computer" }, { name: "extensions" }));

// Brain's button and `mewla://phone-data/<kind>`: a kind of this phone's data (ui/phone/data.ts).
setOpenPhoneData(() => openPage({ name: "computer" }, { name: "extensions" }, { name: "extensions-service", id: "phone" }));

/** Phone use's page: `mewla://phone` (its notifications) and its floating control open it. */
export function openPhonePage() {
  openPage({ name: "computer" }, { name: "settings" }, { name: "settings-phone" });
}

/** Screen, where an agent's display and the Mac's screen have their full view: the floating screen's Open. */
export function openScreenPage(worker: string | null) {
  openPage({ name: "computer" }, screenRoute(worker));
}

/** Moves every Brain terminal on the stack to Brain's current host. */
function followBrainHost(host: string) {
  const stale = (route: BesideRoute) => route.name === "session" && route.brain === true && route.workerId !== host;
  const follow = <R extends BesideRoute>(route: R): R => (stale(route) ? { name: "session", workerId: host, brain: true } as R : route);
  const routes = nav.routes();
  if (routes.some(stale)) nav.setRoutes(routes.map(follow));
  const aside = besideNav.routes();
  if (aside.some(stale)) besideNav.setRoutes(aside.map(follow));
}

/** Goes to a place a URL, the palette or `G` then a letter names. */
export function openPlace(place: WebPlace) {
  const routes = routesOfPlace(place);
  if (allBeside(routes, untracked(beside), untracked(inspector))) return openPage(...routes);
  // Brain itself (G then B, the palette): Brain alone, the beside pane closed.
  if (routes.length === 0) closeBeside();
  nav.setRoutes([{ name: "home" }, ...routes]);
}

/** Where the person is: what the URL and the tab title follow. */
export const currentPlace = computed<WebPlace>(() => placeOfRoutes(shown()));

/** A history entry: the stack, with what stood beside Brain. */
function snapshot(): PageSnapshot {
  return { routes: shown() };
}

/** Reopens what a history entry showed, or a place a URL names: never a right column the person hid. */
function restore(page: PoppedPage<PageSnapshot>) {
  asRestore(() => restoreEntry(page));
}

function restoreEntry(page: PoppedPage<PageSnapshot>) {
  if (page.kind === "place") return openPlace(page.place);
  const routes = page.snapshot.routes as Route[];
  if (!routes.length || routes[0]?.name !== "home") return goHome();
  if (allBeside(routes.slice(1), untracked(beside), untracked(inspector))) {
    if (untracked(nav.routes).length > 1) nav.popToRoot();
    return setBesidePages(reuseRoutes(untracked(besidePages) as unknown[], routes.slice(1)) as Route[]);
  }
  // An entry of Brain alone (Back from what stood beside it): the pane closed.
  if (routes.length === 1) closeBeside();
  nav.setRoutes(reuseRoutes(untracked(nav.routes) as unknown[], routes) as Route[]);
}

/** The page the floating screen floats over: whose Session or Work file it is, and whether it is Screen or the Phone page. */
const floatPage = () => {
  const top = shown().at(-1) as { name: string; workerId?: string; id?: string } | undefined;
  return {
    owner: routeOwner(top, (id) => workFiles().find((item) => item.id === id)?.frontmatter.worker_session),
    screenPage: top?.name === "screen",
    phonePage: top?.name === "settings-phone",
    thread: top?.name === "home" ? "brain" : top?.name === "session" && top.workerId === sessionChat() ? top.workerId ?? null : null,
  };
};

/** How a beside page's own links push and its Back pops: a preview's link to a file opens in the pane, anything else over Brain. */
const besidePageNav: PageNav = {
  push: (route) => push(route as Route),
  pop: () => besideNav.pop(),
  routes: () => besideNav.routes(),
  openWork: (workId) => push({ name: "workDetail", workId }),
};

/** The stack a page is made on: the one stack, or the beside pane's. */
type PageStackOf = { nav: NavStackState<Route>; more: PageNav; top: (index: number) => boolean };
const MAIN: PageStackOf = { nav, more: pageNav, top: isTop };
const BESIDE: PageStackOf = { nav: besideNav as unknown as NavStackState<Route>, more: besidePageNav, top: isBesideTop };

function page(route: Route, index: () => number, on: PageStackOf = MAIN): JSX.Element {
  const nav = on.nav;
  switch (route.name) {
    case "home": return <Home />;
    case "session": {
      // A Worker that runs on another computer opens here, its pane as that computer shows it (the current computer
      // proxies it); one this computer runs for another's Brain opens by the id that Brain knows it by. When that
      // pane would be empty (its agent ended there, that computer is not heard from, the current computer is too
      // old to proxy), a page says where it is and what to read instead: never an empty terminal.
      const found = () => workerForRoute(workers(), route.workerId);
      // Its Work names it (the computer said, or the Work page that opened it noted it): this computer's Brain's Worker.
      const ours = () => Boolean(sessionWorkOf(route.workerId)) || Boolean(endedSessionHint(route.workerId));
      // Open on its chat, it stays that when the Worker leaves the list (it ended, or its computer took back the yes):
      // what was said and what is half typed stay in front of the person.
      let chatOpen = false;
      effect(() => { const w = found(); if (w) chatOpen = Boolean(w.computer) && threadIsHere(w); });
      const elsewhere = () => (found() || !chatOpen) && elsewhereOf(found(), route.workerId, proxiesRemote(), { hydrated: workersHydrated(), ours: ours() });
      // A "rw-…" id is resolved once the list is in, so its page is the one it names (a Session this computer runs for
      // another's Brain is listed by its own id); after that a reconnect never redraws the page.
      const resolved = signal(!route.workerId.startsWith("rw-") || Boolean(untracked(found)) || untracked(workersHydrated));
      effect(() => { if (!untracked(resolved) && (workersHydrated() || found())) resolved.set(true); });
      // A "rw-…" id the list does not have and no Work here names: the computer's Brain is asked once whether one of
      // its Works did (a Worker that left the list); a Work makes it `ours` (its page above), none says it is not here.
      const unlisted = () => route.workerId.startsWith("rw-") && !found() && !chatOpen && !ours();
      const asked = signal<"" | "asking" | "none" | "failed">("");
      const ask = () => {
        asked.set("asking");
        askSessionWork(route.workerId, { again: true }).then(() => asked.set(sessionWorkOf(route.workerId) ? "" : "none"), () => asked.set("failed"));
      };
      effect(() => { if (resolved() && unlisted() && connection() === "connected" && untracked(asked) === "") untracked(ask); });
      const session = () => <Session nav={nav} workerId={untracked(found)?.id ?? route.workerId} hint={route.hint} brain={route.brain} from={route.from} active={() => on.top(index())} />;
      return (
        <If when={resolved()} else={<SessionLooking />}>
          {() => (
            <If when={elsewhere()} else={
              <If when={unlisted()} else={session()}>
                {() => (
                  <If when={asked() === "none" || asked() === "failed"} else={<SessionLooking />}>
                    <SessionNotListed failed={() => asked() === "failed"} retry={ask} allSessions={() => nav.push({ name: "allSessions" })} />
                  </If>
                )}
              </If>
            }>
              <ElsewhereSession id={route.workerId} worker={found} />
            </If>
          )}
        </If>
      );
    }
    case "allSessions": return <AllSessions nav={nav} />;
    case "feed": return <FeedPage card={route.card} back={() => nav.pop()} onTop={() => on.top(index())} />;
    case "feedCard": return <CardPage id={route.card} back={() => nav.pop()} onTop={() => on.top(index())} />;
    case "computer": return <ComputerPage nav={pageNav} onSwitchExecutor={openBrainHost} />;
    case "peer": return <ComputerDetail computerKey={route.key} />;
    case "pair": return <PairPage onScreen={() => isTop(index())} onPaired={() => goHome()} />;
    case "workThing": return <WorkThing thing={route.thing} nav={nav} askBrain={workLinks.askBrain} onTop={() => on.top(index())} />;
    case "workDetail": return <WorkDetail workId={route.workId} process={route.process} nav={nav} links={workLinks} onTop={() => on.top(index())} />;
    case "calendar":
    case "item":
    case "triggers":
    case "trigger":
    case "triggerCheck":
    case "run":
    case "workFile":
      return calendarRoute(route, nav);
    default:
      return <MorePageView route={route} nav={on.more} onPair={() => nav.push({ name: "pair" })} />;
  }
}

/**
 * A page learns whether there is a Back (the stack holds more than home) and what Back does: the
 * desktops and the web draw their own header, and on iOS and Android Back carries the connection
 * mark itself (SPEC §1.3). Around the stack, not each page: a NavStack's page must be its NavPage.
 */
function Paged<R>(props: { nav: NavStackState<R>; edge?: "main"; children: JSX.Element }) {
  const canGoBack = () => {
    const routes = props.nav.routes();
    if (routes.length < 2) return false;
    // On the Mac's wide window the left pane is the way back from the pages its rows open over Brain (w-session,
    // w-cal draw no Back); This Mac keeps its ‹ (w-mac), and a page opened from a page keeps it too.
    // With the pane hidden (core/shell/panes.ts) the page keeps its Back.
    return !(isMacApp() && leftShown() && routes.length === 2 && PANE_PAGES.has((routes[1] as { name: string }).name));
  };
  // A page the Mac's inspector put on the whole window goes back beside the thread (contract, Esc).
  const restore = () => (props.edge === "main" && inspectorEnlarged() ? restoreInspector : null);
  return <PageStack.Provider value={{ canGoBack, back: () => props.nav.pop(), edge: props.edge, restore }}>{props.children}</PageStack.Provider>;
}

/** The Mac's folded pane shows over the page (the rail's counts pressed). */
const peeking = computed(() => macRail() && railPeek());

/** The pages the Mac's left pane opens with its rows (a Session, a Work, Calendar and its items, All Sessions). */
const PANE_PAGES: ReadonlySet<string> = new Set(["session", "workDetail", "workThing", "calendar", "item", "triggers", "trigger", "run", "workFile", "allSessions"]);

function Stack() {
  return (
    <Paged nav={nav} edge="main">
      <NavStack state={nav} style={{ flex: 1 }}>{(route, index) => page(route, index)}</NavStack>
    </Paged>
  );
}

/** A beside page: nothing at the root (it is never drawn), else the preview the route names. */
function besidePage(route: BesideRoute, index: () => number): JSX.Element {
  if (route.name === "empty") return <View />;
  return page(route, index, BESIDE);
}

/**
 * The beside pane (core/web/beside.ts): the previews opened beside Brain. The first has no Back; × closes the pane
 * (the thread takes the width again) and a later preview's Back returns to the one before.
 */
function BesideStack() {
  const canGoBack = () => besideNav.routes().length > 2;
  return (
    <PageStack.Provider value={{ canGoBack, back: () => besideNav.pop(), close: () => closeBeside, enlarge: () => (inspector() ? enlargeInspector : null), edge: "beside" }}>
      <NavStack testID="beside-stack" state={besideNav} style={{ flex: 1 }}>
        {besidePage}
      </NavStack>
    </PageStack.Provider>
  );
}

/**
 * The Session's title for the browser tab, as its row and its page name it. A computed: the list
 * changes with every status line, and only a new title may rewrite the history entry.
 */
const pageTitle = computed((): string | null => {
  const place = currentPlace();
  if (place.key !== "session") return null;
  const worker = workers().find((w) => w.id === place.workerId);
  if (!worker) return null;
  const link = workLinkOf(worker);
  return sessionRowModel(worker, { workTitle: link?.workTitle, calendarLabel: link?.calendarLabel }).title || null;
});

/** What every layout lays over the stack. The floating screen stays in the right pane: docked at its right on wide when there is room, else in a corner. */
function Overlays(props: { bottomInset?: () => number }) {
  return (
    <>
      <ScreenFloatHost page={floatPage} onOpenPhone={openPhonePage} onOpenScreen={openScreenPage} bottomInset={props.bottomInset} leftInset={() => (leftShown() ? paneWidth() : 0)}
        tucked={screenTucked} onCount={(count, asking) => {
          screensUp.set(count);
          screenAsking.set(asking);
        }} onFocus={(inside) => screenFocused.set(inside)} />
      <AgentViewHost />
      <WhatsNewSheet />
      <NewSession onCreated={(workerId, fromSession, hint) => (fromSession ? replaceSession({ name: "session", workerId, hint }) : openSession(workerId, hint))} />
      <ServicesSheet onOpenSession={(workerId) => openSession(workerId)} />
      <AddBrowser />
      <DeviceAdded />
      <CalendarAlertCard />
      <DevWaitChip />
    </>
  );
}

/**
 * The app's frame (soft-final SPEC §14): one tree at every width. On wide (ui/shell/layout.ts: 1024 pt of usable
 * width, or 760 on its side, as an open foldable held like a book), on any device, the tray is the left pane beside
 * the one stack; otherwise the stack alone, as on a phone. Crossing the gate (a resize, a turn, folding or unfolding)
 * only adds or removes the pane: the stack, its pages, their scroll and what is typed stay as they were.
 */
export function Shell() {
  loadPaneWidth();
  loadPaneChoices();
  loadPreviewShare();
  loadScreenSlot();
  // On the desktops and the web every place has a URL and the tab a title (SPEC §14.5).
  if (!mobile) syncWebLocation({ place: currentPlace, snapshot, pageTitle, serverId: () => current()?.id ?? null, restore });
  adoptNameWhenConnected();
  // Narrow to wide: an open tray becomes the left pane (§14.6), and the phone's overlay does not come back when narrowed again.
  effect(() => {
    if (wide()) untracked(() => {
      if (trayOpen()) trayOpen.set(false);
      if (catOpen()) catOpen.set(false);
    });
  });
  // Crossing the split's gate: the previews above Brain move beside it, and back on the stack when it closes.
  effect(() => {
    const split = beside();
    untracked(() => {
      const main = nav.routes();
      const aside = besidePages();
      const next = crossBeside(split, main, aside, untracked(inspector));
      const changed = (a: readonly Route[], b: readonly Route[]) => a.length !== b.length || a.some((route, i) => route !== b[i]);
      if (changed(next.beside, aside)) {
        if (next.beside.length) setBesidePages(next.beside);
        else closeBeside();
      }
      if (changed(next.main, main)) nav.setRoutes(next.main);
    });
  });
  // Brain's terminal is Brain's host's: one the computer replaces (after a restart, or a lost Session resumed) takes the
  // open terminal with it, on whatever page of the stack it is.
  effect(() => {
    const host = brain()?.host_worker?.id;
    if (host) untracked(() => followBrainHost(host));
  });
  const strip = () => {
    const slot = screenSlot();
    return slot?.kind === "strip" ? slot.width : 0;
  };
  const below = () => {
    const slot = screenSlot();
    return slot?.kind === "below" ? slot.height : 0;
  };
  return (
    // On the Mac the window is transparent: the left pane is the sidebar material, the right pane paper (DESIGN-MAC.md §3).
    <View class={isMacApp() ? "flex-1" : "flex-1 bg-background"}>
      {/* The pane toggles over the window's top bar (a desktop window in the wide layout): first in the Tab order, drawn above the panes. */}
      <PaneToggles />
      {/* Clear of what the system draws at the sides: a phone's notch or island on its side, the iPhone Duo's
          84 pt status rail (right of its cover screen, right of its inner screen on its side). Every page, its
          composer, the tray and their controls lay out between them; the canvas runs on under the system's. */}
      <View class="flex-1 flex-row" style={{ paddingLeft: safeArea().left, paddingRight: safeArea().right }}>
        {/* Mewla for Mac's icon rail where the left pane would be (hidden, or a window under 1024): the counts stay. */}
        <If when={macRail()}><MacRail /></If>
        {/* Hidden by the person (core/shell/panes.ts), the pane is kept as it is (its scroll, its sections) and takes no room. */}
        {/* Folded into the Mac's rail, the pane peeks over the page from the rail's counts (`railPeek`), with the same state. */}
        <If when={peeking()}><View testID="rail-peek-scrim" class="absolute inset-0" style={{ zIndex: 9 }} onPress={() => railPeek.set(false)} accessibilityLabel="Close the pane" role="button" /></If>
        <If when={wide()}><View testID="left-column" class={peeking() ? "absolute bottom-0 top-0 flex-row shadow-float" : "h-full flex-row"}
            style={{ display: leftShown() || peeking() ? "flex" : "none", ...(peeking() ? { left: MAC_RAIL_WIDTH + safeArea().left, zIndex: 10 } : {}) }}
            onFocusIn={() => focusIn.left.set(true)} onFocusOut={() => focusIn.left.set(false)}>
            <LeftPane shown={() => leftShown() || peeking()} />
            <PaneHandle />
          </View></If>
        {/* An agent's screen on wide has its slot here (ui/shell/screenSlot.ts): a strip at the pane's right, or below the
            preview; the page lays out beside it, a handle between them, and the floating window stands over the slot. */}
        <View testID="right-pane" class={isMacApp() ? "flex-1 bg-background" : "flex-1"} onLayout={({ bounds }) => {
          rightPaneWidth.set(bounds.size.width);
          rightPaneHeight.set(bounds.size.height);
          paneBottom.set(bounds.origin.y + bounds.size.height);
        }}>
          <View class="flex-1 flex-row">
            <View class="h-full flex-col" style={!besideShown() || inspectorFloats() ? { flex: 1 } : { width: previewWidths().thread }}>
              <Stack />
              {/* A preview on the stack (no room beside the thread): the screen below it. */}
              <If when={!besideShown() && below()}><ScreenHandle axis="y" /><View testID="screen-slot" style={{ height: below() }} /></If>
            </View>
            {/* The handle between the thread and the preview. */}
            <If when={besideShown() && !inspectorFloats()}><SplitHandle /></If>
            {/* Kept while the split is up, so what it shows keeps its state under a page that covers both (Settings). On a
                Mac window too narrow for the three columns the inspector floats over the thread's right side. */}
            <If when={beside()}><View testID="beside-pane" class={inspectorFloats() ? "absolute bottom-0 right-0 top-0 flex-col overflow-hidden border-l-[0.5px] border-border bg-background shadow-float" : "h-full flex-1 flex-col overflow-hidden"}
                style={{ display: besideShown() ? "flex" : "none", ...(inspectorFloats() ? { width: floatWidth(), zIndex: 5 } : {}) }}
                onFocusIn={() => focusIn.right.set(true)} onFocusOut={() => focusIn.right.set(false)}>
                <BesideStack />
                <If when={besideShown() && below()}><ScreenHandle axis="y" /><View testID="screen-slot" style={{ height: below() }} /></If>
              </View></If>
            <If when={strip()}><ScreenHandle axis="x" /><View testID="screen-slot" class="h-full" style={{ width: strip() }} /></If>
          </View>
        </View>
      </View>
      {/* In the system's vertical bar, when there is one (the iPhone Duo): the page's controls and the app's places. */}
      <Rail />
      <Overlays bottomInset={belowSections} />
      <DesktopOverlays />
      <MenuHost />
      <SwitcherHost />
    </View>
  );
}

/**
 * Before any computer: pair one. A browser served by a computer first asks that computer to let
 * it in (BrowserJoin); "Use a pairing link" leads to the pairing page, as on a phone.
 */
export function FirstRun() {
  // Mewla for Mac joins its own daemon: no onboarding to pair a computer, it is this one.
  if (isMacApp()) return <MacStarting />;
  const web = platform.os === "web" && host.available();
  // A phone: the guided onboarding, which also shows the connected step after any pairing.
  if (!web) return <Onboarding onContinue={() => goHome()} onSettings={() => openPage({ name: "computer" })} />;
  const join = createNavStack<{ name: "join" } | { name: "pair" }>([{ name: "join" }]);
  return (
    <Paged nav={join}>
      <NavStack state={join} style={{ flex: 1 }}>
        {(route) => (<If when={route.name === "join"} else={<PairPage />}><BrowserJoin onPairingLink={() => join.push({ name: "pair" })} /></If>)}
      </NavStack>
    </Paged>
  );
}
