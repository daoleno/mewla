// The keys of a person's own keyboard, as the remote computer takes them. The viewer page (client/ui/more/screen/
// runtime/viewer.js) reads the browser's key events with noVNC's keyboard module and passes each one here; this is
// the one place that says what a key means on the other computer:
//
// - Command is the shortcut key of an Apple keyboard, Control everywhere else: Command goes to a Mac as Command and to
//   Linux and Windows as Control, so ⌘C copies there. The other way round, Control+C, X, V, A and Z reach a Mac as
//   Command (its other Control keys stay Control). In a terminal there they are the terminal's (Control+C stops a
//   program), and Control+Shift+C and V copy and paste, as in a terminal on Linux.
// - Option composes characters on an Apple keyboard: what it composed is typed, and it is Alt with every other key.
// - A modifier held since before the picture had the keys is sent around the key it is held for.
// - A modifier that a shortcut turns into another one never goes down and up by itself on the computer: a Mac takes
//   two such taps of Control for its Dictation shortcut and asks to turn it on, in the middle of a copy (2026-12-23).
//
// No browser in it: keysyms in, keysyms out.

export const KEYSYM = {
  Shift: 0xffe1,
  Control: 0xffe3,
  ControlRight: 0xffe4,
  Alt: 0xffe9,
  Command: 0xffeb,
  CommandRight: 0xffec,
  Insert: 0xff63,
} as const;

/** Keys a WebKit page reports as the numeric keypad's (arrows carry its flag on a Mac), by what they are. */
const NAMED: Record<string, number> = {
  ArrowLeft: 0xff51, ArrowUp: 0xff52, ArrowRight: 0xff53, ArrowDown: 0xff54,
  Home: 0xff50, End: 0xff57, PageUp: 0xff55, PageDown: 0xff56, Delete: 0xffff,
};
const PUNCTUATION: Record<string, string> = {
  Minus: "-", Equal: "=", BracketLeft: "[", BracketRight: "]", Backslash: "\\", Semicolon: ";", Quote: "'",
  Comma: ",", Period: ".", Slash: "/", Backquote: "`", Space: " ",
};
/** The shortcuts a Mac has on Command and every other computer on Control. */
const EDITS = "cxvaz";

export interface HeldFlags {
  ctrlKey: boolean;
  altKey: boolean;
  metaKey: boolean;
}

/** Whether this browser runs on an Apple computer, phone or tablet (its keyboard has Command and Option). */
export function appleKeyboard(platform: string): boolean {
  return /mac|iphone|ipad|ipod/i.test(platform);
}

/** The key itself, without what a modifier or another keyboard layout made of it. */
function plainKey(code: string): string | null {
  if (/^Key[A-Z]$/.test(code)) return code[3].toLowerCase();
  if (/^Digit[0-9]$/.test(code)) return code[5];
  return PUNCTUATION[code] ?? null;
}

/** The character a keysym types, or null for a key that types none. */
function character(keysym: number): string | null {
  if ((keysym >= 0x20 && keysym <= 0x7e) || (keysym >= 0xa0 && keysym <= 0xff)) return String.fromCharCode(keysym);
  if (keysym >= 0x01000100 && keysym <= 0x0110ffff) return String.fromCodePoint(keysym - 0x01000000);
  return null;
}

const isControl = (code: string) => code === "ControlLeft" || code === "ControlRight";
const isAlt = (code: string) => code === "AltLeft" || code === "AltRight";
const isMeta = (code: string) => code === "MetaLeft" || code === "MetaRight";
const isShift = (code: string) => code === "ShiftLeft" || code === "ShiftRight";

export class RemoteKeys {
  /** The remote computer is a Mac. */
  mac = false;
  /** That Mac has a terminal in front (the computer says so as it changes). */
  terminal = false;
  /** The modifier keys down on this keyboard: what each is on the computer, and whether it is down there too. */
  private held = new Map<string, { keysym: number; sent: boolean }>();
  /** Every other key down: what it was sent as (null: already let go). */
  private down = new Map<string, number | null>();
  /** Modifiers sent for a key because their own press was never seen, by that key. */
  private borrowed = new Map<string, string[]>();

  constructor(private readonly send: (keysym: number, down: boolean) => void, private readonly apple: boolean) {}

  /** One key event, as noVNC reads it (its keysym and the key's code). `flags` are the modifiers the event says are held. */
  key(keysym: number, code: string, down: boolean, flags?: HeldFlags): void {
    if (isControl(code) || isAlt(code) || isMeta(code) || isShift(code)) return this.modifier(keysym, code, down);
    if (down) this.press(keysym, code, flags);
    else this.lift(code);
  }

  /** Whether this key pastes there: what `pastes` says, but in a Mac's terminal Control+V is the program's. */
  pastes(e: Parameters<typeof pastes>[0]): boolean {
    return pastes(e) && !(this.inTerminal && e.code !== "Insert" && e.ctrlKey && !e.metaKey && !e.shiftKey);
  }

  /** A PC keyboard on a Mac's terminal: its Control keys are the terminal's, and with Shift they copy and paste. */
  get inTerminal(): boolean {
    return this.terminal && this.mac && !this.apple;
  }

  /** The keys are no longer this picture's (another window, another view): nothing stays down on the computer. */
  release(): void {
    for (const code of [...this.down.keys()]) this.lift(code);
    for (const code of [...this.held.keys()]) this.modifier(0, code, false);
  }

  /** Runs `action` with no modifier down on the computer. The ones still held go down again with what needs them. */
  bare(action: () => void): void {
    this.lower();
    action();
  }

