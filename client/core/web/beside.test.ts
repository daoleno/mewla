import { describe, expect, test } from "bun:test";
import { allBeside, besideShows, besideSplit, crossBeside, intoBeside, isPreview, openedBeside, opensBeside, outOfBeside, PREVIEW_BESIDE_MIN_WIDTH, previewSplit, shareOf, shownRoutes, storedShare, enlargedBeside, INSPECTOR_SPLIT, INSPECTOR_SPLIT_MIN, isBesidePage, isInspectorPage } from "./beside";

const home = { name: "home" };
const session = { name: "session", workerId: "w1" };
const work = { name: "workDetail", workId: "k1" };
const settings = { name: "settings" };

describe("beside", () => {
  test("the preview split from a 1028 right pane (a laptop and up), never a phone", () => {
    const split = (rightPane: number, desktop = true, wide = true) => besideSplit({ desktop, wide, rightPane });
    expect(PREVIEW_BESIDE_MIN_WIDTH).toBe(1028);
    // Web with the 320 pane: 1366, 1440, 1920, 3440; the Mac with its 280: 1440, 1512, 1728.
    expect([1366 - 320, 1440 - 320, 1920 - 320, 3440 - 320, 1440 - 280, 1512 - 280, 1728 - 280].map((w) => split(w))).toEqual([true, true, true, true, true, true, true]);
    // A Mac 1280 window (1000) and a 1280 browser (960) cover, as a phone.
    expect(split(1280 - 280)).toBe(false);
    expect(split(1280 - 320)).toBe(false);
    expect(split(PREVIEW_BESIDE_MIN_WIDTH - 1)).toBe(false);
    expect(split(3000, false)).toBe(false);
    expect(split(3000, true, false)).toBe(false);
  });

  test("only a preview opens beside: a file a chat names, a Work file, one file of Brain's workspace", () => {
    const previews = [{ name: "files-preview" }, { name: "workFile" }, { name: "files-workspace", file: "worklog/x/index.html" }];
    expect(previews.every((route) => opensBeside(route))).toBe(true);
    expect([session, work, settings, { name: "calendar" }, { name: "computer" }, undefined, { name: "files-workspace" }, { name: "files-workspace", trail: ["worklog"] }].some((route) => opensBeside(route))).toBe(false);
    expect(isPreview({ name: "files-workspace", file: "" })).toBe(false);
    expect(opensBeside({ name: "files-preview" }, false)).toBe(false);
  });

  test("the pane shows only while a preview is open on Brain's page", () => {
    expect(besideShows(true, 1, 0)).toBe(false);
    expect(besideShows(true, 1, 1)).toBe(true);
    expect(besideShows(true, 2, 1)).toBe(false);
    expect(besideShows(false, 1, 1)).toBe(false);
  });

  test("a second preview goes over the first (Back returns to it); the same one again changes nothing; a Session replaces", () => {
    const a = { name: "files-preview", reference: "/a.html" };
    const b = { name: "files-preview", reference: "/b.pdf" };
    expect(openedBeside([a], [b])).toEqual([a, b]);
    expect(openedBeside([a, b], [{ ...b }])).toEqual([a, b]);
    expect(openedBeside([], [a])).toEqual([a]);
    expect(openedBeside([a], [session])).toEqual([session]);
    expect(openedBeside([session], [a])).toEqual([a]);
  });

  test("crossing the gate: a preview stands beside while the split is up and goes on the stack out of it; a Session or a Work always covers", () => {
    const file = { name: "files-preview", reference: "/a.html" };
    // Out of the split: the preview covers the thread, as on a phone, still open.
    expect(crossBeside(false, [home], [file])).toEqual({ main: [home, file], beside: [] });
    // Into the split: a preview over Brain moves beside it; a Session over Brain stays over it.
    expect(crossBeside(true, [home, file], [])).toEqual({ main: [home], beside: [file] });
    expect(crossBeside(true, [home, session], [])).toEqual({ main: [home, session], beside: [] });
    expect(crossBeside(true, [home, file, session], [])).toEqual({ main: [home, file, session], beside: [] });
    expect(crossBeside(true, [home], [file])).toEqual({ main: [home], beside: [file] });
    // Settings over Brain: the stack stays and the pane is kept as it was.
    expect(crossBeside(true, [home, settings], [file])).toEqual({ main: [home, settings], beside: [file] });
    expect(crossBeside(false, [home], [])).toEqual({ main: [home], beside: [] });
  });

  test("the preview split: 55 % to the preview, the thread never under 480, the preview never under 540", () => {
    expect(previewSplit(1232, 0.55)).toEqual({ thread: 551, preview: 673 });
    expect(previewSplit(1046, 0.55)).toEqual({ thread: 480, preview: 558 });
    expect(previewSplit(1448, 0.9)).toEqual({ thread: 480, preview: 960 });
    expect(previewSplit(1448, 0.1)).toEqual({ thread: 900, preview: 540 });
    // Narrower than both (a docked screen's strip): the thread keeps its 480.
    expect(previewSplit(1000, 0.55).thread).toBe(480);
    // A width dragged to, as the share kept: held to the limits.
    expect(previewSplit(1232, shareOf(1232, 700)).preview).toBe(700);
    expect(previewSplit(1232, shareOf(1232, 2000)).preview).toBe(1232 - 8 - 480);
    expect(previewSplit(1232, shareOf(1232, 100)).preview).toBe(540);
    expect(storedShare(null)).toBe(0.55);
    expect(storedShare("x")).toBe(0.55);
    expect(storedShare("0.62")).toBe(0.62);
  });

  test("crossing in moves the previews above Brain beside it; crossing out puts them back on the stack", () => {
    const file = { name: "files-preview", reference: "/a.html" };
    const next = { name: "files-preview", reference: "/b.pdf" };
    expect(intoBeside([home, file, next])).toEqual({ main: [home], beside: [file, next] });
    expect(intoBeside([home])).toBeNull();
    expect(intoBeside([home, settings, file])).toBeNull();
    expect(intoBeside([home, session])).toBeNull();
    expect(outOfBeside([home], [file, next])).toEqual([home, file, next]);
    expect(outOfBeside([home], [])).toBeNull();
    expect(outOfBeside([home, settings], [file])).toBeNull();
  });

  test("what the URL reads: Brain and what stands beside it while Brain shows", () => {
    expect(shownRoutes([home], [session], true)).toEqual([home, session]);
    expect(shownRoutes([home, settings], [session], true)).toEqual([home, settings]);
    expect(shownRoutes([home], [session], false)).toEqual([home]);
  });
});

