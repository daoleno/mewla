import { describe, expect, test } from "bun:test";
import { appleKeyboard, composes, KEYSYM, pastes, RemoteKeys } from "./remoteKeys";

const NAMES: Record<number, string> = { [KEYSYM.Shift]: "Shift", [KEYSYM.Control]: "Ctrl", [KEYSYM.ControlRight]: "CtrlR", [KEYSYM.Alt]: "Alt", [KEYSYM.Command]: "Cmd", [KEYSYM.CommandRight]: "CmdR", 0xff51: "Left" };
const sym = (ch: string) => (ch.charCodeAt(0) < 256 ? ch.charCodeAt(0) : 0x01000000 + ch.codePointAt(0)!);

function keyboard(client: "apple" | "pc", remote: "mac" | "other") {
  const wire: string[] = [];
  const keys = new RemoteKeys((keysym, down) => wire.push(`${down ? "+" : "-"}${NAMES[keysym] ?? (keysym >= 0x01000000 ? String.fromCodePoint(keysym - 0x01000000) : String.fromCharCode(keysym))}`), client === "apple");
  keys.mac = remote === "mac";
  const take = () => wire.splice(0).join(" ");
  return { keys, take };
}

/** A chord as a keyboard reports it: noVNC reads Command and Option as other keys on an Apple keyboard, which must not matter. */
function chord(k: ReturnType<typeof keyboard>, modifier: string, ch: string, code: string) {
  k.keys.key(0xffe9, modifier, true);
  k.keys.key(sym(ch), code, true);
  k.keys.key(sym(ch), code, false);
  k.keys.key(0xffe9, modifier, false);
  return k.take();
}

