import { describe, expect, open, test } from "nsh/test";
import { paired, phoneHost } from "../../testing/fixtures";

// A computer's page reached through the computer in use (Minis this phone is not paired with, two of one name), its
// Workers' rows, and what a tap gives: the Work that Worker served, its latest report read to its last line (a marker
// only there), or, for a Worker with no Work, what can be known with what can be done. The whole app on a scripted
// computer whose answers a test can hold or fail (heldComputer.ts); every request goes through the app's own
// reply mapping. All names, ids and texts are invented; each report ends with a marker found nowhere else.

const APP = "./HeldComputerApp.tsx";
const MIN = 60_000;
const ago = (m: number) => new Date(Date.now() - m * MIN).toISOString();
const TWIN_A = "1".repeat(64);
const TWIN_B = "2".repeat(64);
const KILN = "3".repeat(64);
type App = Awaited<ReturnType<typeof open>>;
type Post = { name: string; data: unknown };

const longReport = (who: string, marker: string) => [...Array.from({ length: 24 }, (_, i) => `${who} step ${i + 1}: a synthetic note about the run, nothing more.`), `Last line ${marker}`].join("\n");

interface Spec { id: string; name: string; on: string; onName: string; status: string; summary: string; work?: string }
const SESSIONS: Spec[] = [
  { id: "rw-a-try1", name: "nightly-a (rw-a-try1)", on: TWIN_A, onName: "Twin-Mini", status: "failed", summary: "", work: "w-a" },
  { id: "rw-a-try2", name: "nightly-a (rw-a-try2)", on: TWIN_A, onName: "Twin-Mini", status: "done", summary: "", work: "w-a" },
  { id: "rw-b", name: "nightly-b (rw-b)", on: TWIN_B, onName: "Twin-Mini", status: "done", summary: "", work: "w-b" },
  { id: "rw-k-done", name: "kiln-check (rw-k-done)", on: KILN, onName: "Kiln-Mini", status: "done", summary: "", work: "w-k" },
  { id: "rw-k-none", name: "kiln-scratch (rw-k-none)", on: KILN, onName: "Kiln-Mini", status: "done", summary: "Kiln scratch summary 51E: cleared two folders" },
  { id: "rw-k-bare", name: "kiln-bare (rw-k-bare)", on: KILN, onName: "Kiln-Mini", status: "done", summary: "" },
];
const MARK = { a: "END-A-7F3", aOld: "END-A-OLD-19C", b: "END-B-4D1", k: "END-K-2A8" };

function closedWork(id: string, title: string, sessions: { id: string; state: string; report: string; minutes: number }[]) {
  const ws = (s: (typeof sessions)[number]) => ({ session_id: s.id, name: s.id, provider: "claude", state: s.state, summary: "", live: false, joined_at: ago(s.minutes + 30), updated_at: ago(s.minutes), ended_at: ago(s.minutes) });
  return {
    work_id: id, revision: 3, title, status: "done", objective: `${title}: the task as written (no marker here).`, created_at: ago(300), updated_at: ago(5),
    worker_sessions: sessions.map(ws),
    thread: sessions.flatMap((s, i) => [
      { id: `${id}-d${i}`, kind: "dispatch", at: ago(s.minutes + 30), text: `Run ${title}.`, session_id: s.id, name: s.id },
      { id: `${id}-r${i}`, kind: "worker", at: ago(s.minutes), state: s.state, session_id: s.id, name: s.id, text: s.report },
    ]),
    // A checklist with no proof attached: the report is read under it.
    progress: { stage: "moving", percent: 100, outcomes: [{ id: "o1", text: `${title} checklist item`, weight: 1, state: "done" }] },
  };
}

