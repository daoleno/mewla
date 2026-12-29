import { cleanup, colorScheme, computed, effect, host, lifecycle, reduceMotion, signal, Storage, untracked } from "nsh";
import { newestTerminalAttach } from "../terminal/attach";
import { Application, GlobalShortcut, Tray, Window, type WindowRef } from "nsh/desktop";
import { ARRIVE_COUNT_MS, menuBarItem, menuBarReaction, PEEK_MS, peekOf, stopWords, withRunStop, type MenuBarItem, type MenuBarReaction } from "../../core/mac/menuBar";
import type { PetState } from "../../core/settings/petPreview";
import { catNow } from "../home/Cat";
import { brain, brainChat, connection, current, ready, workers } from "../session";
import { linkHooks } from "../kit/wait";
import { nav, openBrainTerminal, openPage, openSession } from "../shell/nav";
import { focusComposer } from "../shell/desktop/keys";
import { newestUploads } from "../more/files/newestUploads";
import { dayKey } from "../../core/calendar/agenda";
import { showCalendarDay } from "../calendar/CalendarPage";
import { clock } from "../calendar/clock";
import { showAlert } from "../shell/alert";
import { tray as trayState } from "../tray/state";
import { appUpdateOwner } from "../update/update";
import { appUpdateMenuItem } from "./appUpdateMenu";
import { grantRequestAction } from "../../core/screen/grantRequest";
import { getAgentUse } from "../../core/settings/computer";
import { guidePermission } from "./permissionGuide";
import { isMacApp, isThisMac, joinLocalDaemon, localProblem, macTitleBar, showMainWindow } from "./local";
import { MENU_BAR_CLIPS, MENU_BAR_IMAGES } from "./menubarImages";
import { startMacMenus } from "./menus";
import { atLogin, readStartAtLogin, setStartAtLogin, toggleStartAtLogin } from "./login";
import { openSettings, openSettingsPage } from "./settingsPlace";
import { macShortcut, offerShortcutOnce, openShortcutOffer, startQuickChatShortcut } from "./QuickChatShortcut";
import { openPairPhone } from "./PairPhone";
import { openPerch, PERCH, sendToBrain, togglePerch } from "./Perch";
import { relayProof } from "./relayProof";
import { bridgeProof } from "./bridgeProof";
import { openChatPath } from "../chat/links";
import { sessionFileStartedAt } from "../../core/files/sessionFilePreview";
import { startRunCard } from "./RunCard";
import { quickRun, stopBrainOnScreen } from "./glance";
import iRunLight from "./assets/menubar-run/run-light.png";
import iRunDark from "./assets/menubar-run/run-dark.png";

/** The perch's shortcut until the person picks another (DESIGN-MAC.md §2.2): ⌥Space, else ⇧⌘Space while another app
 * holds ⌥Space (owner 12-02). The host may name one of its own (`host.params.quickChatShortcut`), with no fallback. */
export const DEFAULT_PERCH_SHORTCUTS = ["alt+space", "mod+shift+space"] as const;

/** The shortcut the system gave the perch, or null while another app holds it (Settings › General shows it). */
const perchShortcut = macShortcut;

const LOGIN_DEFAULT_KEY = "mewla:mac:start_at_login_default";

type MacParams = { release?: boolean; quickChatShortcut?: string; startHidden?: boolean; startInactive?: boolean; devScript?: { perch?: boolean; quickSend?: string; pairPhone?: boolean; settings?: "general" | "permissions"; shortcutOffer?: boolean; terminal?: boolean; attach?: boolean; raise?: number; open?: "calendar" | "triggers" | "screen" | "computer"; trigger?: string; calendarDay?: number; calendarScene?: string; traySqueeze?: string; session?: string; size?: [number, number]; fullScreen?: boolean; minimize?: number; close?: number; perchAt?: number; update?: boolean; grant?: "asked" | "not_now"; imageInput?: boolean; imageSession?: string; file?: string; fileSession?: string; relay?: string; allow?: "screen_recording" | "accessibility"; allowAfter?: number; bridge?: boolean } };

