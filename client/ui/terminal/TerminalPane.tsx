import { cleanup, Clipboard, colorScheme, effect, keyboardFrame, openUrl, platform, Scroll, signal, Text, token, untracked, View, type NativeComponentRef } from "nsh";
import { Button } from "nsh/base";
import { BackHandler } from "nsh/mobile";
import { TerminalNavigator } from "../../core/terminal/navigation";
import { TerminalSession } from "../../core/terminal/session";
import { HISTORY_FAILED } from "../../core/terminal/history";
import { linkAction, NO_SEARCH, tapAction } from "../../core/terminal/text";
import type { Transport } from "../../core/transport";
import { Icon, type IconName } from "../icons/Icon";
import { AttachmentTray } from "../more/files/Pages";
import { createTerminalAttach, type TerminalAttach } from "./attach";
import { MacAttachChips } from "./MacAttachChips";
import { belowSections, bottomBarInset } from "../shell/below";
import { keyBarPadding, terminalGroupPadding, terminalTight } from "../../core/terminal/keyboardRoom";
import { keyboardLift } from "../../core/shell/belowStack";
import { TerminalSurface, type TerminalTheme } from "./contract";
import { TerminalJumpControls, TerminalRendererFailure, TerminalSearchBar } from "./TerminalOverlays";
import { keyboardOnlyWeb, WebTerminalSurface } from "./web/WebTerminalSurface";
import { windowZoom } from "../mac/zoom";
import { loadTerminalTextSize, setTerminalTextSize, TERMINAL_TEXT, terminalTextSize } from "./fontSize";
import { motion } from "../../core/motion/tokens";
import { SlowLine, StateView, states, useWait } from "../kit/wait";
import { current, resumeConnection } from "../session";
import { writeClipboard } from "../kit/clipboard";
import { registerTerminal, terminalUp, type TerminalHandle } from "../shell/desktop/keys";
import { holdsApp } from "../shell/held";

/**
 * The native view on the phones and the Mac (client/macos/src/terminal); the web's is libghostty-vt (WebAssembly) on a
 * canvas in a web view, with the same contract (WebTerminalSurface).
 */
const webSurface = platform.os === "web";
/**
 * Mewla for Mac's terminal fills the right pane under its header on the canvas: no group around it (no surface,
 * radius or inset), 10 20 inside the grid (RESULT-DESIGN-PAIRS #5). The phones and the web keep the group.
 */
const MAC = platform.os === "macos";
const GROUP = MAC ? "flex-1 overflow-hidden bg-background" : "mx-1.5 mt-1 flex-1 overflow-hidden rounded-(--radius-group) bg-card";
const GROUP_FILL = MAC ? "bg-background" : "bg-card";
const Surface: typeof TerminalSurface = webSurface ? WebTerminalSurface : TerminalSurface;
// The text size is the device's (fontSize.ts): mono 10/14 on the phones until a pinch sets 8–14; 13 on the web.
loadTerminalTextSize();

const PALETTE_DARK = ["#1d1b19", "#e0685a", "#8fbf7f", "#e3b55f", "#7aa2f7", "#c49bd8", "#6fc1c1", "#d8d2c8", "#57514a", "#ff8a7a", "#a8d898", "#f2cb7c", "#9ab6ff", "#d9b2ea", "#8ed8d8", "#f4f0ea"];
// Light: the packer (client/native/terminal/TerminalVt.cpp) draws any text under 4.5:1 darker, hue kept, so a slot is
// chosen for both its uses: bright black (8) is the app's faint grey, a light panel under ink where a program asks for
// a band in it (Codex's message), grey text at 4.5:1 where it writes in it.
const PALETTE_LIGHT = ["#161412", "#b3372b", "#3f7a33", "#946112", "#2c55c0", "#80428f", "#21787a", "#d8d2c8", "#a6a9b0", "#d24a3c", "#4f9441", "#b37a1a", "#3d6be0", "#9b56ab", "#2a9396", "#fbfaf7"];

/** The terminal's colors from the app's theme, light or dark like the rest of the app: it sits in a surface group. */
function theme(): TerminalTheme {
  const dark = colorScheme() === "dark";
  // Selection is ink, not the platform's colour (SPEC 11, Terminal): ink handles and an ink wash at 20 %.
  return {
    background: token(MAC ? "background" : "card"), foreground: token("foreground"), cursor: token("foreground"),
    selection: dark ? "#F2F3F533" : "#13141633", handle: dark ? "#F2F3F5" : "#131416",
    palette: dark ? PALETTE_DARK : PALETTE_LIGHT,
  };
}