  /** What comes next (a key, a click, a scroll) is with the modifiers held here. */
  settle(which: (code: string) => boolean = () => true): void {
    for (const [code, modifier] of this.held) {
      if (modifier.sent || !which(code)) continue;
      modifier.sent = true;
      this.send(modifier.keysym, true);
    }
  }

  private lower(which: (code: string) => boolean = () => true): void {
    for (const [code, modifier] of [...this.held].reverse()) {
      if (!modifier.sent || !which(code)) continue;
      modifier.sent = false;
      this.send(modifier.keysym, false);
    }
  }

  private modifier(keysym: number, code: string, down: boolean): void {
    if (!down) {
      const modifier = this.held.get(code);
      this.held.delete(code);
      if (modifier?.sent) this.send(modifier.keysym, false);
      return;
    }
    if (this.held.has(code)) return;
    this.held.set(code, { keysym: this.meaning(keysym, code), sent: false });
    // Option may compose a character, and a PC's Control may be Command: that shows with the key.
    if (this.apple ? !isAlt(code) : !(this.mac && isControl(code))) this.settle((other) => other === code);
  }

  private meaning(keysym: number, code: string): number {
    if (this.apple && isAlt(code)) return KEYSYM.Alt;
    if (isMeta(code)) {
      if (this.apple && !this.mac) return KEYSYM.Control;
      return code === "MetaRight" ? KEYSYM.CommandRight : KEYSYM.Command;
    }
    // The right Alt that types characters on many PC keyboards (AltGr) keeps noVNC's reading.
    if (code === "AltLeft") return KEYSYM.Alt;
    if (code === "ControlLeft") return KEYSYM.Control;
    if (code === "ControlRight") return KEYSYM.ControlRight;
    return keysym;
  }

  private has(which: (code: string) => boolean): boolean {
    for (const code of this.held.keys()) if (which(code)) return true;
    return false;
  }

  /** Modifiers the event says are held, whose press the picture never got, go down for this key. */
  private borrow(code: string, flags: HeldFlags): void {
    const taken: string[] = [];
    for (const [on, which, stand] of [[flags.ctrlKey, isControl, "ControlLeft"], [flags.altKey, isAlt, "AltLeft"], [flags.metaKey, isMeta, "MetaLeft"]] as const) {
      if (!on || this.has(which)) continue;
      this.modifier(0, stand, true);
      taken.push(stand);
    }
    if (taken.length) this.borrowed.set(code, taken);
  }

  private press(keysym: number, code: string, flags?: HeldFlags): void {
    if (flags && !this.down.has(code)) this.borrow(code, flags);
    let sym = NAMED[code] ?? keysym;
    if (!sym) return;
    const chord = this.has(isControl) || this.has(isMeta);
    let ch = NAMED[code] ? null : character(sym);
    // A shortcut is its key, whatever Option or a Cyrillic layout makes of it.
    if (chord && ch !== null && ch > "~") {
      const plain = plainKey(code);
      if (plain) {
        ch = plain;
        sym = plain.charCodeAt(0);
      }
    }
    if (this.apple && this.has(isAlt)) {
      if (ch !== null && !chord && (this.mac || ch <= "~")) return this.typed(sym, code);
      if (ch !== null && !chord) sym = plainKey(code)?.charCodeAt(0) ?? sym;
    }
    if (!this.apple && this.mac && ch !== null && EDITS.includes(ch.toLowerCase()) && this.has(isControl) && !this.has(isAlt) && !this.has(isMeta)) {
      if (!this.terminal) return this.asCommand(sym, code, this.has(isShift));
      if (this.has(isShift) && ch.toLowerCase() === "c") return this.asCommand("c".charCodeAt(0), code, false);
    }
    this.settle();
    this.down.set(code, sym);
    this.send(sym, true);
  }

  private lift(code: string): void {
    const sent = this.down.get(code);
    this.down.delete(code);
    if (sent) this.send(sent, false);
    const borrowed = this.borrowed.get(code);
    if (!borrowed) return;
    this.borrowed.delete(code);
    for (const stand of [...borrowed].reverse()) this.modifier(0, stand, false);
  }

  /** A character Option composed: typed as it is, with no Option around it. */
  private typed(keysym: number, code: string): void {
    this.down.set(code, null);
    this.bare(() => {
      this.send(keysym, true);
      this.send(keysym, false);
    });
  }

  /** Control+C and the like, for a Mac: Command stands in for Control around the key. */
  private asCommand(keysym: number, code: string, shift: boolean): void {
    this.down.set(code, null);
    this.lower((held) => !(shift && isShift(held)));
    if (shift) this.settle(isShift);
    this.send(KEYSYM.Command, true);
    this.send(keysym, true);
    this.send(keysym, false);
    this.send(KEYSYM.Command, false);
  }
}

/** Whether a key pastes: V with the shortcut key (Shift too: plain paste, a terminal's), or Shift+Insert. */
export function pastes(e: { key: string; code: string; ctrlKey: boolean; metaKey: boolean; altKey: boolean; shiftKey: boolean }): boolean {
  if (e.altKey) return false;
  if (e.code === "Insert") return e.shiftKey && !e.ctrlKey && !e.metaKey;
  return (e.ctrlKey || e.metaKey) && (e.key.toLowerCase() === "v" || (e.code === "KeyV" && e.key > "~"));
}

/** Whether an input method has this key (it is composing, or the key starts a composition): the browser's, not the computer's. */
export function composes(e: { key: string; keyCode: number; isComposing: boolean }): boolean {
  return e.isComposing || e.keyCode === 229 || e.key === "Process" || e.key === "Dead";
}