/** The menu bar cat's clip playing: the arc while Brain's turn runs, or a reaction once; its frame and its time. */
type Playing = { clip: "arc" | MenuBarReaction; frame: number; ms: number };
const playing = signal<Playing | null>(null);

/** The peek's words while it shows (DESIGN-MAC.md §2.1). */
const peek = signal<string | null>(null);

/** Stop Mewla on this Mac…: asked in the window, with what stops; then the daemon stops and the app quits. */
async function stopMewla(): Promise<void> {
  showMainWindow();
  const answer = await showAlert({
    title: "Stop Mewla on this Mac?",
    description: stopWords(untracked(workers).filter((worker) => worker.status === "running").length),
    actions: [
      { id: "cancel", label: "Cancel", role: "cancel" },
      { id: "stop", label: "Stop Mewla", role: "destructive" },
    ],
  });
  if (answer.action !== "stop") return;
  try {
    await host.call("app.stop", {}, { timeout: 60_000 });
  } catch (error) {
    console.warn("stop mewla:", error);
    return;
  }
  Application.quit();
}

/** The Mac's own surfaces: this computer's daemon as the current server, the menu bar cat, the perch. */
export function startMac(): void {
  if (!isMacApp()) return;
  const params = host.params as MacParams;
  // The app runs with no window shown (the menu bar cat, the perch, its Dock icon) until Quit; the Dock's reopen
  // brings the window back. NSH 0.7's window model: the main window is the implicit first window `mount` opens (after this runs), and
  // a close press would close it for good, so it hides instead, as ⌘W does (menus.ts).
  Application.setQuitMode("explicit");
  Application.on("reopen", () => {
    console.log("app: reopen");
    showMainWindow();
  });
  // When the app is the one in front, in the log: what an update's hand-over waits on (ui/update/update.ts).
  effect(() => console.log(`app: lifecycle ${lifecycle()}`));
  // Started again for an update while the person used another app: NSH takes the focus as the window shows (the
  // activation lands a moment after the start, so it is given back once the app reports it active, not before); the
  // person's app gets it back, so this window is as not in use as the one it replaces was (update.ts).
  let gaveFocusBack = false;
  effect(() => {
    if (!params.startInactive || gaveFocusBack || lifecycle() !== "active") return;
    gaveFocusBack = true;
    void host.call("app.deactivate").catch(() => {});
  });
  let wired: WindowRef | null = null;
  effect(() => {
    const main = Window.get("main");
    if (!main) return;
    untracked(() => {
      if (main !== wired) {
        const first = wired === null;
        wired = main;
        main.set({ titleBar: macTitleBar(), transparent: true, closeOnPress: false });
        // Started again in place of a window that was closed (an update's hand-over, ui/update/update.ts): it stays
        // closed, only the menu bar cat, as before.
        if (first && params.startHidden) {
          console.log("window: main kept hidden, as the window this start replaced was");
          main.hide();
        } else {
          reenterFullScreen(main);
        }
      }
      // The close press's listener goes with this run of the effect, which runs again as the window hides and shows:
      // registered on every run, so every close hides it (registered once, the Dock's reopen left the close button
      // doing nothing: 0.4.30 gate, Mac run 45726960468). The first time the person closes the window, the quick
      // chat's shortcut is offered from the cat (§2.4, `m-shortcut`): its close button here, ⌘W in menus.ts. Their
      // close, not the window's state, which also goes hidden when it is minimized or the app hidden (⌘H).
      main.on("closePress", () => {
        main.hide();
        offerShortcutOnce();
      });
    });
  });
  // The traffic lights stay centred in the strip at every zoom (core/mac/strip.ts `lightsInset`).
  effect(() => {
    const titleBar = macTitleBar();
    untracked(() => wired?.set({ titleBar }));
  });
  // The window's shown/hidden state in the log (the lifecycle checks read it).
  let wasVisible: boolean | undefined;
  effect(() => {
    const visible = Window.get("main")?.state()?.visible;
    if (visible === undefined) return;
    if (visible !== wasVisible) console.log(`window: main ${visible ? "shown" : "hidden"}`);
    wasVisible = visible;
  });
  // This computer's daemon is the app's computer: join it once the stored computers are read.
  let joined = false;
  effect(() => {
    if (!ready() || joined) return;
    joined = true;
    void untracked(joinLocalDaemon);
  });
  // This Mac's own connection dropped: its daemon is asked again, so the pane says why in its words while it is down
  // (`mewla pair`'s own error), and its entry is made again if it went (owner 11-23).
  effect(() => {
    if (!joined || connection() !== "waiting" || !isThisMac(current())) return;
    void untracked(joinLocalDaemon);
  });
  // Try again on This Mac asks its daemon again too (its entry made or moved, the connection rebound), not only the
  // connection that failed.
  const reconnect = linkHooks.reconnect;
  linkHooks.reconnect = () => {
    reconnect();
    if (isThisMac(untracked(current))) void joinLocalDaemon();
  };
  // And once it answers again, the reason goes with it, without waiting for the next ask.
  effect(() => {
    if (connection() === "connected" && isThisMac(current())) untracked(() => localProblem.set(""));
  });

  const cat = computed(() => menuBarItem({ cat: catNow(), needs: trayState().needs.length }));
  // The menu bar cat moves only to react, once (P3): the arrival when something starts to need the person, the nod
  // when a Work comes back done; and the arc turns while Brain's turn runs. Under reduced motion nothing moves.
  let last: { item: MenuBarItem; cat: PetState } | null = null;
  effect(() => {
    const now = { item: cat(), cat: catNow() };
    const reaction = menuBarReaction(last, now);
    last = now;
    const clip = now.item.image === "arc" ? "arc" : reaction;
    untracked(() => playing.set(clip && !reduceMotion() ? { clip, frame: 0, ms: 0 } : null));
  });
  // The peek: a request that starts needing the person while the perch is closed says who asks and what for 6 s, once
  // per request; none for what was there at launch, none under reduced motion (the count only).
  const peeked = new Set<string>();
  // What arrives with the first snapshot after connecting was already there.
  let connectedAt = 0;
  effect(() => {
    if (connection() === "connected") connectedAt = Date.now();
  });
  effect(() => {
    const needs = trayState().needs;
    untracked(() => {
      const next = peekOf(peeked, needs);
      for (const need of needs) peeked.add(need.key);
      if (!next || !connectedAt || Date.now() - connectedAt < 5_000 || reduceMotion() || Window.get(PERCH)) return;
      peek.set(next.words);
      setTimeout(() => untracked(peek) === next.words && peek.set(null), PEEK_MS);
    });
  });
  effect(() => {
    const clip = playing()?.clip;
    if (!clip) return;
    const { frames, frameMs, loop } = MENU_BAR_CLIPS[clip === "arrive" ? (colorScheme() === "dark" ? "arrive-dark" : "arrive-light") : clip];
    const timer = setInterval(() => {
      const now = untracked(playing);
      if (!now) return;
      const frame = now.frame + 1;
      if (frame < frames.length) playing.set({ ...now, frame, ms: now.ms + frameMs });
      else if (loop) playing.set({ ...now, frame: 0, ms: now.ms + frameMs });
      else playing.set(null);
    }, frameMs);
    cleanup(() => clearInterval(timer));
  });
  readStartAtLogin();
  // Start at login is on by default (it is how the cat comes back, DESIGN-MAC.md §2.4), once: the person's choice
  // stands after that. Only the release; Mewla Dev never registers a login item.
  if (params.release) {
    void Storage.getItem(LOGIN_DEFAULT_KEY).then(async (done) => {
      if (done) return;
      // Only once the daemon's LaunchAgent is registered (client/macos agent.rs `wait_configured`): the two never
      // write to Background Task Management at once.
      await host.call("app.configured", {}, { timeout: 310_000 }).catch(() => false);
      // What the system says afterwards is logged: the release's first run is proven by it (macos-app.yml, `update`).
      return setStartAtLogin(true).then(() => Application.launchAtLogin()).then((on) => { console.log(`start at login: ${on ? "on" : "off"} after the first run's default`); return Storage.setItem(LOGIN_DEFAULT_KEY, "1"); });
    }).catch((error) => console.warn("start at login:", error));
  }

  // The menu bar cat: a click opens the perch under it; a right-click (or ⌃-click) opens the menu.
  const traySpec = () => {
    const now = cat();
    const play = playing();
    // The seal's red is drawn in the image, one per appearance: the app's own, as the stock host gives no menu bar
    // appearance (the face is ink on a light bar, white on a dark one).
    const dark = colorScheme() === "dark";
    const clipName = play && (play.clip === "arrive" ? (dark ? "arrive-dark" : "arrive-light") : play.clip);
    const clip = clipName ? MENU_BAR_CLIPS[clipName] : null;
    // Still images; under reduced motion the arc rests on its frame 03 (DESIGN-MAC.md §2.1).
    const still = { quiet: MENU_BAR_IMAGES.quiet, offline: MENU_BAR_IMAGES.offline, arc: MENU_BAR_CLIPS.arc.frames[3], needs: dark ? MENU_BAR_IMAGES["needs-dark"] : MENU_BAR_IMAGES["needs-light"] };
    const counting = now.needs > 0 && (play?.clip !== "arrive" || play.ms >= ARRIVE_COUNT_MS);
    const frame = clip ? Math.min(play!.frame, clip.frames.length - 1) : 0;
    // Brain on the screen (Screen in Quick Chat): the cat with a blue dot, still, for the whole run; Stop heads its menu.
    const run = quickRun() !== null;
    return {
      iconName: run ? `run:${dark ? "dark" : "light"}` : clip ? `${clipName}:${frame}` : `${now.image}:${dark ? "dark" : "light"}`,
      icon: run ? (dark ? iRunDark : iRunLight) : clip ? clip.frames[frame] : still[now.image],
      tooltip: connection() === "connected" ? "Mewla" : "Mewla: connecting",
      title: peek() ? [{ text: peek()! }] : counting ? [{ text: String(now.needs) }] : undefined,
      // The cat's menu as the design draws it (DESIGN-MAC.md §2.1, `m-menu`).
      menu: withRunStop([
        { label: "Open Mewla", onSelect: showMainWindow },
        { label: "Quick chat", shortcut: perchShortcut() ?? undefined, onSelect: () => openPerch() },
        { type: "separator" as const },
        { label: "Pair a phone…", onSelect: () => void openPairPhone() },
        { label: "Settings…", shortcut: "mod+,", onSelect: openSettings },
        { type: "separator" as const },
        {
          label: "Start at login",
          checked: atLogin(),
          onSelect: toggleStartAtLogin,
        },
        ...appUpdateMenuItem(appUpdateOwner().state(), () => appUpdateOwner().press()),
        { type: "separator" as const },
        { label: "Stop Mewla on this Mac…", onSelect: () => void stopMewla() },
        { label: "Quit Mewla", shortcut: "mod+q", onSelect: () => Application.quit() },
      ], run, () => void stopBrainOnScreen().catch((error) => console.warn("stop:", error))),
    };
  };
  // Set again only when what it shows changes. Each Tray.set gives the menu's rows new ids and drops the old ones'
  // handlers, so a row chosen in a menu opened before it did nothing (the walk of 11-22: Pair a phone… from the cat,
  // while each daemon snapshot set the same tray again). The key names the icon (its clip and frame, or the still);
  // JSON leaves the handlers out.
  const trayKey = computed(() => {
    const { icon: _icon, ...shown } = traySpec();
    return JSON.stringify(shown);
  });
  effect(() => {
    trayKey();
    untracked(() => {
      const { iconName: _name, ...spec } = traySpec();
      Tray.set({ ...spec, onClick: ({ bounds }) => togglePerch(bounds) });
    });
  });

  startMacMenus(perchShortcut);
  startRunCard();

  void startQuickChatShortcut(params.quickChatShortcut ? [params.quickChatShortcut] : DEFAULT_PERCH_SHORTCUTS, () => togglePerch());

  // Mewla Dev's proof script (host.params.devScript, set only by the Dev host): once this Mac's daemon answers, the
  // perch opens as the shortcut opens it (perch) and the phone pairing window opens (pairPhone); once Brain's chat is
  // open, the perch sends one line (quickSend).
  const script = params.devScript;
  if (script) {
    let connected = false;
    let sent = false;
    let terminal = false;
    let imaged = false;
    // The page on top of the window's stack, each time it changes: what a capture of the window should show.
    let top = "";
    effect(() => {
      const route = nav.routes().at(-1) as { name: string; workerId?: string } | undefined;
      const now = route ? `${route.name}${route.workerId ? ` ${route.workerId}` : ""}` : "";
      if (now !== top) console.log(`dev script: page ${(top = now)}`);
    });
    if (script.imageInput) imageInputLog();
    // Image input in a Session's chat and a Work's reply box too: the run makes them on this daemon (a Session named
    // so, which the daemon names "<name> (<id>)"; a Work of that id); each opens once it exists, its composer taking
    // the keyboard itself: a Session opens beside Brain, and `focusComposer` is Brain's there.
    if (script.imageSession) openOnceThere("session", () => untracked(workers).find((worker) => worker.name.startsWith(script.imageSession!))?.id, () => workers(), (id) => openSession(id, { focusComposer: true }), () => {});
    // A file a Session's reply names, opened as a tap on it opens it (chat/links.ts `openChatPath`), read through that
    // Session (a Session named `fileSession`): the file preview proofs (owner 12-09, a PDF that never loaded).
    if (script.file && script.fileSession) {
      openOnceThere("file", () => untracked(workers).find((worker) => worker.name.startsWith(script.fileSession!) && worker.process_id)?.id, () => workers(), (id) => {
        const worker = untracked(workers).find((w) => w.id === id)!;
        const startedAt = sessionFileStartedAt(worker.started_at);
        openChatPath(script.file!, { identity: () => (startedAt ? { workerId: worker.id, processId: worker.process_id!, startedAt } : null), notice: (text) => console.log(`dev script: file: ${text}`) });
      });
    }
    // The app's lifecycle as NSH tells it (on a Mac `background` is hidden or covered): whether the window could draw.
    effect(() => console.log(`dev script: lifecycle ${lifecycle()}`));
    // The connection to the daemon, each time it changes: a daemon restart shows as waiting, then connected again.
    effect(() => console.log(`dev script: connection ${connection()}`));
    effect(() => {
      if (!current() || connection() !== "connected") return;
      const chat = Boolean(brainChat());
      const hostId = brain()?.host_worker?.id ?? "";
      untracked(() => {
        if (!connected) {
          connected = true;
          console.log("dev script: connected");
          // The dialog first: it brings the window forward, which would close an open perch (it closes on blur).
          if (script.pairPhone) openPairPhone();
          // Settings and the shortcut offer for the side-by-side captures (m-settings, m-access, m-shortcut).
          if (script.settings) openSettingsPage(script.settings);
          if (script.shortcutOffer) openShortcutOffer();
          if (script.perch && !script.quickSend) togglePerch();
          // A page and the window's size for the captures beside w-cal, w-screen, w-mac, w-small and w-full.
          if (script.open) openPage(({ calendar: { name: "calendar" }, triggers: { name: "calendar" }, screen: { name: "screen" }, computer: { name: "computer" } } as const)[script.open]);
          // Calendar's own pages for the captures beside its mocks: the Triggers page (over Calendar, as its row opens
          // it), one Trigger, Month on a day `calendarDay` days from today.
          if (script.open === "triggers") nav.push({ name: "triggers" });
          if (script.trigger) nav.push({ name: "trigger", id: script.trigger });
          if (typeof script.calendarDay === "number") showCalendarDay(dayKey(untracked(clock), script.calendarDay));
          // A Session's page (the fidelity captures' busy desk, macos-fidelity.yml).
          if (script.session) openSession(script.session);
          if (script.size) Window.get("main")?.setBounds({ size: { width: script.size[0], height: script.size[1] } });
          if (script.fullScreen) Window.get("main")?.setMode("fullScreen");
          // `minimize` seconds later the window goes to the Dock.
          // The app's own update (macos-app.yml, `update`): once a newer release is found it is taken, as the row's button takes it.
          if (script.update) void updateProof();
          if (script.grant) void grantProof(script.grant);
          // A computer on Mewla Relay: relay, LAN and back as the run cuts the network (relayProof.ts).
          // Never in a release app: it pairs a code with no confirmation (security review 11-23, finding 6).
          if (script.relay && !params.release) void relayProof(script.relay);
          // `allowAfter` seconds later instead of at once (the permission guide walk's main-window entry: the screen is
          // read before the request).
          if (script.allow) {
            const permission = script.allow;
            if (script.allowAfter) setTimeout(() => void allowProof(permission), script.allowAfter * 1000);
            else void allowProof(permission);
          }
          if (script.bridge) void bridgeProof();
          if (script.minimize) setTimeout(() => { Window.get("main")?.minimize(); console.log("dev script: minimized"); }, script.minimize * 1000);
          // `close` seconds later the window closes as its close button closes it (macos-app.yml: a hand-over keeps it closed).
          if (script.close) setTimeout(() => { Window.get("main")?.hide(); console.log("dev script: closed"); }, script.close * 1000);
          // `perchAt` seconds later the perch opens as its shortcut opens it (a run on the screen: on Stop).
          if (script.perchAt) setTimeout(() => { togglePerch(); console.log("dev script: perch opened"); }, script.perchAt * 1000);
        }
        // Brain's host's terminal in the window (the Mac's terminal view: libghostty-vt in an AppKit view, client/macos/src/terminal).
        if (!terminal && script.terminal && hostId) {
          terminal = true;
          openBrainTerminal(hostId);
          console.log(`dev script: terminal ${hostId}`);
          if (script.attach) void attachProof();
          // `raise` seconds later the window comes in front for a capture: shown, never focused (in the background the
          // app does not activate and takes no keys).
          if (script.raise) {
            setTimeout(() => {
              Window.get("main")?.show();
              console.log("dev script: raised");
            }, script.raise * 1000);
          }
        }
        // Image input (macos-image-input.yml): Brain's composer takes the keyboard once its chat is open; the run then
        // pastes and drags into the window as a person does.
        if (!imaged && script.imageInput && chat) {
          imaged = true;
          setTimeout(() => {
            focusComposer();
            console.log("dev script: image ready");
          }, 1500);
        }
        if (!sent && script.quickSend && chat) {
          sent = true;
          togglePerch();
          console.log(`dev script: perch sent ${sendToBrain(script.quickSend)}`);
        }
      });
    });
  }
}

