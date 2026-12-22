import { describe, expect, open, test, type App } from "nsh/test";

// A Stat draws its own surface. On a Panel it shares that surface instead (daemon/genui shell.tsx), so its label and
// value line up with what else the Panel holds. Headless; `--target android|ios|macos` lays it out on each platform.
const APP = "../../fixture/genui/StatApp.tsx";

function left(app: App, text: string) {
  const place = app.layout(`text:${text}`);
  if (!place) throw new Error(`${text} is not on screen`);
  return Math.round(place.x);
}

describe("a Stat", () => {
  test("on a Panel it lines up with the Panel's other content", async () => {
    const app = await open(APP, { width: 390, height: 844 });
    expect(left(app, "Trip fund")).toBe(left(app, "Twelve deposits"));
    expect(left(app, "3,600")).toBe(left(app, "Twelve deposits"));
  });

  test("on its own it keeps its surface's 12-point padding", async () => {
    const app = await open(APP, { width: 390, height: 844 });
    expect(left(app, "On its own")).toBe(left(app, "After it") + 12);
    expect(left(app, "86")).toBe(left(app, "After it") + 12);
  });
});
