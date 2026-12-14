import { untracked } from "nsh";
import type { PermissionItem } from "../../core/permissions/items";
import { isMacApp } from "../mac/local";
import { openMacPermissions } from "../mac/MacSettings";
import { current } from "../session";
import { push } from "../shell/nav";

/**
 * Open, wherever a permission shows outside Settings (a card, a line on the computer page, Screen, Labs): Settings ›
 * Permissions of that computer, at that row. Once the row is done, the page goes back (the phone pops it; the Mac
 * closes the Settings window it opened for this). The computer in use unless `serverId` names another.
 */
export function openPermissions(target: { serverId?: string; item?: PermissionItem } = {}): void {
  const now = untracked(current)?.id;
  const serverId = target.serverId && target.serverId !== now ? target.serverId : undefined;
  // Mewla for Mac: the computer in use has its Permissions in the Settings window; another one's open in the window's stack.
  if (isMacApp() && !serverId) return openMacPermissions(target.item);
  push({ name: "settings-permissions", ...(serverId ? { id: serverId } : {}), ...(target.item ? { item: target.item } : {}) });
}