/**
 * The terminal group's padding inside its surface (SPEC 11 "Terminal group", core/terminal/keyboardRoom.ts):
 * the usual, or a tight one over the keyboard on a short window. Android's view draws it itself, so scrolled
 * history runs on into it up to the group's edge and its grid is the inner area; iOS and the web view sit inside it.
 */
const NATIVE_PADDING = platform.os === "android";
/** The group's top margin (`mt-1`) and the key bar's keys, which the tight layout keeps. */
const GROUP_TOP = 4;
const KEY_HEIGHT = 44;

type Key = { label?: string; icon?: IconName; data?: string; repeat?: boolean; id: string };
const KEYS: Key[] = [
  { id: "esc", label: "esc", data: "\u001b" },
  { id: "tab", label: "tab", data: "\t" },
  { id: "ctrl", label: "ctrl" },
  { id: "ctrl-c", label: "^C", data: "\u0003" },
  { id: "ctrl-d", label: "^D", data: "\u0004" },
  { id: "ctrl-b", label: "^B", data: "\u0002" },
  { id: "up", label: "Up", icon: "chevron-up", data: "\u001b[A", repeat: true },
  { id: "down", label: "Down", icon: "chevron-down", data: "\u001b[B", repeat: true },
  { id: "left", label: "Left", icon: "chevron-left", data: "\u001b[D", repeat: true },
  { id: "right", label: "Right", icon: "chevron-right", data: "\u001b[C", repeat: true },
  { id: "enter", label: "Enter", icon: "enter", data: "\r" },
  { id: "paste", label: "Paste", icon: "clipboard" },
];

/** Ctrl armed by the bar turns the next typed letter into its control character. */
export function withControl(data: string): string {
  if (data.length !== 1) return data;
  const code = data.toLowerCase().charCodeAt(0);
  if (code >= 97 && code <= 122) return String.fromCharCode(code - 96);
  if ("[\\]^_".includes(data)) return String.fromCharCode(data.charCodeAt(0) - 64);
  if (data === " ") return "\u0000";
  return data;
}

/** One shell word: single quotes, with any quote inside closed, escaped and reopened. */
export function shellQuote(value: string): string {
  return `'${value.replace(/'/g, `'"'"'`)}'`;
}

/** A tapped file path, for the Session's file preview: `line` and `column` when the path carried them (`a.ts:12:5`). */
export type TerminalPathPosition = { line?: number; column?: number };

/**
 * A Session's terminal: the native view, attached to the Session's pane, with
 * the key bar above the keyboard. The view scrolls the history the computer
 * keeps; scrolled up, it offers search, the previous and next prompt and the
 * way back to the live screen. A tapped URL opens in the browser and a tapped
 * file path (or file: URL) goes to `onOpenPath`; text a program copies
 * (OSC 52) reaches the clipboard.
 */
