import { cleanup, computed, effect, signal, Storage, Text, untracked, View, type JSX } from "nsh";
import { isAvailable as mobile } from "nsh/mobile";
import { inFront } from "../kit/inFront";
import { floatPlaceholder, phoneMode } from "../../core/phone/setup";
import {
  displayShown,
  displaySource,
  FLOAT_HIDDEN_KEY,
  floatRetryDelay,
  floatSources,
  hideKey,
  macSource,
  parseHiddenKeys,
  unhiddenOn,
  withHidden,
  phoneSource,
  pickSource,
  requestId,
  screenTarget,
  type FloatPage,
  withoutCarded,
  type ScreenSource,
} from "../../core/screen/float";
import { haltDisplay, listDisplays, SCREEN_TOO_OLD, tellPhoneView, screenRequest, ScreenRequestError, type ScreenAgent } from "../../core/screen/screen";
import { floatedScreenAgents } from "../../core/screen/screenPageModel";
import { mayUseScreen } from "../../core/sessions/workerStatusPresentation";
import type { StoredServer } from "../../core/storedServerContract";
import { Spinner } from "../kit/kit";
import { LINUX_MODIFIERS, MAC_MODIFIERS, RemoteSession, RemoteView } from "../more/screen/RemoteView";
import { RESHAPE_SETTLE_MS } from "../../core/screen/stage";
import { PhoneLiveView } from "../phone/contract";
import { phoneAvailable, phoneControl, phoneStatus } from "../phone/state";
import { current, workers } from "../session";
import { ScreenFloat, type FloatMenuItem } from "./ScreenFloat";
import { phoneViewShape } from "../screenview/room";
import { agentDisplays, forgetDisplays, heardDisplays, picturesGiven } from "./agentDisplays";

/** How often the current computer is asked which agents use a screen, while one might. */
const POLL_MS = 3_000;
/** How often, while nothing runs, while a display an agent left (a sign-in page for the person) is still open. */
const LEFT_OPEN_POLL_MS = 15_000;
/** Frames the phone's small window asks for, and the width in steps so a resize does not ask again at every move. */
const PHONE_FPS = 4;
const FRAME_STEP = 120;
const FRAME_MIN = 240;
const FRAME_MAX = 720;

export interface ScreenFloatHostProps {
  /** The page the person is on: whose it is, and whether it is Screen or the Phone page (on screen, not just mounted under a hidden tab). */
  page: () => FloatPage;
  onOpenPhone: () => void;
  /** Opens Screen (for a display, at its Worker's). */
  onOpenScreen: (worker: string | null) => void;
  /** What lies under the window's area at the bottom (the tab bar). */
  bottomInset?: () => number;
  /** What lies left of it (the wide layout's left pane). */
  leftInset?: () => number;
  /** The person hid the right column its slot is in: no window is drawn until it shows again (what is up is kept). */
  tucked?: () => boolean;
  /** Hears how many screens are up for the page shown, drawn or tucked away, and whether one asks for the person. */
  onCount?: (count: number, asking: boolean) => void;
  /** Hears the keyboard focus come into the window and leave it (gone with the window too: another screen, another computer, tucked). */
  onFocus?: (inside: boolean) => void;
}

/**
 * The floating live view of whichever agent screen the person is near: while the agent of the Session or
 * Work file on screen uses the phone, its Linux display or the Mac, it floats over the page. Mounted once
 * above the app's sections; each screen's own page is the full view and hides it there. From the Expo
 * app's ScreenFloatHost.
 */
