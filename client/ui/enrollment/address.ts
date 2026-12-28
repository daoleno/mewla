import { host, openUrl, platform } from "nsh";
import { writeClipboard } from "../kit/clipboard";

/**
 * The address a new browser opens, as something to act on (owner 12-20: "the link should open"): a tap opens it in this
 * device's browser, a long press or the copy icon copies it, Share hands it to the system's share sheet. The new
 * browser is usually on another device, so copy and share matter as much as open.
 */
export function openAddress(address: string): void {
  void openUrl(address).catch(() => {});
}

export const copyAddress = (address: string): Promise<boolean> => writeClipboard(address).then(() => true, () => false);

/** Whether this app's host has a share sheet (phones and the Mac; a browser tab has none). */
export const canShareAddress = () => platform.os === "android" || platform.os === "ios" || platform.os === "macos";

/** Opens the share sheet with the address, under `title` where the sheet takes words (phones); false when the host could not (the caller copies instead). */
export async function shareAddress(address: string, title = ""): Promise<boolean> {
  try {
    await (platform.os === "macos" ? host.call("app.share", { url: address }) : host.call("files.shareText", { text: title ? `${title}\n${address}` : address }, { timeout: 0 }));
    return true;
  } catch {
    return false;
  }
}
