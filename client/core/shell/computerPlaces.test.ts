import { describe, expect, test } from "bun:test";
import { ComputerPlaces, placeKind, type Place } from "./computerPlaces";

type R = { name: string; workerId?: string; trail?: string[] };
const at = (...routes: R[]): Place<R> => ({ routes, beside: [], tray: false });
const names = (place: Place<R>) => place.routes.map((r) => r.workerId ?? r.name).join(">");

describe("staying in place across computers", () => {
  test("Screen to its Screen, Files to its Files, a Session to its Sessions, Calendar to its Calendar", () => {
    const go = (...routes: R[]) => names(new ComputerPlaces<R>().move("a", "b", at(...routes)));
    expect(go({ name: "computer" }, { name: "screen" })).toBe("computer>screen");
    // A desktop's dock opens it by itself, and marks it.
    expect(go({ name: "screen" })).toBe("screen");
    expect(go({ name: "files-workspace", trail: ["notes"] })).toBe("files-workspace");
    expect(go({ name: "session", workerId: "w1" })).toBe("allSessions");
    expect(go({ name: "calendar" }, { name: "item" })).toBe("calendar");
    expect(go({ name: "computer" }, { name: "settings" }, { name: "settings-providers" })).toBe("computer>settings");
    expect(go()).toBe("");
  });

  test("each computer remembers: coming back shows the same Session, going there again the one open there", () => {
    const places = new ComputerPlaces<R>();
    expect(names(places.move("a", "b", at({ name: "session", workerId: "a1" })))).toBe("allSessions");
    // On b the person opens one of its own, then goes back and forth.
    expect(names(places.move("b", "a", at({ name: "allSessions" }, { name: "session", workerId: "b1" })))).toBe("a1");
    expect(names(places.move("a", "b", at({ name: "session", workerId: "a1" })))).toBe("allSessions>b1");
  });

  test("the kind of page follows the person: from b's Screen, a shows its Screen, and still knows its Session", () => {
    const places = new ComputerPlaces<R>();
    places.move("a", "b", at({ name: "session", workerId: "a1" }));
    expect(names(places.move("b", "a", at({ name: "computer" }, { name: "screen" })))).toBe("computer>screen");
    places.move("a", "b", at({ name: "computer" }, { name: "screen" }));
    expect(names(places.move("b", "a", at({ name: "allSessions" })))).toBe("a1");
  });

  test("another computer's Session or folder is never carried over", () => {
    const place = new ComputerPlaces<R>().move("a", "b", { ...at(), beside: [{ name: "session", workerId: "a1" }] });
    expect(JSON.stringify(place)).not.toContain("a1");
  });

  test("Brain's Work stays open as Work; the app's own pages stay as they are", () => {
    const places = new ComputerPlaces<R>();
    expect(places.move("a", "b", { ...at(), tray: true })).toEqual({ routes: [], beside: [], tray: true });
    const pet = at({ name: "computer" }, { name: "settings" }, { name: "settings-pet" });
    expect(places.move("a", "b", pet)).toBe(pet);
  });

  test("a computer that is removed is forgotten", () => {
    const places = new ComputerPlaces<R>();
    places.move("b", "a", at({ name: "session", workerId: "b1" }));
    places.keep(["a"]);
    expect(names(places.move("a", "b", at({ name: "session", workerId: "a1" })))).toBe("allSessions");
  });

  test("every page is of some kind", () => {
    expect(placeKind(at({ name: "friends-post" }))).toBe("computer");
    expect(placeKind(at({ name: "git-diff" }))).toBe("sessions");
  });
});
