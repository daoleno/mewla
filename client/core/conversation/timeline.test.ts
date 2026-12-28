import { describe, expect, test } from "bun:test";
import { SCREENSHOT_CHAT_ACTIVITY_EVENTS } from "../timeline/chatActivityFixtures";
import type { CodexConversationEvent } from "./conversation";
import { initialInterfaceChatThreadState, interfaceChatThreadReducer, type InterfaceChatThreadState, type PendingUserMessage } from "./thread";
import { createChatTimeline, isWorkingRow } from "./timeline";

function state(events: CodexConversationEvent[], extra: Partial<InterfaceChatThreadState> = {}, running = false): InterfaceChatThreadState {
  return {
    ...initialInterfaceChatThreadState("test:timeline"),
    loading: false,
    conversation: { available: true, events, activity: running ? { id: "turn-1", status: "running" } as never : undefined },
    ...extra,
  };
}

const pending = (id: string, lifecycle: PendingUserMessage["lifecycle"]): PendingUserMessage => ({
  id, body: "and then?", sentText: "and then?", attachments: [], createdAt: "2026-06-18T09:31:00.000Z", lifecycle,
  dispatchRequestId: `req-${id}`, dispatchAttemptOrder: 1, createdAfterEventIds: ["activity-assistant"],
});

describe("chat timeline", () => {
  test("a Session's finished tool run folds into one row; messages stay", () => {
    const items = createChatTimeline("session")(state(SCREENSHOT_CHAT_ACTIVITY_EVENTS));
    expect(items[0]).toMatchObject({ type: "message", role: "user" });
    expect(items.some((item) => item.type === "message" && item.role === "assistant")).toBe(true);
    const activities = items.filter((item) => item.type === "activity");
    expect(activities.length).toBeLessThan(SCREENSHOT_CHAT_ACTIVITY_EVENTS.filter((e) => e.kind !== "user_message" && e.kind !== "assistant_message").length);
  });

  test("Working shows while a reply runs, not while a question waits", () => {
    const timeline = createChatTimeline("brain");
    const events = SCREENSHOT_CHAT_ACTIVITY_EVENTS.slice(0, 1);
    expect(timeline(state(events, {}, true)).some(isWorkingRow)).toBe(true);
    const asking: CodexConversationEvent = {
      id: "ask", seq: 2, call_id: "ask", kind: "tool", tool_name: "AskUserQuestion", status: "running", timestamp: "2026-06-18T09:30:01.000Z",
      choice: { call_id: "ask", state: "pending", questions: [{ question: "Color?", options: [{ label: "Blue" }] }] },
    } as never;
    expect(timeline(state([...events, asking], {}, true)).some(isWorkingRow)).toBe(false);
  });

  test("where a Worker stands is no row; it comes back when its turn turns out to be for the person", () => {
    const timeline = createChatTimeline("brain");
    const at = (second: number) => `2026-06-18T09:30:0${second}.000Z`;
    const live: CodexConversationEvent = { id: "live", seq: 1, kind: "assistant_message", role: "assistant", body: "The upload limit is live.", timestamp: at(1) };
    const turn: CodexConversationEvent[] = [
      { id: "step", seq: 2, kind: "command", command: "mewla work list", status: "done", timestamp: at(2), aside: true },
      { id: "end", seq: 3, kind: "assistant_message", role: "assistant", body: "The review found one gap.", timestamp: at(3), aside: true },
    ];
    expect(timeline(state([live, ...turn])).map((item) => item.id)).toEqual(["live"]);
    expect(timeline(state([live, ...turn.map((event) => ({ ...event, aside: undefined }))])).map((item) => item.id)).toEqual(["live", "step", "end"]);
  });

  test("Brain on a Work's event does not say Working in the chat, until the person writes", () => {
    const timeline = createChatTimeline("brain");
    const events = SCREENSHOT_CHAT_ACTIVITY_EVENTS.slice(0, 1);
    const onEvent = (extra: Partial<InterfaceChatThreadState> = {}) => {
      const made = state(events, extra, true);
      return { ...made, conversation: { ...made.conversation!, activity: { ...made.conversation!.activity!, aside: true } } };
    };
    expect(timeline(onEvent()).some(isWorkingRow)).toBe(false);
    expect(timeline(onEvent({ pendingUserMessages: [pending("p1", "sending" as never)] })).some(isWorkingRow)).toBe(true);
    expect(timeline(state(events, {}, true)).some(isWorkingRow)).toBe(true);
  });

  test("unchanged rows keep their objects; a streamed reply replaces only its own", () => {
    const timeline = createChatTimeline("session");
    const first = timeline(state(SCREENSHOT_CHAT_ACTIVITY_EVENTS));
    expect(timeline(state(SCREENSHOT_CHAT_ACTIVITY_EVENTS))).toBe(first);
    const events = SCREENSHOT_CHAT_ACTIVITY_EVENTS.map((e) => (e.id === "activity-assistant" ? { ...e, body: `${e.body} More.` } : e));
    const next = timeline(state(events));
    expect(next).not.toBe(first);
    for (const [index, item] of next.entries()) {
      if (item.id === "activity-assistant") expect(item).not.toBe(first[index]);
      else if (item.type === "message") expect(item).toBe(first.find((f) => f.id === item.id)!);
    }
  });
});

