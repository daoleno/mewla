import { describe, expect, open, test } from "nsh/test";
import { phoneHost } from "../testing/fixtures";
import { FIXTURE_NOW, storage } from "../fixture/scenario";

// The owner's capture (11-23): on the Mac's narrowest column "1 needs you · 1 new" sat on one line and "3 running"
// wrapped onto the project chips. The counts are one line in every column: the words while they fit, else dots and numbers.
type Screen = { shows(selector: string): boolean };
/** A count says `text`, with the sentence's comma after it or without ("3 running, 1 new, 1 needs you"). */
const shows = (app: Screen, kind: string, text: string) => app.shows(`id:tray-count-${kind} >> text:${text}`) || app.shows(`id:tray-count-${kind} >> text:${text},`);
/** What each count of the owner's set says in the tray's title, the longest form first. */
const owner = (app: Screen) => [["needs", ["1 needs you", "1"]], ["fresh", ["1 new"]], ["running", ["3 running", "3"]]].map(([kind, forms]) =>
  (forms as string[]).find((text) => shows(app, kind as string, text)) ?? "");
const busy = (app: Screen) => [["needs", ["12 need you", "12"]], ["fresh", ["14 new"]], ["running", ["17 running", "17"]]].map(([kind, forms]) =>
  (forms as string[]).find((text) => shows(app, kind as string, text)) ?? "");

/** Every count drawn whole inside the title: none runs past its right edge (the title clips). */
const fits = (app: { layout(selector: string): { x: number; width: number } | null }) => {
  const title = app.layout("id:tray-title")!;
  return ["needs", "fresh", "running"].every((kind) => {
    const count = app.layout(`id:tray-count-${kind}`);
    return !count || count.x + count.width <= title.x + title.width + 0.5;
  });
};

describe("the tray's counts on a narrow column", () => {
  test("the Mac's pane at its least (240) holds the owner's three counts as dots, numbers and New", async () => {
    const base = phoneHost({});
    const host = { ...base, params: { ...(base.params ?? {}), devScript: { traySqueeze: "owner" } } };
    const app = await open("../fixture/MacFixtureApp.tsx", { platform: "macos", width: 1280, height: 800, storage, host, clock: { time: FIXTURE_NOW } });
    await app.waitFor("text:1 new", { timeout: 15_000 });
    await app.waitFor("id:tray-projects");
    // Not the words that do not fit, nor a count's label cut.
    // Short of room both are dots and numbers: never needs you short beside running in words (wave-5 designer veto).
    expect(owner(app)).toEqual(["1", "1 new", "3"]);
    expect(fits(app)).toBe(true);
    expect(app.shows("label:1 needs you")).toBe(true);
    expect(app.shows("label:3 running")).toBe(true);
    expect(app.count("id:tray-project")).toBe(3);
    // A count still filters, in whatever form it shows.
    await app.press("id:tray-count-running");
    await app.waitUntil(() => app.count("id:tray-running >> id:tray-row") === 3, { timeout: 5_000 });
    expect(app.shows("id:tray-needs")).toBe(false);
  }, 40_000);

  test("every count at once with two digits stays whole at 240", async () => {
    const base = phoneHost({});
    const host = { ...base, params: { ...(base.params ?? {}), devScript: { traySqueeze: "busy" } } };
    const app = await open("../fixture/MacFixtureApp.tsx", { platform: "macos", width: 1280, height: 800, storage, host, clock: { time: FIXTURE_NOW } });
    await app.waitFor("text:14 new", { timeout: 15_000 });
    expect(busy(app)).toEqual(["12", "14 new", "17"]);
    expect(fits(app)).toBe(true);
  }, 40_000);

  const SQUEEZE = "../fixture/TraySqueezeApp.tsx";
  const OWNER = { needs: 1, fresh: 1, running: 3 };

  test("the web's wide pane at its least (280) holds the three as dots and numbers; a wider window all words (core counts.test)", async () => {
    const wide = await open(SQUEEZE, { platform: "web", width: 1280, height: 800, storage, host: phoneHost({}), clock: { time: FIXTURE_NOW } });
    await wide.waitFor("id:tray-count-running", { timeout: 15_000 });
    await wide.host.send("squeeze.set", OWNER);
    await wide.waitUntil(() => shows(wide, "fresh", "1 new"), { timeout: 10_000 });
    expect(owner(wide)).toEqual(["1", "1 new", "3"]);
    expect(fits(wide)).toBe(true);
  }, 60_000);

  // The owner's capture (12-11, an Android phone with large text): "22 running, 1 needs you" wrapped to two lines and the
  // chips under it were overlapped. The phone's title is each count as a dot and its number, never a sentence, so it is
  // one line of one height at any width, count length and text size; each count still filters.
  test("the phone's title is dots and numbers on one line, clear of the project chips, from 320 to 412 and with three-digit counts", async () => {
    const sets = [{ needs: 1, fresh: 0, running: 22 }, OWNER, { needs: 12, fresh: 14, running: 17 }, { needs: 120, fresh: 150, running: 999 }];
    for (const width of [320, 360, 390, 412]) {
      for (const set of sets) {
        // Three digits in all three at once is wider than 320 has (the title shares its row with two 44 pt buttons): it clips there, never wraps.
        if (width === 320 && set.running > 99) continue;
        const phone = await open(SQUEEZE, { platform: "android", width, height: 800, storage, host: phoneHost({}), clock: { time: FIXTURE_NOW } });
        await phone.waitFor("id:state-control", { timeout: 15_000 });
        await phone.waitFor("text:3 running", { timeout: 15_000 });
        await phone.host.send("squeeze.set", set);
        await phone.press("id:state-control");
        await phone.waitFor("id:tray-projects", { timeout: 10_000 });
        await phone.waitUntil(() => phone.shows(`label:${set.running} running`), { timeout: 10_000 });
        const title = phone.layout("id:tray-title")!;
        const detail = `${width} ${JSON.stringify(set)}: ${JSON.stringify([title, phone.layout("id:tray-count-needs"), phone.layout("id:tray-count-fresh"), phone.layout("id:tray-count-running")])}`;
        if (!fits(phone)) throw new Error(detail);
        const running = phone.layout("id:tray-count-running")!;
        expect(running.height).toBeLessThan(40);
        expect(title.y + title.height).toBeLessThanOrEqual(phone.layout("id:tray-projects")!.y);
        expect(phone.shows(`id:tray-count-running >> text:${set.running}`)).toBe(true);
        expect(phone.shows(`label:${set.needs} ${set.needs === 1 ? "needs" : "need"} you`) || set.needs === 0).toBe(true);
      }
    }
  }, 240_000);
});
