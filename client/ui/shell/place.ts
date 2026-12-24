import { Storage, untracked } from "nsh";
import { KEPT_PLACE_KEY, readKeptPlace, type KeptPlace } from "../../core/shell/keptPlace";
import { current, openBrainThread, routedBrainThread } from "../session";
import { asRestore, besidePages, catOpen, nav, setBesidePages, trayOpen } from "./nav";
import type { Route } from "./routes";

/** Keeps the pages open now for the code that starts next (core/shell/keptPlace.ts). */
export async function keepPlace(): Promise<void> {
  const place = untracked((): KeptPlace<Route> | null => {
    const server = current();
    return server && { serverId: server.id, at: Date.now(), routes: [...nav.routes()], beside: besidePages(), tray: trayOpen(), cat: catOpen(), thread: routedBrainThread() };
  });
  if (place) await Storage.setItem(KEPT_PLACE_KEY, JSON.stringify(place));
}

/** At start, once the computer is known: reopens what the code before this one kept a moment ago. */
export async function reopenKeptPlace(): Promise<void> {
  const raw = await Storage.getItem(KEPT_PLACE_KEY).catch(() => null);
  if (!raw) return;
  void Storage.removeItem(KEPT_PLACE_KEY).catch(() => {});
  untracked(() => {
    // A link or a notification that came with the start has its page or thread open already: that one stays.
    if (nav.routes().length > 1 || routedBrainThread()) return;
    const place = readKeptPlace<Route>(raw, Date.now(), current()?.id);
    if (!place) return;
    asRestore(() => {
      trayOpen.set(place.tray);
      catOpen.set(place.cat);
      if (place.beside.length) setBesidePages(place.beside);
      if (place.routes.length > 1) nav.setRoutes(place.routes);
    });
    if (place.thread) openBrainThread(place.thread);
  });
}
