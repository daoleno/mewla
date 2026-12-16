import { describe, expect, test } from "bun:test";
import { headerEdge, leftToggleX, paneToggleY, MAC_LEFT_PANE_KEY, paneKey, PANE_KEYS, PANE_TOGGLE_AFTER_LIGHTS, paneToggleLabel, panes, rightColumn, storedHidden, INSPECTOR_KEY } from "./panes";
import { buildPaletteItems } from "../web/palette";
import { desktopShortcutRows } from "../web/shortcuts";

const base = { desktop: true, wide: true, leftHidden: false, rightHidden: false, right: null } as const;

describe("panes", () => {
  test("a desktop window in the wide layout lays out the left pane and draws its toggle", () => {
    expect(panes(base)).toEqual({ left: true, right: false, leftToggle: true, rightToggle: false });
  });

  test("the four combinations are each the person's, independent of the other side", () => {
    for (const leftHidden of [false, true]) {
      for (const rightHidden of [false, true]) {
        const state = panes({ ...base, leftHidden, rightHidden, right: "preview" });
        expect(state.left).toBe(!leftHidden);
        expect(state.right).toBe(!rightHidden);
        expect(state.leftToggle && state.rightToggle).toBe(true);
      }
    }
  });

  test("a narrow window leaves the left pane out by itself, and widening brings back what the person chose", () => {
    expect(panes({ ...base, wide: false })).toMatchObject({ left: false, leftToggle: false });
    expect(panes({ ...base, wide: false, leftHidden: true })).toMatchObject({ left: false, leftToggle: false });
    expect(panes({ ...base, leftHidden: false }).left).toBe(true);
    expect(panes({ ...base, leftHidden: true }).left).toBe(false);
  });

  test("a phone or a tablet keeps its navigation: no toggles, and a kept choice never hides its pane", () => {
    const touch = panes({ ...base, desktop: false, leftHidden: true, rightHidden: true, right: "preview" });
    expect(touch).toEqual({ left: true, right: true, leftToggle: false, rightToggle: false });
  });

  test("the right toggle is drawn only while the right column has something, hidden or shown", () => {
    expect(panes({ ...base, rightHidden: true }).rightToggle).toBe(false);
    expect(panes({ ...base, rightHidden: true, right: "screen" })).toMatchObject({ right: false, rightToggle: true });
    expect(panes({ ...base, right: "screen" })).toMatchObject({ right: true, rightToggle: true });
  });
});

describe("rightColumn", () => {
  test("previews beside the thread first, else a docked screen, else nothing", () => {
    expect(rightColumn({ previews: true, screen: true })).toBe("preview");
    expect(rightColumn({ previews: false, screen: true })).toBe("screen");
    expect(rightColumn({ previews: false, screen: false })).toBeNull();
  });
});

describe("kept choices", () => {
  test("hidden only when kept as 1", () => {
    expect(storedHidden("1")).toBe(true);
    expect(storedHidden(null)).toBe(false);
    expect(storedHidden("")).toBe(false);
    expect(storedHidden("true")).toBe(false);
  });
});

describe("the toggles' words and keys", () => {
  test("the label says what pressing does", () => {
    expect(paneToggleLabel("left", false)).toBe("Hide left pane");
    expect(paneToggleLabel("left", true)).toBe("Show left pane");
    expect(paneToggleLabel("right", true)).toBe("Show right pane");
  });

  test("one modified key each, never Ctrl+Alt (AltGr on Windows)", () => {
    expect(PANE_KEYS).toEqual({ left: "mod+\\", right: "mod+shift+\\" });
    for (const key of Object.values(PANE_KEYS)) expect(key).not.toMatch(/alt/);
  });

  test("Mewla for Mac shows the Mac's own keys: ⌃⌘S for the left pane, ⌥⌘0 for the inspector (⌘⌥, never AltGr); elsewhere the shared ones", () => {
    expect(paneKey("left", true)).toBe(MAC_LEFT_PANE_KEY);
    expect(paneKey("right", true)).toBe(INSPECTOR_KEY);
    expect(paneKey("left", false)).toBe(PANE_KEYS.left);
    expect(paneKey("right", false)).toBe(PANE_KEYS.right);
    expect(INSPECTOR_KEY).toMatch(/^mod\+alt\+/);
  });

  test("on the Mac the right pane is the inspector", () => {
    expect(paneToggleLabel("right", true, true)).toBe("Show inspector");
    expect(paneToggleLabel("right", false, true)).toBe("Hide inspector");
    expect(paneToggleLabel("left", false, true)).toBe("Hide left pane");
  });

  test("a Mac window with no room for the left pane (under 1024) lays none out and draws no left toggle; the person's choice is untouched", () => {
    const narrow = panes({ desktop: true, wide: true, leftHidden: false, rightHidden: false, right: "preview", leftRoom: false });
    expect(narrow).toEqual({ left: false, right: true, leftToggle: false, rightToggle: true });
    expect(panes({ desktop: true, wide: true, leftHidden: false, rightHidden: false, right: null }).left).toBe(true);
  });

  test("the palette offers the toggles the window draws, named for what they do", () => {
    const items = buildPaletteItems({ sessions: [], work: [], panes: { left: { hidden: true, shortcut: "⌘\\" } } });
    expect(items.find((item) => item.id === "action:pane-left")).toMatchObject({ label: "Show left pane", shortcut: "⌘\\", action: { kind: "toggle-pane", side: "left" } });
    expect(items.find((item) => item.id === "action:pane-right")).toBeUndefined();
    expect(buildPaletteItems({ sessions: [], work: [] }).some((item) => item.id.startsWith("action:pane-"))).toBe(false);
  });

  test("the shortcuts sheet lists both keys when the window has them", () => {
    const rows = desktopShortcutRows("⌘", { left: "⌘\\", right: "⇧⌘\\" });
    expect(rows.slice(2, 4)).toEqual([{ keys: "⌘\\", label: "Hide or show the left pane" }, { keys: "⇧⌘\\", label: "Hide or show the right pane" }]);
    expect(desktopShortcutRows("Ctrl").some((row) => row.label.includes("pane"))).toBe(false);
  });
});

describe("headerEdge", () => {
  test("a Mac window's hidden pane: the toggle stands after the traffic lights and the header starts after it", () => {
    expect(leftToggleX(true, 12)).toBe(PANE_TOGGLE_AFTER_LIGHTS);
    expect(headerEdge({ left: true, right: false, lights: true, size: 28, margin: 12 })).toBe(PANE_TOGGLE_AFTER_LIGHTS + 28 + 8);
  });

  test("a browser: the toggle at the margin; the larger end wins so a centred row stays over its content", () => {
    expect(headerEdge({ left: true, right: false, lights: false, size: 36, margin: 12 })).toBe(56);
    expect(headerEdge({ left: false, right: true, lights: false, size: 36, margin: 12 })).toBe(56);
    expect(headerEdge({ left: true, right: true, lights: true, size: 28, margin: 12 })).toBe(PANE_TOGGLE_AFTER_LIGHTS + 36);
    expect(headerEdge({ left: false, right: false, lights: true, size: 28, margin: 12 })).toBe(0);
  });
});

describe("paneToggleY", () => {
  test("one row in both states: the lights' row on a Mac window, else the top bar (a browser, a Mac's full screen)", () => {
    expect(paneToggleY({ lightsRow: 46, toolbar: 46, size: 28 })).toBe(9);
    expect(paneToggleY({ lightsRow: 0, toolbar: 52, size: 36 })).toBe(8);
    expect(paneToggleY({ lightsRow: 0, toolbar: 46, size: 28 })).toBe(9);
  });
});
