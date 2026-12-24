import { describe, expect, open, test, type App } from "nsh/test";
import { answering, expoTokenService, framesOf, paired, pairedTwo, phoneHost, pressUntil, pressWhenEnabled, typeUntil } from "../testing/fixtures";
import { makeSessionKey } from "../../core/sessions/sessionKeys";

const APP = "../FakeDaemonApp.tsx";
const WEB = {
  "app.origin": () => "http://127.0.0.1:1",
  "links.initial": () => null,
  "web.initialPath": () => ({ path: "/", state: null }),
  "web.setLocation": () => null,
};
const session = (id: string, patch: Record<string, unknown> = {}) => ({ id, name: "", status: "done", cwd: "/home/me/mewla", command: "claude --permission-mode bypassPermissions", provider: "claude", updated_at: Date.now(), ...patch });

/**
 * `drawnHeader`: the phone-width web app, whose page header is the app's own laid-out row. NSH 0.5.1's
 * headless Android model lays a native header's items at the screen's origin, so a Session's title covers
 * ⋯ and the Git chip there (nsh-upstream-1111/DRAFT-headless-header-item-order.md); a test that presses a
 * header action runs here until NSH places them. Back to Android when it does.
 */
async function sessionsApp(daemon: Record<string, unknown>, options: { drawnHeader?: boolean } = {}) {
  const host = phoneHost({ brain: {}, ...daemon }, options.drawnHeader ? WEB : {});
  const app = await open(APP, options.drawnHeader
    ? { host, storage: paired, platform: "web", width: 390, height: 844 }
    : { host, storage: paired, platform: "android" });
  // The inbox link opens the tray; its last row is All Sessions, by folder.
  await app.host.send("links.open", { url: "mewla://sessions" });
  await app.waitFor("id:tray-all-sessions");
  await pressUntil(app, "id:tray-all-sessions", "id:sessions");
  return app;
}

/** A Session's saved composer draft (`mewla.draft.v1:<server>:agent:<id>`), or "". */
function sessionDraft(app: { storage(): Record<string, string> }, workerId: string): string {
  const entry = Object.entries(app.storage()).find(([key]) => key.startsWith("mewla.draft.v1:") && key.endsWith(`:agent:${workerId}`));
  return entry ? String((JSON.parse(entry[1]) as { v?: string }).v ?? "") : "";
}