describe("Brain's tool rows", () => {
  // Brain's own calls, as its host Session recorded them on 11-12 (BRAIN-LOOK item 5).
  const M = "M=/home/me/.mewla/bin/mewla;";
  const command = (id: string, seq: number, text: string, status = "completed"): CodexConversationEvent =>
    ({ id, seq, kind: "command", command: text, body: "ok", status, exit_code: status === "failed" ? 1 : 0, timestamp: `2026-11-12T17:28:${10 + seq}.000Z` }) as CodexConversationEvent;
  const said = (id: string, seq: number, kind: "assistant_message" | "update", body: string): CodexConversationEvent =>
    ({ id, seq, kind, role: "assistant", body, timestamp: `2026-11-12T17:28:${10 + seq}.000Z` }) as CodexConversationEvent;
  const activities = (items: ReturnType<ReturnType<typeof createChatTimeline>>) => items.filter((item) => item.type === "activity");

  test("a turn's run folds as a Session's does: what it did, its kind's icon, its files, no steps word", () => {
    const events = [
      command("c1", 1, "cat routing.md | head -60; echo ----; cat policies/delegation.md | head -60"),
      command("c2", 2, `${M} $M brain work create -title "Hello file" | head -c 600`),
      said("a", 3, "assistant_message", "Opened it."),
    ];
    const brain = activities(createChatTimeline("brain")(state(events)));
    const session = activities(createChatTimeline("session")(state(events)));
    expect(brain).toEqual(session);
    expect(brain).toHaveLength(1);
    const run = brain[0]!;
    if (run.type !== "activity") throw new Error("not a tool row");
    expect(run).toMatchObject({ title: "Ran 1 command, read 1 file", detail: "routing.md", icon: "terminal" });
    expect(run.steps?.map((step) => step.id)).toEqual(["explore:c1", "c2"]);
    expect(`${run.title} ${run.detail} ${run.icon}`).not.toMatch(/steps|layers|Worked/);
  });

  test("a single call is its own row and says what it ran, not a bare Read", () => {
    const spawn = `${M} $M worker spawn -name "Hello writer" -work f97f32b9 -prompt "Create hello.txt. Report back with the output of: cat -A hello.txt" | head -c 800`;
    const rows = activities(createChatTimeline("brain")(state([said("a", 1, "assistant_message", "Sonnet at low."), command("c3", 2, spawn)])));
    expect(rows).toHaveLength(1);
    expect(rows[0]!.type === "activity" && rows[0]!.title).toMatch(/^Run \$M worker spawn/);
  });

  // Owner 12-09: an agent's update between steps (Claude "updates" thinking) is a thought riding in the run, as Codex's,
  // Pi's and agy's reasoning are, so the same calls read the same in Brain chat and a Worker's Session; a call at work is in the run too.
  test("an update between steps rides in the run as a thought, and a call at work is the run's own row", () => {
    const events = [
      command("c1", 1, "cat a.md"), command("c2", 2, "git status"),
      said("u", 3, "update", "Quota is now 256."),
      command("c3", 4, "cat c.md"), command("c4", 5, "go test ./...", "running"),
    ];
    for (const kind of ["brain", "session"] as const) {
      const rows = createChatTimeline(kind)(state(events)).filter((row) => !isWorkingRow(row));
      expect(rows.map((row) => row.type === "activity" && row.title)).toEqual([expect.stringMatching(/^Run/)]);
      const run = rows[0]!;
      if (run.type !== "activity") throw new Error("not a tool row");
      expect(run).toMatchObject({ tone: "running" });
      expect(run.steps?.find((step) => step.id === "u")).toMatchObject({ activityKind: "reasoning", body: "Quota is now 256." });
    }
  });

  test("a note that background work ended is no row (a daemon before 0.5.10 sends it as a status)", () => {
    const note = { id: "n1", seq: 9, kind: "status", source: "task_notification", status: "done", title: "Fetch the report", body: "cat > a.md <<'EOF'", timestamp: "2026-11-12T17:28:30.000Z" } as CodexConversationEvent;
    const rows = activities(createChatTimeline("brain")(state([command("c1", 1, "git status"), note])));
    expect(rows.map((row) => row.id)).toEqual(["c1"]);
  });
});


