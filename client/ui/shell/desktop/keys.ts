import { computed, platform, signal } from "nsh";

/** A Session's terminal is on screen. Set by the Session page. */
export const terminalShowing = signal(false);

/**
 * The terminal owns every key (Ctrl+K is the shell's kill-line, letters are typing), so the
 * desktop's shortcuts step aside for it. In a browser the terminal is its own frame: while it has
 * the focus its keys never reach the page, and with the focus elsewhere (the left pane, a header)
 * the shortcuts work, as the Expo web app's did (parity #27). Elsewhere the terminal showing is enough.
 */
export const terminalOwnsKeys = computed(() => terminalShowing() && platform.os !== "web");

interface ComposerHandle {
  focus(): void;
  /** On screen now: the page is shown and its chat is. */
  active(): boolean;
  /** Its field has the keyboard. */
  focused(): boolean;
}

const composers = new Set<ComposerHandle>();

/** A chat composer that `/` may focus; returns its removal. */
export function registerComposer(composer: ComposerHandle): () => void {
  composers.add(composer);
  return () => void composers.delete(composer);
}

/** Brain's message box is to take the keyboard once it is there and open: the app may only be starting. */
export const typingWanted = signal(false);
/** With Brain out of reach for longer than this the wish is over: the keyboard does not come up by itself later. */
const TYPING_WAITS_MS = 5_000;
let typingOver: ReturnType<typeof setTimeout> | undefined;
export function wantTyping(): void {
  clearTimeout(typingOver);
  typingWanted.set(true);
  typingOver = setTimeout(() => typingWanted.set(false), TYPING_WAITS_MS);
}

/** `/`: the message box of the chat on screen, if there is one. */
export function focusComposer(): void {
  for (const composer of composers) {
    if (composer.active()) return composer.focus();
  }
}

interface PictureHandle {
  /** The remote screen has the keyboard. */
  has(): boolean;
  /** It takes it: the one shown now, or the next one as it comes up. */
  take(): void;
}

let picture: PictureHandle | null = null;

/** The remote screen on the page (Screen), which may have the keyboard; returns its removal. */
export function registerPicture(handle: PictureHandle): () => void {
  picture = handle;
  return () => {
    if (picture === handle) picture = null;
  };
}

export interface TerminalHandle {
  /** On screen and drawn, and its history's search is not open (that field has the keyboard then). */
  active(): boolean;
  focus(): void;
}

const terminals = new Set<TerminalHandle>();

/** A Session's terminal, which takes the keyboard back; returns its removal. */
export function registerTerminal(terminal: TerminalHandle): () => void {
  terminals.add(terminal);
  return () => void terminals.delete(terminal);
}

/** Until when a terminal that comes up takes the keyboard: the page of the computer just come to may still be drawn. */
let terminalDue = 0;

function focusTerminal(): void {
  for (const terminal of terminals) {
    if (terminal.active()) return terminal.focus();
  }
  terminalDue = Date.now() + 5_000;
}

/** A terminal is up and can take the keyboard: it does if it is due. */
export function terminalUp(terminal: TerminalHandle): void {
  if (Date.now() > terminalDue || !terminal.active()) return;
  terminalDue = 0;
  if (!composerFocused()) terminal.focus();
}

/**
 * What has the keyboard now, given back by calling the answer: the message box, the remote screen, a terminal (one
 * that shows has the keys: `terminalOwnsKeys`), or nothing of the app's own (null).
 */
export function keyboardOwner(): (() => void) | null {
  if (composerFocused()) return focusComposer;
  if (picture?.has()) return () => picture?.take();
  if (terminalOwnsKeys() && [...terminals].some((terminal) => terminal.active())) return focusTerminal;
  return null;
}

/** The message box on screen has the keyboard. */
export function composerFocused(): boolean {
  return [...composers].some((composer) => composer.active() && composer.focused());
}
