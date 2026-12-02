import { describe, expect, test } from "bun:test";
import { heldBy, knownHolder, normalise, shortcutOf, takeShortcut } from "./shortcut";

const none = { control: false, alt: false, shift: false, platform: false };
const heard = (code: string, key: string, mods: Partial<typeof none> = {}) => ({ code, key, modifiers: { ...none, ...mods } });

describe("the quick chat's recorder", () => {
  test("a key with ⌘, ⌃ or ⌥ is a shortcut, spelt as the keymap spells it", () => {
    expect(shortcutOf(heard("Space", " ", { platform: true, shift: true }))).toBe("shift+mod+space");
    expect(shortcutOf(heard("KeyK", "k", { alt: true }))).toBe("alt+k");
    expect(shortcutOf(heard("Digit1", "!", { platform: true, shift: true }))).toBe("shift+mod+1");
    // The physical key, whatever the layout or Option types.
    expect(shortcutOf(heard("KeyM", "µ", { alt: true }))).toBe("alt+m");
    expect(shortcutOf(heard("F5", "F5"))).toBe("f5");
  });
  test("not yet: a modifier alone, a plain or Shift-only key, Escape", () => {
    expect(shortcutOf(heard("ShiftLeft", "Shift", { shift: true }))).toBeNull();
    expect(shortcutOf(heard("MetaLeft", "Meta", { platform: true }))).toBeNull();
    expect(shortcutOf(heard("KeyA", "A", { shift: true }))).toBeNull();
    expect(shortcutOf(heard("Escape", "Escape", { platform: true }))).toBeNull();
  });
  test("without a code (synthetic input) the key is read", () => {
    expect(shortcutOf(heard("", " ", { platform: true }))).toBe("mod+space");
    expect(shortcutOf(heard("", "Unidentified", { platform: true }))).toBeNull();
  });
  test("one spelling per keystroke; the apps that hold the usual ones are named", () => {
    expect(normalise("mod+shift+space")).toBe("shift+mod+space");
    expect(normalise("shift+mod+space")).toBe("shift+mod+space");
    expect(heldBy("mod+space")).toBe("Spotlight or Raycast");
    expect(heldBy("alt+space")).toBe("another app");
    expect(heldBy("shift+mod+k")).toBe("another app");
  });
  test("what a Mac already uses is never taken: the system's, every app's Copy, Quit and Close, the launchers", () => {
    for (const taken of ["mod+c", "mod+v", "mod+q", "mod+w", "mod+z", "shift+mod+z", "mod+tab", "mod+space", "shift+mod+4"]) {
      expect(knownHolder(taken)).not.toBeNull();
    }
    expect(knownHolder("mod+c")).toBe("every app (Edit and File menus)");
    expect(knownHolder("mod+shift+space")).toBeNull();
    // ⌥Space is the quick chat's own default: whoever registers it first holds it.
    expect(knownHolder("alt+space")).toBeNull();
    expect(knownHolder("alt+mod+k")).toBeNull();
  });
});

describe("the quick chat's shortcut at start", () => {
  const defaults = ["alt+space", "mod+shift+space"];
  const system = (held: string[]) => {
    const asked: string[] = [];
    return { asked, register: async (shortcut: string) => (asked.push(shortcut), !held.includes(shortcut)) };
  };
  test("⌥Space when it is free", async () => {
    const mac = system([]);
    expect(await takeShortcut(null, defaults, mac.register)).toEqual({ wanted: "alt+space", registered: "alt+space", passedOver: null });
    expect(mac.asked).toEqual(["alt+space"]);
  });
  test("⇧⌘Space while another app holds ⌥Space, and the ⌥Space it passed over is named", async () => {
    const mac = system(["alt+space"]);
    expect(await takeShortcut(null, defaults, mac.register)).toEqual({ wanted: "mod+shift+space", registered: "mod+shift+space", passedOver: "alt+space" });
  });
  test("both held: none, and ⌥Space is the one shown as taken", async () => {
    const mac = system(defaults);
    expect(await takeShortcut(null, defaults, mac.register)).toEqual({ wanted: "alt+space", registered: null, passedOver: null });
  });
  test("one the person recorded stays theirs: no fallback, shown as taken while held", async () => {
    const free = system([]);
    expect(await takeShortcut("ctrl+alt+k", defaults, free.register)).toEqual({ wanted: "ctrl+alt+k", registered: "ctrl+alt+k", passedOver: null });
    const held = system(["ctrl+alt+k"]);
    expect(await takeShortcut("ctrl+alt+k", defaults, held.register)).toEqual({ wanted: "ctrl+alt+k", registered: null, passedOver: null });
    expect(held.asked).toEqual(["ctrl+alt+k"]);
  });
});