export function ScreenFloatHost(props: ScreenFloatHostProps) {
  const displays = agentDisplays;
  forgetDisplays();
  const mac = signal<ScreenAgent[]>([]);
  const picked = signal<string | null>(null);
  const tick = signal(0);
  const refresh = () => tick.set(tick() + 1);
  // A display that was up stays up between the agent's actions while its Worker runs.
  let shown = new Set<string>();
  let missing = { server: "", display: false, mac: false };
  /** What last made the reads below start now: a display staying open only changes how often they repeat. */
  let lastWake = "";

  // A computed: only whether something runs. A Session's own news (its activity, its output, several a second
  // while Workers run) must not run the reads below again: each one signs two requests on the JS thread, and
  // Brain's thread stuttered under them (owner 11-13).
  const running = computed(() => workers().some(mayUseScreen));
  const mayUse = () => running();
  // A display outlives its agent's turn (a page left for the person); while one is open it is read now and then.
  const leftOpen = computed(() => displays().length > 0);

  // A new computer: nothing to show until the next read. Nothing that could use a screen: no Mac agents.
  let reset = "";
  let resetServer = "";
  effect(() => {
    const server = current()?.id ?? "";
    const key = `${server}:${mayUse()}`;
    untracked(() => {
      if (key === reset) return;
      reset = key;
      mac.set([]);
      if (server !== resetServer) forgetDisplays();
      resetServer = server;
    });
  });

  // Asks while something could be using a screen and the app is in front: often while an agent runs, now and then while
  // a display it left is open, and once otherwise (coming to the front, a new computer), so a page left for the person
  // shows on its Work card. Never asks an endpoint the computer has said it lacks.
  /** The computer that heard this phone's view, and the view it heard. */
  let toldView = "";
  effect(() => {
    const server = current();
    const active = inFront();
    const enabled = mayUse();
    const lingering = leftOpen();
    tick();
    if (!server || !active) {
      lastWake = ""; // coming back to the front reads again
      return;
    }
    let stopped = false;
    if (missing.server !== server.id) missing = { server: server.id, display: false, mac: false };
    const read = async () => {
      const gone = missing;
      const [shownNow, status] = await Promise.all([
        gone.display
          ? null
          : listDisplays(server).then(
              (result) => {
                if (!result.available) gone.display = true;
                return result;
              },
              (error) => {
                if (error instanceof ScreenRequestError && (error.status === 404 || error.status === 503)) gone.display = true;
                return null;
              },
            ),
        gone.mac || !enabled
          ? null
          : screenRequest(server).then(
              (result) => {
                if (!result.supported) gone.mac = true;
                return result;
              },
              () => null,
            ),
      ]);
      if (stopped || current()?.id !== server.id) return;
      if (shownNow) heardDisplays(shownNow);
      const fit = shownNow?.pictures ? untracked(phoneViewShape) : undefined;
      if (fit && toldView !== `${server.id}|${fit}`) {
        toldView = `${server.id}|${fit}`;
        void tellPhoneView(server, fit).catch(() => {}); // an older computer takes no such word
      }
      if (status) mac.set(floatedScreenAgents(status));
    };
    const wake = `${server.id}:${enabled}:${tick()}`;
    if (wake !== lastWake) void read();
    lastWake = wake;
    const every = enabled ? POLL_MS : lingering ? LEFT_OPEN_POLL_MS : 0;
    const timer = every ? setInterval(() => void read(), every) : undefined;
    return () => {
      stopped = true;
      if (timer) clearInterval(timer);
    };
  });

  // The agent on the phone asks the person to take over: each request has its own id, so one hidden in an earlier
  // request comes back for the next.
  let requests = 0;
  const phoneRequest = computed<{ text: string; id: string } | null>((previous?: { text: string; id: string } | null) => requestId(previous ?? null, phoneStatus()?.handoff ?? null, () => `${++requests}`));
  const all = computed<ScreenSource[]>(() => {
    const list = workers();
    const out: ScreenSource[] = [];
    const phone = phoneAvailable() ? phoneSource(phoneStatus(), list, phoneRequest()?.id ?? null) : null;
    if (phone) out.push(phone);
    for (const display of displays()) {
      const worker = list.find((candidate) => candidate.id === display.id);
      const key = `display:${display.id}`;
      if (displayShown(display, { running: mayUseScreen(worker), shown: shown.has(key) })) {
        out.push(displaySource(display, worker?.name));
      }
    }
    for (const agent of mac()) out.push(macSource({ ...agent, name: agent.name || list.find((candidate) => candidate.id === agent.worker)?.name }));
    return out;
  });
  // Up stays up while hidden or under Screen: brought back, a display is still the one that was up.
  effect(() => {
    const keys = all().filter((s) => s.kind === "display").map((s) => s.key);
    untracked(() => {
      shown = new Set(keys);
    });
  });

  // What the person hid, per computer and kept across launches; it comes back from the screen's own page.
  const hidden = signal<readonly string[]>([]);
  const hiddenSet = computed(() => new Set(hidden()));
  let hiddenServer = "";
  const keepHidden = (server: string, keys: readonly string[]) => {
    hidden.set(keys);
    void Storage.setItem(`${FLOAT_HIDDEN_KEY}:${server}`, JSON.stringify(keys)).catch(() => undefined);
  };
  effect(() => {
    const server = current()?.id ?? "";
    untracked(() => {
      if (server === hiddenServer) return;
      hiddenServer = server;
      hidden.set([]);
      hiddenDuring.set(new Map());
      if (!server) return;
      void Storage.getItem(`${FLOAT_HIDDEN_KEY}:${server}`)
        .then((saved) => {
          if (hiddenServer === server) hidden.set(unhiddenOn(parseHiddenKeys(saved), props.page()));
        })
        .catch(() => undefined);
    });
  });
  // The request each window was hidden in: hidden while its agent asks, it stays hidden until the next request.
  const hiddenDuring = signal<ReadonlyMap<string, string>>(new Map());
  const hide = (source: ScreenSource) => {
    const server = current()?.id;
    if (!server) return;
    const key = hideKey(source);
    keepHidden(server, withHidden(hidden(), key));
    if (source.asking) hiddenDuring.set(new Map([...hiddenDuring(), [key, source.asking]]));
  };
  // A window that closed itself (its view could not come back): until the screen goes and comes again, its page opens,
  // the app comes back to the front, or another computer is current.
  const closed = signal<ReadonlySet<string>>(new Set());
  const reopen = (keep: (key: string) => boolean) => {
    const now = closed();
    const next = new Set([...now].filter(keep));
    if (next.size !== now.size) closed.set(next);
  };
  effect(() => {
    const page = props.page();
    untracked(() => {
      const server = current()?.id;
      const kept = unhiddenOn(hidden(), page);
      if (server && kept !== hidden()) keepHidden(server, kept);
      reopen((key) => !(key === "phone" ? page.phonePage : page.screenPage));
    });
  });
  effect(() => {
    const keys = new Set(all().map((s) => s.key));
    untracked(() => reopen((key) => keys.has(key)));
  });
  effect(() => {
    current();
    if (inFront()) untracked(() => reopen(() => false));
  });

  const sources = computed(() => floatSources(picturesGiven() ? withoutCarded(all(), displays(), props.page().thread) : all(), props.page(), hiddenSet(), closed(), hiddenDuring()));
  const source = () => pickSource(sources(), picked());
  effect(() => {
    const list = sources();
    const asking = list.some((source) => Boolean(source.asking));
    untracked(() => props.onCount?.(list.length, asking));
  });

  const cycle = () => {
    const list = sources();
    const index = list.findIndex((s) => s.key === source()?.key);
    if (list.length > 0) picked.set(list[(index + 1) % list.length].key);
  };
  const shared = (key: string) => {
    const index = () => Math.max(0, sources().findIndex((s) => s.key === key));
    return { count: () => sources().length, index, onCycle: cycle };
  };

  // One window per screen and computer: what changes in it redraws in place; another screen is a new window.
  const content = (key: string): JSX.Element => {
    const server = current();
    const first = untracked(source);
    if (!server || !first) return <View />;
    const live = () => sources().find((s) => s.key === first.key) ?? first;
    const onHide = () => hide(untracked(live));
    if (first.kind === "phone") return <PhoneContent source={live} {...shared(first.key)} onOpen={props.onOpenPhone} onHide={onHide} bottomInset={props.bottomInset} leftInset={props.leftInset} />;
    return (
      <RemoteContent
        server={server}
        source={live}
        {...shared(first.key)}
        onOpen={() => props.onOpenScreen(first.kind === "display" ? first.owner : null)}
        onChanged={refresh}
        onHide={onHide}
        onGiveUp={() => closed.set(new Set([...closed(), first.key]))}
        bottomInset={props.bottomInset}
        leftInset={props.leftInset}
        key={key}
      />
    );
  };
  // A computed, so a poll that changes nothing about which screen it is never rebuilds the window under a finger.
  const windowKey = computed(() => {
    if (props.tucked?.()) return "";
    const s = source();
    return s ? `${current()?.id ?? ""}|${s.key}` : "";
  });
  // A window that goes takes the focus with it, whether or not it said so on its way out.
  effect(() => {
    windowKey();
    untracked(() => props.onFocus?.(false));
  });
  cleanup(() => props.onFocus?.(false));
  // At the window's origin, as the window's own frame is: it only hears the focus come and go.
  return (
    <View class="absolute" style={{ left: 0, top: 0 }} onFocusIn={() => props.onFocus?.(true)} onFocusOut={() => props.onFocus?.(false)}>
      {((key) => untracked(() => (key ? content(key) : null)))(windowKey())}
    </View>
  );
}