describe("the shortcut key", () => {
  test("⌘C, X, V, A, Z are Command on a Mac and Control on Linux and Windows (2026-12-23: all of them arrived as Alt)", () => {
    for (const ch of "cxvaz") {
      const code = `Key${ch.toUpperCase()}`;
      expect(chord(keyboard("apple", "mac"), "MetaLeft", ch, code)).toBe(`+Cmd +${ch} -${ch} -Cmd`);
      expect(chord(keyboard("apple", "other"), "MetaLeft", ch, code)).toBe(`+Ctrl +${ch} -${ch} -Ctrl`);
    }
  });
  test("Control+C, X, V, A, Z from a PC keyboard are Command on a Mac; every other Control key stays Control", () => {
    for (const ch of "cxvaz") {
      const code = `Key${ch.toUpperCase()}`;
      expect(chord(keyboard("pc", "other"), "ControlLeft", ch, code)).toBe(`+Ctrl +${ch} -${ch} -Ctrl`);
      expect(chord(keyboard("pc", "mac"), "ControlLeft", ch, code)).toBe(`+Cmd +${ch} -${ch} -Cmd`);
    }
    expect(chord(keyboard("pc", "mac"), "ControlLeft", "e", "KeyE")).toBe("+Ctrl +e -e -Ctrl");
  });
  test("in a Mac's terminal a PC's Control keys are the terminal's, and with Shift C copies and V pastes", () => {
    const k = keyboard("pc", "mac");
    k.keys.terminal = true;
    for (const ch of "cxvaz") expect(chord(k, "ControlLeft", ch, `Key${ch.toUpperCase()}`)).toBe(`+Ctrl +${ch} -${ch} -Ctrl`);
    k.keys.key(KEYSYM.Control, "ControlLeft", true);
    k.keys.key(KEYSYM.Shift, "ShiftLeft", true);
    k.take();
    k.keys.key(sym("C"), "KeyC", true);
    k.keys.key(sym("C"), "KeyC", false);
    expect(k.take()).toBe("-Shift +Cmd +c -c -Cmd");
    k.keys.release();
    expect(k.take()).toBe("");
    const v = { key: "v", code: "KeyV", ctrlKey: true, metaKey: false, altKey: false, shiftKey: false };
    expect(k.keys.pastes(v)).toBe(false);
    expect(k.keys.pastes({ ...v, key: "V", shiftKey: true })).toBe(true);
    expect(k.keys.pastes({ ...v, key: "Insert", code: "Insert", ctrlKey: false, shiftKey: true })).toBe(true);
    k.keys.terminal = false;
    expect(k.keys.pastes(v)).toBe(true);
    expect(chord(k, "ControlLeft", "c", "KeyC")).toBe("+Cmd +c -c -Cmd");
  });
  test("a PC's Control is never tapped by itself on a Mac (2026-12-23: Ctrl+A, Ctrl+C opened its Dictation question)", () => {
    const k = keyboard("pc", "mac");
    k.keys.key(KEYSYM.Control, "ControlLeft", true);
    for (const ch of "ac") {
      k.keys.key(sym(ch), `Key${ch.toUpperCase()}`, true);
      k.keys.key(sym(ch), `Key${ch.toUpperCase()}`, false);
    }
    k.keys.key(KEYSYM.Control, "ControlLeft", false);
    expect(k.take()).toBe("+Cmd +a -a -Cmd +Cmd +c -c -Cmd");
    // With another key, or a click, it is Control.
    k.keys.key(KEYSYM.Control, "ControlLeft", true);
    expect(k.take()).toBe("");
    k.keys.settle();
    expect(k.take()).toBe("+Ctrl");
    k.keys.key(KEYSYM.Control, "ControlLeft", false);
    expect(k.take()).toBe("-Ctrl");
  });
  test("Control+Shift+Z keeps its Shift down (redo on a Mac)", () => {
    const k = keyboard("pc", "mac");
    k.keys.key(KEYSYM.Control, "ControlLeft", true);
    k.keys.key(KEYSYM.Shift, "ShiftLeft", true);
    k.keys.key(sym("Z"), "KeyZ", true);
    k.keys.release();
    expect(k.take()).toBe("+Shift +Cmd +Z -Z -Cmd -Shift");
  });
  test("a Mac's terminal changes nothing for an Apple keyboard, nor for another computer", () => {
    const mac = keyboard("apple", "mac");
    mac.keys.terminal = true;
    expect(chord(mac, "MetaLeft", "c", "KeyC")).toBe("+Cmd +c -c -Cmd");
    expect(chord(mac, "ControlLeft", "c", "KeyC")).toBe("+Ctrl +c -c -Ctrl");
    expect(mac.keys.pastes({ key: "v", code: "KeyV", ctrlKey: false, metaKey: true, altKey: false, shiftKey: false })).toBe(true);
    const linux = keyboard("pc", "other");
    linux.keys.terminal = true;
    expect(linux.keys.pastes({ key: "v", code: "KeyV", ctrlKey: true, metaKey: false, altKey: false, shiftKey: false })).toBe(true);
  });
  test("Control on an Apple keyboard is Control everywhere (⌃C stops a program on a Mac)", () => {
    expect(chord(keyboard("apple", "mac"), "ControlLeft", "c", "KeyC")).toBe("+Ctrl +c -c -Ctrl");
    expect(chord(keyboard("apple", "other"), "ControlLeft", "c", "KeyC")).toBe("+Ctrl +c -c -Ctrl");
  });
  test("a shortcut on a layout without Latin letters is its key", () => {
    expect(chord(keyboard("pc", "other"), "ControlLeft", "с", "KeyC")).toBe("+Ctrl +c -c -Ctrl");
  });
});

describe("Option on an Apple keyboard", () => {
  test("with a key that types nothing it is Alt", () => {
    const k = keyboard("apple", "other");
    k.keys.key(0xff7e, "AltLeft", true);
    expect(k.take()).toBe("");
    k.keys.key(0xff96, "ArrowLeft", true);
    k.keys.key(0xff96, "ArrowLeft", false);
    k.keys.key(0xff7e, "AltLeft", false);
    expect(k.take()).toBe("+Alt +Left -Left -Alt");
  });
  test("what it composes is typed; on Linux and Windows a letter it only decorates is Alt with that letter", () => {
    expect(chord(keyboard("apple", "mac"), "AltLeft", "ƒ", "KeyF")).toBe("+ƒ -ƒ");
    expect(chord(keyboard("apple", "other"), "AltLeft", "@", "KeyL")).toBe("+@ -@");
    expect(chord(keyboard("apple", "other"), "AltLeft", "ƒ", "KeyF")).toBe("+Alt +f -f -Alt");
  });
  test("in a shortcut it is Alt with the key itself (⌥⌘I)", () => {
    const k = keyboard("apple", "mac");
    k.keys.key(0, "AltLeft", true);
    k.keys.key(0, "MetaLeft", true);
    k.keys.key(sym("ˆ"), "KeyI", true);
    k.keys.key(sym("ˆ"), "KeyI", false);
    k.keys.release();
    expect(k.take()).toBe("+Cmd +Alt +i -i -Alt -Cmd");
  });
});