/** Opens the page of what `find` names once it exists (`watch` changes as it may come), then focuses its composer. */
/**
 * The window kept in full screen (`restoreBounds`, client/macos/src/main.rs) comes back in full screen. NSH 0.7 holds a
 * kept full screen until the window first shows and enters it then, into a Space macOS never brings up: the app runs
 * with no window on screen (NSH-ISSUE-fullscreen-relaunch.md; the Mac capture run saw it on every launch after its
 * full screen one). So, once it shows: out of that full screen, and into it again from the shown window, as a person's
 * own ⌃⌘F does, which macOS brings up.
 */
function reenterFullScreen(main: WindowRef): void {
  const pending = signal(false);
  void Storage.getItem("nsh.window:main").then((kept) => {
    try {
      if ((JSON.parse(kept ?? "null") as { mode?: string } | null)?.mode === "fullScreen") pending.set(true);
    } catch {
      // Nothing kept, or not a placement: it opens as NSH opens it.
    }
  });
  effect(() => {
    const state = main.state();
    if (!pending() || !state?.visible) return;
    if (state.mode === "fullScreen") return untracked(() => main.setMode("normal"));
    pending.set(false);
    console.log("window: main back in full screen");
    untracked(() => main.setMode("fullScreen"));
  });
}

function openOnceThere(what: string, find: () => string | undefined, watch: () => unknown, open: (id: string) => void, focus: () => void = focusComposer): void {
  let opened = false;
  effect(() => {
    watch();
    const id = find();
    if (opened || !id) return;
    opened = true;
    untracked(() => open(id));
    setTimeout(() => {
      focus();
      console.log(`dev script: ${what} ready ${id}`);
    }, 1500);
  });
}

