import { untracked } from "nsh";
import type { PermissionItem } from "../../core/permissions/items";
import { isMacApp, showMainWindow } from "../mac/local";
import { current } from "../session";
import { push } from "../shell/nav";

/**
 * Open, wherever a permission shows outside Settings (a card, a line on the computer page, Screen, Quick Chat's
 * Screen): Settings › Permissions of that computer, at that row. Once the row is done, the page goes back. The
 * computer in use unless `serverId` names another. On the Mac it opens in the main window, brought forward.
 */
export function openPermissions(target: { serverId?: string; item?: PermissionItem } = {}): void {
  const now = untracked(current)?.id;
  const serverId = target.serverId && target.serverId !== now ? target.serverId : undefined;
  if (isMacApp()) showMainWindow();
  push({ name: "settings-permissions", ...(serverId ? { id: serverId } : {}), ...(target.item ? { item: target.item } : {}) });
}