function daemon(o: { extra?: Spec[]; works?: Record<string, unknown>[] } = {}) {
  // Extra Sessions are the newest: the page lists newest first, so the ones here come after them.
  const all = [...(o.extra ?? []), ...SESSIONS];
  return {
    brain: { chat_thread_id: "t-now", current_work: [] },
    closed_work: o.works ?? [
      closedWork("w-a", "Twin A nightly", [{ id: "rw-a-try1", state: "failed", report: `Twin A first try failed. ${MARK.aOld}`, minutes: 120 }, { id: "rw-a-try2", state: "done", report: longReport("Twin A", MARK.a), minutes: 20 }]),
      closedWork("w-b", "Twin B nightly", [{ id: "rw-b", state: "done", report: longReport("Twin B", MARK.b), minutes: 30 }]),
      closedWork("w-k", "Kiln check", [{ id: "rw-k-done", state: "done", report: longReport("Kiln", MARK.k), minutes: 40 }]),
    ],
    conversations: { "brain-host": [] },
    worker_sessions: all.map((s, i) => ({
      id: s.id, name: s.name, status: s.status, project: "samples", cwd: "/Users/tester/samples", command: "claude", provider: "claude", delegated: true,
      summary: s.summary, last_output_lines: [], started_at: ago(200 + i), updated_at: ago(10 + i), computer: s.onName, computer_id: s.on,
    })),
    computers: {
      open_requests: 0, remote_terminal: true,
      computers: [
        { daemon_id: TWIN_A, name: "Twin-Mini", online: true, open_requests: 0, version: "0.4.76" },
        { daemon_id: TWIN_B, name: "Twin-Mini", online: true, open_requests: 0, version: "0.4.76" },
        { daemon_id: KILN, name: "Kiln-Mini", online: true, open_requests: 0, version: "0.4.76" },
      ],
    },
  };
}

async function launch(o: Parameters<typeof daemon>[0] = {}, storage: Record<string, string> = paired) {
  const app = await open(APP, { storage, host: phoneHost(daemon(o)) });
  await app.waitFor("id:home-cat", { timeout: 15_000 });
  await app.press("id:home-cat");
  await app.waitFor("id:computer-page", { timeout: 10_000 });
  return app;
}
async function hand(app: App, command: Record<string, unknown>) {
  app.host.send("app.heldComputer", command);
  await app.wait(50);
}
const marks = (app: App, what: string) => (app.host.posts() as Post[]).filter((p) => p.name === "app.testFrame" && (p.data as { type?: string })?.type === `held:${what}`).length;
const row = (id: string) => `id:computer-work-${id}`;
const has = (app: App, text: string) => app.texts().some((t) => t.includes(text));

async function toComputer(app: App, daemonId: string, serverId?: string) {
  // A computer paired with this app is listed as itself (its row opens its page); one only reached through the
  // computer in use is listed under it.
  const opener = serverId ? `id:computer-${serverId}` : `id:peer-${daemonId}`;
  await app.waitFor(opener, { timeout: 10_000 });
  await app.press(opener);
  await app.waitFor("id:computer-detail", { timeout: 10_000 });
}
/** The row on screen: ended Work is history behind Finished; open it, then bring the row into view. */
async function rowInView(app: App, id: string) {
  await app.wait(800);
  if (!app.shows(row(id)) && app.shows("id:computer-detail-finished-toggle")) await app.press("id:computer-detail-finished-toggle");
  await app.waitFor(row(id), { timeout: 5_000 });
  const at = app.layout(row(id));
  if (at && at.y + at.height > 600) await app.scroll("id:computer-detail", at.y - 300).catch(() => {});
}
async function backTo(app: App, selector: string) {
  for (let i = 0; i < 4 && !app.shows(selector); i++) {
    await app.back();
    await app.wait(300);
  }
}