describe("Mewla for Mac's inspector", () => {
  const work = { name: "workDetail", workId: "w1" };
  const session = { name: "session", workerId: "mh-1" };
  const brainTerminal = { name: "session", workerId: "mh-b", brain: true };
  const file = { name: "files-preview", file: "/a.html" };

  test("a Work and a Session open beside the thread on the Mac only; Brain's own terminal never does", () => {
    expect(isInspectorPage(work)).toBe(true);
    expect(isInspectorPage(session)).toBe(true);
    expect(isInspectorPage(brainTerminal)).toBe(false);
    expect(opensBeside(work, true, true)).toBe(true);
    expect(opensBeside(work, true, false)).toBe(false);
    expect(isBesidePage(file, false)).toBe(true);
    expect(allBeside([work, session], true, true)).toBe(true);
    expect(allBeside([work, { name: "settings" }], true, true)).toBe(false);
  });

  test("the owner's 1280 window (992 right of the 280 pane) has the three columns: the thread 480, the inspector the rest", () => {
    expect(INSPECTOR_SPLIT_MIN).toBe(928);
    expect(previewSplit(992, 0.55, { thread: INSPECTOR_SPLIT.thread, preview: INSPECTOR_SPLIT.inspector })).toEqual({ thread: 480, preview: 504 });
    // The browser's preview keeps its own minimums.
    expect(previewSplit(992, 0.55)).toEqual({ thread: 480, preview: 504 });
    expect(previewSplit(1200, 0.55).preview).toBeGreaterThanOrEqual(540);
  });

  test("crossing the split moves a Work over Brain beside it only with the inspector", () => {
    const home = { name: "home" };
    expect(crossBeside(true, [home, work], [], true)).toEqual({ main: [home], beside: [work] });
    expect(crossBeside(true, [home, work], [], false)).toEqual({ main: [home, work], beside: [] });
  });

  test("enlarged, the inspector's pages go over Brain on the whole window; nothing to enlarge is null", () => {
    const home = { name: "home" };
    expect(enlargedBeside([home], [work, session])).toEqual([home, work, session]);
    expect(enlargedBeside([home], [])).toBeNull();
    expect(enlargedBeside([home, { name: "settings" }], [work])).toBeNull();
  });
});