/**
 * The image input run's log (macos-image-input.yml): the chips of the newest composer (Brain's, then a Session's or
 * a Work's as the run opens them) each time they change (how many, each one's state and name). Send empties them; the
 * run's capture shows the message they went with.
 */
function imageInputLog(): void {
  effect(() => {
    const items = newestUploads()?.items() ?? [];
    console.log(`dev script: chips ${items.length}${items.map((item) => ` [${item.status} ${item.asset.name}${item.error ? `: ${item.error}` : ""}]`).join("")}`);
  });
}

/**
 * The permission flow's proof (macos-permissions.yml, macos-permission-guide.yml): Privacy & access's Allow for one grant
 * (the host's guide: macOS's own request first, else System Settings with the panel; the daemon following the grant),
 * the step the host answered, then every state the daemon reads for the grants, as it changes.
 */
async function allowProof(permission: "screen_recording" | "accessibility"): Promise<void> {
  const server = untracked(current);
  if (!server) return;
  let last = "";
  const read = async () => {
    const status = await getAgentUse(server);
    const line = (status.computer?.permissions ?? []).map((grant) => `${grant.id}=${grant.state}`).join(" ");
    if (line !== last) console.log(`dev script: grants ${(last = line)}`);
  };
  await read().catch(() => {});
  try {
    const { answer } = await guidePermission(server, permission, {
      onLine: (line) => console.log(`dev script: line ${permission}: ${line}`),
      onGiven: () => console.log(`dev script: given ${permission}`),
    });
    console.log(`dev script: allow ${permission}: ${answer ? `${answer.step} (listed ${answer.listed})` : "no answer"}`);
  } catch (error) {
    console.log(`dev script: allow failed ${error instanceof Error ? error.message : String(error)}`);
  }
  setInterval(() => void read().catch(() => {}), 1_000);
}

