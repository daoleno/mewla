import { describe, expect, test } from "bun:test";
import { normalizeCodexConversation } from "../conversation/conversation";
import { createToolRunFolder } from "./foldToolRuns";
import { buildTimeline } from "./model";
import type { ActivityTimelineItem } from "./activityTypes";

const normalize = (events: Record<string, unknown>[]) => normalizeCodexConversation({ available: true, events }).events;

/** A turn of calls as the daemon sends them (`tool` read), with what the agent says between them. */
function turn(between: (index: number) => Record<string, unknown> | null) {
  const calls = [
    { kind: "command", command: "git status", tool: { kind: "command", target: "git status", status: "done", duration_ms: 400 } },
    { kind: "tool", tool_name: "Read", tool: { kind: "read", target: "src/cart.ts", status: "done", result: "lines 1–200" } },
    { kind: "tool", tool_name: "Grep", tool: { kind: "search", target: "retryPayment", status: "done", result: "4 results" } },
    { kind: "tool", tool_name: "Edit", tool: { kind: "edit", target: "src/cart.ts", status: "done", added: 12, removed: 3 } },
    { kind: "command", command: "npm test", status: "failed", tool: { kind: "command", target: "npm test", status: "failed", result: "exit 1" } },
  ];
  const events: Record<string, unknown>[] = [{ id: "u", seq: 1, kind: "user_message", role: "user", body: "Fix the cart test." }];
  calls.forEach((call, index) => {
    const words = between(index);
    if (words) events.push({ id: `w${index}`, seq: events.length + 1, ...words });
    events.push({ id: `c${index}`, seq: events.length + 1, source: "claude_code_transcript", ...call });
  });
  events.push({ id: "m", seq: events.length + 1, kind: "assistant_message", role: "assistant", body: "Fixed." });
  return createToolRunFolder()(buildTimeline(normalize(events)));
}

const runs = (items: ReturnType<typeof turn>) =>
  items.filter((item): item is ActivityTimelineItem => item.type === "activity").map((item) => ({ title: item.title, ledger: item.ledger, calls: item.steps?.filter((step) => !step.activityKind).length }));

describe("provider update events", () => {
  test("an update is a thought: a soft line on its own, not a message and not a call", () => {
    const items = buildTimeline(normalize([
      { id: "u1", seq: 1, kind: "update", role: "assistant", body: "Quota is now 256." },
      { id: "m1", seq: 2, kind: "assistant_message", role: "assistant", body: "Done." },
    ]));
    expect(items.filter((item) => item.type === "message")).toHaveLength(1);
    expect(items.find((item) => item.type === "activity")).toMatchObject({ activityKind: "reasoning", body: "Quota is now 256.", tone: "neutral" });
    expect(items).toHaveLength(2);
  });

  test("a Worker's Claude saying updates between calls shows the same run as Brain's Claude saying nothing", () => {
    const brain = turn(() => null);
    const worker = turn((index) => (index % 2 ? { kind: "update", role: "assistant", body: `Next, step ${index}.` } : null));
    const codex = turn((index) => (index % 2 ? { kind: "commentary", title: "Reasoning", status: "done", body: `Next, step ${index}.` } : null));
    expect(runs(brain)).toEqual([{ title: "Edited 1 file, ran 2 commands, read 1 file", ledger: { durationMs: 400, failed: 1 }, calls: 5 }]);
    expect(runs(worker)).toEqual(runs(brain));
    expect(runs(codex)).toEqual(runs(brain));
    // The updates ride in the run as its thoughts, where Codex's reasoning does.
    const steps = (worker.find((item) => item.type === "activity") as ActivityTimelineItem).steps!;
    expect(steps.filter((step) => step.activityKind === "reasoning").map((step) => step.body)).toEqual(["Next, step 1.", "Next, step 3."]);
  });
});