export function TerminalPane(props: { transport: Transport; targetId: string; active: () => boolean; onOpenPath?: (path: string, position: TerminalPathPosition) => void; program?: () => string | undefined;
  /** Its Attach when the page owns it (Mewla for Mac's header action); otherwise the pane makes its own. */
  attach?: TerminalAttach;
  /** Closes a Session whose program ended (the ended notice's Close); absent where it is not the person's to close. */
  onClose?: () => void;
  /** Where its notices start, below what the page floats over its top. */
  noticeTop?: () => number }) {
  const noticeTop = () => ({ top: props.noticeTop?.() ?? 12 });
  // A program someone may be typing into: the app never starts itself again over it.
  holdsApp(() => true);
  let surface: NativeComponentRef | undefined;
  const ctrl = signal(false);
  const keyboard = signal(false);
  /** The view's own history viewport is above the live screen. */
  const scrolledBack = signal(false);
  const problem = signal("");
  let problemAt = 0;
  const exited = signal<number | null | undefined>(undefined);
  const historyNotice = signal("");
  const searching = signal(false);
  const search = signal(NO_SEARCH);
  const rendererFailure = signal<string | null>(null);
  const pending: Array<[string, unknown]> = [];
  /** Commands for the view, held until it exists. */
  const command = (name: string, args: unknown) => (surface ? surface.command(name, args) : pending.push([name, args]));

  const nav = new TerminalNavigator(() => session.history, {
    scrollTo: (row) => command("scrollTo", { row }),
    scrollToBottom: () => command("scrollToBottom", {}),
    mark: (row) => command("mark", { row }),
  }, (state) => search.set(state));

  // SPEC §16.4 Terminal attach: the well at once, the slow line from 3 s, "Couldn't attach" with Try again at the
  // attachment's own 15 s bound, the last screen dimmed with "Reconnecting…" while the computer is away.
  const wait = useWait({ read: () => session.retry(), reconnect: resumeConnection, failMs: 16_000 });
  wait.start();
  const session: TerminalSession = new TerminalSession(props.transport, props.targetId, {
    reset: () => {
      if (platform.os === "macos") console.log(`terminal: opened ${props.targetId}`);
      wait.resolve();
      for (let i = pending.length - 1; i >= 0; i--) if (pending[i][0] === "write") pending.splice(i, 1);
      problem.set("");
      command("reset", {});
    },
    output: (data) => command("write", { data }),
    sessionSize: (cols, rows) => command("sessionSize", { cols, rows }),
    history: (render) => {
      command("history", render);
      nav.historyChanged(render);
    },
    historyNotice: (text) => historyNotice.set(text),
    exit: (code) => {
      // A view that could not go on says why, then exits: that is the news, the program may well run on.
      if (!code || Date.now() - problemAt > 1_000) problem.set("");
      exited.set(code);
    },
    error: (message) => {
      if (platform.os === "macos") console.log(`terminal: error ${message}`);
      if (!session.attached) return wait.fail();
      problemAt = Date.now();
      problem.set(message);
    },
  }, { program: () => props.program?.() });
  cleanup(() => session.close());

  const type = (data: string) => {
    const out = ctrl() ? withControl(data) : data;
    ctrl.set(false);
    session.input(out);
  };
  /** The view sends a key after the word the keyboard is composing (it comes back as input), if it can. */
  let viewKeys = false;
  const keyBar = (data: string) => {
    if (!viewKeys) return type(data);
    const out = ctrl() ? withControl(data) : data;
    ctrl.set(false);
    command("key", { data: out });
  };
  // Attach: a picked file goes to the computer, then its path is typed at the prompt, quoted for the shell.
  const attachment = untracked(() => props.attach) ?? createTerminalAttach();
  const uploads = attachment.uploads;
  effect(() => {
    const ready = uploads.ready();
    if (ready.length === 0) return;
    untracked(() => {
      for (const file of ready) {
        session.input(`${shellQuote(file.path)} `);
        // Mewla for Mac's proof run reads it (macos-app.yml, the attach scenario).
        if (MAC) console.log("terminal: typed an attachment's path");
      }
      uploads.clear();
    });
  });
  const attach = attachment.attach;

  let holdTimer: ReturnType<typeof setTimeout> | undefined;
  let repeatTimer: ReturnType<typeof setInterval> | undefined;
  const press = (key: Key) => {
    if (key.repeat) return; // sent on press down
    if (key.id === "ctrl") return ctrl.set(!ctrl());
    // Through the view, which frames it for bracketed paste (a newline in it is not Enter).
    if (key.id === "paste") return void Clipboard.readText().then((text) => {
      if (!text) return;
      if (scrolledBack()) command("scrollToBottom", {});
      command("paste", { text });
    }).catch(() => {});
    if (key.data) keyBar(key.data);
  };
  /** The key under the finger: drawn inverted, as the mock's pressed key. */
  const down = signal<string | null>(null);
  // Arrows: one on touch, then repeating while held, like a hardware key.
  const hold = (key: Key) => {
    if (!key.repeat || !key.data) return;
    release();
    keyBar(key.data);
    holdTimer = setTimeout(() => (repeatTimer = setInterval(() => keyBar(key.data!), 70)), 350);
  };
  const release = () => {
    clearTimeout(holdTimer);
    clearInterval(repeatTimer);
  };
  cleanup(release);

  /** Back to the live screen. */
  const toBottom = () => command("scrollToBottom", {});
  const closeSearch = () => {
    searching.set(false);
    nav.clearSearch();
  };
  const focusKeyboard = () => {
    command("focus", {});
    keyboard.set(true);
  };
  // The switcher of computers had the keyboard for a moment: it comes back here (shell/desktop/keys.ts).
  // Not on a phone, where that would raise its keyboard: there it stays down until a tap.
  let drawn = false;
  const handle: TerminalHandle = { active: () => drawn && untracked(props.active) && !untracked(searching), focus: focusKeyboard };
  if (platform.desktop) cleanup(registerTerminal(handle));
  // Leaving the terminal (the chat, another page) lets go of the keyboard; coming back keeps it down until tapped.
  // Coming back takes the Session's size back for this grid, if another viewer took it meanwhile.
  effect(() => {
    if (props.active()) {
      untracked(() => {
        session.setShown(true);
        session.claim();
        if (platform.desktop) terminalUp(handle);
      });
      return;
    }
    untracked(() => {
      session.setShown(false);
      if (!keyboard()) return;
      command("blur", {});
      keyboard.set(false);
      ctrl.set(false);
    });
  });

  // The keyboard the terminal raised is its own (no field), so Android's Back would leave the page with it
  // up: Back hides it first (R4#4).
  onBackPress(() => {
    if (!props.active() || !keyboard() || keyboardFrame().height <= 0) return false;
    command("blur", {});
    keyboard.set(false);
    ctrl.set(false);
    return true;
  });

  // A tap: a link opens; on the live screen of a program that takes mouse reports (Claude Code's
  // fullscreen view, any mouse TUI), a click there, which raises no keyboard (the key bar has its key);
  // elsewhere on the live screen, the keyboard. A long press selects (the view's).
  const tap = (col: number, row: number, text: string, index: number) => {
    const link = index >= 0 ? linkAction(text, index) : null;
    const action = tapAction({ link, row, live: !scrolledBack(), clickable: session.clickable });
    if (link?.kind === "url") return void openUrl(link.url).catch(() => {});
    if (link?.kind === "path") return props.onOpenPath?.(link.path, { ...(link.line !== undefined ? { line: link.line } : {}), ...(link.column !== undefined ? { column: link.column } : {}) });
    if (action === "none") return;
    if (action === "click" && session.click(col, row)) return;
    if (scrolledBack()) toBottom();
    focusKeyboard();
  };

  // The view's grid goes to the Session. One reported before this device's text size is read is held:
  // that size may change the grid, and the Session is then sized once, not twice.
  let heldGrid: { cols: number; rows: number } | null = null;
  let grids = 0;
  let heldTimer: ReturnType<typeof setTimeout> | undefined;
  const takeGrid = (cols: number, rows: number) => {
    grids++;
    nav.setGridRows(rows);
    if (platform.os === "macos" && grids === 1) console.log(`terminal: grid taken ${cols}x${rows} (shown ${untracked(props.active)}, link ${props.transport.state})`);
    session.resize(cols, rows);
  };
  effect(() => {
    const size = terminalTextSize();
    if (size === undefined) return;
    untracked(() => {
      const held = heldGrid;
      heldGrid = null;
      if (!held) return;
      if (size === TERMINAL_TEXT.default) return takeGrid(held.cols, held.rows);
      // The view reports the grid of the new size; the held one stands only if that grid is the same.
      const seen = grids;
      heldTimer = setTimeout(() => grids === seen && takeGrid(held.cols, held.rows), 300);
    });
  });
  cleanup(() => clearTimeout(heldTimer));

  // The pane's height as laid out (the key bar's margin and the paddings below change nothing of it): with the
  // keyboard's lift it says how much room the group has, and whether that room is tight.
  const paneHeight = signal(0);
  const lift = () => (props.active() ? keyboardLift(keyboardFrame().height, belowSections()) : 0);
  const tight = () => {
    const usual = keyBarPadding(false);
    return terminalTight({ keyboard: lift(), room: paneHeight() - GROUP_TOP - usual.top - KEY_HEIGHT - usual.bottom - lift() });
  };
  const padding = () => (MAC ? { top: 10, right: 20, bottom: 10, left: 20 } : terminalGroupPadding(tight()));

  return (
    <View class="flex-1" style={{ backgroundColor: token("background") }} onLayout={({ bounds }) => paneHeight.set(bounds.size.height)}>
      {/* The terminal group (a surface, radius 20) and what floats over it, above the key bar (and so above the keyboard). */}
      <View testID="terminal-group" class={GROUP}
        style={NATIVE_PADDING ? undefined : { paddingTop: padding().top, paddingRight: padding().right, paddingBottom: padding().bottom, paddingLeft: padding().left }}>
        <Surface testID="terminal-surface" class="flex-1" fontSize={(terminalTextSize() ?? TERMINAL_TEXT.default) * windowZoom()} theme={theme()} padding={NATIVE_PADDING ? padding() : undefined}
          ref={(node) => {
            surface = node;
            for (const [name, args] of pending.splice(0)) node.command(name, args);
          }}
          onSize={({ cols, rows, keys }) => {
            viewKeys = keys === true;
            if (!drawn) {
              drawn = true;
              if (platform.desktop) terminalUp(handle);
            }
            rendererFailure.set(null);
            if (terminalTextSize() === undefined) {
              if (platform.os === "macos" && !heldGrid) console.log("terminal: grid held (no text size yet)");
              heldGrid = { cols, rows };
            }
            else takeGrid(cols, rows);
          }}
          onFontSize={({ size }) => setTerminalTextSize(size)}
          onFailed={({ message }) => rendererFailure.set(message)}
          onInput={({ data }) => {
            if (scrolledBack()) command("scrollToBottom", {});
            type(data);
          }}
          onScroll={({ lines }) => session.drag(lines)}
          onViewport={({ top, atBottom }) => {
            nav.viewport(top, atBottom);
            scrolledBack.set(!atBottom);
          }}
          onTapCell={({ col, row, text, index }) => tap(col, row, text, index)}
          onCopy={({ text }) => void writeClipboard(text).catch(() => {})} />
        <View class={`absolute inset-0 ${GROUP_FILL}`} style={{ pointerEvents: "none", opacity: wait.dim() ? 0.5 : 0, transitionProperty: "opacity", transitionDuration: motion.dur.base }} />
        <SlowLine on={wait.slow()} testID="terminal-slow-line" />
        <If when={wait.view() === "failed"}>
          <View testID="terminal-attach-failed" class={`absolute inset-0 justify-center ${GROUP_FILL}`}>
            <StateView icon="terminal" title="Couldn't attach" detail={`${current()?.name || "Your computer"} didn't answer`}
              actions={[{ title: "Try again", onPress: wait.retry, testID: "terminal-try-again" }]} />
          </View>
        </If>
        <If when={wait.view() === "away"}>
          <View class={`absolute inset-0 justify-center ${GROUP_FILL}`}>
            <StateView {...states.away(current()?.name, undefined, wait.retry)} />
          </View>
        </If>
        <If when={wait.dim()} else={<If when={problem() || exited() !== undefined} else={<If when={scrolledBack() && historyNotice() && !searching()}><Button testID="terminal-history-notice" disabled={historyNotice() !== HISTORY_FAILED} onPress={() => session.retryHistory()}
            class="absolute left-3 right-3 rounded-xl border border-border bg-card px-3 py-2" style={noticeTop()}>
            <Text class="text-sub text-muted-foreground">{historyNotice()}</Text>
          </Button></If>}><View class="absolute left-3 right-3 flex-row items-center gap-3 rounded-xl border border-border bg-card px-3 py-2" style={noticeTop()}
            onPress={() => {
              if (exited() === undefined) problem.set("");
            }}>
            <Text testID="terminal-notice" class="flex-1 text-sub">{problem() || `The program ended${typeof exited() === "number" ? ` (exit ${exited()})` : ""}.`}</Text>
            <If when={exited() !== undefined && props.onClose}><Button testID="terminal-close" onPress={() => props.onClose?.()} accessibilityLabel="Close this session"
                class="min-h-[44px] min-w-[44px] items-center justify-center px-2 active:opacity-60">
                <Text class="text-sub font-semibold">Close</Text>
              </Button></If>
          </View></If>}><View class="absolute left-3 right-3 rounded-xl border border-border bg-card px-3 py-2" style={noticeTop()}>
            <Text testID="terminal-reconnecting" class="text-sub text-muted-foreground">Reconnecting…</Text>
          </View></If>
        <If when={scrolledBack() && rendererFailure() === null}><TerminalJumpControls onSearch={() => searching.set(true)} onPrompt={(direction) => nav.jumpPrompt(direction)}
            onBottom={() => {
              closeSearch();
              toBottom();
            }} /></If>
        <If when={searching() && rendererFailure() === null}><TerminalSearchBar state={search} onQuery={(query) => nav.runSearch(query, 0)} onStep={(step) => nav.step(step)} onClose={closeSearch} /></If>
        <If when={rendererFailure() !== null}><TerminalRendererFailure message={rendererFailure()!} onRetry={() => command("retry", {})} /></If>
        {/* Mewla for Mac: the chips float over the grid at its top right; the grid never resizes (DESIGN-MAC.md §2.3.1). */}
        <If when={MAC}><MacAttachChips attach={attachment} /></If>
      </View>
      <If when={!MAC && uploads.items().length > 0}><AttachmentTray uploads={uploads} /></If>
      <If when={!MAC && attachment.problem()}><Text testID="terminal-attach-problem" class="px-3 py-1 text-caption text-destructive">{attachment.problem()}</Text></If>
      {/* Mewla for Mac has no key bar: a keyboard has every key, and Attach is the header's (DESIGN-MAC.md §2.3.1). */}
      <If when={!MAC}><View
        style={{
          marginBottom: lift(),
          // Clear of the system's navigation bar (three buttons or the gesture handle), as the chat composer is.
          paddingBottom: keyBarPadding(tight()).bottom + (keyboardFrame().height > 0 ? 0 : bottomBarInset()),
        }}>
        {/* The key bar (SPEC 11): 44-high surface keys, radius 12, mono 13/600, 6 apart, scrolling sideways. */}
        {/* A press that turns into a sideways scroll may never get its press-up: the scroll ends a held key's repeat. */}
        <Scroll horizontal scrollbar={false} keyboardShouldPersistTaps="handled" class="grow-0" contentClass="flex-row gap-1.5 px-1.5" contentStyle={{ paddingTop: keyBarPadding(tight()).top }}
          onScroll={() => {
            if (down() === null) return;
            down.set(null);
            release();
          }} scrollEventThrottle={64}>
          <KeyTile testID="terminal-attach" label="Attach" icon="attach" disabled={uploads.picking()} onPress={attach} />
          {/* A physical keyboard has every key here (keyboard-only web): only Attach stays. */}
          <If when={!keyboardOnlyWeb()}><>
          <KeyTile testID="terminal-keyboard" label="Keyboard" icon="keyboard" onPress={() => {
            const show = keyboardFrame().height === 0;
            if (show) focusKeyboard();
            else {
              command("blur", {});
              keyboard.set(false);
            }
          }} />
          {KEYS.filter((key) => key.id !== "paste" || !webSurface).map((key) => (
            <KeyTile testID={`key-${key.id}`} label={key.label ?? key.id} icon={key.icon} text={!key.icon}
              on={() => (key.id === "ctrl" && ctrl()) || down() === key.id}
              onPress={() => press(key)}
              onPressDown={() => { down.set(key.id); hold(key); }}
              onPressUp={() => { down.set(null); release(); }} />
          ))}
          </></If>
        </Scroll>
      </View></If>
    </View>
  );
}