describe("Sessions", () => {
  test("lists the computer's Sessions by folder, each folder's caption with its count; with two, a caption folds", async () => {
    const app = await sessionsApp({ worker_sessions: [session("a", { name: "release notes" }), session("b", { cwd: "/home/me/site", status: "running", provider: "codex", command: "codex" }), session("c", { needs_attention: true, status: "blocked" })] });
    await app.waitFor("text:release notes");
    expect(app.count("id:session-row")).toBe(3);
    expect(app.texts()).toContain("mewla");
    expect(app.texts()).toContain("site");
    // The first caption is the mewla folder's: folded, it keeps its count and its Session waiting on you.
    await app.press("id:section >> nth=0");
    await app.waitFor("text:2");
    expect(app.count("id:session-row")).toBe(1);
  }, 20_000);

  test("a tap that spans a Session's update still opens it: the update does not rebuild the row under the finger", async () => {
    const app = await sessionsApp({ worker_sessions: [session("a", { name: "release notes", status: "running" })] });
    await app.waitFor("text:release notes");
    await app.dragAndHold("id:session-row", { x: 0, y: 0 });
    await app.host.send("app.daemonPush", { type: "worker_session_updated", worker_session: session("a", { name: "release notes v2", status: "done" }) });
    // The update has reached the row while the finger is still down.
    await app.waitFor("text:release notes v2");
    await app.drop();
    await app.waitFor("id:session-menu");
  }, 20_000);

  test("one folder has its caption and count, and does not fold; with none, it offers New session", async () => {
    const one = await sessionsApp({ worker_sessions: [session("a", { name: "only" }), session("b", { name: "other" })] });
    await one.waitFor("text:only");
    expect(one.count("id:section")).toBe(1);
    expect(one.texts()).toContain("mewla");
    expect(one.texts()).toContain("2");
    expect(one.count("id:session-row")).toBe(2);
    const none = await sessionsApp({ worker_sessions: [] });
    await none.waitFor("text:No sessions yet");
    // The chosen pet, idle, above it.
    expect(none.shows("id:sessions-empty-cat")).toBe(true);
    expect(none.texts()).toContain("New session");
  }, 20_000);

  test("New session (the tray's +): a tile chooses the agent, the last folder is chosen, Start starts it and opens it", async () => {
    const app = await open(APP, { host: phoneHost({ brain: {}, worker_sessions: [session("a", { name: "first" })] }), storage: paired, platform: "android" });
    await app.host.send("links.open", { url: "mewla://sessions" });
    // An ended Session sits in Done, one row that opens in place.
    await app.waitFor("id:tray-done-toggle");
    await app.press("id:tray-done-toggle");
    await app.waitFor("text:first");
    await app.press("id:tray-new");
    await app.waitFor("id:preset-codex");
    // SPEC §11 New session sheet: Agent, Folder (recent projects by name, the path under it), Start; no raw path field.
    for (const text of ["Agent", "Folder", "mewla", "/home/me/mewla", "Other folder…", "Start"]) expect(app.texts()).toContain(text);
    await app.press("id:preset-codex");
    await app.wait(100);
    expect(framesOf(app.host.posts(), "create_session")).toHaveLength(0);
    await app.press("id:new-launch");
    // Its page: a new Session opens on its terminal, under the collapsed capsule.
    await app.waitFor("id:capsule-name");
    const create = framesOf(app.host.posts(), "create_session").at(-1)!;
    expect(create).toMatchObject({ cwd: "/home/me/mewla", command: "codex --dangerously-bypass-approvals-and-sandbox", name: "" });
    const active = framesOf(app.host.posts(), "set_active_worker").map((f) => f.worker_id);
    expect(active.at(-1)).toBe("w101");
  }, 20_000);

  test("the held first message shows as sending in the Session; a second message queues behind it and goes once the first went (SPEC §16.4 Sending)", async () => {
    const app = await open(APP, { host: phoneHost({ brain: {}, worker_sessions: [session("a", { name: "first" })] }), storage: paired, platform: "android" });
    await app.host.send("links.open", { url: "mewla://sessions" });
    // An ended Session sits in Done, one row that opens in place.
    await app.waitFor("id:tray-done-toggle");
    await app.press("id:tray-done-toggle");
    await app.waitFor("text:first");
    await app.press("id:tray-new");
    await app.waitFor("id:preset-claude");
    await app.press("id:preset-claude");
    await app.waitFor("id:new-task");
    await app.type("id:new-task", "Fix the flaky checkout test");
    await app.press("id:new-launch");
    await app.waitUntil(() => framesOf(app.host.posts(), "create_session").length > 0, { timeout: 5_000 });
    const create = framesOf(app.host.posts(), "create_session").at(-1)!;
    // The Task goes with create_session; the computer holds it.
    expect(create).toMatchObject({ text: "Fix the flaky checkout test" });
    await app.waitFor("id:capsule-name", { timeout: 10_000 });
    const workerId = String(framesOf(app.host.posts(), "set_active_worker").map((f) => f.worker_id).at(-1));
    // Held: not in the Session's draft, so a second message cannot go before it.
    expect(sessionDraft(app, workerId)).toBe("");
    // The computer names its agent (the fake's new Session has none), so the Session shows its chat.
    await app.host.send("app.daemonPush", { type: "worker_session_updated", worker_session: { id: workerId, name: "", status: "running", cwd: "/home/me/mewla", command: "claude", provider: "claude", updated_at: Date.now() } });
    await app.waitFor("id:session-chat", { timeout: 10_000 });
    // In the thread as the first message, sending.
    await app.waitFor("text:Fix the flaky checkout test");
    expect(app.shows("id:user-message")).toBe(true);
    // The composer stays usable; what the person sends waits behind the held message.
    await typeUntil(app, "id:composer", "and run it twice", "id:send");
    await pressWhenEnabled(app, "id:send");
    await app.waitFor("text:and run it twice");
    await app.wait(500);
    expect(framesOf(app.host.posts(), "send_input")).toHaveLength(0);
    // The agent took the first: the second goes, and the first is never sent from the phone.
    await app.host.send("app.daemonPush", { type: "session_first_message", worker_id: workerId, request_id: create.request_id, outcome: "sent" });
    await app.waitUntil(() => framesOf(app.host.posts(), "send_input").length === 1, { timeout: 5_000 });
    expect(framesOf(app.host.posts(), "send_input")[0]).toMatchObject({ worker_id: workerId, text: "and run it twice" });
    expect(sessionDraft(app, workerId)).toBe("");
  }, 25_000);

  test("a held first message that did not go leaves the thread and is the draft again; what queued behind it goes", async () => {
    const app = await open(APP, { host: phoneHost({ brain: {}, worker_sessions: [session("a", { name: "first" })] }), storage: paired, platform: "android" });
    await app.host.send("links.open", { url: "mewla://sessions" });
    // An ended Session sits in Done, one row that opens in place.
    await app.waitFor("id:tray-done-toggle");
    await app.press("id:tray-done-toggle");
    await app.waitFor("text:first");
    await app.press("id:tray-new");
    await app.waitFor("id:preset-claude");
    await app.press("id:preset-claude");
    await app.waitFor("id:new-task");
    await app.type("id:new-task", "Fix the flaky checkout test");
    await app.press("id:new-launch");
    await app.waitUntil(() => framesOf(app.host.posts(), "create_session").length > 0, { timeout: 5_000 });
    const create = framesOf(app.host.posts(), "create_session").at(-1)!;
    await app.waitFor("id:capsule-name", { timeout: 10_000 });
    const workerId = String(framesOf(app.host.posts(), "set_active_worker").map((f) => f.worker_id).at(-1));
    // The computer names its agent (the fake's new Session has none), so the Session shows its chat.
    await app.host.send("app.daemonPush", { type: "worker_session_updated", worker_session: { id: workerId, name: "", status: "running", cwd: "/home/me/mewla", command: "claude", provider: "claude", updated_at: Date.now() } });
    await app.waitFor("id:session-chat", { timeout: 10_000 });
    await app.waitFor("text:Fix the flaky checkout test");
    await typeUntil(app, "id:composer", "and run it twice", "id:send");
    await pressWhenEnabled(app, "id:send");
    await app.waitFor("text:and run it twice");
    await app.host.send("app.daemonPush", { type: "session_first_message", worker_id: workerId, request_id: create.request_id, outcome: "not_sent", text: "Fix the flaky checkout test" });
    await app.waitUntil(() => sessionDraft(app, workerId) === "Fix the flaky checkout test", { timeout: 3_000 });
    await app.waitUntil(() => framesOf(app.host.posts(), "send_input").length === 1, { timeout: 5_000 });
    expect(framesOf(app.host.posts(), "send_input")[0]).toMatchObject({ text: "and run it twice" });
    expect(app.count("id:user-message")).toBe(1);
  }, 25_000);

  test("New session's custom command: a Soft group, no uppercase labels; Start launches the typed command", async () => {
    const app = await open(APP, { host: phoneHost({ brain: {}, worker_sessions: [session("a", { name: "first" })] }), storage: paired, platform: "android" });
    await app.host.send("links.open", { url: "mewla://sessions" });
    // An ended Session sits in Done, one row that opens in place.
    await app.waitFor("id:tray-done-toggle");
    await app.press("id:tray-done-toggle");
    await app.waitFor("text:first");
    await app.press("id:tray-new");
    await app.waitFor("id:preset-codex");
    expect(app.texts()).toContain("Folder");
    expect(app.texts().some((text) => text === "WORKING DIRECTORY" || text === "Advanced")).toBe(false);
    await app.press("id:new-advanced");
    await app.waitFor("id:new-command");
    await app.type("id:new-command", "htop");
    await app.press("id:new-launch");
    await app.waitFor("id:capsule-name");
    expect(framesOf(app.host.posts(), "create_session").at(-1)).toMatchObject({ command: "htop" });
  }, 20_000);

  test("the tray menu's Services lists ports by project; a port's page opens its terminal and shares it after asking", async () => {
    const web = { id: "svc-1", generation: "g1", worker_id: "a", worker_name: "dev server", project: "mewla", cwd: "/home/me/mewla", process: "vite", pid: 9, port: 5173, protocol: "tcp", binds: ["0.0.0.0"], urls: [{ label: "LAN", url: "http://192.0.2.10:5173", address: "192.0.2.10:5173", kind: "lan" }], local_only: false, source: "session" };
    const app = await sessionsApp({
      worker_sessions: [session("a", { name: "dev server" })],
      replies: {
        list_session_services: { type: "session_service_list", services: [web], interfaces: [] },
        service_tunnel: { type: "service_tunnel", service_id: "svc-1", tunnel: { status: "running", url: "https://quiet-cat.trycloudflare.com", generation: "g1" } },
      },
    });
    await app.waitFor("text:dev server");
    app.onDialog((dialog) => (dialog.buttons.includes("Services") ? "Services" : dialog.buttons.includes("Start tunnel") ? "Start tunnel" : null));
    await app.host.send("links.open", { url: "mewla://sessions" });
    await app.waitFor("id:tray-menu");
    await answering(app, () => app.press("id:tray-menu"));
    await app.waitFor("id:service-row");
    expect(app.texts()).toContain("5173");
    expect(app.texts()).toContain("1 port");
    await app.press("id:service-row");
    await app.waitFor("id:service-terminal");
    expect(app.texts()).toContain("192.0.2.10:5173");
    await answering(app, () => app.press("id:tunnel-toggle"));
    await app.waitFor("id:tunnel-copy");
    expect(framesOf(app.host.posts(), "service_tunnel").at(-1)).toMatchObject({ service_id: "svc-1", service_generation: "g1", tunnel_action: "start" });
    expect(app.texts()).toContain("Stop public tunnel");
    await app.press("id:service-terminal");
    await app.waitFor("id:session-menu");
    expect(framesOf(app.host.posts(), "set_active_worker").at(-1)?.worker_id).toBe("a");
  }, 20_000);

  // NSH 0.5.0 crashed (SIGSEGV) on a page torn down under an open sheet, so the switch waited 400 ms for sheets to
  // close; 0.5.1 does not (longbridge/nsh#1643), and the switch is at once.
  test("a switch of computer closes an open sheet and switches at once", async () => {
    const servers = JSON.parse(paired["mewla:v3:servers"]);
    const storage = { ...paired, "mewla:v3:servers": JSON.stringify([...servers, { ...servers[0], id: "s2", name: "Lab", daemonId: "c".repeat(64) }]) };
    const app = await open(APP, { host: phoneHost({ brain: {}, worker_sessions: [session("a", { name: "dev server" })] }), storage, platform: "android" });
    await app.host.send("links.open", { url: "mewla://sessions" });
    // An ended Session sits in Done, one row that opens in place.
    await app.waitFor("id:tray-done-toggle");
    await app.press("id:tray-done-toggle");
    await app.waitFor("text:dev server");
    app.onDialog((dialog) => (dialog.buttons.includes("Services") ? "Services" : dialog.buttons.includes("Cancel") ? "Cancel" : null));
    // The menu offers Services once the computer is connected; a slow runner may get there after the list shows.
    for (let tries = 0; !app.shows("id:services-sheet") && tries < 5; tries += 1) {
      await app.press("id:tray-menu");
      await app.waitFor("id:services-sheet", { timeout: 2_000 }).catch(() => {});
    }
    expect(app.shows("id:services-sheet")).toBe(true);
    await app.host.send("links.open", { url: "mewla://sessions?serverId=s2" });
    await app.waitUntil(() => app.storage()["mewla:v1:current_server_id"] === "s2" && !app.shows("id:services-sheet"));
    await app.wait(500);
    expect(app.shows("id:services-sheet")).toBe(false);
  }, 20_000);

  test("a long press selects; Terminate asks, then ends them and they leave the list", async () => {
    const app = await sessionsApp({ worker_sessions: [session("a", { name: "one" }), session("b", { name: "two" })] });
    await app.waitFor("text:one");
    await app.longPress("text:one");
    await app.waitFor("text:1 selected");
    await app.waitFor("text:two", { timeout: 10_000 });
    await app.press("text:two");
    await app.waitFor("text:2 selected");
    app.onDialog(() => "Terminate");
    await answering(app, () => app.press("id:selection-terminate"));
    await app.waitFor("text:No sessions yet");
    expect(framesOf(app.host.posts(), "kill_worker").map((f) => f.worker_id).sort()).toEqual(["a", "b"]);
    expect(app.dialogs()[0]).toMatchObject({ title: "Terminate 2 sessions?" });
  }, 20_000);
  test("Back while selecting ends selecting and stays on Sessions (parity #26)", async () => {
    const app = await sessionsApp({ worker_sessions: [session("a", { name: "one" }), session("b", { name: "two" })] });
    await app.waitFor("text:one");
    await app.longPress("text:one");
    await app.waitFor("text:1 selected");
    await app.back();
    await app.waitUntil(() => !app.shows("text:1 selected"));
    expect(app.count("id:session-row")).toBe(2);
    expect(app.shows("id:selection-terminate")).toBe(false);
  }, 20_000);

  test("a row names itself to a screen reader: title and state (parity #10)", async () => {
    const app = await sessionsApp({ worker_sessions: [session("a", { name: "release notes", status: "running" })] });
    await app.waitFor("text:release notes");
    expect(app.count("label:release notes, Running, Claude Code · mewla")).toBe(1);
  }, 20_000);

  test("a row says what its Session does in words, never its terminal; running, a live dot and how long", async () => {
    const pasted = '"$MEWLA_WORKER_PROGRESS_CMD" worker progress --turn-id t1 --status running';
    const footer = "⏸ manual mode on · ? for shortcuts";
    const app = await sessionsApp({ worker_sessions: [
      session("a", { name: "pasted", status: "running", delegated: true, running_since: Date.now() - 12 * 60_000, summary: pasted, last_output_lines: [pasted] }),
      session("b", { name: "quiet one", status: "unknown", summary: footer, last_output_lines: [footer] }),
      session("c", { name: "reporter", status: "running", phase: "working", summary: "Rerunning the suite", running_since: Date.now() - 4 * 60_000 }),
    ] });
    await app.waitFor("text:reporter");
    // Nothing reported: the agent and project, never the bare "Working" or "Idle".
    expect(app.texts().filter((t) => t === "Claude Code · mewla").length).toBe(2);
    expect(app.texts()).not.toContain("Working");
    expect(app.texts()).toContain("Rerunning the suite");
    expect(app.texts()).toContain("12m");
    expect(app.texts()).toContain("4m");
    expect(app.count("id:row-live")).toBe(2);
    expect(app.texts()).not.toContain("live");
    expect(app.texts().some((t) => t.includes("MEWLA_WORKER_PROGRESS") || t.includes("manual mode"))).toBe(false);
  }, 20_000);
});

