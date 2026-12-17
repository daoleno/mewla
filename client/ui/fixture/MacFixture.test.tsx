import { describe, expect, open, test } from "nsh/test";
import { afterLights, lightsEnd, STRIP, stripCorner } from "../../core/mac/strip";
import { phoneHost } from "../testing/fixtures";
import { FIXTURE_NOW, storage } from "./scenario";

// The busy desk the Mac's fidelity captures are taken on (MacFixtureApp.tsx, macos-fidelity.yml): the app joins the
// scripted workbench as this Mac's own daemon and shows the mock's Sessions in the left pane.
type App = Awaited<ReturnType<typeof open>>;

/** The window's hidden title bar as mac.ts asks for it (MAC_TITLE_BAR): headless draws none, so its area is given. */
const TITLE_BAR = { "nsh/desktop": { titleBar: { height: STRIP.height, left: lightsEnd(), right: 0 } } };

/**
 * Mewla for Mac's bar in the inspector (client/DESIGN.md "The strip", CHROME-SPEC 12-17): its content actions are
 * wells of the strip, `gap` apart in their group; then the group gap, and the pane toggle a corner from the window's edge.
 */
function barPitch(app: App, ids: string[]) {
  const frames = ids.map((id) => app.layout(`id:beside-pane >> id:${id}`)!);
  for (const frame of frames) expect([frame.width, frame.height, frame.y]).toEqual([STRIP.well, STRIP.well, stripCorner()]);
  for (let i = 1; i < frames.length; i++) expect(frames[i]!.x).toBe(frames[i - 1]!.x + STRIP.well + STRIP.gap);
  const toggle = app.layout("id:pane-toggle-right")!;
  expect(toggle.x - (frames.at(-1)!.x + STRIP.well)).toBe(STRIP.group);
}

/**
 * A ⋯'s menu opens under it, right-aligned to it (kit/Menu `MenuPopover`), clear of the traffic lights (owner 12-17: it
 * opened at the window's top left, over the lights).
 */
function underItsButton(app: App, button: string, popover: string) {
  const at = app.layout(button)!;
  const menu = app.layout(popover)!;
  expect(menu.y).toBeGreaterThanOrEqual(at.y + at.height);
  expect(Math.round(menu.x + menu.width)).toBe(Math.round(at.x + at.width));
  expect(menu.x).toBeGreaterThan(afterLights());
}

/** The left pane's material (core/mac/materials.ts `sidebar`) over the window's canvas, as the eye sees it. */
const PANE = { light: "#F2F3F5", dark: "#060708" } as const;

/** WCAG's contrast ratio of two `#rrggbb` colours. */
function contrast(a: string, b: string): number {
  const lum = (hex: string) => {
    const [r, g, b] = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255).map((c) => (c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4));
    return 0.2126 * r + 0.7152 * g + 0.0722 * b;
  };
  const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

/** Centred on the strip's middle line. */
const middle = (frame: { y: number; height: number }) => frame.y + frame.height / 2;

/**
 * The strip's audit (CHROME-SPEC 12-17): every control a well at the corner's height, the toggles in their corners and
 * after the lights, the test copy's mark a group after the left toggle, each title at its pane's content edge, all on
 * the middle line; the right toggle a corner from the window's right edge.
 */