interface FloatProps {
  source: () => ScreenSource;
  count: () => number;
  index: () => number;
  onCycle: () => void;
  onOpen: () => void;
  /** The person closed the window: it stays closed for this Worker until they open the screen's own page. */
  onHide: () => void;
  bottomInset?: () => number;
  leftInset?: () => number;
}

/** Phone use: the native live view, watch only. Taking over is in the Phone page, which Take over opens. */
function PhoneContent(props: FloatProps) {
  const mode = () => (phoneStatus() ? phoneMode(phoneStatus()!) : "idle");
  const placeholder = () => (phoneStatus() ? floatPlaceholder(phoneStatus()!) : null);
  const menu = (): FloatMenuItem[] => [
    mode() === "handoff"
      ? { id: "done", label: "Done", run: () => phoneControl("handoffDone") }
      : mode() === "driving"
        ? { id: "give-back", label: "Give back", run: () => phoneControl("giveBack") }
        : {
            id: "take-over",
            label: "Take over",
            run: () => {
              phoneControl("takeOver");
              props.onOpen();
            },
          },
    { id: "stop", label: "Stop", destructive: true, run: () => phoneControl("stop") },
  ];
  return (
    <ScreenFloat
      ratio={() => props.source().width / props.source().height}
      title={() => props.source().title}
      count={props.count}
      index={props.index}
      onCycle={props.onCycle}
      onOpen={props.onOpen}
      onHide={props.onHide}
      menu={menu}
      attention={() => mode() === "handoff"}
      bottomInset={props.bottomInset}
      leftInset={props.leftInset}
    >
      {(picture) => (
        <View class="flex-1">
          <View class="absolute inset-0" style={{ pointerEvents: "none" }}>
            <PhoneLiveView class="flex-1" fps={PHONE_FPS} maxWidth={Math.min(FRAME_MAX, Math.max(FRAME_MIN, Math.ceil((picture().width * 3) / FRAME_STEP) * FRAME_STEP))} />
          </View>
          <If when={placeholder()}><View testID="screen-float-placeholder" class="absolute inset-0 items-center justify-center gap-2 bg-black p-3" style={{ pointerEvents: "none" }}>
              <If when={!placeholder()!.failed}><Spinner size={20} tone="onBlackSoft" /></If>
              <If when={placeholder()!.text}><Text class={`text-center text-caption ${placeholder()!.failed ? "text-destructive" : "text-white/70"}`}>{placeholder()!.text!}</Text></If>
            </View></If>
        </View>
      )}
    </ScreenFloat>
  );
}