/** Puts the focus in the composer as a tap does, with nothing typed. */
async function focusComposer(app: App): Promise<void> {
  await app.compose("id:composer", "a");
  await app.compose("id:composer", "");
}

describe("a Session", () => {
  const transcript = [
    { id: "u1", seq: 1, kind: "user_message", timestamp: "2026-11-11T07:00:00.000Z", body: "Delete the build folder" },
    { id: "a1", seq: 2, kind: "assistant_message", timestamp: "2026-11-11T07:00:05.000Z", body: "I need your **permission** to run `rm -rf build`." },
  ];
  const blocked = session("w9", {
    name: "cleanup", status: "blocked", process_id: 42, started_at: 1_700_000_000_000,
    prompt: { id: "p-1", kind: "permission", provider: "claude", title: "Run this command?", request: "rm -rf build", options: [{ number: 1, label: "Yes", selected: true }, { number: 2, label: "No" }] },
  });

  test("shows its chat, and the prompt open in its terminal as a request card in its thread the person can answer", async () => {
    const app = await sessionsApp({ worker_sessions: [blocked], conversations: { w9: transcript } });
    await app.waitFor("text:cleanup");
    await app.waitFor("text:cleanup", { timeout: 10_000 });
    await app.press("text:cleanup");
    await app.waitFor("id:request-card");
    // The terminal's permission menu: what it runs, then No and Yes (the default).
    expect(app.texts()).toContain("Approve");
    await app.press("id:request-show-command");
    expect(app.texts()).toContain("rm -rf build");
    expect(app.texts()).toContain("Delete the build folder");
    await app.wait(500);
    // Blocked, the capsule's mark has the red dot; answered, it goes.
    expect(app.shows("id:capsule-needs-you")).toBe(true);
    await app.press("id:prompt-option-2");
    await app.waitUntil(() => !app.shows("id:capsule-needs-you"));
    expect(framesOf(app.host.posts(), "answer_prompt").at(-1)).toMatchObject({ worker_id: "w9", prompt_answer: { prompt_id: "p-1", number: 2 } });
    await app.waitFor("id:request-sealed");
    expect(app.shows("id:request-card")).toBe(false);
  }, 20_000);

  test("the menu switches to the terminal and renames it on this phone", async () => {
    const app = await sessionsApp({ worker_sessions: [session("w1", { name: "notes", status: "done" })], conversations: { w1: transcript } }, { drawnHeader: true });
    await app.waitFor("text:notes", { timeout: 10_000 });
    await app.press("text:notes");
    await app.waitFor("id:session-chat");
    app.onDialog((dialog) => (dialog.buttons.includes("Rename") ? "Rename" : null));
    await answering(app, () => app.press("id:session-menu"));
    await app.waitFor("id:rename-input");
    await app.type("id:rename-input", "Scratchpad");
    await app.press("id:rename-save");
    await app.waitFor("text:Scratchpad");
    await app.back();
    await app.waitFor("text:Scratchpad");
  }, 20_000);

  test("a failed Session's menu still terminates after asking: failed is no proof its program ended (Close is the ended notice's)", async () => {
    const app = await sessionsApp({ worker_sessions: [session("w1", { name: "crashed", status: "failed", summary: "Ended unexpectedly (exit code 1)" })], conversations: { w1: transcript } }, { drawnHeader: true });
    await app.waitFor("text:crashed", { timeout: 10_000 });
    await app.press("text:crashed");
    await app.waitFor("id:session-chat");
    let items: string[] = [];
    app.onDialog((dialog) => {
      if (dialog.buttons.includes("Rename")) items = dialog.buttons;
      return dialog.buttons.includes("Terminate") ? "Terminate" : null;
    });
    await answering(app, () => app.press("id:session-menu"));
    await app.waitUntil(() => framesOf(app.host.posts(), "kill_worker").length > 0);
    expect(items).toContain("Terminate");
    expect(items).not.toContain("Close");
    expect(app.dialogs().some((d) => d.title === "Terminate this session?")).toBe(true);
    expect(framesOf(app.host.posts(), "kill_worker").map((f) => f.worker_id)).toEqual(["w1"]);
  }, 20_000);

  test("a DSH Session's permission request is reviewed and allowed once", async () => {
    const dshSession = session("w5", { name: "dsh run", status: "running", provider: "dsh", command: "dsh", process_id: 77, started_at: 1_700_000_000_000, capabilities: { structured_events: true } });
    const app = await sessionsApp({
      worker_sessions: [dshSession],
      conversations: { w5: { source: "dsh_session_jsonl", events: [] } },
      dsh: { epoch: "e1", items: [{ rpcId: "r1", payload: { type: "approval/requested", sessionId: "s", toolName: "Bash", reason: "Run `make deploy`" } }] },
    });
    await app.waitFor("text:dsh run", { timeout: 10_000 });
    await app.press("text:dsh run");
    await app.waitFor("id:dsh-banner");
    expect(app.texts()).toContain("Permission requested");
    await app.press("id:dsh-review");
    await app.waitFor("id:dsh-allow");
    await app.press("id:dsh-allow");
    await app.waitFor("id:dsh-banner", { state: "gone" });
    const answers = framesOf(app.host.posts(), "dsh_interaction").filter((f) => f.dsh_answer);
    expect(answers.at(-1)).toMatchObject({ worker_id: "w5", process_id: 77, dsh_answer: { epoch: "e1", rpcId: "r1", outcome: "allowed-once" } });
  }, 20_000);

  test("a Codex Session's /status is sent as typed, and its model chip opens Model & Effort", async () => {
    const codex = session("w3", { name: "codex run", status: "done", provider: "codex", command: "codex", capabilities: { structured_events: true, model_profile_managed: true, model_profile_active_switch: true } });
    const runtime = { session_id: "w3", client: "codex", connection_id: "c1", connection_name: "OpenAI", model_id: "gpt-6", reasoning_efforts: ["low", "high"], credential_ready: true, hot_switchable: true };
    const app = await sessionsApp({
      worker_sessions: [codex],
      conversations: { w3: [] },
      replies: {
        get_thread_runtime: { type: "thread_runtime", runtime },
        list_providers: { type: "providers", revision: 1, connections: [{ id: "c1", name: "OpenAI", clients: ["codex"], credential_ready: true, advanced: false }], defaults: { codex: { connection_id: "c1" } }, presets: [], models: { c1: [{ id: "gpt-6", available: true, source: "catalog" }] } },
      },
    });
    await app.waitFor("text:codex run", { timeout: 10_000 });
    await app.press("text:codex run");
    await app.waitFor("id:composer");
    await focusComposer(app);
    await app.waitFor("id:model-chip");
    expect(app.texts()).toContain("gpt-6");
    await typeUntil(app, "id:composer", "/status", "id:send");
    await pressWhenEnabled(app, "id:send");
    await app.waitUntil(() => framesOf(app.host.posts(), "send_input").length === 1);
    expect(framesOf(app.host.posts(), "send_input")[0]).toMatchObject({ worker_id: "w3", text: "/status" });
    expect(framesOf(app.host.posts(), "codex_slash_commands")).toHaveLength(0);
    expect(framesOf(app.host.posts(), "codex_status")).toHaveLength(0);
    await focusComposer(app);
    await app.press("id:model-chip");
    await app.waitFor("id:model-row-gpt-6");
  }, 20_000);

  test("a Session on its agent's own sign-in shows its model by the agent's name and lists the agent's models", async () => {
    const pi = session("w6", { name: "pi run", status: "done", provider: "pi", command: "pi", capabilities: { structured_events: true, model_profile_managed: true, model_profile_active_switch: true } });
    const runtime = {
      session_id: "w6", client: "pi", connection_id: "pi", connection_name: "Pi", model_id: "go/deepseek-flash", reasoning_effort: "high",
      reasoning_efforts: ["minimal", "high"], credential_ready: true, hot_switchable: true,
      native_models: [
        { id: "go/deepseek-flash", display_name: "DeepSeek Flash", available: true, source: "pi_native", reasoning_efforts: ["minimal", "high"] },
        { id: "go/kimi", display_name: "Kimi", available: true, source: "pi_native", reasoning_efforts: [] },
      ],
    };
    const app = await sessionsApp({ worker_sessions: [pi], conversations: { w6: [] }, replies: { get_thread_runtime: { type: "thread_runtime", runtime } } });
    await app.waitFor("text:pi run", { timeout: 10_000 });
    await app.press("text:pi run");
    await app.waitFor("id:composer");
    // At rest the composer shows no model; it shows beside Send once the field is focused.
    await app.wait(800);
    expect(app.count("id:model-chip")).toBe(0);
    expect(app.count("id:composer-tools")).toBe(0);
    await focusComposer(app);
    await app.waitFor("id:composer-tools");
    await app.waitFor("id:model-chip");
    expect(app.texts()).toContain("DeepSeek Flash");
    await app.press("id:model-chip");
    await app.waitFor("id:model-row-go/kimi");
    expect(framesOf(app.host.posts(), "list_providers")).toHaveLength(0);
  }, 20_000);

  test("a Session whose agent gives no model list shows no model control, focused or not", async () => {
    const grok = session("w7", { name: "grok run", status: "done", provider: "grok", command: "grok", capabilities: { structured_events: true, model_profile_managed: true, model_profile_active_switch: true } });
    const app = await sessionsApp({ worker_sessions: [grok], conversations: { w7: [] }, replies: { get_thread_runtime: { type: "error", code: "binding_not_found", message: "Grok: not signed in." } } });
    await app.waitFor("text:grok run", { timeout: 10_000 });
    await app.press("text:grok run");
    await app.waitFor("id:composer");
    await focusComposer(app);
    await app.wait(800);
    expect(app.count("id:model-chip")).toBe(0);
    expect(app.count("id:composer-tools")).toBe(0);
  }, 20_000);

  test("a Calendar run's Session is titled by its run, says where it came from, and opens its Work", async () => {
    const startedAt = Date.parse("2026-07-17T03:00:30Z");
    const work = {
      id: "wf-1", project: "calendar", path: "calendar/wf-1.md", title: "Daily digest", mtime: "2026-07-17T03:01:00Z", body: "# Daily digest\n\nRead the three papers.\n",
      frontmatter: { id: "wf-1", kind: "calendar_action", created: "2026-07-17T03:00:00Z", worker_session: "w4", extra: { calendar_item_id: "c1", calendar_run_id: "r1" } },
    };
    const calendarItem = { id: "c1", title: "Paper digest", kind: "scheduled_action", status: "scheduled", timezone: "UTC", due_at: "2026-07-18T03:00:00Z", runs: [{ id: "r1", status: "running", scheduled_for: "2026-07-17T03:00:00Z", work_id: "wf-1" }] };
    const app = await sessionsApp({ worker_sessions: [session("w4", { started_at: startedAt })], conversations: { w4: [] }, work_items: [work], calendar_items: [calendarItem] }, { drawnHeader: true });
    // The run's label comes before the Work's title, as in v0.3.1.
    await app.waitFor("text:Paper digest · Jul 17");
    // Its tile is its agent's logo (no badge): the run's title and the screen reader say it came from Calendar.
    expect(app.count("id:session-row")).toBe(1);
    await app.press("id:session-row");
    // Its title is the run; the second line is where it runs and what it does, not the title again.
    await app.waitFor("id:session-state");
    expect(app.count("text:Paper digest · Jul 17")).toBe(1);
    app.onDialog((dialog) => (dialog.buttons.includes("Open its Work") ? "Open its Work" : null));
    await answering(app, () => app.press("id:session-menu"));
    await app.waitFor("id:work-file-page");
    expect(app.texts()).toContain("Read the three papers.");
  }, 20_000);

  test("a Calendar run's capsule says the run once; one button shows the other view", async () => {
    const startedAt = Date.parse("2026-11-13T00:30:00Z");
    const work = {
      id: "wf-2", project: "calendar", path: "calendar/wf-2.md", title: "Daily Hacker News Briefing", mtime: "2026-11-13T00:31:00Z", body: "# Daily Hacker News Briefing\n",
      frontmatter: { id: "wf-2", kind: "calendar_action", created: "2026-11-13T00:30:00Z", worker_session: "w5", extra: { calendar_item_id: "c2", calendar_run_id: "r2" } },
    };
    const calendarItem = { id: "c2", title: "Daily Hacker News Briefing", kind: "scheduled_action", status: "scheduled", timezone: "UTC", due_at: "2026-11-14T00:30:00Z", runs: [{ id: "r2", status: "running", scheduled_for: "2026-11-13T00:30:00Z", work_id: "wf-2" }] };
    const app = await sessionsApp({ worker_sessions: [session("w5", { started_at: startedAt, cwd: "/home/me/briefings" })], conversations: { w5: [] }, work_items: [work], calendar_items: [calendarItem] });
    await app.setViewport(363, 780);
    await app.waitFor("text:Daily Hacker News Briefing · Nov 13");
    await app.press("id:session-row");
    await app.waitFor("id:session-status");
    // On the phone the capsule says the run once (two lines, ending in "…" before the controls), nothing else.
    expect(app.count("text:Daily Hacker News Briefing · Nov 13")).toBe(1);
    expect(app.shows("id:session-menu")).toBe(true);
    // In the chat the button shows the terminal; pressed, the chat.
    await app.waitFor("id:session-chat");
    await app.waitFor("label:Show terminal");
    await app.press("id:session-mode");
    await app.waitUntil(() => !app.shows("id:session-chat"));
    // On the terminal the capsule is collapsed: a tap on the name brings the button back, showing the chat.
    await app.waitFor("id:capsule-collapsed");
    await app.press("id:capsule-name");
    await app.waitFor("label:Show chat");
    await app.press("id:session-mode");
    await app.waitFor("id:session-chat");
  }, 20_000);

  test("Brain's terminal says what its host runs, with a Session's controls: the view button goes back to Brain's chat", async () => {
    // The computer names host_worker's provider only once it sees the host's pane: until then, the executor Brain hosts on.
    const executor = { id: "claude", name: "claude", provider: "claude", capabilities: { interactive_tty: true, structured_events: true } };
    const brain = { chat_thread_id: "t1", host_executor: executor, host_worker: { id: "brain-host", name: "Brain", status: "running", cwd: "/home/me/brain", command: "claude" } };
    const tree = { type: "brain_workspace_tree", workspace_tree: { workspace: "/home/me/brain", path: "", entries: [{ name: "current.md", path: "current.md", kind: "file" }] } };
    const app = await open(APP, { host: phoneHost({ brain, conversations: { "brain-host": [] }, replies: { brain_workspace_tree: tree } }, WEB), storage: paired, platform: "web", width: 390, height: 844 });
    const openTerminal = async () => {
      await app.waitFor("id:brain-menu");
      await pressUntil(app, "id:brain-menu", "id:brain-menu-terminal");
      await pressUntil(app, "id:brain-menu-terminal", "id:session-status");
    };
    await openTerminal();
    expect(app.texts()).toContain("Claude Code · workspace");
    expect(app.texts()).not.toContain("Shell terminal · workspace");
    // The view button shows the other view, Brain's chat, which is home's.
    await app.press("label:Show chat");
    await app.waitFor("id:session-status", { state: "gone" });
    await openTerminal();
    // ⋯ has what Brain's menu does there, only what can act now (no executor to switch to, no switchable model here):
    // not a Session's Rename, Terminate, Changes or New Terminal.
    app.onDialog((dialog) => (dialog.buttons.includes("Browse workspace") ? "Browse workspace" : null));
    await answering(app, () => app.press("id:session-menu"));
    const items = app.dialogs().at(-1)!.buttons;
    expect(items).toContain("Browse workspace");
    for (const not of ["Rename", "Terminate", "Changes", "New Terminal", "Switch executor", "Model & Effort"]) expect(items).not.toContain(not);
    await app.waitFor("text:current.md");
  }, 20_000);

  test("a chat it cannot read says why and opens the terminal; a ready one says where it runs", async () => {
    const app = await sessionsApp({
      worker_sessions: [session("w6", { name: "broken" }), session("w8", { name: "fresh", cwd: "/home/me/code/mewla" })],
      conversations: { w6: { available: false, reason: "transcript_malformed", events: [] }, w8: [] },
    });
    await app.waitFor("text:broken", { timeout: 10_000 });
    await app.press("text:broken");
    await app.waitFor("id:chat-open-terminal");
    expect(app.texts()).toContain("Chat could not read this session transcript. Open the terminal view.");
    await app.press("id:chat-open-terminal");
    await app.waitFor("id:chat-open-terminal", { state: "gone" });
    await app.back();
    await app.waitFor("text:fresh", { timeout: 10_000 });
    await app.press("text:fresh");
    await app.waitFor("text:Ready");
    expect(app.texts()).toContain("…/code/mewla");
  }, 20_000);

  test("a mewla://sessions/<id> link (a notification, Work, Calendar) opens that Session", async () => {
    const app = await sessionsApp({ worker_sessions: [session("w7", { name: "linked" })], conversations: { w7: [] } });
    await app.waitFor("text:linked");
    await app.host.send("links.open", { url: "mewla://brain" });
    await app.host.send("links.open", { url: "mewla://sessions/w7" });
    await app.waitFor("id:session-menu");
    expect(framesOf(app.host.posts(), "set_active_worker").at(-1)?.worker_id).toBe("w7");
  }, 20_000);

  test("a Session's Git button, beside the view button, opens Git review of its folder; ⋯ no longer lists it", async () => {
    const files = [{ path: "app.ts", staged: false, unstaged: true, untracked: false, additions: 3, deletions: 1 }, { path: "notes.md", staged: false, unstaged: false, untracked: true, additions: 0, deletions: 0 }];
    const status = { available: true, repo_root: "/home/me/mewla", repo_name: "mewla", branch: "main", has_commits: true, clean: false, file_count: 2, staged_file_count: 0, unstaged_file_count: 1, untracked_file_count: 1, additions: 3, deletions: 1, files };
    const app = await sessionsApp({ worker_sessions: [session("w5", { name: "repo work" })], conversations: { w5: [] }, replies: { git_diff_status: { type: "git_diff_status", status } } }, { drawnHeader: true });
    await app.waitFor("text:repo work", { timeout: 10_000 });
    await app.press("text:repo work");
    await app.waitFor("id:session-git");
    expect(framesOf(app.host.posts(), "git_diff_status").at(-1)).toMatchObject({ target_id: "w5", cwd: "/home/me/mewla" });
    app.onDialog((dialog) => (dialog.buttons.includes("Rename") ? "Cancel" : null));
    await answering(app, () => app.press("id:session-menu"));
    expect(app.dialogs().at(-1)!.buttons).not.toContain("Changes");
    await app.press("id:session-git");
    await app.waitFor("id:git-page");
  }, 20_000);

  test("+ › Files uploads a picked file and the message carries where the computer keeps it", async () => {
    const app = await open(APP, {
      host: phoneHost({ brain: {}, worker_sessions: [session("w6", { name: "attach" })], conversations: { w6: [] } }, {
        "files.pick": () => [{ uri: "content://picker/plan.pdf", name: "plan.pdf", mimeType: "application/pdf", size: 2048 }],
        "files.upload": () => Promise.resolve().then(() => ({ status: 200, body: JSON.stringify({ path: "/state/uploads/plan.pdf", name: "plan.pdf" }) })),
        "files.cancel": () => null,
      }),
      storage: paired,
      platform: "android",
    });
    await app.host.send("links.open", { url: "mewla://sessions/w6" });
    await app.waitFor("id:composer");
    // Under a full suite's load a press or the first keys after a sheet closes can be lost: each step waits for what it does.
    await pressUntil(app, "id:composer-plus", "id:attach-files");
    await pressUntil(app, "id:attach-files", "id:attachment-state-ready");
    await typeUntil(app, "id:composer", "Read this", "id:send");
    await pressWhenEnabled(app, "id:send");
    await app.waitUntil(() => framesOf(app.host.posts(), "send_input").length === 1);
    expect(framesOf(app.host.posts(), "send_input")[0]).toMatchObject({ worker_id: "w6", text: "Read this", attachments: [{ name: "plan.pdf", path: "/state/uploads/plan.pdf", content_type: "application/pdf" }] });
    await app.waitFor("id:attachment-state-ready", { state: "gone" });
  }, 20_000);

  test("in a browser, a file dropped on a Session's chat is a chip and goes with the message", async () => {
    const app = await open(APP, {
      host: phoneHost({ brain: {}, worker_sessions: [session("w6", { name: "attach" })], conversations: { w6: [] } }, {
        "files.upload": () => Promise.resolve().then(() => ({ status: 200, body: JSON.stringify({ path: "/state/uploads/shot.png", name: "shot.png" }) })),
        "files.cancel": () => null,
        "files.thumbnail": () => null,
      }),
      storage: paired,
      platform: "web",
    });
    await app.host.send("links.open", { url: "mewla://sessions/w6" });
    await app.waitFor("id:composer");
    await app.host.send("files.dragOver", { target: "file-drop-session-w6" });
    await app.waitFor("text:Drop to attach");
    await app.host.send("files.dropped", { target: "file-drop-session-w6", files: [{ uri: "web-file:1", name: "shot.png", mimeType: "image/png", size: 2048 }] });
    await app.waitFor("id:attachment-state-ready");
    await typeUntil(app, "id:composer", "Look", "id:send");
    await pressWhenEnabled(app, "id:send");
    await app.waitUntil(() => framesOf(app.host.posts(), "send_input").length === 1 || framesOf(app.host.calls(), "send_input").length === 1);
    const sent = [...framesOf(app.host.posts(), "send_input"), ...framesOf(app.host.calls(), "send_input")][0];
    expect(sent).toMatchObject({ worker_id: "w6", text: "Look", attachments: [{ name: "shot.png", path: "/state/uploads/shot.png" }] });
  }, 20_000);

  test("a reply's image on the computer is read through the Session and shown", async () => {
    const reply = [{ id: "a1", seq: 1, kind: "assistant_message", timestamp: new Date().toISOString(), body: "Here is the chart:\n\n![chart](out/chart.png)" }];
    const png = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==";
    const app = await sessionsApp({ worker_sessions: [session("w8", { name: "charts" })], conversations: { w8: reply }, replies: { codex_asset: { type: "codex_asset", path: "/home/me/mewla/out/chart.png", content_type: "image/png", data_url: png } } });
    await app.waitFor("text:charts", { timeout: 10_000 });
    await app.press("text:charts");
    await app.waitUntil(() => framesOf(app.host.posts(), "codex_asset").length === 1);
    expect(framesOf(app.host.posts(), "codex_asset")[0]).toMatchObject({ path: "out/chart.png", cwd: "/home/me/mewla" });
    expect(app.texts()).toContain("Today");
  }, 20_000);
  test("in the terminal, Terminate offline says the computer is offline instead of doing nothing (parity #37)", async () => {
    const app = await sessionsApp({ worker_sessions: [session("w1", { name: "notes", status: "done" })], conversations: { w1: transcript } }, { drawnHeader: true });
    await app.waitFor("text:notes", { timeout: 10_000 });
    await app.press("text:notes");
    await app.waitFor("id:session-chat");
    app.onDialog((dialog) => (dialog.buttons.includes("Terminate") ? "Terminate" : null));
    await app.press("id:session-mode");
    await app.waitUntil(() => !app.shows("id:session-chat"));
    await app.host.send("app.daemonDown");
    await app.waitFor("id:terminal-offline", { timeout: 10_000 });
    await answering(app, () => app.press("id:session-menu"));
    await app.waitFor("id:terminal-notice");
    expect(app.texts()).toContain("Your computer is offline.");
    expect(app.dialogs().some((dialog) => dialog.title === "Terminate this session?")).toBe(false);
    expect(framesOf(app.host.posts(), "kill_worker")).toEqual([]);
  }, 20_000);

  test("a terminal that cannot attach says \"Couldn't attach\" with Try again over its well, never a blank screen (SPEC §16.4)", async () => {
    // A manual clock runs the wait to its bound at once (headless, the terminal measures no size and never asks to open).
    const app = await open(APP, { host: phoneHost({ brain: {}, worker_sessions: [session("w1", { name: "notes", status: "done" })], conversations: { w1: transcript }, replies: { terminal_open: { type: "terminal_error", message: "pane gone" } } }), storage: paired, platform: "android", clock: {} });
    await app.host.send("links.open", { url: "mewla://sessions/w1" });
    await app.waitFor("id:session-chat");
    await app.press("id:session-mode");
    await app.waitFor("id:terminal-group", { timeout: 10_000 });
    // The computer refuses the attachment (or never answers, by the 16 s bound): the named state over the well.
    await app.waitFor("id:terminal-attach-failed", { timeout: 20_000 });
    expect(app.texts()).toContain("Couldn't attach");
    await app.press("id:terminal-try-again");
    await app.waitUntil(() => !app.shows("id:terminal-attach-failed"));
  }, 20_000);

  test("the terminal sits in its surface group over a key bar of tiles in the mock's order, words in mono as the mock writes them", async () => {
    // A phone (touch: every key shows), the Session last left in its terminal (saved under the app's own Session key).
    const host = phoneHost({ brain: {}, worker_sessions: [session("w1", { name: "notes", status: "done" })], conversations: { w1: transcript } });
    const app = await open(APP, { host, storage: { ...paired, "mewla:codex_render_modes": JSON.stringify({ [makeSessionKey("s1", "w1")]: "terminal" }) }, platform: "android" });
    await app.host.send("links.open", { url: "mewla://sessions/w1" });
    // Its title comes from the computer's list: the Session is known (a chat agent), and its saved choice still holds.
    await app.waitFor("text:notes", { timeout: 10_000 });
    await app.waitFor("id:terminal-group", { timeout: 10_000 });
    expect(app.shows("id:session-chat")).toBe(false);
    const keys = ["terminal-attach", "terminal-keyboard", "key-esc", "key-tab", "key-ctrl", "key-ctrl-c", "key-ctrl-d", "key-ctrl-b", "key-up", "key-down", "key-left", "key-right", "key-enter", "key-paste"];
    for (const key of keys) expect(app.count(`id:${key}`)).toBe(1);
    for (const word of ["esc", "tab", "ctrl", "^C", "^D", "^B"]) expect(app.texts()).toContain(word);
    for (const label of ["Attach", "Keyboard", "Up", "Down", "Left", "Right", "Enter", "Paste"]) expect(app.count(`label:${label}`)).toBe(1);
  }, 20_000);

  test("a file tapped in a Session without a live generation says why (parity #38)", async () => {
    const reply = [{ id: "a1", seq: 1, kind: "assistant_message", timestamp: new Date().toISOString(), body: "Wrote [the notes](/home/me/mewla/notes.md)." }];
    const app = await sessionsApp({ worker_sessions: [session("w2", { name: "writer" })], conversations: { w2: reply } });
    await app.waitFor("text:writer", { timeout: 10_000 });
    await app.press("text:writer");
    await app.waitFor("text:the notes");
    await app.press("text:the notes");
    await app.waitFor("text:This Session has no live generation identity. Refresh the Session list and try again.");
    expect(app.shows("id:file-preview")).toBe(false);
  }, 20_000);

  test("a file preview opened from a Session closes when the Session restarts (parity #44)", async () => {
    const reply = [{ id: "a1", seq: 1, kind: "assistant_message", timestamp: new Date().toISOString(), body: "Wrote [the notes](/home/me/mewla/notes.md)." }];
    const live = session("w3", { name: "writer", status: "running", process_id: 42, started_at: 1_700_000_000_000 });
    const app = await sessionsApp({ worker_sessions: [live], conversations: { w3: reply } });
    await app.waitFor("text:writer", { timeout: 10_000 });
    await app.press("text:writer");
    await app.waitFor("text:the notes");
    await app.press("text:the notes");
    await app.waitFor("id:file-preview");
    // The same generation again (a status update) keeps it open.
    await app.host.send("app.daemonPush", { type: "worker_session_updated", worker_session: { ...live, status: "done" } });
    await app.wait(300);
    expect(app.shows("id:file-preview")).toBe(true);
    await app.host.send("app.daemonPush", { type: "worker_session_updated", worker_session: { ...live, process_id: 43, started_at: 1_700_000_100_000 } });
    await app.waitUntil(() => !app.shows("id:file-preview"), { timeout: 5_000 });
    expect(app.shows("id:session-menu")).toBe(true);
  }, 20_000);
  test("New Terminal from a Session starts in its folder with its agent's Provider connection (parity #39, #40)", async () => {
    const providers = {
      type: "providers", revision: 1,
      connections: [{ id: "gw", name: "Gateway", preset_id: "custom", clients: ["claude"], credential_ready: true, advanced: false }],
      defaults: { claude: { connection_id: "gw" } },
      presets: [{ id: "custom", label: "Custom Gateway", clients: ["claude"], advanced: true }],
      models: {},
    };
    const app = await sessionsApp({ worker_sessions: [session("w4", { name: "site work", cwd: "/home/me/site" }), session("w0", { name: "other", cwd: "/home/me/mewla" })], conversations: { w4: transcript }, replies: { list_providers: providers } }, { drawnHeader: true });
    await app.waitFor("text:site work", { timeout: 10_000 });
    await app.press("text:site work");
    await app.waitFor("id:session-chat");
    app.onDialog((dialog) => (dialog.buttons.includes("New Terminal") ? "New Terminal" : null));
    await answering(app, () => app.press("id:session-menu"));
    await app.waitFor("id:new-cwd");
    // Its folder is listed first and chosen; another Session's comes after it.
    expect(app.texts().indexOf("/home/me/site")).toBeLessThan(app.texts().indexOf("/home/me/mewla"));
    await app.press("id:preset-claude");
    await app.press("id:new-launch");
    await app.waitUntil(() => framesOf(app.host.posts(), "create_session").length > 0, { timeout: 5_000 });
    expect(framesOf(app.host.posts(), "create_session").at(-1)).toMatchObject({ target_id: "w4", cwd: "/home/me/site", connection_id: "gw" });
  }, 20_000);
  test("an open Git review closes when its Session changes folder (parity #43)", async () => {
    const files = [{ path: "app.ts", staged: false, unstaged: true, untracked: false, additions: 3, deletions: 1 }];
    const status = { available: true, repo_root: "/home/me/mewla", repo_name: "mewla", branch: "main", has_commits: true, clean: false, file_count: 1, staged_file_count: 0, unstaged_file_count: 1, untracked_file_count: 0, additions: 3, deletions: 1, files };
    const repo = session("w8", { name: "repo work" });
    const app = await sessionsApp({ worker_sessions: [repo], conversations: { w8: [] }, replies: { git_diff_status: { type: "git_diff_status", status } } }, { drawnHeader: true });
    await app.waitFor("text:repo work", { timeout: 10_000 });
    await app.press("text:repo work");
    await app.waitFor("id:session-git");
    await app.press("id:session-git");
    await app.waitFor("id:git-page");
    await app.host.send("app.daemonPush", { type: "worker_session_updated", worker_session: { ...repo, cwd: "/home/me/site" } });
    await app.waitUntil(() => !app.shows("id:git-page"), { timeout: 5_000 });
    expect(app.shows("id:session-menu")).toBe(true);
  }, 20_000);

  // Release check 4b (2026-11-13): a computer switch that took away a page waiting with its slow line (the line's bar
  // sized from a width its own onLayout measured) stopped `nsh test`'s engine here; it hung until the runner's timeout.
  test("a link for the other computer while All Sessions waits, and one back: the app keeps answering", async () => {
    const app = await open(APP, { host: phoneHost({ worker_sessions: [session("w-1")] }), storage: pairedTwo, platform: "android", network: expoTokenService });
    await app.waitFor("id:composer");
    await app.press("id:state-control");
    await app.waitFor("id:tray-all-sessions");
    await app.press("id:tray-all-sessions");
    await app.waitFor("id:sessions");
    await app.host.send("links.open", { url: "mewla://calendar?serverId=s2" });
    await app.waitFor("id:calendar-page", { timeout: 10_000 });
    await app.host.send("links.open", { url: "mewla://sessions?serverId=s1" });
    await app.waitFor("id:tray-all-sessions", { timeout: 10_000 });
    await app.press("id:tray-all-sessions");
    await app.waitFor("id:sessions", { timeout: 10_000 });
    await app.host.send("links.open", { url: "mewla://calendar?serverId=s2" });
    await app.waitFor("id:calendar-page", { timeout: 10_000 });
    await app.wait(500);
    expect(app.shows("id:calendar-page")).toBe(true);
  }, 30_000);
});
