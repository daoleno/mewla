/**
 * Where the person stands when they move to another computer (client/DESIGN.md "Moving between computers"): the same
 * kind of page there, as they last left it on that computer; its first page when they were never on one there. Only a
 * switch the person makes from where they are keeps a place: a notification, a pairing or a removal goes where it goes.
 *
 * What a page shows is the computer's (its Session, its folder), so a place is kept per computer and never carried to
 * another. Pure: the routes are the shell's (ui/shell/routes.ts), told apart by name.
 */
export interface PlaceRoute {
  name: string;
}

export type PlaceKind = "home" | "sessions" | "feed" | "work" | "calendar" | "files" | "screen" | "stats" | "resources" | "extensions" | "settings" | "computer" | "app";

export interface Place<R extends PlaceRoute> {
  /** Above home, bottom to top. */
  routes: readonly R[];
  /** Beside Brain on a wide window. */
  beside: readonly R[];
  /** Brain's Work (the tray) stood open over home. */
  tray: boolean;
}

const KINDS: Record<string, PlaceKind> = {
  home: "home",
  session: "sessions", allSessions: "sessions", "files-preview": "sessions",
  feed: "feed", feedCard: "feed",
  workDetail: "work", workFile: "work",
  calendar: "calendar", item: "calendar", run: "calendar", triggers: "calendar", trigger: "calendar", triggerCheck: "calendar",
  "files-workspace": "files",
  screen: "screen",
  resources: "resources",
  computer: "computer", peer: "computer", pair: "computer", device: "computer", "settings-computer": "computer",
  // The app's own pages, the same whichever computer is in use.
  "settings-pet": "app", "settings-licenses": "app", "settings-license": "app",
};

function kindOfRoute(name: string): PlaceKind {
  const known = KINDS[name];
  if (known) return known;
  if (name.startsWith("settings")) return "settings";
  if (name.startsWith("extensions")) return "extensions";
  if (name.startsWith("stats")) return "stats";
  if (name.startsWith("git")) return "sessions";
  // Friends is a feed of the computer's own; its first page is the nearest there.
  return "computer";
}

/** What kind of page the person is on: the topmost of what shows (beside Brain first). */
export function placeKind<R extends PlaceRoute>(place: Place<R>): PlaceKind {
  const top = place.beside.at(-1) ?? place.routes.at(-1);
  if (!top) return place.tray ? "work" : "home";
  return kindOfRoute(top.name);
}

/**
 * The first page of a kind, for a computer it was never opened on. `alone`: a page that is reached from the computer
 * page as well as by itself (a desktop's dock, `G` keys) stands by itself, as the one the person comes from does.
 */
export function firstPlace(kind: PlaceKind, alone = false): Place<PlaceRoute> {
  const at = (...names: string[]): Place<PlaceRoute> => ({ routes: names.map((name) => ({ name })), beside: [], tray: false });
  switch (kind) {
    case "home": case "app": return at();
    case "work": return { ...at(), tray: true };
    case "sessions": return at("allSessions");
    case "feed": return at("feed");
    case "calendar": return at("calendar");
    case "files": return at("files-workspace");
    case "computer": return at("computer");
    default: return alone ? at(kind) : at("computer", kind);
  }
}

/** What each computer remembers: its last place of each kind, while the app runs. */
export class ComputerPlaces<R extends PlaceRoute> {
  private kept = new Map<string, Map<PlaceKind, Place<R>>>();

  /** The person goes from `from` (standing at `place`) to `to`: where they stand there. */
  move(from: string | null, to: string, place: Place<R>): Place<R> {
    const kind = placeKind(place);
    if (kind === "app") return place;
    if (from) {
      let mine = this.kept.get(from);
      if (!mine) this.kept.set(from, (mine = new Map()));
      mine.set(kind, place);
    }
    return this.kept.get(to)?.get(kind) ?? (firstPlace(kind, place.routes[0]?.name === kind) as Place<R>);
  }

  /** Only these computers are left: a removed one's places go with it. */
  keep(ids: readonly string[]): void {
    for (const id of [...this.kept.keys()]) if (!ids.includes(id)) this.kept.delete(id);
  }
}