/**
 * The permission card's proof (macos-app.yml, `grant`): the run asks for a grant with `mewla agent-use need`; once the card is in
 * Brain's thread it is logged, and `not_now` presses that button as the card does (the card's own request). Every state it
 * shows is logged.
 */
async function grantProof(press: "asked" | "not_now"): Promise<void> {
  const card = () => (brainChat()?.current.conversation?.events ?? []).filter((event) => event.source === "grant_request").at(-1);
  const until = async (ok: () => boolean, ms = 90_000) => {
    for (let waited = 0; !ok(); waited += 250) {
      if (waited > ms) return false;
      await new Promise((resolve) => setTimeout(resolve, 250));
    }
    return true;
  };
  if (!(await until(() => Boolean(card())))) return void console.log("dev script: grant stopped (no card)");
  // The run's `mewla agent-use need` may still be answering: the card pressed is the newest, once the thread has settled.
  await new Promise((resolve) => setTimeout(resolve, 8_000));
  console.log(`dev script: grant card ${card()!.status} ${card()!.grant_permission} "${card()!.body}"`);
  const server = untracked(current);
  if (press === "asked" || !server) return;
  try {
    await grantRequestAction(server, card()!.id, press);
    await until(() => card()!.status !== "asked", 15_000);
    console.log(`dev script: grant pressed ${press}: card ${card()!.status}`);
  } catch (error) {
    console.log(`dev script: grant press failed ${error instanceof Error ? error.message : String(error)}`);
  }
}

