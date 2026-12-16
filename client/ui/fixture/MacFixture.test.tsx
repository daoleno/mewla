import { describe, expect, open, test } from "nsh/test";
import { phoneHost } from "../testing/fixtures";
import { FIXTURE_NOW, storage } from "./scenario";

// The busy desk the Mac's fidelity captures are taken on (MacFixtureApp.tsx, macos-fidelity.yml): the app joins the
// scripted workbench as this Mac's own daemon and shows the mock's Sessions in the left pane.
/**
 * Mewla for Mac's bar in the inspector (client/DESIGN.md "Mewla for Mac: chat and inspector", the bar; owner 12-17,
 * header-sheet H1b): its content actions are 44 frames that touch, so the glyphs sit 44 apart; then a clear gap, the
 * last 64 before the pane toggle alone in the window's corner.
 */
function barPitch(app: Awaited<ReturnType<typeof open>>, ids: string[]) {
  const frames = ids.map((id) => app.layout(`id:beside-pane >> id:${id}`)!);
  for (const frame of frames) expect([frame.width, frame.height]).toEqual([44, 44]);
  for (let i = 1; i < frames.length; i++) expect(frames[i]!.x).toBe(frames[i - 1]!.x + 44);
  const toggle = app.layout("id:pane-toggle-right")!;
  expect(toggle.x + toggle.width / 2 - (frames.at(-1)!.x + 22)).toBe(64);
}

