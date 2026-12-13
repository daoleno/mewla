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

function daemon(o: { extra?: Spec[]; works?: Record<string, unknown>[]; drop?: string[] } = {}) {
  // Extra Sessions are the newest: the page lists newest first, so the ones here come after them. `drop`: Sessions left
  // out, so a row's own line is the only one of its words on the page.
  const all = [...(o.extra ?? []), ...SESSIONS].filter((s) => !o.drop?.includes(s.id));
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

async function launch(o: Parameters<typeof daemon>[0] = {}, storage: Record<string, string> = paired, receiver?: { at: string; daemon: Record<string, unknown> }) {
  const host = phoneHost(daemon(o)) as { params?: Record<string, unknown> };
  const app = await open(APP, { storage, host: receiver ? { ...host, params: { ...host.params, receiver } } : host });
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
/** The text a node with a testID draws (a Text): the one text drawn exactly where it is. */
function textOf(app: App, selector: string): string {
  if (!app.shows(selector)) return "";
  const at = app.layout(selector);
  for (const t of new Set(app.texts())) {
    if (!t) continue;
    try {
      if (app.shows(`${selector} >> text:${t}`)) return t;
    } catch {
      // not a selector for this text
    }
    try {
      const r = app.layout(`text:${t}`);
      if (at && r && Math.abs(r.x - at.x) < 1 && Math.abs(r.y - at.y) < 1) return t;
    } catch {
      // drawn more than once: only the scoped match above tells which
    }
  }
  return "";
}
/** The block a row draws (its Row, its note or where-line under it): from its top to the next Worker row's top. */
function inRowBlock(app: App, id: string, text: string): boolean {
  const top = app.layout(row(id));
  let r: ReturnType<App["layout"]> = null;
  try {
    r = app.layout(`text:${text}`);
  } catch {
    return false; // drawn more than once: not this row's own
  }
  if (!top || !r) return false;
  const nexts = SESSIONS.map((s) => s.id).filter((x) => x !== id && app.shows(row(x))).map((x) => app.layout(row(x))!.y).filter((y) => y > top.y);
  const bottom = nexts.length ? Math.min(...nexts) : top.y + top.height + 120;
  return r.y >= top.y && r.y < bottom;
}
/** The frames the app sent to the computer in use (`app.testFrame`, not the hand's marks or the receiver's). */
function framesSent(app: App, from = 0): { type: string; [k: string]: unknown }[] {
  const out: { type: string; [k: string]: unknown }[] = [];
  let receiverNext = false;
  for (const p of (app.host.posts() as Post[]).slice(from)) {
    if (p.name !== "app.testFrame") continue;
    const f = p.data as { type: string; [k: string]: unknown };
    if (f.type === "held:receiver") { receiverNext = true; continue; }
    if (f.type.startsWith("held:")) continue;
    out.push({ ...f, to: receiverNext ? "receiver" : "in use" });
    receiverNext = false;
  }
  return out;
}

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
  test("ended with a summary of its own: the summary is readable here, as a summary, on that row or where the row leads; never an empty terminal", async () => {
    const app = await launch({ drop: ["rw-k-bare"] });
    await toComputer(app, KILN);
    await rowInView(app, "rw-k-none");
    await app.wait(1_000);
    const SUMMARY = "Kiln scratch summary 51E";
    const find = () => app.texts().find((t) => t.includes(SUMMARY)) ?? "";
    // On the row itself (its block, not another row's).
    const onRow = find() !== "" && inRowBlock(app, "rw-k-none", find());
    const whereLine = textOf(app, `${row("rw-k-none")}-where`);
    // Or where the row leads: a page of its own with the summary, not the computer's page, not a terminal.
    let atDestination = false;
    let destination = "stayed";
    if (!onRow) {
      await app.press(row("rw-k-none")).catch(() => {});
      await app.wait(1_000);
      if (!app.shows("id:computer-detail")) {
        destination = app.shows("id:session-status") ? "a Session page" : "a page";
        atDestination = find() !== "";
      }
    }
    const summary = find();
    const labelled = /^(Summary|Its summary|Last said)/i.test(summary) || app.texts().some((t) => /^(Summary|Its summary|What it said|Last said)\b/i.test(t));
    console.log(`no Work, summary: onRow=${onRow} destination=${destination} atDestination=${atDestination} summary="${summary}" labelled=${labelled} where="${whereLine}"`);
    expect({ readable: onRow || atDestination, labelled, notEmptyTerminal: !(destination === "a Session page" && !atDestination) })
      .toEqual({ readable: true, labelled: true, notEmptyTerminal: true });
  }, 60_000);

  test("ended with nothing to read: that row's own line gives a reason and a way, and pressing it opens nothing", async () => {
    const app = await launch({ drop: ["rw-k-none"] });
    await toComputer(app, KILN);
    await rowInView(app, "rw-k-bare");
    await app.wait(1_000);
    const where = textOf(app, `${row("rw-k-bare")}-where`);
    await app.press(row("rw-k-bare")).catch(() => {});
    await app.wait(800);
    const left = !app.shows("id:computer-detail");
    console.log(`no Work, nothing: left=${left} where="${where}"`);
    expect({ left, reason: /Its conversation is on|ran on|ended on/i.test(where), way: /Pair|Update|Open on/i.test(where) || app.shows(`${row("rw-k-bare")}-there`) })
      .toEqual({ left: false, reason: true, way: true });
  }, 60_000);

  test("why there is no Work is said apart: a computer too old to ask, an ask that failed, an answer of none", async () => {
    const said: Record<string, string> = {};
    for (const why of ["old", "failed", "none"] as const) {
      // Kiln's other rows left out: a computer too old to ask says the same under every row.
      const app = await launch({ drop: ["rw-k-none", "rw-k-done"] });
      if (why === "old") await hand(app, { op: "fail", type: "brain_session_works", code: "unknown_message_type", message: "unknown message type" });
      if (why === "failed") await hand(app, { op: "fail", type: "brain_session_works", message: "link dropped" });
      await toComputer(app, KILN);
      await rowInView(app, "rw-k-bare");
      await app.wait(1_000);
      await app.press(row("rw-k-bare")).catch(() => {});
      await app.wait(1_000);
      // That row's own lines: where it says why, and the note a failed ask leaves under it.
      said[why] = [textOf(app, `${row("rw-k-bare")}-where`), textOf(app, `${row("rw-k-bare")}-note`)].filter(Boolean).join(" / ");
    }
    console.log(`reasons ${JSON.stringify(said)}`);
    const distinct = new Set(Object.values(said)).size;
    expect({ allSaid: Object.values(said).every(Boolean), distinct }).toEqual({ allSaid: true, distinct: 3 });
  }, 120_000);

  // That computer as its own scripted daemon (HeldComputerApp's receiver): it lists the Session under its own id, with
  // the id the first computer's Brain gave it as `lent_id`, and holds its conversation. Seen only when its words show.
  test("paired with the Mini it ran on: Open on … switches to it and shows that Session's own conversation there", async () => {
    const storage = { ...paired, "mewla:v3:servers": JSON.stringify([JSON.parse(paired["mewla:v3:servers"])[0], { id: "s2", name: "Kiln-Mini", url: "ws://127.0.0.1:2/ws", daemonId: KILN, daemonPublicKey: "9".repeat(64) }]) };
    const there = { id: "kn-bare-own", name: "kiln-bare-there", status: "done", project: "samples", cwd: "/Users/tester/samples", command: "claude", provider: "claude", delegated: true,
      lent_to: "Desk", lent_id: "rw-k-bare", summary: "", last_output_lines: [], started_at: ago(200), updated_at: ago(15) };
    const decoy = { ...there, id: "kn-other", name: "kiln-other-there", lent_id: "rw-k-none", updated_at: ago(5) };
    const receiver = { at: "127.0.0.1:2", daemon: {
      brain: { chat_thread_id: "t-kiln", current_work: [] }, worker_sessions: [decoy, there],
      conversations: {
        "brain-host": [],
        "kn-bare-own": [{ id: "u1", seq: 1, kind: "user_message", timestamp: ago(60), body: "Clean the kiln scratch folder" }, { id: "a1", seq: 2, kind: "assistant_message", timestamp: ago(59), body: "KB-THERE-3Q cleared; nothing else touched." }],
        "kn-other": [{ id: "u1", seq: 1, kind: "user_message", timestamp: ago(30), body: "other" }, { id: "a1", seq: 2, kind: "assistant_message", timestamp: ago(29), body: "KO-DECOY-8Z not this one." }],
      },
    } };
    const app = await launch({}, storage, receiver);
    await toComputer(app, KILN, "s2");
    await rowInView(app, "rw-k-bare");
    await app.wait(1_000);
    const thereBtn = `${row("rw-k-bare")}-there`;
    const offered = app.shows(thereBtn);
    const from = (app.host.posts() as Post[]).length;
    if (offered) await app.press(thereBtn);
    await app.waitUntil(() => app.storage()["mewla:v1:current_server_id"] === "s2", { timeout: 8_000 }).catch(() => {});
    await app.waitUntil(() => has(app, "KB-THERE-3Q"), { timeout: 10_000 }).catch(() => {});
    const switched = app.storage()["mewla:v1:current_server_id"] === "s2";
    const read = has(app, "KB-THERE-3Q");
    const decoyShown = has(app, "KO-DECOY-8Z");
    const askedThere = framesSent(app, from).filter((f) => f.to === "receiver" && f.type === "codex_conversation_subscribe").map((f) => f.worker_id);
    console.log(`open there: offered=${offered} switched=${switched} read=${read} decoy=${decoyShown} asked=${JSON.stringify(askedThere)} words=${app.texts().slice(0, 14).join(" | ")}`);
    await backTo(app, "id:computer-page");
    expect({ offered, switched, read, decoyShown, elsewherePage: app.shows("id:session-elsewhere"), askedOwnId: askedThere.includes("kn-bare-own") })
      .toEqual({ offered: true, switched: true, read: true, decoyShown: false, elsewherePage: false, askedOwnId: true });
  }, 60_000);
});