function stripAudit(app: App, width: number) {
  const mid = STRIP.height / 2;
  const left = app.layout("id:pane-toggle-left")!;
  expect([left.x, left.y, left.width, left.height]).toEqual([afterLights(), stripCorner(), STRIP.well, STRIP.well]);
  const mark = app.layout("id:dev-badge")!;
  expect([mark.x, middle(mark)]).toEqual([afterLights() + STRIP.well + STRIP.group, mid]);
  const right = app.layout("id:pane-toggle-right");
  if (right) expect([right.x + right.width, right.y]).toEqual([width - stripCorner(), stripCorner()]);
  const brain = app.layout("id:home-header >> text:Brain")!;
  expect(middle(brain)).toBe(mid);
  // Brain's menu is ⋯ at the row's far right (owner 12-17), a well on the middle line; "Brain" is a plain title.
  const more = app.layout("id:home-header >> id:brain-menu")!;
  expect([more.width, more.height, middle(more)]).toEqual([STRIP.well, STRIP.well, mid]);
  expect(more.x).toBeGreaterThan(brain.x + brain.width);
  expect(app.layout("id:home-header")!.height).toBe(STRIP.height);
  return { brain, mark };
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
    // The page shown is plain to see in the dock (owner 12-17: in light its well could not be seen): its well is at least
    // 3:1 against the pane's material (WCAG non-text contrast), in light and in dark; the other places have none.
    for (const scheme of ["light", "dark"] as const) {
      await app.setColorScheme(scheme);
      await app.wait(100);
      const well = app.viewStyle("id:mac-place-brain >> id:selected-well")!.backgroundColor!;
      expect(contrast(well, PANE[scheme])).toBeGreaterThanOrEqual(3);
    }
    expect(app.count("id:mac-dock >> id:selected-well")).toBe(1);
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
    await app.waitFor("id:beside-pane >> id:session-title", { timeout: 5_000 });
    // Two composers now: Brain's, still in the middle, and the Session's in the inspector (the thread keeps its 480).
    expect(app.count("id:composer")).toBe(2);
    const pane = app.layout("id:beside-pane")!;
    expect(pane.x).toBeGreaterThanOrEqual(280 + 8 + 480);
    expect(pane.x + pane.width).toBe(1280);
    expect(app.shows("id:work-board")).toBe(false);
    // Its bar (client/DESIGN.md "The strip"): the plain title, the view's well and ⋯, the group gap and the window's pane
    // toggle, which is the inspector's one close: no ×, no state mark, no project word, no coloured Git (it is in the menu).
    for (const gone of ["page-close", "session-state", "session-project", "session-git", "session-attach"]) expect(app.shows(`id:beside-pane >> id:${gone}`)).toBe(false);
    // Its state, who runs it and where are the title's label (no mark, no second line on the Mac's bar).
    expect(app.shows("id:beside-pane >> id:page-header >> label:Running · Claude Code · atlas-api")).toBe(true);
    barPitch(app, ["session-mode", "session-menu"]);
    // ⋯ is the bar's last action and opens the Session's menu under it; a right-click on the bar opens the same. The title
    // is no menu (owner 12-17).
    expect(app.shows("id:beside-pane >> id:session-title >> id:session-menu")).toBe(false);
    await app.press("id:beside-pane >> id:session-menu");
    await app.waitFor("id:session-menu-popover", { timeout: 5_000 });
    underItsButton(app, "id:beside-pane >> id:session-menu", "id:session-menu-popover");
    await app.keyboard.press("escape");
    await app.waitFor("id:session-menu-popover", { state: "gone", timeout: 5_000 });
    await app.rightClick("id:beside-pane >> id:page-header");
    await app.waitFor("id:session-menu-popover", { timeout: 5_000 });
    underItsButton(app, "id:beside-pane >> id:session-menu", "id:session-menu-popover");
    await app.keyboard.press("escape");
    await app.waitFor("id:session-menu-popover", { state: "gone", timeout: 5_000 });
    // The ⋯ menu's first row puts it on the whole window (header-sheet C1: no expand on the bar); there its first
    // row brings it back beside the thread.
    expect(app.shows("id:beside-pane >> id:page-enlarge")).toBe(false);
    await app.press("id:beside-pane >> id:session-menu");
    await app.waitFor("text:Show on Whole Window", { timeout: 5_000 });
    await app.press("text:Show on Whole Window");
    await app.waitUntil(() => !app.shows("id:beside-pane"), { timeout: 5_000 });
    expect(app.shows("id:session-title")).toBe(true);
    expect(app.shows("id:page-restore")).toBe(false);
    await app.press("id:session-menu");
    await app.waitFor("text:Back to Inspector", { timeout: 5_000 });
    await app.press("text:Back to Inspector");
    await app.waitFor("id:beside-pane >> id:session-title", { timeout: 5_000 });
    // A window too narrow for three columns: the inspector floats over the thread's right side.
    await app.setViewport(1100, 800);
    await app.waitUntil(() => app.layout("id:beside-pane")?.width === 440, { timeout: 5_000 });
    // Floating, the bar keeps its places up to the toggle; a Work in it has its menu as ⋯, no ×.
    barPitch(app, ["session-mode", "session-menu"]);
    await app.press("id:left-pane >> text:Docs refresh");
    await app.waitFor("id:beside-pane >> id:work-detail", { timeout: 5_000 });
    expect(app.shows("id:beside-pane >> id:page-close")).toBe(false);
    // A Work has no content action: ⋯ alone before the toggle; its title is plain.
    expect(app.shows("id:beside-pane >> id:page-enlarge")).toBe(false);
    expect(app.shows("id:beside-pane >> id:page-header >> id:work-menu")).toBe(true);
    barPitch(app, ["work-menu"]);
    await app.press("id:beside-pane >> id:work-menu");
    await app.waitFor("role:menu", { timeout: 5_000 });
    underItsButton(app, "id:beside-pane >> id:work-menu", "role:menu");
    await app.keyboard.press("escape");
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

  test("the strip (CHROME-SPEC 12-17): one 52 bar, its controls on the grid and the middle line, each title over its content, at 1280 and 1024 and with either pane hidden", async () => {
    const app = await open("./MacFixtureApp.tsx", { platform: "macos", width: 1280, height: 800, storage, host: phoneHost({}), clock: { time: FIXTURE_NOW }, modules: TITLE_BAR });
    await app.waitFor("id:left-pane >> text:Cache layer for the catalogue API", { timeout: 15_000 });
    await app.press("id:left-pane >> text:Cache layer for the catalogue API");
    await app.waitFor("id:beside-pane >> id:session-title", { timeout: 5_000 });
    const content = () => app.layout("id:mac-thread-column")!.x + 24;
    // Three columns: the sidebar's strip holds the lights, the toggle and the mark; "Brain" stands on the thread's cards.
    let { brain } = stripAudit(app, 1280);
    expect(brain.x).toBe(content());
    const header = app.layout("id:beside-pane >> id:page-header")!;
    expect(header.height).toBe(STRIP.height);
    const title = app.layout("id:beside-pane >> id:session-title >> text:Cache layer for the catalogue API")!;
    expect([title.x, middle(title)]).toEqual([header.x + 16, STRIP.height / 2]);
    barPitch(app, ["session-mode", "session-menu"]);
    // Brain's ⋯ opens its menu under it, never at the window's top left over the lights.
    await app.press("id:home-header >> id:brain-menu");
    await app.waitFor("id:brain-menu-popover", { timeout: 5_000 });
    underItsButton(app, "id:home-header >> id:brain-menu", "id:brain-menu-popover");
    await app.keyboard.press("escape");
    await app.waitFor("id:brain-menu-popover", { state: "gone", timeout: 5_000 });
    // The strip runs on over the split's handle, its hairline too; the line between the columns starts under it.
    expect(app.layout("id:split-handle-strip")!.height).toBe(STRIP.height);
    // The sidebar hidden (⌃⌘S): the lights, the toggle and the mark stay; "Brain" starts a group after the mark.
    await app.keyboard.press("ctrl+cmd+s");
    await app.waitUntil(() => !app.shows("id:left-pane"));
    const hidden = stripAudit(app, 1280);
    expect(hidden.brain.x).toBe(Math.max(content(), hidden.mark.x + hidden.mark.width + STRIP.group));
    await app.keyboard.press("ctrl+cmd+s");
    await app.waitFor("id:left-pane");
    // The inspector hidden (⌥⌘0): its toggle stays in the corner; "Brain" follows the thread's centred column.
    await app.keyboard.press("alt+cmd+0");
    await app.waitUntil(() => !app.shows("id:beside-pane >> id:session-title"));
    ({ brain } = stripAudit(app, 1280));
    expect(brain.x).toBe(content());
    await app.keyboard.press("alt+cmd+0");
    await app.waitFor("id:beside-pane >> id:session-title");
    // 1024: the inspector floats over the thread, its title over its content and its well the group gap before the toggle.
    await app.setViewport(1024, 800);
    await app.waitUntil(() => app.layout("id:beside-pane")?.width === 440, { timeout: 5_000 });
    ({ brain } = stripAudit(app, 1024));
    expect(brain.x).toBe(content());
    const floating = app.layout("id:beside-pane >> id:page-header")!;
    expect(app.layout("id:beside-pane >> id:session-title >> text:Cache layer for the catalogue API")!.x).toBe(floating.x + 16);
    barPitch(app, ["session-mode", "session-menu"]);
  }, 40_000);
});
