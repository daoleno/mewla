import { describe, expect, open, test } from "nsh/test";
import { paired, phoneHost } from "../../testing/fixtures";

// A Work of Brain's Workers on a computer this phone reaches only through the one in use: its files read from that
// computer, and, when this phone is paired with it, the Worker's own conversation there. The whole app on a scripted
// computer whose answers a test can hold or fail (heldComputer.ts); every request goes through the app's own reply
// mapping. All names, ids and texts are invented.

const APP = "./HeldComputerApp.tsx";
const MIN = 60_000;
const ago = (m: number) => new Date(Date.now() - m * MIN).toISOString();
const KILN = "3".repeat(64);
type App = Awaited<ReturnType<typeof open>>;
type Post = { name: string; data: unknown };

interface Spec { id: string; name: string }
const SESSIONS: Spec[] = [
  { id: "rw-k-none", name: "kiln-scratch (rw-k-none)" },
  { id: "rw-k-bare", name: "kiln-bare (rw-k-bare)" },
];

function daemon(o: { extra?: Spec[]; works?: Record<string, unknown>[] } = {}) {
  return {
    brain: { chat_thread_id: "t-now", current_work: [] },
    closed_work: o.works ?? [],
    conversations: { "brain-host": [] },
    worker_sessions: [...(o.extra ?? []), ...SESSIONS].map((s, i) => ({
      id: s.id, name: s.name, status: "done", project: "samples", cwd: "/Users/tester/samples", command: "claude", provider: "claude", delegated: true,
      summary: "", last_output_lines: [], started_at: ago(200 + i), updated_at: ago(10 + i), computer: "Kiln-Mini", computer_id: KILN,
    })),
    computers: { open_requests: 0, remote_terminal: true, computers: [{ daemon_id: KILN, name: "Kiln-Mini", online: true, open_requests: 0, version: "0.4.76" }] },
  };
}

async function launch(storage: Record<string, string>, receiver: { at: string; daemon: Record<string, unknown> }) {
  const host = phoneHost(daemon()) as { params?: Record<string, unknown> };
  const app = await open(APP, { storage, host: { ...host, params: { ...host.params, receiver } } });
  await app.waitFor("id:home-cat", { timeout: 15_000 });
  return app;
}
async function hand(app: App, command: Record<string, unknown>) {
  await app.host.send("app.heldComputer", command);
  await app.wait(50);
}
const has = (app: App, text: string) => app.texts().some((t) => t.includes(text));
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

async function backTo(app: App, selector: string) {
  for (let i = 0; i < 4 && !app.shows(selector); i++) {
    await app.back();
    await app.wait(300);
  }
}

describe("A Worker of a computer this phone is paired with", () => {
  // That computer as its own scripted daemon (HeldComputerApp's receiver): it lists the Session under its own id, with
  // the id the first computer's Brain gave it as `lent_id`, and holds its conversation. Seen only when its words show.
  test("its Session here says where it is; Switch to switches to it and shows that Session's own conversation there", async () => {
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
    const app = await launch(storage, receiver);
    await app.host.send("links.open", { url: "mewla://sessions/rw-k-bare" });
    await app.waitFor("id:session-elsewhere-open", { timeout: 10_000 });
    const from = (app.host.posts() as Post[]).length;
    await app.press("id:session-elsewhere-open");
    await app.waitUntil(() => app.storage()["mewla:v1:current_server_id"] === "s2", { timeout: 8_000 });
    await app.waitUntil(() => has(app, "KB-THERE-3Q"), { timeout: 10_000 });
    const askedThere = framesSent(app, from).filter((f) => f.to === "receiver" && f.type === "codex_conversation_subscribe").map((f) => f.worker_id);
    expect({ decoy: has(app, "KO-DECOY-8Z"), elsewherePage: app.shows("id:session-elsewhere"), askedOwnId: askedThere.includes("kn-bare-own") })
      .toEqual({ decoy: false, elsewherePage: false, askedOwnId: true });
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
const fileSpec: Spec = { id: "rw-k-file", name: "kiln-files (rw-k-file)" };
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

describe("A Work's files written on another computer", () => {
  async function toFileWork(sign = false) {
    const host = phoneHost(daemon({ extra: [fileSpec], works: [fileWork()] })) as { params?: Record<string, unknown> };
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
    await app.host.send("links.open", { url: "mewla://brain/work/w-f" });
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
