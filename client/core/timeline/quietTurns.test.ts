import { describe, expect, test } from "bun:test";
import type { CodexConversationEvent, ProviderActivity } from "../conversation/conversation";
import { createChatTimeline } from "../conversation/timeline";
import type { ActivityTimelineItem } from "./activityTypes";
import type { TimelineItem } from "./types";
import { ABOVE, BELOW, toolNeighbours } from "./toolGroups";

// The thread of the owner's picture (12-25 00:01) in its shape, with made-up words: a reply, one turn of three calls,
// five turns of one call, each turn closed on nothing but the closing line, then the person's message the next day.
let seq = 0;
const at = (minutes: number) => new Date(2026, 11, 24, 23, minutes).toISOString();

function call(minutes: number, intent: string, ms: number, extra: Partial<CodexConversationEvent> = {}): CodexConversationEvent {
  seq += 1;
  return {
    id: `call-${seq}`, seq, timestamp: at(minutes), kind: "command", body: intent, command: "true", status: "done", exit_code: 0,
    source: "claude_code_transcript", tool: { kind: "command", target: "true", intent, status: "done", duration_ms: ms }, ...extra,
  } as CodexConversationEvent;
}

function reply(minutes: number, body = "<!--needs nothing-->"): CodexConversationEvent {
  seq += 1;
  return { id: `reply-${seq}`, seq, timestamp: at(minutes), kind: "assistant_message", role: "assistant", body, source: "claude_code_transcript" };
}

function person(minutes: number): CodexConversationEvent {
  seq += 1;
  return { id: `said-${seq}`, seq, timestamp: at(minutes), kind: "user_message", role: "user", body: "And now?", source: "brain_timeline" };
}

const running: ProviderActivity = { id: "turn-now", status: "running", started_at: at(59) };

function rows(events: CodexConversationEvent[], activity?: ProviderActivity, turnEnd = false): TimelineItem[] {
  return createChatTimeline("brain")(
    { conversation: { events, activity }, pendingUserMessages: [] } as never,
    { turnEnd },
  );
}

/** A thread as one word a row: words and their time, or a tool row's title. */
const read = (items: TimelineItem[]) =>
  items.map((item) => (item.type === "message" ? `${item.role}: ${item.body}` : (item as ActivityTimelineItem).title));

const picture = () => [
  reply(56, "Two small faults remain.\n\n<!--needs nothing-->"),
  call(56, "Send the faults on", 6000), call(56, "Look up the picker", 500, { kind: "tool", tool_name: "Read", tool: { kind: "read", target: "a.md", status: "done", duration_ms: 300 } }), call(56, "See who has it", 300), reply(56),
  call(57, "Give the times", 16000), reply(57),
  call(57, "Settle the first notice", 383), reply(57),
  call(58, "Settle the second notice", 1100), reply(58),
  call(59, "Settle the third notice", 211), reply(59),
  call(59, "Give it a date", 292), reply(59),
  person(61),
];

describe("turns without words are one quiet row", () => {
  test("the picture's six rows are one, with their whole time, and open onto every step", () => {
    const items = rows(picture());
    expect(read(items)).toEqual(["assistant: Two small faults remain.", "Ran 7 commands, read 1 file", "user: And now?"]);
    const block = items[1] as ActivityTimelineItem;
    expect(block.ledger?.durationMs).toBe(6000 + 300 + 300 + 16000 + 383 + 1100 + 211 + 292);
    expect(block.steps).toHaveLength(8);
    // Alone among its neighbours: a message's room above and below, none inside.
    expect(toolNeighbours(items).size).toBe(0);
  });

  test("a running turn shows on its own, and joins when it ends without words", () => {
    const done = [call(10, "Settle one", 100), reply(10), call(11, "Settle two", 100), reply(11)];
    const atWork = [...done, call(12, "Look at three", 0, { status: "running", tool: { kind: "command", target: "true", intent: "Look at three", status: "running" } })];
    const timeline = createChatTimeline("brain");
    const state = (events: CodexConversationEvent[], activity?: ProviderActivity) => ({ conversation: { events, activity }, pendingUserMessages: [] }) as never;

    const during = timeline(state(atWork, running));
    expect(read(during)).toEqual(["Ran 2 commands", "Look at three", "Working"]);
    expect(toolNeighbours(during).get(during[0].id)).toBe(BELOW);
    expect(toolNeighbours(during).get(during[1].id)).toBe(ABOVE);

    // Between two calls of the same turn nothing runs, and it still stands apart.
    expect(read(timeline(state([...done, call(12, "Look at three", 90)], running)))).toEqual(["Ran 2 commands", "Look at three", "Working"]);

    const after = timeline(state([...done, call(12, "Look at three", 90), reply(12)]));
    expect(read(after)).toEqual(["Ran 3 commands"]);
    expect(after[0].id).toBe(during[0].id);
  });

  test("a turn with words keeps its own calls out of the row above", () => {
    const items = rows([
      call(10, "Settle one", 100), reply(10), call(11, "Settle two", 100), reply(11),
      call(12, "Read the report", 100), call(12, "Check it", 100), reply(12, "It passed."),
      call(13, "Settle three", 100), reply(13),
    ]);
    expect(read(items)).toEqual(["Ran 2 commands", "Ran 2 commands", "assistant: It passed.", "Settle three"]);
  });

  test("a card ends the row, and so does a failed turn's own row", () => {
    const card = { id: "card", seq: 900, timestamp: at(12), kind: "status", role: "assistant", title: "Signed out", body: "Sign in again.", status: "warning", source: "browser_notice" } as CodexConversationEvent;
    const items = rows([call(10, "Settle one", 100), reply(10), call(11, "Settle two", 100), reply(11), card, call(13, "Settle three", 100), reply(13), call(14, "Settle four", 100), reply(14)]);
    expect(read(items)).toEqual(["Ran 2 commands", "Signed out", "Ran 2 commands"]);
  });

  test("a new day starts a new row", () => {
    const items = rows([call(58, "Settle one", 100), reply(58), call(59, "Settle two", 100), reply(59), call(61, "Settle three", 100), reply(61), call(62, "Settle four", 100), reply(62)]);
    expect(read(items)).toEqual(["Ran 2 commands", "Ran 2 commands"]);
  });

  test("Mewla for Mac keeps a silent turn's calls in the row, after the words before them", () => {
    const items = rows(picture(), undefined, true);
    expect(read(items)).toEqual(["assistant: Two small faults remain.", "Ran 7 commands, read 1 file", "user: And now?"]);
    const words = rows([call(10, "Settle one", 100), reply(10), call(11, "Read it", 100), reply(11, "It passed."), call(11, "Note it", 100)], running, true);
    expect(read(words)).toEqual(["Settle one", "assistant: It passed.", "Ran 2 commands", "Working"]);
  });
});
