import { openPage } from "../shell/nav";
import { showMainWindow } from "./local";

/**
 * ⌘,, the Mewla menu's and the cat menu's Settings…: the one Settings, in the main window (owner 12-17: no Settings
 * window of its own). It stands on the computer page, the gear's and the cat's place, so Back lands where they go and
 * the gear shows as the place in use.
 */
export function openSettings(): void {
  showMainWindow();
  openPage({ name: "computer" }, { name: "settings" });
}

/** The dev script's captures (macos-app.yml): Settings, or its Permissions for the computer in use. */
export function openSettingsPage(page: "general" | "permissions"): void {
  showMainWindow();
  openPage({ name: "computer" }, { name: "settings" }, ...(page === "permissions" ? [{ name: "settings-permissions" } as const] : []));
}