interface RemoteContentProps extends FloatProps {
  server: StoredServer;
  /** The agent's display or control changed here: read the computer again. */
  onChanged: () => void;
  /** The view ended and cannot come back: the window closes itself. */
  onGiveUp: () => void;
  key?: string;
}

/**
 * A Linux display or the Mac's screen, to watch: the same live picture as Screen's stage, too small to use.
 * A tap opens the stage.
 */
function RemoteContent(props: RemoteContentProps) {
  const first = untracked(props.source);
  const target = screenTarget(first);
  const display = first.kind === "display";
  // An agent's display takes the window's own shape once it is large enough to lay a page out for (MIN_FIT), after a
  // resize has settled; the window keeps the shape it opened with, so the two never chase each other. No pointer handle
  // or zoom button: the window is for watching.
  // On a desktop there is no keyboard to make room for: the display is laid out again when its slot gets shorter too.
  const session = new RemoteSession(props.server, { watch: target?.watch, worker: target?.worker, route: target?.route, align: display ? "across" : "center", controls: false, reflow: display, fitSettleMs: display ? RESHAPE_SETTLE_MS : 0, fitShrink: display && !mobile });
  const shape = first.width > 0 && first.height > 0 ? first.width / first.height : 0;
  session.connect();
  // A view that ends while the app is in front tries again by itself (floatRetryDelay), and the window closes itself
  // when it cannot come back: never a dark window waiting for a tap.
  let failures = 0;
  let everLive = false;
  let retry: ReturnType<typeof setTimeout> | null = null;
  const cancelRetry = () => {
    if (retry !== null) clearTimeout(retry);
    retry = null;
  };
  effect(() => {
    const phase = session.phase();
    untracked(() => {
      if (phase === "live") {
        failures = 0;
        everLive = true;
        return;
      }
      if (phase !== "lost" || !inFront() || retry !== null) return;
      failures += 1;
      const delay = floatRetryDelay(failures, { everLive, outdated: session.reason() === SCREEN_TOO_OLD });
      if (delay === null) {
        props.onGiveUp();
        return;
      }
      retry = setTimeout(() => {
        retry = null;
        if (inFront()) session.connect();
      }, delay);
    });
  });
  // A phone that leaves the app (a Mac window hidden or minimized) pauses its view: nothing streams and the last picture
  // stays; coming back connects it again (an agent's display kept its layout meanwhile).
  effect(() => {
    const active = inFront();
    untracked(() => {
      cancelRetry();
      if (!active) session.pause();
      else if (session.phase() === "lost" || session.phase() === "paused") {
        failures = 0;
        session.connect();
      }
    });
  });
  cleanup(() => {
    cancelRetry();
    session.disconnect("float");
  });

  const stop = async () => {
    try {
      if (display) await haltDisplay(props.server, first.owner ?? "");
      else await screenRequest(props.server, { action: "stop_agent", worker: first.owner ?? undefined });
    } catch {
      // The next read shows what the computer says.
    }
    props.onChanged();
  };
  const menu = (): FloatMenuItem[] => [
    { id: "stop", label: "Stop", destructive: true, run: () => void stop() },
  ];
  return (
    <ScreenFloat
      ratio={() => (display && shape > 0 ? shape : props.source().width / props.source().height)}
      title={() => props.source().title}
      count={props.count}
      index={props.index}
      onCycle={props.onCycle}
      onOpen={props.onOpen}
      onHide={props.onHide}
      menu={menu}
      bottomInset={props.bottomInset}
      leftInset={props.leftInset}
      fills={() => display}
    >
      {(picture) => (
        <View class="flex-1">
          <View style={{ width: picture().width, height: picture().height, pointerEvents: "none" }}>
            <RemoteView session={session} label={`${display ? "Display" : "Screen"} of ${props.source().title}`} modifiers={display ? LINUX_MODIFIERS : MAC_MODIFIERS} typing={false} onTypingChange={() => {}} class="flex-1" />
          </View>
          {/* Until the picture comes (again), or while the agent's display has nothing on it yet: the agent's mark on the
              window's own black, with a spinner while it connects. It reconnects by itself or the window closes. */}
          <If when={(session.phase() !== "live" && !session.still()) || props.source().blank}><View testID="screen-float-cover" class="absolute inset-x-0 top-0 items-center justify-center gap-2 bg-black" style={{ height: picture().height, pointerEvents: "none" }}>
              <View class="size-9 items-center justify-center rounded-full bg-white/15"><Text class="text-body font-bold text-white">{Array.from(props.source().title.trim())[0]?.toUpperCase() ?? "A"}</Text></View>
              <If when={session.phase() !== "live"}><Spinner size={16} tone="onBlackSoft" /></If>
            </View></If>
          {/* Coming back: the last picture, still, and a spinner only once that takes a while. */}
          <If when={session.still() && session.waits() && !props.source().blank}><View class="absolute inset-x-0 top-0 items-center justify-center bg-black/40" style={{ height: picture().height, pointerEvents: "none" }}>
              <Spinner size={16} tone="onBlackSoft" />
            </View></If>
        </View>
      )}
    </ScreenFloat>
  );
}
