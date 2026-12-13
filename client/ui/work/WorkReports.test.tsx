import { describe, expect, open, test } from "nsh/test";
import { expoTokenService, paired, phoneHost } from "../testing/fixtures";
import { forgetProcessMemory } from "./WorkPage";

const APP = "../FakeDaemonApp.tsx";

/**
 * Round 3 of the computer page (REVIEW-ae0298d88): Works the way they really end, judged with outcomes and mostly
 * without proof, each with its latest report and a file no outcome names. Every piece carries a marker found only
 * in it (task T-, progress P-, report R-, its last sentence L-, file F-), so a check on one never passes on another:
 * the round-2 proof passed on the task's copy of the report.
 */
const at = (minutes: number) => new Date(Date.UTC(2026, 11, 14, 1, minutes)).toISOString();

/** The five Works' shape: outcomes and how many carry proof (5/2, 6/1, 5/0, 5/0, 2/0). */
const SHAPES: [number, number][] = [[5, 2], [6, 1], [5, 0], [5, 0], [2, 0]];

function work(index: number, outcomesCount: number, proofs: number) {
  const id = `w-r${index}`;
  const file = { key: `/srv/lab/r${index}/F-${index}-notes.md`, kind: "document", path: `/srv/lab/r${index}/F-${index}-notes.md`, name: `F-${index}-notes.md`, at: at(30) };
  const proofFiles = [...Array(proofs)].map((_, i) => ({ key: `/srv/lab/r${index}/proof-${i}.png`, kind: "image", path: `/srv/lab/r${index}/proof-${i}.png`, name: `proof-${i}.png`, at: at(20) }));
  const outcomes = [...Array(outcomesCount)].map((_, i) => ({
    id: `o${i}`, text: `Outcome ${index}.${i + 1} holds`, weight: 1, state: "done", ...(i < proofs ? { proof: [proofFiles[i]!.key] } : {}),
  }));
  const report = `R-${index} The gate ran on the lab computer and every suite passed after the clock fix. ` +
    "Setup, typecheck and the unit suites are green; the fixture clock no longer lands on a leap second. ".repeat(3) +
    `L-${index} closes the report.`;
  return {
    work_id: id, revision: 4, title: `gate-run-${index}`, objective: `T-${index} Run the gate and say what is red.`, status: "done",
    created_at: at(0), updated_at: at(40), worker_sessions: [{ session_id: `%r${index}`, name: `gate-${index}`, provider: "claude", state: "done", live: false, joined_at: at(1), ended_at: at(30), updated_at: at(30) }],
    progress: { stage: "done", percent: 100, outcomes }, deliverables: [...proofFiles, file],
    thread: [
      { id: `d${index}`, kind: "dispatch", at: at(1), session_id: `%r${index}`, name: `gate-${index}`, text: `T-${index} Run the gate and say what is red.` },
      { id: `u${index}`, kind: "updates", at: at(5), lines: [{ at: at(5), text: `P-${index} suites running` }] },
      { id: `r${index}`, kind: "worker", at: at(30), session_id: `%r${index}`, name: `gate-${index}`, state: "done", text: report, files: [file.key] },
      { id: `c${index}`, kind: "system", at: at(40), state: "done" },
    ],
  };
}

/** A Work whose first Worker failed and whose second reported: two attempts, one page. */
const retried = {
  work_id: "w-retry", revision: 6, title: "gate-retry", status: "done", created_at: at(0), updated_at: at(50),
  worker_sessions: [
    { session_id: "%a6", name: "gate-a6", provider: "claude", state: "failed", live: false, joined_at: at(1), ended_at: at(10), updated_at: at(10) },
    { session_id: "%a4", name: "gate-a4", provider: "claude", state: "done", live: false, joined_at: at(12), ended_at: at(40), updated_at: at(40) },
  ],
  progress: { stage: "done", percent: 100, outcomes: [{ id: "o1", text: "The gate is green", weight: 1, state: "done" }, { id: "o2", text: "The cause is named", weight: 1, state: "done" }] },
  deliverables: [],
  thread: [
    { id: "ra6", kind: "worker", at: at(10), session_id: "%a6", name: "gate-a6", state: "failed", text: "R-A6 The lab computer went to sleep mid-run; nothing was checked." },
    { id: "ra4", kind: "worker", at: at(40), session_id: "%a4", name: "gate-a4", state: "done", text: "R-A4 Gate green after the clock fix." },
  ],
};