describe("keys that stay right", () => {
  test("an arrow WebKit calls the keypad's is an arrow", () => {
    const k = keyboard("apple", "mac");
    k.keys.key(0xff96, "ArrowLeft", true);
    k.keys.key(0xff96, "ArrowLeft", false);
    expect(k.take()).toBe("+Left -Left");
  });
  test("a held key repeats, and lets go once", () => {
    const k = keyboard("pc", "other");
    for (let i = 0; i < 3; i++) k.keys.key(sym("a"), "KeyA", true);
    k.keys.key(sym("a"), "KeyA", false);
    expect(k.take()).toBe("+a +a +a -a");
  });
  test("losing the keys lets every one go, a held Option and Command too", () => {
    const k = keyboard("apple", "mac");
    k.keys.key(0, "MetaLeft", true);
    k.keys.key(KEYSYM.Shift, "ShiftLeft", true);
    k.keys.key(sym("a"), "KeyB", true);
    k.take();
    k.keys.release();
    expect(k.take()).toBe("-a -Cmd -Shift");
    k.keys.key(sym("a"), "KeyA", true);
    expect(k.take()).toBe("+a");
  });
  test("a modifier held since before the picture had the keys goes around its key", () => {
    const k = keyboard("apple", "other");
    k.keys.key(sym("c"), "KeyC", true, { ctrlKey: false, altKey: false, metaKey: true });
    k.keys.key(sym("c"), "KeyC", false);
    expect(k.take()).toBe("+Ctrl +c -c -Ctrl");
  });
  test("a key with no meaning is not sent", () => {
    const k = keyboard("pc", "other");
    k.keys.key(0, "Fn", true);
    k.keys.key(0, "Fn", false);
    expect(k.take()).toBe("");
  });
  test("text is typed with no modifier down, and the held ones come back with the next key", () => {
    const k = keyboard("pc", "other");
    k.keys.key(KEYSYM.Control, "ControlLeft", true);
    k.take();
    k.keys.bare(() => {});
    expect(k.take()).toBe("-Ctrl");
    k.keys.key(sym("x"), "KeyX", true);
    expect(k.take()).toBe("+Ctrl +x");
  });
});

describe("what a key is for", () => {
  const e = (over: Partial<Parameters<typeof pastes>[0]>) => ({ key: "v", code: "KeyV", ctrlKey: false, metaKey: false, altKey: false, shiftKey: false, ...over });
  test("paste keys", () => {
    expect(pastes(e({ metaKey: true }))).toBe(true);
    expect(pastes(e({ ctrlKey: true }))).toBe(true);
    expect(pastes(e({ ctrlKey: true, shiftKey: true, key: "V" }))).toBe(true);
    expect(pastes(e({ ctrlKey: true, key: "м" }))).toBe(true);
    expect(pastes(e({ shiftKey: true, key: "Insert", code: "Insert" }))).toBe(true);
    expect(pastes(e({}))).toBe(false);
    expect(pastes(e({ metaKey: true, altKey: true }))).toBe(false);
  });
  test("an input method's keys are the browser's", () => {
    expect(composes({ key: "n", keyCode: 229, isComposing: false })).toBe(true);
    expect(composes({ key: "Enter", keyCode: 13, isComposing: true })).toBe(true);
    expect(composes({ key: "Dead", keyCode: 69, isComposing: false })).toBe(true);
    expect(composes({ key: "a", keyCode: 65, isComposing: false })).toBe(false);
  });
  test("Apple keyboards by the browser's platform", () => {
    expect(["MacIntel", "iPhone", "iPad"].every(appleKeyboard)).toBe(true);
    expect(["Linux armv8l", "Win32", "Linux x86_64"].some(appleKeyboard)).toBe(false);
  });
});
