import { describe, expect, test } from "bun:test";
import { screenWebViewScrolls } from "./viewerHost";

describe("Screen's web view", () => {
  test("scrolls on Android, so the viewer gets the finger's moves", () => {
    expect(screenWebViewScrolls("android")).toBe(true);
  });
  test("does not scroll on iOS and the web", () => {
    expect(screenWebViewScrolls("ios")).toBe(false);
    expect(screenWebViewScrolls("web")).toBe(false);
  });
});