/** Reports the page holds only in part: one kept as its first line, one clipped at the thread's limit. */
const partial = {
  work_id: "w-part", revision: 2, title: "gate-partial", status: "done", created_at: at(0), updated_at: at(50),
  worker_sessions: [
    { session_id: "%p1", name: "gate-p1", provider: "claude", state: "done", live: false, joined_at: at(1), ended_at: at(10), updated_at: at(10) },
    { session_id: "%p2", name: "gate-p2", provider: "claude", state: "done", live: false, joined_at: at(12), ended_at: at(40), updated_at: at(40) },
  ],
  progress: { stage: "done", percent: 100, outcomes: [{ id: "o1", text: "Reported", weight: 1, state: "done" }] },
  deliverables: [],
  thread: [
    { id: "pc", kind: "worker", at: at(10), session_id: "%p1", name: "gate-p1", state: "done", text: "R-CUT Gate ran: setup, typecheck and mobile green; 3 unit suites red. The three red suites share one cause, a fixture clock set to a leap secon...", cut: true },
    { id: "pl", kind: "worker", at: at(40), session_id: "%p2", name: "gate-p2", state: "done", text: "R-CLIP " + "word ".repeat(600) + "…", clipped: true },
  ],
};

/** A Work whose Worker ran on another computer: its files are that computer's, by its pinned id; one kept with only a name. */
const MINI = "7f3a000000000000000000000000000000000000000000000000000000000001";
const REMOTE_PATH = "/srv/lab/r9/F-9-remote.md";
const elsewhere = {
  work_id: "w-remote", revision: 3, title: "gate-remote", status: "done", created_at: at(0), updated_at: at(50),
  worker_sessions: [{ session_id: "rw-9", name: "gate-9", provider: "claude", state: "done", live: false, joined_at: at(1), ended_at: at(30), updated_at: at(30) }],
  progress: { stage: "done", percent: 100, outcomes: [{ id: "o1", text: "Gate ran on Lab-Mini", weight: 1, state: "done" }] },
  deliverables: [
    { key: `computer:${MINI}:${REMOTE_PATH}`, kind: "document", remote_path: REMOTE_PATH, name: "F-9-remote.md", at: at(30), computer: MINI, computer_name: "Lab-Mini" },
    { key: "computer:name:Old-Mini:/srv/lab/r9/shot.png", kind: "image", remote_path: "/srv/lab/r9/shot.png", name: "shot.png", at: at(29), computer_name: "Old-Mini" },
    // An entry that says it is elsewhere yet carries a path here is never opened as this computer's.
    { key: `computer:${MINI}:/srv/lab/r9/odd.md`, kind: "document", path: "/srv/lab/r9/odd.md", name: "odd.md", at: at(28), computer: MINI, computer_name: "Lab-Mini" },
  ],
  thread: [{ id: "r9", kind: "worker", at: at(30), session_id: "rw-9", name: "gate-9", state: "done", text: `R-9 Report in ${REMOTE_PATH}. L-9 closes it.` }],
};

/** Five done (folded) and one under way; the only file, on Lab-Mini, is the proof of the third done one. */
const FOLD_PATH = "/srv/lab/f1/FOLD-REPORT.md";
const folded = {
  work_id: "w-fold", revision: 4, title: "gate-fold", status: "done", created_at: at(0), updated_at: at(60),
  worker_sessions: [{ session_id: "rw-f1", name: "gate-f1", provider: "claude", state: "done", live: false, joined_at: at(1), ended_at: at(50), updated_at: at(50) }],
  progress: {
    stage: "moving", percent: 80,
    outcomes: [
      ...[1, 2, 3, 4, 5].map((n) => ({ id: `fd${n}`, text: `Fold step ${n} done`, weight: 1, state: "done", ...(n === 3 ? { proof: [`computer:${MINI}:${FOLD_PATH}`] } : {}) })),
      { id: "fo", text: "Fold step 6 still going", weight: 1, state: "doing" },
    ],
  },
  deliverables: [{ key: `computer:${MINI}:${FOLD_PATH}`, kind: "document", remote_path: FOLD_PATH, name: "FOLD-REPORT.md", at: at(50), computer: MINI, computer_name: "Lab-Mini" }],
  thread: [{ id: "rf", kind: "worker", at: at(50), session_id: "rw-f1", name: "gate-f1", state: "done", text: `R-F Wrote ${FOLD_PATH}. L-F closes it.` }],
};

