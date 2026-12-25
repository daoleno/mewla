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

async function launch(o: Parameters<typeof daemon>[0] = {}, storage: Record<string, string> = paired, receiver?: { at: string; daemon: Record<string, unknown> }, layout: "phone" | "mac" = "phone") {
  const host = phoneHost(daemon(o)) as { params?: Record<string, unknown> };
  const window = layout === "mac" ? { platform: "macos" as const, width: 1280, height: 800 } : {};
  const app = await open(APP, { ...window, storage, host: receiver ? { ...host, params: { ...host.params, receiver } } : host });
  await app.waitFor("id:home-cat", { timeout: 15_000 });
  await app.press("id:home-cat");
  await app.waitFor("id:computer-page", { timeout: 10_000 });
  return app;
}
async function hand(app: App, command: Record<string, unknown>) {
  await app.host.send("app.heldComputer", command);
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
  test("ended with a summary of its own: that row shows it, under a label that calls it its last summary; the row leads nowhere empty", async () => {
    const app = await launch({ drop: ["rw-k-bare"] });
    await toComputer(app, KILN);
    await rowInView(app, "rw-k-none");
    await app.wait(1_000);
    const SUMMARY = "Kiln scratch summary 51E";
    const summary = app.texts().find((t) => t.includes(SUMMARY)) ?? "";
    const label = app.texts().find((t) => /^(Last summary|Its last summary|Summary)$/i.test(t.trim())) ?? "";
    // Both in that row's own block (from its top to the next Worker row's), never another row's.
    // In that row's own block: inside its summary node (by the row's id) where the page names one, and by place.
    const block = `${row("rw-k-none")}-summary`;
    const scoped = (t: string) => (app.shows(block) ? app.shows(`${block} >> text:${t}`) : true);
    const summaryOnRow = summary !== "" && inRowBlock(app, "rw-k-none", summary) && scoped(summary);
    const labelOnRow = label !== "" && inRowBlock(app, "rw-k-none", label) && scoped(label);
    const labelAbove = Boolean(label && summary && app.layout(`text:${label}`)!.y <= app.layout(`text:${summary}`)!.y);
    const whereLine = textOf(app, `${row("rw-k-none")}-where`);
    await app.press(row("rw-k-none")).catch(() => {});
    await app.wait(800);
    const stayed = app.shows("id:computer-detail");
    const emptyTerminal = app.shows("id:session-status") && !has(app, SUMMARY);
    console.log(`no Work, summary: summary="${summary}" label="${label}" summaryOnRow=${summaryOnRow} labelOnRow=${labelOnRow} labelAbove=${labelAbove} where="${whereLine}" stayed=${stayed}`);
    expect({ summaryOnRow, labelOnRow, labelAbove, stayed, emptyTerminal }).toEqual({ summaryOnRow: true, labelOnRow: true, labelAbove: true, stayed: true, emptyTerminal: false });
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
    // Why nothing shows (the computer in use wrote nothing for it, or where its conversation is) and where to go.
    expect({ left, reason: /has nothing it wrote|wrote nothing|Its conversation is on|ran on|ended on/i.test(where), way: /Pair|Update|Open on/i.test(where) || app.shows(`${row("rw-k-bare")}-there`) })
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
// The same path as the remote file, as this computer would have it: never read for a file of another computer.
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
    // A file on another computer as the daemon sends it: `remote_path` (its path there), never `path`.
    deliverables: [
      { key: fileKey, kind: "document", remote_path: FILE_PATH, name: "F-ONLY-notes.md", at: ago(60), computer: KILN, computer_name: "Kiln-Mini" },
      { key: shotKey, kind: "image", remote_path: SHOT_PATH, name: "shot-K.png", at: ago(61), computer: KILN, computer_name: "Kiln-Mini" },
    ],
  };
}
const fileSpec: Spec = { id: "rw-k-file", name: "kiln-files (rw-k-file)", on: KILN, onName: "Kiln-Mini", status: "done", summary: "", work: "w-f" };
const meta = (name: string, path: string, kind: string, contentType: string) => ({ name, path, relative_path: path, kind, content_type: contentType, size: 64, modified_at: ago(60), generation: `g-${name}`, too_large: false, preview_limit_bytes: 50 * 1024 * 1024 });
/** Kiln's files, answered by computer and path (heldComputer.ts `computerFiles`). */
const computerFiles = {
  [`${KILN}:${FILE_PATH}`]: { metadata: meta("F-ONLY-notes.md", FILE_PATH, "markdown", "text/markdown"), text: { content: "# Kiln notes\n\nFONLY-7W the only file's own words.\n", bytes_read: 64, truncated: false, generation: "g-F-ONLY-notes.md" } },
  [`${KILN}:${SHOT_PATH}`]: { metadata: meta("shot-K.png", SHOT_PATH, "image", "image/png") },
};
type FileFrame = { type: string; computer?: unknown; path?: unknown; worker_id?: unknown; process_id?: unknown; to: string };
const FILE_TYPES = /^(session_file_|codex_asset)/;
/** Every request naming a file: what it names, field by field. */
const fileAsks = (app: App, from = 0) => framesSent(app, from).filter((f) => FILE_TYPES.test(f.type)) as unknown as FileFrame[];
/** Asked of that computer, for that path, by its fields: `computer` is Kiln's id, `path` the path there, no Session. */
const askedThere = (asks: FileFrame[], path: string) => asks.length > 0 && asks.every((f) => f.computer === KILN && f.path === path && f.worker_id === undefined && f.process_id === undefined && f.type !== "codex_asset");

describe("A Work's files from a computer's row", () => {
  async function toFileWork(sign = false) {
    const works = [...(daemon().closed_work as Record<string, unknown>[]), fileWork()];
    const host = phoneHost(daemon({ extra: [fileSpec], works })) as { params?: Record<string, unknown> };
    capabilities.length = 0;
    const network = {
      // A picture's stream is signed by the computer in use: what that request names is recorded, and refused (no stream here).
      "POST http://127.0.0.1:1/session-file-capability": (request: { body?: string | null }) => {
        try {
          capabilities.push(JSON.parse(request.body ?? "{}") as Record<string, unknown>);
        } catch {
          capabilities.push({ unreadable: request.body ?? "" });
        }
        if (!sign) return { status: 503, headers: { "content-type": "text/plain" }, body: "no stream in this rig" };
        return { status: 200, body: { version: 1, device_id: "dev-test", expires_at_ms: Date.now() + 600_000, get_signature: "a".repeat(128), head_signature: "b".repeat(128) } };
      },
      // The stream the capability signs: a 1 x 1 PNG (what the computer in use relays of Kiln's file).
      "GET http://127.0.0.1:1/session-file*": () => ({ status: 200, headers: { "content-type": "image/png" }, body: PNG_1PX }),
    };
    const app = await open(APP, { storage: paired, host: { ...host, params: { ...host.params, computerFiles } }, network: network as never });
    await app.waitFor("id:home-cat", { timeout: 15_000 });
    await app.press("id:home-cat");
    await app.waitFor("id:computer-page", { timeout: 10_000 });
    await toComputer(app, KILN);
    await rowInView(app, "rw-k-file");
    await app.press(row("rw-k-file"));
    await app.waitFor("id:work-title", { timeout: 10_000 });
    return app;
  }
  const capabilities: Record<string, unknown>[] = [];
  const PNG_1PX = "\x89PNG\r\n\x1a\n";
  const docChips = (app: App) => ["id:work-report-section >> id:work-deliverable-document", "id:work-proof-document"].filter((sel) => app.shows(sel));

  test("the only file, proof of a done outcome folded behind Done, shows with the report, opens its own words from that computer, and once Done opens it is beside its outcome only", async () => {
    const app = await toFileWork();
    const title = app.texts().includes("Kiln files");
    // The precondition: its outcome is folded behind Done.
    const folded = app.shows("id:work-done-fold") && !app.shows("id:work-proof-document");
    const shownFolded = docChips(app);
    const from = (app.host.posts() as Post[]).length;
    if (shownFolded[0]) await app.press(shownFolded[0]);
    await app.waitUntil(() => has(app, "FONLY-7W"), { timeout: 8_000 }).catch(() => {});
    const opened = has(app, "FONLY-7W");
    const asks = fileAsks(app, from);
    await backTo(app, "id:work-title");
    const backOnWork = app.shows("id:work-title") && app.texts().includes("Kiln files");
    // Done opened: the file beside its outcome, and no longer also with the report.
    if (app.shows("id:work-done-fold")) await app.press("id:work-done-fold");
    await app.wait(300);
    const shownOpen = docChips(app);
    console.log(`only file: folded=${folded} shownFolded=${JSON.stringify(shownFolded)} opened=${opened} asks=${JSON.stringify(asks.map((f) => ({ type: f.type, computer: f.computer === KILN, path: f.path === FILE_PATH, worker: f.worker_id !== undefined })))} back=${backOnWork} shownOpen=${JSON.stringify(shownOpen)}`);
    expect({ folded, title, shownFolded, opened, askedThere: askedThere(asks, FILE_PATH), backOnWork, shownOpen })
      .toEqual({ folded: true, title: true, shownFolded: ["id:work-report-section >> id:work-deliverable-document"], opened: true, askedThere: true, backOnWork: true, shownOpen: ["id:work-proof-document"] });
  }, 60_000);

  // What is checked of a picture is what it asks: no picture of it is read to draw its chip, and its press asks
  // Kiln for that path. Whether the picture then shows needs the file stream (not scripted here): not claimed.
  test("a picture written on another computer: no read to draw its chip, and its press asks that computer for that path (requests only, the picture itself not claimed)", async () => {
    const app = await toFileWork();
    await app.wait(1_000);
    const drawn = fileAsks(app).filter((f) => f.path === SHOT_PATH || JSON.stringify(f).includes("shot-K"));
    const shot = ["id:work-deliverable-image", "id:work-proof-image"].find((sel) => app.shows(sel));
    const from = (app.host.posts() as Post[]).length;
    if (shot) await app.press(shot);
    await app.wait(1_500);
    const asks = fileAsks(app, from);
    const otherFileText = has(app, "FONLY-7W");
    const signed = capabilities.map((c) => ({ computer: c.computer === KILN, path: c.path === SHOT_PATH, worker: c.worker_id !== undefined }));
    console.log(`remote picture: chip=${shot} drawnReads=${drawn.length} signed=${JSON.stringify(signed)} asks=${JSON.stringify(asks.map((f) => ({ type: f.type, computer: f.computer === KILN, path: f.path === SHOT_PATH, worker: f.worker_id !== undefined })))} words=${app.texts().slice(0, 8).join(" | ")}`);
    // A stream signed is signed for that computer's file too (when the page gets that far).
    expect({ chip: Boolean(shot), thumbnailReads: drawn.length, askedThere: askedThere(asks, SHOT_PATH), otherFileText, streamSignedElsewhere: signed.some((c) => !c.computer || !c.path || c.worker) })
      .toEqual({ chip: true, thumbnailReads: 0, askedThere: true, otherFileText: false, streamSignedElsewhere: false });
  }, 60_000);

  // The picture itself (REVIEW-WIRE 3): the stream signed for Kiln's path is what the page's image view loads. Headless
  // runs list no image loads among requests and draw no pixels, so the view's source is told by failing loads: the
  // exact signed URL (Kiln's id, that path, the capability) failing turns the view into the page's problem with Refresh;
  // the same URL for another path failing leaves it as it was. Shown: the view loads that computer's file. Not shown:
  // its pixels.
  const streamOf = (path: string) => {
    const u = new URL("http://127.0.0.1:1/session-file");
    u.searchParams.set("computer", KILN);
    u.searchParams.set("path", path);
    return `${u.toString()}&generation=*&file_cap_device=dev-test&file_cap_expires=*&file_cap_get=${"a".repeat(128)}&file_cap_head=${"b".repeat(128)}`;
  };
  for (const failing of ["none", "this path", "another path"] as const) {
    test(`a remote picture's stream signed for Kiln's path, failing loads: ${failing}`, async () => {
      const app = await toFileWork(true);
      await app.wait(1_000);
      const shot = ["id:work-deliverable-image", "id:work-proof-image"].find((sel) => app.shows(sel));
      if (failing !== "none") await app.failImages(streamOf(failing === "this path" ? SHOT_PATH : "/Users/tester/samples/kiln/other.png"));
      if (shot) await app.press(shot);
      await app.wait(2_000);
      const problem = app.shows("id:file-problem");
      const preview = app.shows("id:file-preview");
      const said = app.texts().filter((t) => /couldn't|could not|unavailable|failed|stream/i.test(t)).slice(0, 2);
      console.log(`remote picture stream, failing ${failing}: chip=${shot} signed=${JSON.stringify(capabilities.map((c) => ({ computer: c.computer === KILN, path: c.path === SHOT_PATH })))} preview=${preview} problem=${problem} said=${JSON.stringify(said)} refresh=${app.shows("id:file-problem-action")}`);
      expect({ chip: Boolean(shot), signedFor: capabilities.some((c) => c.computer === KILN && c.path === SHOT_PATH), preview, problem, refresh: app.shows("id:file-problem-action") })
        .toEqual({ chip: true, signedFor: true, preview: true, problem: failing === "this path", refresh: failing === "this path" });
    }, 60_000);
  }

  // The computer's snapshot came between the finger going down on the picture and lifting: the page made its lists anew
  // with the same rows, and the tap opened nothing (every 3 s in this rig, on CI 2026-12-25 as the press above landed).
  test("a snapshot that changes nothing of the Work, during a tap on its picture: the tap opens the picture", async () => {
    const app = await toFileWork(true);
    await app.wait(300);
    await app.dragAndHold("id:work-deliverable-image", { x: 0, y: 0 }, { hold: 50 });
    await app.host.send("app.daemonPush", { type: "brain_snapshot", brain: daemon().brain });
    await app.wait(100);
    await app.drop();
    await app.waitFor("id:file-preview");
  }, 60_000);

  for (const why of ["offline", "missing"] as const) {
    test(`the remote file's read fails (${why === "offline" ? "that computer is offline" : "the file is gone there"}): the page says so, Refresh asks that computer again, and Back is the same Work; this computer's same path is never read`, async () => {
      const app = await toFileWork();
      const chip = docChips(app)[0];
      if (why === "offline") await hand(app, { op: "fail", type: "session_file_metadata", times: 1, message: `read ${FILE_PATH} on Kiln-Mini: Kiln-Mini is offline` });
      else await hand(app, { op: "fail", type: "session_file_metadata", times: 2, code: "session_file_missing", message: `${FILE_PATH} is not on that computer` });
      const from = (app.host.posts() as Post[]).length;
      if (chip) await app.press(chip);
      await app.waitFor("id:file-problem", { timeout: 8_000 }).catch(() => {});
      const problem = app.shows("id:file-problem");
      const said = app.texts().filter((t) => /offline|not on that computer|no longer|gone|missing|couldn't|could not|unavailable/i.test(t));
      // Refresh: the page's own way, asked again of that computer.
      const refresh = app.shows("id:file-problem-action");
      if (refresh) await app.press("id:file-problem-action");
      await app.waitUntil(() => has(app, "FONLY-7W") || app.shows("id:file-problem"), { timeout: 8_000 }).catch(() => {});
      await app.wait(500);
      const recovered = has(app, "FONLY-7W");
      const asks = fileAsks(app, from);
      const metadataAsks = asks.filter((f) => f.type === "session_file_metadata").length;
      await backTo(app, "id:work-title");
      const backOnWork = app.shows("id:work-title") && app.texts().includes("Kiln files");
      console.log(`remote file ${why}: problem=${problem} said=${JSON.stringify(said)} refresh=${refresh} recovered=${recovered} metadataAsks=${metadataAsks} asks=${JSON.stringify(asks.map((f) => ({ type: f.type, computer: f.computer === KILN, path: f.path === FILE_PATH })))} back=${backOnWork}`);
      expect({ chip: Boolean(chip), problem, said: said.length > 0, refresh, askedAgain: metadataAsks >= 2, askedThere: askedThere(asks, FILE_PATH), recovered, backOnWork })
        .toEqual({ chip: true, problem: true, said: true, refresh: true, askedAgain: true, askedThere: true, recovered: why === "offline", backOnWork: true });
    }, 60_000);
  }
});


// The owner's second screenshot, by its path, with invented data at Mewla for Mac's 1280 window: a Mini's page
// (one of two of that name) listing its Workers, one still running and finished ones with long summaries; a finished
// one pressed opens the Work it served, its report read to its last line, and Back is that Mini's page again, the
// computer in use unchanged, never a terminal.
describe("The owner's second screenshot's path (a Mini's Workers, 1280)", () => {
  test("Twin A's finished Worker, pressed at 1280: its Work, its report to the end, Back to Twin A's page", async () => {
    const running: Spec = { id: "rw-a-live", name: "release-guard (rw-a-live)", on: TWIN_A, onName: "Twin-Mini", status: "running", summary: "Running · Writing incident-replay test (two scripted controllers) to prove the defect on baseline" };
    const app = await launch({ extra: [running] }, paired, undefined, "mac");
    const width = Math.round(app.layout("id:computer-page")?.width ?? 0);
    await toComputer(app, TWIN_A);
    await app.wait(800);
    if (app.shows("id:computer-detail-finished-toggle") && !app.shows(row("rw-a-try1")) && !app.shows(row("rw-a-try2"))) await app.press("id:computer-detail-finished-toggle");
    await app.waitUntil(() => app.shows(row("rw-a-try1")) || app.shows(row("rw-a-try2")), { timeout: 5_000 }).catch(() => {});
    const lead = app.shows(row("rw-a-try2")) ? "rw-a-try2" : "rw-a-try1";
    const runningShown = app.shows(row("rw-a-live"));
    const inUse = app.storage()["mewla:v1:current_server_id"] ?? "";
    await app.press(row(lead));
    await app.waitFor("id:work-title", { timeout: 10_000 }).catch(() => {});
    const title = app.texts().includes("Twin A nightly");
    const report = await readLatestReport(app, MARK.a);
    const terminal = app.shows("id:session-status") || app.shows("id:session-elsewhere");
    await backTo(app, "id:computer-detail");
    const backOnTwinA = app.shows("id:computer-detail") && (app.shows(row(lead)) || app.shows("id:computer-detail-finished-toggle"));
    const inUseAfter = app.storage()["mewla:v1:current_server_id"] ?? "";
    console.log(`screenshot 2: width=${width} running=${runningShown} lead=${lead} title=${title} report=${JSON.stringify(report)} terminal=${terminal} back=${backOnTwinA} inUse=${inUse}->${inUseAfter}`);
    expect({ wide: width > 900, runningShown, title, report: report.full && report.marked, terminal, backOnTwinA, inUse: inUseAfter === inUse })
      .toEqual({ wide: true, runningShown: true, title: true, report: true, terminal: false, backOnTwinA: true, inUse: true });
  }, 60_000);
});
