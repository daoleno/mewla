import type { DeadlineTimers } from "./screenLiveDeadline";

/**
 * Screen's picture is drawn by a page in the app's web view; until that page says it is ready, nothing the computer
 * sends can show. A web view that never opens the page (an app whose web views are not granted: an NSH 0.6 Dev app
 * handed a newer nsh.json, 11-29, where the owner waited 19 s and closed) used to be found out only by the 20 s
 * live deadline, as "the picture could not reach this device". The page not being ready is said for what it is, soon.
 */
export const viewerWatchTiming = {
  /** When the web view is asked whether it shows pages at all, if the page is not ready by then. */
  checkMs: 2_500,
  /** When a page still not ready is given up on. */
  deadlineMs: 6_000,
};

/** The app cannot show web pages (its web views are not granted). */
export const VIEWER_NOT_GRANTED = "This build of Mewla can't open web pages, so Screen can't show the picture.";
/** The device shows no web views at all. */
export const VIEWER_UNAVAILABLE = "This device can't show web pages, so Screen can't show the picture.";
/** The page did not come up for another reason. */
export const VIEWER_NOT_READY = "Screen's picture page didn't open on this device.";

/** What a web view error on Screen's page means to the person. */
export function viewerErrorReason(error: { code?: unknown; message?: unknown }): string {
  if (error.code === "ERR_ACCESS_DENIED") return VIEWER_NOT_GRANTED;
  if (error.code === "ERR_FEATURE_UNAVAILABLE_ON_PLATFORM") return VIEWER_UNAVAILABLE;
  return typeof error.message === "string" && error.message ? `${VIEWER_NOT_READY} ${error.message}` : VIEWER_NOT_READY;
}

/**
 * Watches for the page to come up: after `checkMs` asks `available()` (the web view shows pages here) and gives up at
 * once when it says no; gives up at `deadlineMs` in any case. `fail` gets the reason. The returned function stops it
 * (the page is ready, or the view ended).
 */
export function watchViewer(options: { available: () => Promise<boolean>; fail: (reason: string) => void; timers?: DeadlineTimers }): () => void {
  const timers = options.timers ?? realTimers;
  let done = false;
  const finish = (reason: string) => {
    if (done) return;
    done = true;
    timers.clear(deadline);
    options.fail(reason);
  };
  const check = timers.set(() => {
    if (done) return;
    options.available().then(
      (shows) => {
        if (!shows) finish(VIEWER_NOT_GRANTED);
      },
      () => {
        // The shell cannot say: the deadline decides.
      },
    );
  }, viewerWatchTiming.checkMs);
  const deadline = timers.set(() => finish(VIEWER_NOT_READY), viewerWatchTiming.deadlineMs);
  return () => {
    if (done) return;
    done = true;
    timers.clear(check);
    timers.clear(deadline);
  };
}

const realTimers: DeadlineTimers = {
  set: (callback, ms) => setTimeout(callback, ms),
  clear: (handle) => clearTimeout(handle as ReturnType<typeof setTimeout>),
};