/**
 * One key of the bar: a surface tile, 44 high and at least 46 wide, radius 12; its word in mono 13/600,
 * or its icon. On (Ctrl armed, or under the finger) it is inverted ink.
 */
function KeyTile(props: { testID: string; label: string; icon?: IconName; text?: boolean; on?: () => boolean; disabled?: boolean; onPress: () => void; onPressDown?: () => void; onPressUp?: () => void }) {
  const on = () => props.on?.() ?? false;
  return (
    <Button testID={props.testID} accessibilityLabel={props.label} disabled={props.disabled} onPress={props.onPress} onPressDown={props.onPressDown} onPressUp={props.onPressUp}
      class={`h-[44px] min-w-[46px] items-center justify-center rounded-xl px-3 ${on() ? "bg-primary" : "bg-card"}`}>
      <If when={props.text} else={<Icon name={props.icon!} size={20} color={on() ? "card" : "foreground"} />}><Text class={`font-mono text-code font-semibold ${on() ? "text-card" : "text-foreground"}`}>{props.label}</Text></If>
    </Button>
  );
}

/** Android's Back while the pane lives; a browser has its own back (NSH's web runtime has no `BackHandler.on`). */
function onBackPress(listener: () => boolean): void {
  if (platform.os === "web" || platform.os === "macos") return;
  cleanup(BackHandler.on("press", listener));
}
