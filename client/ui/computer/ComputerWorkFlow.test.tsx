import { describe, expect, open, test } from "nsh/test";
import { expoTokenService, paired, phoneHost } from "../testing/fixtures";
import { MINI_A, MINI_B, minisDaemon } from "../fixture/minisScene";

// The whole app on a scripted computer: from the cat, the computer page, a Mini's page, a finished Worker's Work
// (its brief, thread, result and report), and back the way it came. Owner 12-14: a Mini's Workers were a dead end.
const APP = "../FakeDaemonApp.tsx";

describe("From a computer to the Work done there, and back", () => {
  test("a Mini's finished Worker opens its Work's page with the result; Back returns to the Mini as it was, then the computer page", async () => {
    const app = await open(APP, { platform: "android", storage: paired, network: expoTokenService, host: phoneHost(minisDaemon()) });
    await app.waitFor("id:home-cat", { timeout: 15_000 });
    await app.press("id:home-cat");
    await app.waitFor("id:computer-page");
    // Two Minis of one name: two rows, each with its own state.
    await app.waitFor(`id:peer-${MINI_A}`, { timeout: 10_000 });
    expect(app.shows(`id:peer-${MINI_B}`)).toBe(true);
    expect(app.texts()).toContain("Through Desk · Online · 1 needs you · 1 working");
    await app.press(`id:peer-${MINI_A}`);
    await app.waitFor("id:computer-detail");
    expect(app.shows("id:computer-detail-needs >> id:computer-work-rw-a2")).toBe(true);
    await app.waitFor("text:Finished · 3");
    if (!app.shows("id:computer-work-rw-a3")) await app.press("id:computer-detail-finished-toggle");
    await app.waitFor("id:computer-work-rw-a3");
    expect(app.texts()).toContain("Harbor · 代理按需读取上下文");
    expect(app.texts()).toContain("Agent finished · Reviewing");

    // The finished Work, gone from current_work, opens: its title, its brief, the Worker's result, the report.
    await app.press("id:computer-work-rw-a3");
    await app.waitFor("id:work-title", { timeout: 10_000 });
    expect(app.texts()).toContain("Harbor · 代理按需读取上下文");
    // What it set out to do, each done with its proof (the report), then how it went.
    await app.waitFor("text:Context loads on demand", { timeout: 10_000 });
    expect(app.texts()).toContain("Proof passes on the Mini");
    expect(app.shows("id:work-proof-document")).toBe(true);
    await app.press("id:work-process");
    await app.waitFor("id:work-process-body");
    await app.waitUntil(() => app.texts().some((t) => t.includes("Proof tests fail 9/10 on the old head and pass 12/12")) || app.shows("id:work-round-open"), { timeout: 10_000 });
    await app.press("id:work-round-open");
    await app.waitFor("id:work-step-report", { timeout: 10_000 });
    expect(app.texts().some((t) => t.includes("Proof tests fail 9/10 on the old head and pass 12/12"))).toBe(true);
    await app.back();

    // Back: the Mini's page, Finished still open.
    await app.back();
    await app.waitFor("id:computer-work-rw-a3");
    expect(app.shows("id:computer-detail")).toBe(true);
    // A finished Worker there that served no Work: not its ended (blank) terminal; the page stays and says why.
    await app.press("id:computer-work-rw-a5");
    await app.waitFor("id:computer-work-rw-a5-note", { timeout: 10_000 });
    expect(app.texts()).toContain("It ended on Lab-Mini without a Work from Brain here: nothing more to read on Desk.");
    expect(app.shows("id:computer-detail")).toBe(true);
    expect(app.shows("id:session-elsewhere")).toBe(false);
    // Back again: the computer page.
    await app.back();
    await app.waitFor(`id:peer-${MINI_A}`);
    expect(app.shows("id:computer-page")).toBe(true);
  }, 40_000);

  test("the other Mini of the same name is its own page: offline, no live figures, no Work", async () => {
    const app = await open(APP, { platform: "android", storage: paired, network: expoTokenService, host: phoneHost(minisDaemon()) });
    await app.waitFor("id:home-cat", { timeout: 15_000 });
    await app.press("id:home-cat");
    await app.waitFor(`id:peer-${MINI_B}`, { timeout: 10_000 });
    await app.press(`id:peer-${MINI_B}`);
    await app.waitFor("id:computer-detail");
    await app.waitUntil(() => app.texts().some((t) => t.startsWith("Offline · last seen")));
    expect(app.shows("id:computer-detail-resources")).toBe(false);
    expect(app.shows("id:computer-detail-no-work")).toBe(true);
  }, 30_000);
});