const closed = [...SHAPES.map(([o, p], i) => work(i + 1, o, p)), retried, partial, elsewhere, folded];

async function reportsApp(replies?: Record<string, { type: string } & Record<string, unknown>>) {
  forgetProcessMemory();
  const brain = { workers: [], current_work: [], open_work: [] };
  const app = await open(APP, { host: phoneHost({ brain, closed_work: closed, replies }), storage: paired, platform: "android", network: expoTokenService });
  await app.waitFor("id:composer");
  return app;
}

async function openWork(app: Awaited<ReturnType<typeof reportsApp>>, workId: string) {
  await app.host.send("links.open", { url: `mewla://brain/work/${workId}` });
  await app.waitFor("id:work-detail");
  await app.waitFor("id:work-outcomes");
}

describe("A judged Work's report and files (computers round 3)", () => {
  test("each of the five real-shaped Works shows its checklist first, then its latest report and the file no outcome names", async () => {
    const app = await reportsApp();
    for (const [index, [outcomes, proofs]] of SHAPES.entries()) {
      const n = index + 1;
      await openWork(app, `w-r${n}`);
      await app.waitFor(`text:Outcome ${n}.1 holds`);
      await app.waitFor("id:work-report-section >> id:work-report");
      const texts = app.texts();
      // Checklist first: every outcome above the report.
      expect(texts.indexOf(`Outcome ${n}.${outcomes} holds`)).toBeLessThan(texts.indexOf("Latest report"));
      // The report in its Worker's words: its own marker and its last sentence, on this page; not the task's copy,
      // nor the progress line (those are Process).
      expect(texts.some((t) => t.startsWith(`R-${n} `) && t.endsWith(`L-${n} closes the report.`))).toBe(true);
      expect(texts.some((t) => t.includes(`T-${n}`))).toBe(false);
      expect(texts.some((t) => t.includes(`P-${n}`))).toBe(false);
      // The proof sits beside its outcome; the file no outcome names is one tap from the report.
      expect(app.count("id:work-proof-image")).toBe(proofs);
      expect(app.count("id:work-report-section >> id:work-deliverable-document")).toBe(1);
      expect(app.count("id:work-report-section >> id:work-deliverable-image")).toBe(0);
      expect(texts).toContain(`F-${n}-notes.md`);
      // Nothing claims it is less than it is: a whole report carries no note.
      expect(app.shows("id:work-report-note")).toBe(false);
      await app.back();
      await app.waitFor("id:composer");
    }
  }, 60_000);

  test("the report folds on the page and More opens that report in place, not the task", async () => {
    const app = await reportsApp();
    await openWork(app, "w-r3");
    await app.waitFor("id:work-report-section >> id:work-report");
    // The report card's own More: it reads Less once open, and the page is the same page.
    await app.press("id:work-report >> id:work-thread-more");
    await app.waitUntil(() => app.texts().includes("Less"));
    expect(app.shows("id:work-detail")).toBe(true);
    expect(app.count("id:work-report >> text:Less")).toBe(1);
  }, 20_000);

  test("a Work that changed Workers shows the newest report; the earlier attempt and why it failed open in place", async () => {
    const app = await reportsApp();
    await openWork(app, "w-retry");
    await app.waitFor("id:work-report");
    expect(app.texts()).toContain("R-A4 Gate green after the clock fix.");
    expect(app.texts().some((t) => t.includes("R-A6"))).toBe(false);
    expect(app.texts()).toContain("Earlier reports · 1");
    await app.press("id:work-earlier-reports");
    await app.waitFor("id:work-earlier-report");
    expect(app.texts()).toContain("R-A6 The lab computer went to sleep mid-run; nothing was checked.");
    expect(app.texts().some((t) => t.startsWith("Failed "))).toBe(true);
    // In place: the same Work page, its report still first.
    expect(app.shows("id:work-detail")).toBe(true);
    expect(app.count("id:work-report")).toBe(1);
    await app.press("id:work-earlier-reports");
    await app.waitUntil(() => app.count("id:work-earlier-report") === 0);
  }, 20_000);

  test("a report kept only as its first line, or clipped, says so and promises nothing more", async () => {
    const app = await reportsApp();
    await openWork(app, "w-part");
    await app.waitFor("id:work-report");
    // The newest is the clipped one.
    expect(app.texts()).toContain("Shown up to 3,000 characters.");
    await app.press("id:work-earlier-reports");
    await app.waitFor("id:work-earlier-report");
    expect(app.texts()).toContain("Only the first line of this report was kept.");
  }, 20_000);

  test("a file a Worker wrote on another computer opens from that computer by its id; one with no id kept is not read here", async () => {
    const app = await reportsApp({
      session_file_metadata: { type: "session_file_metadata", metadata: { name: "F-9-remote.md", path: REMOTE_PATH, relative_path: REMOTE_PATH, kind: "markdown", content_type: "text/markdown", size: 64, modified_at: at(30), generation: "g9", too_large: false, preview_limit_bytes: 50 * 1024 * 1024 } },
      session_file_text: { type: "session_file_text", text: { content: "# F-9 on Lab-Mini\n\nM-9 the remote file's own words.\n", bytes_read: 64, truncated: false, generation: "g9" } },
    });
    await openWork(app, "w-remote");
    await app.waitFor("id:work-report-section >> id:work-deliverable-document");
    // One file elsewhere that came with a path here is left out, not offered as this computer's.
    expect(app.count("id:work-report-section >> id:work-deliverable-document")).toBe(1);
    expect(app.texts().some((t) => t.includes("odd.md"))).toBe(false);
    // No picture of another computer is loaded to draw the list.
    expect(app.host.posts().some((p) => JSON.stringify(p).includes("/srv/lab/r9/shot.png") && JSON.stringify(p).includes("codex_asset"))).toBe(false);
    await app.press("id:work-report-section >> id:work-deliverable-document");
    await app.waitFor("text:M-9 the remote file's own words.");
    const asks = app.host.posts().map((p) => JSON.stringify(p)).filter((p) => p.includes("session_file_metadata"));
    expect(asks.length).toBeGreaterThan(0);
    expect(asks.every((p) => p.includes(MINI) && p.includes(REMOTE_PATH) && !p.includes("worker_id"))).toBe(true);
    await app.back();
    await app.waitFor("id:work-detail");
    // Kept with only a name: said, never read here or from a computer of that name.
    const before = app.host.posts().length;
    await app.press("id:work-report-section >> id:work-deliverable-image");
    await app.waitFor("text:This file is on Old-Mini");
    expect(app.host.posts().slice(before).some((p) => JSON.stringify(p).includes("shot.png"))).toBe(false);
  }, 20_000);

  test("the only file, the proof of a done outcome folded away, is with the report until Done opens, then beside its outcome; never twice", async () => {
    const app = await reportsApp({
      session_file_metadata: { type: "session_file_metadata", metadata: { name: "FOLD-REPORT.md", path: FOLD_PATH, relative_path: FOLD_PATH, kind: "markdown", content_type: "text/markdown", size: 40, modified_at: at(50), generation: "gf", too_large: false, preview_limit_bytes: 50 * 1024 * 1024 } },
      session_file_text: { type: "session_file_text", text: { content: "# Fold\n\nM-F the folded proof's own words.\n", bytes_read: 40, truncated: false, generation: "gf" } },
    });
    await openWork(app, "w-fold");
    await app.waitFor("id:work-done-fold");
    const chips = () => app.texts().filter((t) => t === "FOLD-REPORT.md").length;
    // Folded: its name and a way to it, under the report.
    await app.waitFor("id:work-report-section >> id:work-deliverable-document");
    expect(app.shows("text:Fold step 3 done")).toBe(false);
    expect(app.count("id:work-proof-document")).toBe(0);
    expect(chips()).toBe(1);
    // Opened: beside the outcome it proves, and gone from the report's row.
    await app.press("id:work-done-fold");
    await app.waitFor("text:Fold step 3 done");
    await app.waitFor("id:work-proof-document");
    expect(app.count("id:work-report-section >> id:work-deliverable-document")).toBe(0);
    expect(app.count("id:work-proof-document")).toBe(1);
    // Folded again: back with the report, still once.
    await app.press("id:work-done-fold");
    await app.waitFor("id:work-report-section >> id:work-deliverable-document");
    expect(app.count("id:work-proof-document")).toBe(0);
    expect(chips()).toBe(1);
    // It opens from Lab-Mini by its id, never here.
    await app.press("id:work-report-section >> id:work-deliverable-document");
    await app.waitFor("text:M-F the folded proof's own words.");
    const asks = app.host.posts().map((p) => JSON.stringify(p)).filter((p) => p.includes("session_file_metadata"));
    expect(asks.every((p) => p.includes(MINI) && p.includes(FOLD_PATH))).toBe(true);
  }, 20_000);
});
