/**
 * The report of a Screen view that ended before its picture showed (`client_diagnostic` `screen_unopened`). The
 * computer sees only its socket drop; this says who ended the view, how its socket ended and how far it got, in the
 * one 300-character line the daemon logs. Nothing in it names an address or what the screen showed.
 */
export interface ScreenUnopened {
  /** Who ended it: "lost" (the view gave up), "away" (the app left), "again", "stage", "screen", "float", "left", "socket", "closed". */
  cause: string;
  /** The reason the view shows, if any. */
  reason: string | null;
  /** Since the view began connecting. */
  ms: number;
  /** The socket opened. */
  opened: boolean;
  /** How the socket ended ("error", "close:1006"), or "" when this side closed it. */
  ending: string;
  /** The page that draws the picture had come up. */
  viewerReady: boolean;
  /** The app's lifecycle state then. */
  lifecycle: string;
  /** The viewer socket's path ("/display/viewer"), "screen" or "watch". */
  route: string;
}

export function screenUnopenedReport(r: ScreenUnopened): { type: "client_diagnostic"; name: string; request_id: string; body: string } {
  const word = (s: string) => s.replace(/[^A-Za-z0-9:,/._-]/g, "_").slice(0, 40) || "-";
  const body = [
    `cause=${word(r.cause)}`,
    `ms=${Math.max(0, Math.round(r.ms))}`,
    `opened=${r.opened}`,
    `ending=${word(r.ending)}`,
    `page=${r.viewerReady}`,
    `app=${word(r.lifecycle)}`,
    `route=${word(r.route)}`,
    `reason=${r.reason ? r.reason.replace(/\s+/g, "_").slice(0, 120) : "-"}`,
  ].join(" ");
  return { type: "client_diagnostic", name: "screen_unopened", request_id: `screen-${Date.now().toString(36)}`, body };
}
