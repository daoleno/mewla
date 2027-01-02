import { effect } from "nsh";
import { focusedWindow, Menu } from "nsh/desktop";
import type { PlaceKey } from "../../core/web/places";
import { runDesktopCommand } from "../shell/desktop/Overlays";
import { stepTerminalTextSize } from "../terminal/fontSize";
import { stepWindowZoom } from "./zoom";
import { ENLARGE_KEY, paneKey, paneToggleLabel } from "../../core/shell/panes";
import { leftShown } from "../shell/layout";
import { paneState, togglePane } from "../shell/panes";
import { besideShown, enlargeInspector, inspectorEnlarged, restoreInspector } from "../shell/nav";
import { openSettings } from "./settingsPlace";
import { openPairPhone } from "./PairPhone";
import { offerShortcutOnce } from "./QuickChatShortcut";
import { detachPerch, openPerch } from "./Perch";
import { canSwitch, computerByNumber, numbered, lastComputer, numberKey } from "../computer/quickSwitch";
import { LAST_COMPUTER_KEY } from "../../core/computer/quickSwitch";
import { current } from "../session";

const go = (key: PlaceKey) => () => runDesktopCommand({ kind: "go", key });

/**
 * The menu bar's menus (DESIGN-MAC.md §2.3): places live in Go, not in a sidebar. Each item runs what the
 * window's keys and ⌘K palette run.
 */
export function startMacMenus(perchShortcut: () => string | null): void {
  effect(() => {
    Menu.setApplicationMenu([
      {
        label: "Mewla",
        submenu: [
          { role: "about" },
          { type: "separator" },
          { label: "Settings…", shortcut: "mod+,", onSelect: openSettings },
          { type: "separator" },
          { role: "hide" },
          { role: "hideOthers" },
          { role: "showAll" },
          { type: "separator" },
          { role: "quit" },
        ],
      },
      {
        label: "File",
        submenu: [
          { label: "New Session", shortcut: "mod+n", onSelect: () => runDesktopCommand({ kind: "new-session" }) },
          { label: "New Chat", shortcut: "mod+shift+n", onSelect: () => runDesktopCommand({ kind: "new-chat" }) },
          { label: "Pair a Phone…", onSelect: () => openPairPhone() },
          { type: "separator" },
          { label: "Close Window", shortcut: "mod+w", onSelect: closeFocusedWindow },
        ],
      },
      {
        label: "Edit",
        submenu: [{ role: "undo" }, { role: "redo" }, { type: "separator" }, { role: "cut" }, { role: "copy" }, { role: "paste" }, { role: "selectAll" }],
      },
      {
        label: "View",
        submenu: [
          // The window's panes (DESIGN-MAC.md §2.3 View; core/shell/panes.ts): dimmed while the window has no room for one.
          { label: menuWords(paneToggleLabel("left", !leftShown())), shortcut: paneKey("left", true), disabled: !paneState().leftToggle, onSelect: () => togglePane("left") },
          { label: menuWords(paneToggleLabel("right", !paneState().right, true)), shortcut: paneKey("right", true), disabled: !paneState().rightToggle, onSelect: () => togglePane("right") },
          // The inspector's page on the whole window, and back beside the thread (Esc on the page too).
          inspectorEnlarged()
            ? { label: "Back to Inspector", onSelect: restoreInspector }
            : { label: "Show on Whole Window", shortcut: ENLARGE_KEY, disabled: !besideShown(), onSelect: enlargeInspector },
          { type: "separator" },
          { label: "Brain's Terminal", shortcut: "mod+shift+t", onSelect: () => runDesktopCommand({ kind: "brain-terminal" }) },
          { type: "separator" },
          // Every window as a whole, the terminal included; the terminal's own text size beside it, without keys.
          { label: "Zoom In", shortcut: "mod+plus", onSelect: () => stepWindowZoom(1) },
          { label: "Zoom Out", shortcut: "mod+minus", onSelect: () => stepWindowZoom(-1) },
          { label: "Actual Size", shortcut: "mod+0", onSelect: () => stepWindowZoom(0) },
          { type: "separator" },
          { label: "Bigger Terminal Text", onSelect: () => stepTerminalTextSize(1) },
          { label: "Smaller Terminal Text", onSelect: () => stepTerminalTextSize(-1) },
          { label: "Default Terminal Text Size", onSelect: () => stepTerminalTextSize(0) },
          { type: "separator" },
          { role: "toggleFullScreen" },
        ],
      },
      {
        label: "Go",
        submenu: [
          { label: "Brain", shortcut: "mod+1", onSelect: go("brain") },
          { label: "All Sessions", shortcut: "mod+2", onSelect: go("sessions") },
          { label: "Calendar", shortcut: "mod+3", onSelect: go("calendar") },
          { label: "Screen", shortcut: "mod+4", onSelect: go("screen") },
          { label: "This Mac", shortcut: "mod+5", onSelect: go("computer") },
          { type: "separator" },
          { label: "Extensions", onSelect: go("extensions") },
          { label: "Stats", onSelect: go("stats") },
          { label: "Resources", onSelect: go("resources") },
          { type: "separator" },
          { label: "Search or Run…", shortcut: "mod+k", onSelect: () => runDesktopCommand({ kind: "palette" }) },
        ],
      },
      {
        label: "Window",
        submenu: [
          { label: "Quick Chat", shortcut: perchShortcut() ?? undefined, onSelect: () => openPerch() },
          { label: "Detach Quick Chat", onSelect: detachPerch },
          { type: "separator" },
          // The computers, by their number keys; the menu's shortcuts work over a terminal and Screen too.
          ...(canSwitch() ? [
            // The key itself is the switcher's (computer/Switcher.tsx hears it first); this is the item chosen by hand, with no key held to let go of.
            { label: "Last Computer", shortcut: LAST_COMPUTER_KEY, onSelect: lastComputer },
            ...numbered().map(({ server, number }) => ({ label: server.name || server.url, shortcut: numberKey(number) ?? undefined, checked: server.id === current()?.id, onSelect: () => computerByNumber(number) })),
            { type: "separator" as const },
          ] : []),
          { role: "minimize" },
          { role: "zoom" },
        ],
      },
    ]);
  });
}

/** A menu item's words in the Mac's title case: "Hide left pane" → "Hide Left Pane". */
function menuWords(label: string): string {
  return label.replace(/\b[a-z]/g, (letter) => letter.toUpperCase());
}

/** ⌘W: closes the window in front; the main window hides, as its close button hides it (mac.ts), and the first time
 * offers the quick chat's shortcut. */
function closeFocusedWindow(): void {
  const window = focusedWindow();
  if (window?.id !== "main") return window?.close();
  window.hide();
  offerShortcutOnce();
}