describe("a row stays the same object while it is the same (owner 11-13: Brain's whole thread flashed)", () => {
  const work: CodexConversationEvent = {
    id: "wr-1", seq: 3, timestamp: "2026-11-13T01:00:00.000Z", kind: "status", title: "Daily digest", body: "Done.", status: "session.done",
    source: "work_result", work_id: "work-1", work_session_id: "w9", session_name: "digest", unread: true, work_review_state: "queued", work_session_state: "open", work_result_current: true,
  } as CodexConversationEvent;
  const events: CodexConversationEvent[] = [
    { id: "u1", seq: 1, kind: "user_message", timestamp: "2026-11-13T00:59:00.000Z", body: "Run the digest" } as CodexConversationEvent,
    { id: "a1", seq: 2, kind: "assistant_message", timestamp: "2026-11-13T00:59:05.000Z", body: "On it." } as CodexConversationEvent,
    work,
  ];

  test("each Brain snapshot projects the thread again with new handlers: the Work card and pending rows are kept", () => {
    const timeline = createChatTimeline("brain");
    const thread = state(events, { pendingUserMessages: [pending("p1", "failed")] });
    // Home makes its options anew each time: a new handler and a new Set of the computer's Sessions.
    const project = () => timeline(thread, { onWorkEvent: () => {}, onPendingAction: () => {}, openSessionIds: new Set(["w9"]) });
    const first = project();
    expect(first.some((item) => item.type === "brain-work-event")).toBe(true);
    expect(project()).toBe(first);
  });

  test("a Work card whose Session goes away is a new row (its press now leads to its Work)", () => {
    const timeline = createChatTimeline("brain");
    const thread = state(events);
    const first = timeline(thread, { onWorkEvent: () => {}, openSessionIds: new Set(["w9"]) });
    const next = timeline(thread, { onWorkEvent: () => {}, openSessionIds: new Set() });
    const card = (items: typeof first) => items.find((item) => item.type === "brain-work-event");
    expect(card(next)).not.toBe(card(first));
    expect(next[0]).toBe(first[0]);
  });
});

describe("a message sent after a Claude reply (owner 12-04: it showed above the reply, then jumped to the bottom)", () => {
  // A Claude reply's row is named by its stream_key (`reply:<key>`), not by its event id; the sent row used to be
  // placed after the last row whose id was an event id it was sent after, so it landed above the reply.
  const user: CodexConversationEvent = { id: "u1", seq: 1, kind: "user_message", role: "user", body: "hi", timestamp: "2026-12-04T07:00:00.000Z" } as CodexConversationEvent;
  const final: CodexConversationEvent = { id: "a1", seq: 2, kind: "assistant_message", role: "assistant", body: "Hello. A long reply.", stream_key: "msg_1:1", timestamp: "2026-12-04T07:00:01.000Z" } as CodexConversationEvent;
  const live: CodexConversationEvent = { id: "live:msg_1:1", seq: 0, kind: "assistant_message", role: "assistant", body: "Hello.", stream_key: "msg_1:1", partial: true, timestamp: "2026-12-04T07:00:01.000Z" } as CodexConversationEvent;
  const echo: CodexConversationEvent = { id: "u2", seq: 3, kind: "user_message", role: "user", body: "and then?", timestamp: "2026-12-04T07:01:00.000Z" } as CodexConversationEvent;
  let revision = 0;
  const snapshot = (s: InterfaceChatThreadState, events: CodexConversationEvent[]) => interfaceChatThreadReducer(s, {
    type: "snapshot", generation: 1,
    payload: { request_id: "r", conversation_id: "brain", revision: ++revision, conversation: { available: true, session_id: "brain", events } },
  } as never);
  const send = (s: InterfaceChatThreadState) => interfaceChatThreadReducer(s, {
    type: "add_pending_user_message",
    message: { id: "pending:1", body: "and then?", sentText: "and then?", attachments: [], createdAt: "2026-12-04T07:01:00.000Z", lifecycle: "pending", dispatchRequestId: "req-1" },
  } as never);
  const start = () => interfaceChatThreadReducer(initialInterfaceChatThreadState("test:jump"), { type: "stream_start", generation: 1 } as never);
  const rows = (items: ReturnType<ReturnType<typeof createChatTimeline>>) => items.map((item) => (item.type === "message" ? `${item.role}:${item.body}` : item.id));

  test("idle Brain, reply final: the sent message is the last row at once and stays there when its echo lands", () => {
    const timeline = createChatTimeline("brain");
    let s = snapshot(start(), [user, final]);
    s = send(s);
    expect(rows(timeline(s))).toEqual(["user:hi", "assistant:Hello. A long reply.", "user:and then?"]);
    s = snapshot(s, [user, final, echo]);
    expect(s.pendingUserMessages).toEqual([]);
    expect(rows(timeline(s))).toEqual(["user:hi", "assistant:Hello. A long reply.", "user:and then?"]);
  });

  test("sent while the reply's live text showed: still last after the final row takes the live row's place", () => {
    const timeline = createChatTimeline("brain");
    let s = snapshot(start(), [user, live]);
    s = send(s);
    expect(rows(timeline(s)).at(-1)).toBe("user:and then?");
    s = snapshot(s, [user, final]);
    expect(rows(timeline(s))).toEqual(["user:hi", "assistant:Hello. A long reply.", "user:and then?"]);
    s = snapshot(s, [user, final, echo]);
    expect(rows(timeline(s))).toEqual(["user:hi", "assistant:Hello. A long reply.", "user:and then?"]);
  });
});
