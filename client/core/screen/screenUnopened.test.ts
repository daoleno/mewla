import { describe, expect, test } from "bun:test";
import { screenUnopenedReport } from "./screenUnopened";

describe("screenUnopenedReport", () => {
  test("says who ended the view and how its socket ended, in one short line", () => {
    const r = screenUnopenedReport({ cause: "stage", reason: null, ms: 412.6, opened: false, ending: "", viewerReady: true, lifecycle: "active", route: "/display/viewer" });
    expect(r.type).toBe("client_diagnostic");
    expect(r.name).toBe("screen_unopened");
    expect(r.body).toBe("cause=stage ms=413 opened=false ending=- page=true app=active route=/display/viewer reason=-");
  });

  test("keeps the reason, without spaces, and the close code", () => {
    const r = screenUnopenedReport({ cause: "lost", reason: "The computer's video could not be verified", ms: 900, opened: true, ending: "close:1006", viewerReady: false, lifecycle: "inactive", route: "screen" });
    expect(r.body).toContain("ending=close:1006");
    expect(r.body).toContain("app=inactive");
    expect(r.body).toContain("reason=The_computer's_video_could_not_be_verified");
    expect(r.body.length).toBeLessThan(300);
  });
});