// Two faults the owner found on a Work's files (computers round 3): the only file proved a done outcome folded behind
// Done, and a file written on another computer drawn or opened as if it were here.
const FILE_PATH = "/Users/tester/samples/kiln/F-ONLY-notes.md";
const SHOT_PATH = "/Users/tester/samples/kiln/shot-K.png";
function fileWork() {
  const fileKey = `computer:${KILN}:${FILE_PATH}`;
  const shotKey = `computer:${KILN}:${SHOT_PATH}`;
  const outcome = (i: number, state: string, proof?: string[]) => ({ id: `o${i}`, text: `Kiln files outcome ${i}`, weight: 1, state, ...(proof ? { proof } : {}) });
  return {
    work_id: "w-f", revision: 4, title: "Kiln files", status: "done", objective: "Write the kiln notes (no marker here).", created_at: ago(300), updated_at: ago(5),
    worker_sessions: [{ session_id: "rw-k-file", name: "rw-k-file", provider: "claude", state: "done", summary: "", live: false, joined_at: ago(90), updated_at: ago(60), ended_at: ago(60) }],
    thread: [
      { id: "wf-d", kind: "dispatch", at: ago(90), text: "Run Kiln files.", session_id: "rw-k-file", name: "rw-k-file" },
      { id: "wf-r", kind: "worker", at: ago(60), state: "done", session_id: "rw-k-file", name: "rw-k-file", text: "Kiln files written. Last line END-F-6C2", files: [fileKey] },
    ],
    // Many done (they fold behind Done while one is still open); the only document proves the third.
    progress: { stage: "moving", percent: 80, outcomes: [outcome(1, "done"), outcome(2, "done"), outcome(3, "done", [fileKey]), outcome(4, "done"), outcome(5, "done"), outcome(6, "todo")] },
    deliverables: [
      { key: fileKey, kind: "document", path: FILE_PATH, name: "F-ONLY-notes.md", at: ago(60), computer: KILN, computer_name: "Kiln-Mini" },
      { key: shotKey, kind: "image", path: SHOT_PATH, name: "shot-K.png", at: ago(61), computer: KILN, computer_name: "Kiln-Mini" },
    ],
  };
}
const fileSpec: Spec = { id: "rw-k-file", name: "kiln-files (rw-k-file)", on: KILN, onName: "Kiln-Mini", status: "done", summary: "", work: "w-f" };
const fileReplies = {
  session_file_metadata: { type: "session_file_metadata", metadata: { name: "F-ONLY-notes.md", path: FILE_PATH, relative_path: FILE_PATH, kind: "markdown", content_type: "text/markdown", size: 64, modified_at: ago(60), generation: "gF", too_large: false, preview_limit_bytes: 50 * 1024 * 1024 } },
  session_file_text: { type: "session_file_text", text: { content: "# Kiln notes\n\nFONLY-7W the only file's own words.\n", bytes_read: 64, truncated: false, generation: "gF" } },
};