/** On a Work's page: its latest report shown in full (folded ones opened by their own More), ending with `marker`. */
async function readLatestReport(app: App, marker: string): Promise<{ full: boolean; marked: boolean; via: string }> {
  await app.waitFor("id:work-report", { timeout: 10_000 }).catch(() => {});
  if (!app.shows("id:work-report")) return { full: false, marked: false, via: "no report on the page" };
  let via = "shown whole";
  if (app.shows("id:work-report >> id:work-thread-more") && !app.shows("id:work-report >> text:Less")) {
    await app.press("id:work-report >> id:work-thread-more");
    via = "its More";
  }
  const full = !app.shows("id:work-report >> id:work-thread-more") || app.shows("id:work-report >> text:Less");
  return { full, marked: app.shows(`id:work-report >> text:${marker}`) || has(app, marker), via };
}

describe("Same-name Minis: the right Work and its report, read to the end", () => {
  test("Twin A's Work (two attempts, one row) opens with its latest report read to its last line; the earlier attempt's report only behind Earlier reports; nothing of Twin B; Back to the row where it was", async () => {
    const app = await launch();
    await toComputer(app, TWIN_A);
    // One row for the Work, keyed by whichever attempt leads it: found by what it shows, not by an attempt's id.
    await app.wait(800);
    if (app.shows("id:computer-detail-finished-toggle") && !app.shows(row("rw-a-try1")) && !app.shows(row("rw-a-try2"))) await app.press("id:computer-detail-finished-toggle");
    await app.waitUntil(() => app.shows(row("rw-a-try1")) || app.shows(row("rw-a-try2")), { timeout: 5_000 });
    const lead = app.shows(row("rw-a-try2")) ? "rw-a-try2" : "rw-a-try1";
    await rowInView(app, lead);
    const oneRow = [row("rw-a-try1"), row("rw-a-try2")].filter((r) => app.shows(r)).length === 1;
    const attempts = app.texts().some((t) => /2 attempts/.test(t));
    const before = app.layout(row(lead));
    await app.press(row(lead));
    await app.waitFor("id:work-title", { timeout: 10_000 });
    const title = app.texts().includes("Twin A nightly");
    const report = await readLatestReport(app, MARK.a);
    const oldInLatest = app.shows(`id:work-report >> text:${MARK.aOld}`);
    let earlier: boolean | null = null;
    if (app.shows("id:work-earlier-reports")) {
      await app.press("id:work-earlier-reports");
      await app.waitFor("id:work-earlier-list", { timeout: 5_000 }).catch(() => {});
      earlier = has(app, MARK.aOld);
    }
    const others = [MARK.b, MARK.k].filter((m) => has(app, m));
    const markerOutsideReport = app.shows(`id:work-task >> text:${MARK.a}`);
    await backTo(app, "id:computer-detail");
    const after = app.layout(row(lead));
    const sameSpot = Boolean(before && after && Math.abs(before.y - after.y) <= 2);
    console.log(`twinA oneRow=${oneRow} attempts=${attempts} report=${JSON.stringify(report)} earlier=${earlier} others=${others} spot=${before?.y}->${after?.y}`);
    expect({ oneRow, attempts, title, report: report.full && report.marked, oldInLatest, earlier, others, markerOutsideReport, sameSpot })
      .toEqual({ oneRow: true, attempts: true, title: true, report: true, oldInLatest: false, earlier: true, others: [], markerOutsideReport: false, sameSpot: true });
  }, 60_000);

  test("the other Twin-Mini opens its own Work and report, never Twin A's", async () => {
    const app = await launch();
    await toComputer(app, TWIN_B);
    await rowInView(app, "rw-b");
    const listsA = app.shows(row("rw-a-try2"));
    await app.press(row("rw-b"));
    await app.waitFor("id:work-title", { timeout: 10_000 });
    const report = await readLatestReport(app, MARK.b);
    const others = [MARK.a, MARK.aOld, MARK.k].filter((m) => has(app, m));
    expect({ listsA, title: app.texts().includes("Twin B nightly"), report: report.full && report.marked, others }).toEqual({ listsA: false, title: true, report: true, others: [] });
  }, 60_000);
});