describe("the Mac fixture", () => {
  test("joins workbench as this Mac and shows the busy desk in two panes", async () => {
    const app = await open("./MacFixtureApp.tsx", { platform: "macos", width: 1280, height: 800, storage, host: phoneHost({}), clock: { time: FIXTURE_NOW } });
    await app.waitFor("id:left-pane", { timeout: 15_000 });
    await app.waitFor("id:tray-needs >> text:Needs you", { timeout: 10_000 });
    expect(app.shows("id:tray-needs >> text:3")).toBe(true);
    expect(app.texts()).toContain("workbench");
    expect(app.texts().join("\n")).toContain("Cache layer for the catalogue API");
    expect(app.shows("id:composer")).toBe(true);
    // The pane (owner 12-16, option 1): Running lists every row that runs, never "N more"; queued and waiting Work is
    // one Waiting row that opens in place; no Idle, no Done, no All Sessions row (the dock has it); Today under them.
    await app.waitFor("id:tray-running >> id:tray-row", { timeout: 10_000 });
    expect(app.shows("id:tray-running-more")).toBe(false);
    expect(app.shows("id:tray-idle")).toBe(false);
    expect(app.shows("id:tray-done")).toBe(false);
    expect(app.shows("id:tray-all-sessions")).toBe(false);
    expect(app.shows("id:pane-brain")).toBe(false);
    expect(app.shows("id:tray-today")).toBe(true);
    for (const place of ["brain", "all", "calendar", "screen", "settings"]) expect(app.shows(`id:mac-dock >> id:mac-place-${place}`)).toBe(true);
    expect(app.shows("id:mac-place-brain >> id:selected-well")).toBe(true);
    if (app.shows("id:tray-waiting-toggle")) {
      const before = app.count("id:tray-row");
      await app.press("id:tray-waiting-toggle");
      await app.waitUntil(() => app.count("id:tray-row") > before, { timeout: 5_000 });
    }
  }, 30_000);

  test("the Calendar scene's pane: Today is one time-first list, its running item too, ending with the ring", async () => {
    const base = phoneHost({});
    const app = await open("./MacFixtureApp.tsx", { platform: "macos", width: 1280, height: 800, storage, host: { ...base, params: { ...(base.params ?? {}), devScript: { calendarScene: "busy" } } } });
    await app.waitFor("id:tray-today", { timeout: 15_000 });
    await app.waitFor("id:tray-today >> label:Running", { timeout: 10_000 });
    expect(app.count("id:tray-today >> id:row-title")).toBe(0);
    expect(app.count("id:tray-today >> id:tray-today-time")).toBe(app.count("id:tray-today >> id:tray-row"));
    expect(app.texts()).toContain("Photo archive sorting (09:50)");
  }, 30_000);

  test("the inspector: a row opens beside the thread (any size), expands onto the whole window and comes back; under the split it floats", async () => {
    const app = await open("./MacFixtureApp.tsx", { platform: "macos", width: 1280, height: 800, storage, host: phoneHost({}), clock: { time: FIXTURE_NOW } });
    await app.waitFor("id:left-pane", { timeout: 15_000 });
    await app.waitFor("id:composer", { timeout: 10_000 });
    expect(app.shows("id:beside-pane")).toBe(false);
    await app.waitFor("id:left-pane >> text:Cache layer for the catalogue API", { timeout: 10_000 });
    await app.press("id:left-pane >> text:Cache layer for the catalogue API");
    // Beside the thread: the composer stays, the Session's page stands at the right.
    await app.waitFor("id:beside-pane >> id:session-state", { timeout: 5_000 });
    // Two composers now: Brain's, still in the middle, and the Session's in the inspector (the thread keeps its 480).
    expect(app.count("id:composer")).toBe(2);
    const pane = app.layout("id:beside-pane")!;
    expect(pane.x).toBeGreaterThanOrEqual(280 + 8 + 480);
    expect(pane.x + pane.width).toBe(1280);
    expect(app.shows("id:work-board")).toBe(false);
    // Its bar (owner 12-16, header-sheet H1): the state's mark and the title with the room, then expand, the view and ⋯,
    // each a 44 frame with no gap, 44 before the window's pane toggle, which is the inspector's one close: no ×, no
    // project word ending in its own "…", no coloured Git (it is in ⋯).
    for (const gone of ["page-close", "session-project", "session-git", "session-attach"]) expect(app.shows(`id:beside-pane >> id:${gone}`)).toBe(false);
    // Who runs it and where are the mark's label (no second line on the Mac's bar).
    expect(app.shows("id:beside-pane >> id:page-header >> label:Running · Claude Code · atlas-api")).toBe(true);
    barPitch(app, ["session-mode"]);
    // No ⋯ on the bar: the title opens the Session's menu, and so does a right-click on the bar.
    const menuTitle = app.layout("id:beside-pane >> id:session-menu")!;
    expect(menuTitle.x + menuTitle.width).toBeLessThan(app.layout("id:beside-pane >> id:session-mode")!.x);
    await app.press("id:beside-pane >> id:session-menu");
    await app.waitFor("id:session-menu-popover", { timeout: 5_000 });
    await app.keyboard.press("escape");
    await app.waitFor("id:session-menu-popover", { state: "gone", timeout: 5_000 });
    await app.rightClick("id:beside-pane >> id:page-header");
    await app.waitFor("id:session-menu-popover", { timeout: 5_000 });
    await app.keyboard.press("escape");
    await app.waitFor("id:session-menu-popover", { state: "gone", timeout: 5_000 });
    // The title menu's first row puts it on the whole window (header-sheet C1: no expand on the bar); there its first
    // row brings it back beside the thread.
    expect(app.shows("id:beside-pane >> id:page-enlarge")).toBe(false);
    await app.press("id:beside-pane >> id:session-menu");
    await app.waitFor("text:Show on Whole Window", { timeout: 5_000 });
    await app.press("text:Show on Whole Window");
    await app.waitUntil(() => !app.shows("id:beside-pane"), { timeout: 5_000 });
    expect(app.shows("id:session-state")).toBe(true);
    expect(app.shows("id:page-restore")).toBe(false);
    await app.press("id:session-menu");
    await app.waitFor("text:Back to Inspector", { timeout: 5_000 });
    await app.press("text:Back to Inspector");
    await app.waitFor("id:beside-pane >> id:session-state", { timeout: 5_000 });
    // A window too narrow for three columns: the inspector floats over the thread's right side.
    await app.setViewport(1100, 800);
    await app.waitUntil(() => app.layout("id:beside-pane")?.width === 440, { timeout: 5_000 });
    // Floating, the bar keeps its pitch up to the toggle; a Work in it has its title as its menu, no ×.
    barPitch(app, ["session-mode"]);
    await app.press("id:left-pane >> text:Docs refresh");
    await app.waitFor("id:beside-pane >> id:work-detail", { timeout: 5_000 });
    expect(app.shows("id:beside-pane >> id:page-close")).toBe(false);
    // A Work has no content action: the toggle alone on its right; its title is its menu.
    expect(app.shows("id:beside-pane >> id:page-enlarge")).toBe(false);
    expect(app.shows("id:beside-pane >> id:page-header >> id:work-menu")).toBe(true);
    await app.setViewport(2560, 1415);
    await app.waitFor("id:beside-pane >> id:work-detail");
  }, 40_000);

  test("under 1024 the pane folds into the rail: its counts stay, they open the pane over the page, and the dock's places are at its foot", async () => {
    const app = await open("./MacFixtureApp.tsx", { platform: "macos", width: 900, height: 700, storage, host: phoneHost({}), clock: { time: FIXTURE_NOW } });
    await app.waitFor("id:mac-rail", { timeout: 15_000 });
    expect(app.shows("id:left-pane")).toBe(false);
    expect(app.shows("id:mac-rail-running")).toBe(true);
    expect(app.shows("id:mac-rail >> id:mac-place-settings")).toBe(true);
    await app.press("id:mac-rail-running");
    await app.waitFor("id:left-pane", { timeout: 5_000 });
    await app.press("id:rail-peek-scrim");
    await app.waitUntil(() => !app.shows("id:left-pane"), { timeout: 5_000 });
    await app.setViewport(1280, 800);
    await app.waitFor("id:left-pane", { timeout: 5_000 });
    expect(app.shows("id:mac-rail")).toBe(false);
  }, 40_000);
});