/**
 * The update proof (macos-app.yml, `update`; macos-release.yml): a release app finds the newer Mewla a loopback manifest
 * offers and downloads it on its own, with no press (the states it goes through are logged: checking, downloading,
 * ready); it waits `hold` seconds so the run can capture the window with its Update button, then takes it as the
 * button does, and the app restarts as the new version. The new app logs that it is current.
 */
async function updateProof(hold = 12): Promise<void> {
  const owner = appUpdateOwner();
  // Every state the update goes through, read every 100 ms (an effect here logged only the first): a press's
  // `installing` lasts a second or two before the window starts again as the new app.
  let shown = "";
  const note = () => {
    const kind = owner.state().kind;
    if (kind !== shown) console.log(`dev script: update ${(shown = kind)}`);
  };
  note();
  setInterval(note, 100);
  const until = async (ok: () => boolean, ms = 90_000) => {
    for (let waited = 0; !ok(); waited += 250) {
      if (waited > ms) return false;
      await new Promise((resolve) => setTimeout(resolve, 250));
    }
    return true;
  };
  // An install that can replace itself downloads by itself and settles at `ready`; `available` is the install that
  // cannot (the release page opens), so there is nothing here to press.
  if (!(await until(() => ["ready", "available", "failed", "current", "checkFailed"].includes(owner.state().kind)))) return void console.log("dev script: update stopped (no answer)");
  const state = owner.state();
  if (state.kind !== "ready") return void console.log(`dev script: update none (${state.kind})`);
  console.log(`dev script: update ready ${state.update.version}: downloaded and waiting, nothing pressed`);
  console.log(`dev script: update found ${state.update.version}`);
  // The cat's menu row for this state, from the function the menu's items come from (a run cannot open a menu bar item's menu).
  console.log(`dev script: menu row ${JSON.stringify(appUpdateMenuItem(state, () => {}).flatMap((item) => ("label" in item ? [item.label] : [])))}`);
  await new Promise((resolve) => setTimeout(resolve, hold * 1000));
  owner.press();
}