describe("A tap whose ask fails, comes late or is overtaken", () => {
  test("the page's ask fails while the tap waits on it: the row says it couldn't ask (never 'no Work'); its Try again opens the Work", async () => {
    const app = await launch();
    await hand(app, { op: "hold", type: "brain_session_works" });
    await toComputer(app, KILN);
    await rowInView(app, "rw-k-done");
    const tapping = app.press(row("rw-k-done"));
    await app.wait(600);
    await hand(app, { op: "release", type: "brain_session_works", fail: { message: "link dropped" } });
    await tapping;
    await app.wait(1_000);
    const note = app.texts().find((t) => /couldn't ask|could not ask/i.test(t)) ?? "";
    const noWork = app.texts().some((t) => /no Work|without a Work|Its conversation is on/i.test(t));
    const retry = app.shows(`${row("rw-k-done")}-retry`);
    if (retry) await app.press(`${row("rw-k-done")}-retry`);
    await app.waitFor("id:work-title", { timeout: 8_000 }).catch(() => {});
    const opened = app.texts().includes("Kiln check") && (await readLatestReport(app, MARK.k)).marked;
    console.log(`fail under tap: held=${marks(app, "held")} note=${note} noWork=${noWork} retry=${retry} opened=${opened}`);
    expect({ held: marks(app, "held") > 0, note: note !== "", noWork, retry, opened }).toEqual({ held: true, note: true, noWork: false, retry: true, opened: true });
  }, 60_000);

  test("Back while the tap's ask is out: the late answer opens nothing", async () => {
    const app = await launch();
    await hand(app, { op: "fail", type: "brain_session_works", times: 1, message: "busy" });
    await toComputer(app, KILN);
    await rowInView(app, "rw-k-done");
    await hand(app, { op: "hold", type: "brain_session_works" });
    const before = marks(app, "held");
    const tapping = app.press(row("rw-k-done"));
    await app.wait(500);
    const heldByTap = marks(app, "held") > before;
    await backTo(app, "id:computer-page");
    await hand(app, { op: "release", type: "brain_session_works" });
    await tapping;
    await app.wait(1_500);
    expect({ heldByTap, onComputerPage: app.shows("id:computer-page"), moved: app.shows("id:work-title") }).toEqual({ heldByTap: true, onComputerPage: true, moved: false });
  }, 60_000);

  test("201 Workers on one Mini (more than one ask names): the oldest one, which served a Work, opens it", async () => {
    const many: Spec[] = Array.from({ length: 200 }, (_, i) => ({ id: `rw-batch-${String(i).padStart(3, "0")}`, name: `batch ${i}`, on: KILN, onName: "Kiln-Mini", status: "done", summary: "" }));
    const app = await launch({ extra: many });
    await toComputer(app, KILN);
    await app.wait(1_500);
    // rw-k-done is older than the batch (listed after it, newest first).
    await rowInView(app, "rw-k-done");
    await app.press(row("rw-k-done"));
    await app.waitFor("id:work-title", { timeout: 8_000 }).catch(() => {});
    const asks = (app.host.posts() as Post[]).filter((p) => p.name === "app.testFrame" && (p.data as { type?: string })?.type === "brain_session_works").length;
    expect({ capped: marks(app, "capped"), asks: asks >= 2, opened: app.texts().includes("Kiln check") }).toEqual({ capped: 0, asks: true, opened: true });
  }, 90_000);
});

describe("A Worker with no Work: what can be known, and what can be done", () => {
  test("ended with a summary of its own: the summary is readable here and reads as a summary; the row leads nowhere empty", async () => {
    const app = await launch();
    await toComputer(app, KILN);
    await rowInView(app, "rw-k-none");
    await app.wait(1_000);
    let navigated = true;
    await app.press(row("rw-k-none")).catch(() => (navigated = false));
    await app.wait(800);
    const left = !app.shows("id:computer-detail");
    if (left) await backTo(app, "id:computer-detail");
    const summary = app.texts().find((t) => t.includes("Kiln scratch summary 51E")) ?? "";
    const labelled = app.texts().some((t) => /summary|last said|it said|its report/i.test(t) && !t.includes("51E")) || /^(Summary|Its summary)/i.test(summary);
    const where = app.texts().find((t) => /Its conversation is on|Pair .* to read it/.test(t)) ?? "";
    console.log(`no Work, summary: pressable=${navigated} left=${left} summary="${summary}" labelled=${labelled} where="${where}"`);
    expect({ left, summary: summary !== "", labelled, where: where !== "" }).toEqual({ left: false, summary: true, labelled: true, where: true });
  }, 60_000);

  test("ended with nothing to read: a reason and a way, and pressing it opens no empty terminal", async () => {
    const app = await launch();
    await toComputer(app, KILN);
    await rowInView(app, "rw-k-bare");
    await app.wait(1_000);
    await app.press(row("rw-k-bare")).catch(() => {});
    await app.wait(800);
    const left = !app.shows("id:computer-detail");
    const where = app.texts().find((t) => /Its conversation is on|Pair .* to read it|Update .* to open/.test(t)) ?? "";
    console.log(`no Work, nothing: left=${left} where="${where}"`);
    expect({ left, where: where !== "" }).toEqual({ left: false, where: true });
  }, 60_000);

  test("why there is no Work is said apart: a computer too old to ask, an ask that failed, an answer of none", async () => {
    const said: Record<string, string> = {};
    for (const why of ["old", "failed", "none"] as const) {
      const app = await launch();
      if (why === "old") await hand(app, { op: "fail", type: "brain_session_works", code: "unknown_message_type", message: "unknown message type" });
      if (why === "failed") await hand(app, { op: "fail", type: "brain_session_works", message: "link dropped" });
      await toComputer(app, KILN);
      await rowInView(app, "rw-k-bare");
      await app.wait(1_000);
      await app.press(row("rw-k-bare")).catch(() => {});
      await app.wait(1_000);
      said[why] = app.texts().filter((t) => /Its conversation is on|Pair .* to read it|Update .* to open|couldn't ask|could not ask/i.test(t)).join(" / ");
    }
    console.log(`reasons ${JSON.stringify(said)}`);
    const distinct = new Set(Object.values(said)).size;
    expect({ allSaid: Object.values(said).every(Boolean), distinct }).toEqual({ allSaid: true, distinct: 3 });
  }, 120_000);

  // What that computer then shows of the Worker needs a real pairing: here one scripted computer plays both, so the
  // Worker still reads as another computer's there (stand-in limit). Checked: the switch, and that Worker's page.
  test("paired with the Mini it ran on: its Open on … switches to that computer and opens that Worker's page there", async () => {
    const storage = { ...paired, "mewla:v3:servers": JSON.stringify([JSON.parse(paired["mewla:v3:servers"])[0], { id: "s2", name: "Kiln-Mini", url: "ws://127.0.0.1:2/ws", daemonId: KILN, daemonPublicKey: "9".repeat(64) }]) };
    const app = await launch({}, storage);
    await toComputer(app, KILN, "s2");
    await rowInView(app, "rw-k-bare");
    await app.wait(1_000);
    const there = `${row("rw-k-bare")}-there`;
    const offered = app.shows(there);
    if (offered) await app.press(there);
    await app.waitUntil(() => app.storage()["mewla:v1:current_server_id"] === "s2", { timeout: 8_000 }).catch(() => {});
    await app.wait(1_500);
    const switched = app.storage()["mewla:v1:current_server_id"] === "s2";
    const onWorker = app.texts().some((t) => t.startsWith("kiln-bare")) && !app.shows("id:computer-detail");
    console.log(`open there: offered=${offered} switched=${switched} onWorker=${onWorker} words=${app.texts().slice(0, 16).join(" | ")}`);
    expect({ offered, switched, onWorker }).toEqual({ offered: true, switched: true, onWorker: true });
  }, 60_000);
});