describe("A Work's files from a computer's row", () => {
  async function toFileWork() {
    const works = [...(daemon().closed_work as Record<string, unknown>[]), fileWork()];
    const app = await open(APP, { storage: paired, host: phoneHost({ ...daemon({ extra: [fileSpec], works }), replies: fileReplies }) });
    await app.waitFor("id:home-cat", { timeout: 15_000 });
    await app.press("id:home-cat");
    await app.waitFor("id:computer-page", { timeout: 10_000 });
    await toComputer(app, KILN);
    await rowInView(app, "rw-k-file");
    await app.press(row("rw-k-file"));
    await app.waitFor("id:work-title", { timeout: 10_000 });
    return app;
  }

  test("the only file proves a done outcome folded behind Done: it is found from what the page shows and opens that file, from that computer", async () => {
    const app = await toFileWork();
    const title = app.texts().includes("Kiln files");
    // Found from what shows: the file on the page, or one fold the page offers (pressed only if the file is not shown).
    const chip = () => ["id:work-proof-document", "id:work-deliverable-document"].find((sel) => app.shows(sel));
    // The precondition: the file's outcome is folded behind Done (else this is not the case at all).
    const folded = app.shows("id:work-done-fold") && !app.shows("id:work-proof-document");
    let via = chip() ? "shown" : "";
    if (!chip() && app.shows("id:work-done-fold")) {
      await app.press("id:work-done-fold");
      await app.wait(300);
      if (chip()) via = "Done fold";
    }
    const found = chip();
    const from = (app.host.posts() as Post[]).length;
    if (found) await app.press(found);
    await app.waitUntil(() => has(app, "FONLY-7W"), { timeout: 8_000 }).catch(() => {});
    const asks = framesSent(app, from).filter((f) => JSON.stringify(f).includes(FILE_PATH));
    const opened = has(app, "FONLY-7W");
    await backTo(app, "id:work-title");
    console.log(`only file: folded=${folded} title=${title} via=${via} found=${found} opened=${opened} asks=${JSON.stringify(asks.map((f) => ({ type: f.type, computer: JSON.stringify(f).includes(KILN) })))}`);
    expect({ folded, title, found: Boolean(found), opened, fromThatComputer: asks.length > 0 && asks.every((f) => JSON.stringify(f).includes(KILN) && !("worker_id" in f)), backOnWork: app.shows("id:work-title") })
      .toEqual({ folded: true, title: true, found: true, opened: true, fromThatComputer: true, backOnWork: true });
  }, 60_000);

  test("a picture written on another computer: no thumbnail is read for its chip, and pressing it asks that computer, never this one's preview", async () => {
    const app = await toFileWork();
    await app.wait(1_000);
    const drawn = framesSent(app).filter((f) => JSON.stringify(f).includes(SHOT_PATH));
    const shot = ["id:work-deliverable-image", "id:work-proof-image"].find((sel) => app.shows(sel));
    const from = (app.host.posts() as Post[]).length;
    if (shot) await app.press(shot);
    await app.wait(1_500);
    const asks = framesSent(app, from).filter((f) => JSON.stringify(f).includes(SHOT_PATH));
    console.log(`remote picture: chip=${shot} drawnReads=${JSON.stringify(drawn.map((f) => f.type))} asks=${JSON.stringify(asks.map((f) => ({ type: f.type, computer: JSON.stringify(f).includes(KILN), worker: "worker_id" in f })))}`);
    expect({
      chip: Boolean(shot), thumbnailReads: drawn.length,
      askedThatComputer: asks.length > 0 && asks.every((f) => JSON.stringify(f).includes(KILN) && !("worker_id" in f) && f.type !== "codex_asset"),
    }).toEqual({ chip: true, thumbnailReads: 0, askedThatComputer: true });
  }, 60_000);
});