/**
 * Mewla Dev's terminal attach proof (macos-app.yml, `attach`): through the terminal's own Attach, one file that goes up
 * (its path typed at the prompt), one that can't (a name over the 1024 bytes uploads allow: a failed chip), a large one
 * cancelled while it uploads, another large one still uploading when the run captures the window; then Retry on the
 * failed one. Cancel and Retry are called as their buttons call them.
 */
async function attachProof(): Promise<void> {
  const until = async (ok: () => boolean, ms = 60_000, step = 250) => {
    for (let waited = 0; !ok(); waited += step) {
      if (waited > ms) throw new Error("timed out");
      await new Promise((resolve) => setTimeout(resolve, step));
    }
  };
  try {
    await until(() => Boolean(newestTerminalAttach()?.uploads.canAttach()));
    const uploads = newestTerminalAttach()!.uploads;
    const settled = () => uploads.items().every((item) => item.status === "failed");
    uploads.add([new File(["Mewla Dev's attach proof\n"], "proof notes.txt", { type: "text/plain" })]);
    console.log("dev script: attach sent");
    await until(settled);
    uploads.add([new File(["refused"], `${"n".repeat(1100)}.txt`, { type: "text/plain" })]);
    await until(() => uploads.items().some((item) => item.status === "failed"));
    console.log(`dev script: attach failed ${uploads.items().find((item) => item.status === "failed")?.error ?? ""}`);
    // Cancel lands while the 1 GB one uploads: as soon as the queue starts it, seen within 10 ms, where 1 GB takes seconds
    // even on a fast runner (a cancel after a fixed hold missed it once runners got faster, run 45193456865).
    const bytes = new Uint8Array(1 << 30);
    const uploading = () => uploads.items().find((item) => item.status === "uploading");
    uploads.add([new File([bytes], "screen recording.mov", { type: "video/quicktime" })]);
    await until(() => Boolean(uploading()), 60_000, 10);
    const large = uploading();
    if (large) {
      uploads.remove(large.id);
      console.log(`dev script: attach cancelled (${uploads.items().some((item) => item.id === large.id) ? "still listed" : "gone"})`);
    } else console.log("dev script: attach cancel missed (the large one was up already)");
    // Another large one, left uploading for the run's capture of the chip over the grid (not asserted).
    uploads.add([new File([bytes], "screen recording 2.mov", { type: "video/quicktime" })]);
    await until(() => Boolean(uploading()));
    console.log("dev script: attach uploading");
    await new Promise((resolve) => setTimeout(resolve, 3000));
    const failed = uploads.items().find((item) => item.status === "failed");
    if (failed) {
      uploads.retry(failed.id);
      await until(() => uploads.items().find((item) => item.id === failed.id)?.status === "failed");
      console.log(`dev script: attach retried, failed again: ${uploads.items().find((item) => item.id === failed.id)?.error ?? ""}`);
    }
    console.log("dev script: attach done");
  } catch (error) {
    console.log(`dev script: attach stopped ${error instanceof Error ? error.message : String(error)}`);
  }
}
