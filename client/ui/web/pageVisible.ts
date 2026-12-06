import { host, signal } from "nsh";
import { webHosted } from "../shell/webLocation";

/**
 * Whether the browser tab is in front of the person. NSH's web `lifecycle()` is always "active", so a tab left in
 * the background would read every result that arrives (owner 12-06: read on the app you look at, not on one you
 * left open). Elsewhere it is always true: the app's own lifecycle says it.
 */
export const pageVisible = signal(true);

if (webHosted) {
  void host.call<boolean>("web.visible").then((visible) => pageVisible.set(visible !== false)).catch(() => {});
  host.on("web.visibility", (payload) => pageVisible.set((payload as { visible?: unknown } | null)?.visible !== false));
}
