import { describe, expect, open, test } from "nsh/test";
import { expoTokenService, paired, phoneHost } from "../testing/fixtures";
import { GATE_PASSAGE, GATE_TITLE, MINI_A, MINI_B, minisDaemon } from "../fixture/minisScene";

// The whole app on a scripted computer: from the cat, the computer page, a Mini's page, a Work its Workers came back
// with (what it is for, each Worker's report, the report file itself), and back the way it came. A Mini's Workers
// were a dead end; a Work with no outcomes judged showed only Ready and Accept.
const APP = "../FakeDaemonApp.tsx";

type App = Awaited<ReturnType<typeof open>>;

async function miniA(app: App) {
  await app.waitFor("id:home-cat", { timeout: 15_000 });
  await app.press("id:home-cat");
  await app.waitFor("id:computer-page");
  await app.waitFor(`id:peer-${MINI_A}`, { timeout: 10_000 });
  await app.press(`id:peer-${MINI_A}`);
  await app.waitFor("id:computer-detail");
}

describe("From a computer to the Work done there, and back", () => {
  test("a Work back from two Workers: the task, each Worker's report, then the report file itself, before Accept; Back keeps the page where it was", async () => {
    const app = await open(APP, { platform: "android", storage: paired, network: expoTokenService, host: phoneHost(minisDaemon()) });
    await app.waitFor("id:home-cat", { timeout: 15_000 });
    await app.press("id:home-cat");
    await app.waitFor("id:computer-page");
    // Two Minis of one name: two rows, each with its own state.
    await app.waitFor(`id:peer-${MINI_A}`, { timeout: 10_000 });
    expect(app.shows(`id:peer-${MINI_B}`)).toBe(true);
    // Two of one name: each says the start of its id, as `mewla computers` names it.
    expect(app.texts()).toContain("ID 111111 · Through Desk · Online · 1 needs you · 1 working");
    expect(app.texts().some((t) => t.startsWith("ID 222222 · Through Desk · Offline"))).toBe(true);
    await app.press(`id:peer-${MINI_A}`);
    await app.waitFor("id:computer-detail");
    expect(app.shows("id:computer-detail-needs >> id:computer-work-rw-a2")).toBe(true);
    // Results to review, waiting on the person's decision: shown, not folded. One Work tried twice is one row (round 3):
    // its newest Worker's state and how many tried; the failed first try is on its page.
    await app.waitFor("id:computer-detail-back >> id:computer-work-rw-a4");
    expect(app.texts()).toContain("Results to review");
    expect(app.texts()).toContain("Ready · agent finished · 2 attempts");
    expect(app.shows("id:computer-work-rw-a6")).toBe(false);
    expect(app.texts().filter((t) => t === GATE_TITLE)).toHaveLength(1);
    // What the person handles, what runs and what came back lead; how this app reaches it is under them.
    const order = app.texts();
    expect(order.indexOf("Needs you")).toBeLessThan(order.indexOf("Results to review"));
    expect(order.indexOf("Results to review")).toBeLessThan(order.indexOf("Connection"));

    await app.press("id:computer-work-rw-a4");
    await app.waitFor("id:work-title", { timeout: 10_000 });
    expect(app.texts()).toContain(GATE_TITLE);
    // First: what it is for, then the newest report (the second Worker's), then what it produced; the first
    // Worker's failed report opens in place under it.
    await app.waitFor("id:work-result >> id:work-report", { timeout: 10_000 });
    expect(app.texts()).toContain("Run the full gate on Lab-Mini and say what is red, with the cause of each.");
    expect(app.count("id:work-report")).toBe(1);
    expect(app.texts()).toContain("Latest report");
    expect(app.texts().some((t) => t.startsWith("Gate ran: setup, typecheck and mobile green"))).toBe(true);
    expect(app.texts().some((t) => t.startsWith("Stopped before the unit suites"))).toBe(false);
    expect(app.texts().some((t) => t.startsWith("Reported "))).toBe(true);
    await app.press("id:work-earlier-reports");
    await app.waitFor("id:work-earlier-report");
    const texts = app.texts();
    const second = texts.findIndex((t) => t.startsWith("Gate ran: setup, typecheck and mobile green"));
    const first = texts.findIndex((t) => t.startsWith("Stopped before the unit suites"));
    expect(first).toBeGreaterThan(second);
    expect(texts.some((t) => t.startsWith("Failed "))).toBe(true);
    await app.press("id:work-earlier-reports");
    await app.waitUntil(() => app.count("id:work-earlier-report") === 0);
    // The Workers ran on the Mini and ended: no Session link leads to an empty terminal.
    expect(app.count("id:work-report >> id:work-thread-session")).toBe(0);
    // The decision comes after what it is about.
    const chip = app.layout("id:work-deliverable-document")!;
    const accept = app.layout("id:work-action-close")!;
    expect(chip).not.toBeNull();
    expect(accept.y).toBeGreaterThan(chip.y);
    // Process stays folded in place.
    expect(app.shows("id:work-process")).toBe(true);
    expect(app.shows("id:work-process-body")).toBe(false);

    // Down the page a little, then the report itself: the file, with a passage only it has.
    await app.scroll("id:work-detail", 120);
    const before = app.layout("id:work-deliverable-document")!;
    expect(before.y).toBeLessThan(chip.y);
    await app.press("id:work-deliverable-document");
    await app.waitFor("id:file-preview", { timeout: 10_000 });
    await app.waitUntil(() => app.texts().some((t) => t.includes(GATE_PASSAGE)), { timeout: 10_000 });

    // Back: the Work where it was left, scrolled as it was.
    await app.back();
    await app.waitFor("id:work-deliverable-document");
    expect(app.shows("id:file-preview")).toBe(false);
    expect(app.layout("id:work-deliverable-document")!.y).toBe(before.y);
    // Back again: the Mini's page; again: the computer page.
    await app.back();
    await app.waitFor("id:computer-work-rw-a4");
    expect(app.shows("id:computer-detail")).toBe(true);
    await app.back();
    await app.waitFor(`id:peer-${MINI_A}`);
    expect(app.shows("id:computer-page")).toBe(true);
  }, 60_000);

  test("a finished Work with outcomes keeps its outcomes first; a Worker with no Work leads nowhere and says where it ran", async () => {
    const app = await open(APP, { platform: "android", storage: paired, network: expoTokenService, host: phoneHost(minisDaemon()) });
    await miniA(app);
    await app.waitFor("text:Finished · 2");
    if (!app.shows("id:computer-work-rw-a3")) await app.press("id:computer-detail-finished-toggle");
    await app.waitFor("id:computer-work-rw-a3");
    expect(app.texts()).toContain("Harbor · 代理按需读取上下文");
    await app.press("id:computer-work-rw-a3");
    await app.waitFor("text:Context loads on demand", { timeout: 10_000 });
    expect(app.texts()).toContain("Proof passes on the Mini");
    expect(app.shows("id:work-proof-document")).toBe(true);
    // Outcomes judged: the page is as it was designed, no second copy of the report above them.
    expect(app.shows("id:work-result")).toBe(false);
    await app.back();
    await app.waitFor("id:computer-work-rw-a5");
    expect(app.texts()).toContain("Ended · no Work");
    await app.waitFor("id:computer-work-rw-a5-where");
    expect(app.texts()).toContain("Desk has nothing it wrote. Pair Lab-Mini with this app to read its conversation there, if it was kept.");
    let pressed = true;
    await app.press("id:computer-work-rw-a5").catch(() => (pressed = false));
    expect(pressed).toBe(false);
    expect(app.shows("id:computer-detail")).toBe(true);
  }, 40_000);

  test("an ended Worker of the Mini opened by its link: no empty terminal, where it ran and its Work instead", async () => {
    const app = await open(APP, { platform: "android", storage: paired, network: expoTokenService, host: phoneHost(minisDaemon()) });
    await app.waitFor("id:home-cat", { timeout: 15_000 });
    await app.host.send("links.open", { url: "mewla://sessions/rw-a4" });
    await app.waitFor("id:session-elsewhere", { timeout: 10_000 });
    await app.waitUntil(() => app.texts().some((t) => t.startsWith("It ended on Lab-Mini")));
    expect(app.texts()).toContain("Its agent ended, so it has no terminal. Pair Lab-Mini with this app to read its conversation there, if it was kept.");
    // What it said of itself, called its summary.
    {
      const t = app.texts();
      expect(t[t.indexOf("Gate ran: 3 unit suites red") - 1]).toBe("Last summary");
    }
    await app.waitFor("id:session-elsewhere-work");
    await app.press("id:session-elsewhere-work");
    await app.waitFor("id:work-result", { timeout: 10_000 });
    expect(app.texts()).toContain(GATE_TITLE);
  }, 40_000);

  test("the other Mini of the same name is its own page: offline, no live figures, no Work", async () => {
    const app = await open(APP, { platform: "android", storage: paired, network: expoTokenService, host: phoneHost(minisDaemon()) });
    await app.waitFor("id:home-cat", { timeout: 15_000 });
    await app.press("id:home-cat");
    await app.waitFor(`id:peer-${MINI_B}`, { timeout: 10_000 });
    await app.press(`id:peer-${MINI_B}`);
    await app.waitFor("id:computer-detail");
    await app.waitUntil(() => app.texts().some((t) => t.startsWith("ID 222222 · Offline · last seen")));
    expect(app.shows("id:computer-detail-resources")).toBe(false);
    expect(app.shows("id:computer-detail-no-work")).toBe(true);
  }, 30_000);
});
