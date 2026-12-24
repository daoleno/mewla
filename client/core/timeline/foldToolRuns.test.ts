import { describe, expect, test } from "bun:test";
import type { CodexConversationEvent } from "../conversation/conversation";
import { SCREENSHOT_CHAT_ACTIVITY_EVENTS } from "./chatActivityFixtures";
import {
  createToolRunFolder,
  gatherTurnTools,
  isFoldableToolRow,
  summarizeToolRun,
} from "./foldToolRuns";
import { shouldAutoExpandActivity } from "./activityModel";
import type { ActivityTimelineItem } from "./activityTypes";
import type { TimelineItem } from "./types";
import { buildTimelineFromSortedEvents } from "./model";
import { timelineItemsSemanticEqual } from "./timelineItemsSemanticEqual";

function row(
  id: string,
  semanticKind: ActivityTimelineItem["semanticKind"],
  extra: Partial<ActivityTimelineItem> = {},
): ActivityTimelineItem {
  return {
    type: "activity",
    id,
    title: id,
    tone: "success",
    icon: "terminal",
    statusKey: "done",
    semanticKind,
    ...extra,
  };
}

const say = (id: string): TimelineItem => ({
  type: "message",
  id,
  role: "assistant",
  body: id,
  attachments: [],
});

describe("folding a turn's finished tool rows", () => {
  test("folds two or more finished rows, leaves a single row alone", () => {
    const fold = createToolRunFolder();
    const one = [say("a"), row("r1", "read_files"), say("b")];
    expect(fold(one)).toBe(one);

    const items = [
      say("a"),
      row("r1", "read_files", { files: ["a.ts"] }),
      row("r2", "run_command"),
      say("b"),
    ];
    const out = fold(items);
    expect(out.map((item) => item.id)).toEqual([
      "a",
      "r1",
      "b",
    ]);
    const group = out[1] as ActivityTimelineItem;
    expect(group.steps?.map((step) => step.id)).toEqual(["r1", "r2"]);
    expect(group.title).toBe("Ran 1 command, read 1 file");
    expect(group.detail).toBe("a.ts");
    expect(group.defaultExpanded).toBe(false);
  });

  test("a failed row is an ordinary finished row: collapsed and folded into the run", () => {
    const failed = row("failed", "run_command", {
      tone: "failed",
      detail: "Failed · exit 1",
    });
    expect(isFoldableToolRow(failed)).toBe(true);
    expect(shouldAutoExpandActivity(failed)).toBe(false);
    const out = createToolRunFolder()([
      row("a", "read_files"),
      failed,
      row("c", "read_files"),
    ]);
    expect(out.map((item) => item.id)).toEqual(["a"]);
    const group = out[0] as ActivityTimelineItem;
    expect(group.steps?.map((step) => step.id)).toEqual(["a", "failed", "c"]);
    expect(group.detail).toBe("1 failed");
    // Quiet like any fold: the count says it, the title is not painted.
    expect(group.tone).toBe("neutral");
    expect(group.defaultExpanded).toBe(false);
    expect(shouldAutoExpandActivity(group)).toBe(false);
    // The failed step inside the opened run starts collapsed too.
    expect(shouldAutoExpandActivity(group.steps![1])).toBe(false);
  });

  test("a run with no failure names the files it touched, and takes its icon from its main kind", () => {
    const out = createToolRunFolder()([
      row("a", "read_files", { files: ["/repo/docs/plan.md"] }),
      row("b", "read_files", { files: ["/repo/src/app.ts"] }),
    ]);
    const group = out[0] as ActivityTimelineItem;
    expect(group.detail).toBe("plan.md, app.ts");
    expect(group.icon).toBe("reader");
    expect(group.tone).toBe("neutral");
  });

  test("Brain's opening reads name the files it read, not a listing's directory or a redirection", () => {
    // Claude's Read and Bash calls as the daemon sends them (Bash is a command event).
    const at = (minute: number) => `2026-11-16T12:0${minute}:00.000Z`;
    const events = [
      {
        id: "read",
        seq: 1,
        kind: "tool",
        tool_name: "Read",
        input: JSON.stringify({ file_path: "/home/me/.mewla/brain/workspace/AGENTS.md" }),
        body: "# Brain",
        status: "done",
        timestamp: at(1),
      },
      {
        id: "cat",
        seq: 2,
        kind: "command",
        command: "cat current.md 2>/dev/null; ls",
        body: "# Current",
        status: "done",
        timestamp: at(2),
      },
      {
        id: "sed",
        seq: 3,
        kind: "command",
        command: "sed -n 1,40p memory.md 2>&1 > /tmp/out && ls -la .",
        body: "# Memory",
        status: "done",
        timestamp: at(3),
      },
      { id: "ls", seq: 4, kind: "command", command: "ls -la", body: "AGENTS.md", status: "done", timestamp: at(4) },
    ] as CodexConversationEvent[];
    const out = createToolRunFolder()(buildTimelineFromSortedEvents(events));
    const runs = out.filter(
      (item): item is ActivityTimelineItem => item.type === "activity",
    );
    expect(runs).toHaveLength(1);
    expect(runs[0].title).toBe("Read 3 files");
    expect(runs[0].detail).toBe("AGENTS.md, current.md, memory.md");
  });

  test("a run never names a directory as a file", () => {
    const out = createToolRunFolder()([
      row("a", "read_files", { files: ["AGENTS.md"] }),
      row("b", "read_files", { files: [".", "..", "/repo/docs/"] }),
    ]);
    expect((out[0] as ActivityTimelineItem).detail).toBe("AGENTS.md, docs");
  });

  test("a blocked, streaming or self-opening row stays visible and splits the run", () => {
    const kept = [
      row("streaming", "run_command", { streaming: true }),
      row("failed", "run_command", { tone: "failed", defaultExpanded: true }),
      row("blocked", "run_command", { detail: "Blocked · needs approval" }),
      row("open", "run_command", { defaultExpanded: true }),
    ];
    expect(
      isFoldableToolRow(row("passed", "test_app", { detail: "Passed · 2s" })),
    ).toBe(true);
    for (const item of kept) {
      expect(isFoldableToolRow(item)).toBe(false);
    }
    const out = createToolRunFolder()([
      row("a", "read_files"),
      row("b", "read_files"),
      kept[1],
      row("c", "read_files"),
      row("d", "read_files"),
      kept[0],
    ]);
    expect(out.map((item) => item.id)).toEqual([
      "a",
      "failed",
      "c",
      "streaming",
    ]);
  });

  // Owner 12-24: four calls at once stood like four messages, then collapsed.
  test("calls at work are one row from the second on, the same row once they are done", () => {
    const fold = createToolRunFolder();
    const at = (id: string, title: string) => row(id, "run_command", { title, tone: "running", statusKey: "running", ledger: {} });
    const done = (id: string, title: string, durationMs: number) => row(id, "run_command", { title, ledger: { durationMs } });
    const one = [say("a"), at("c1", "Measure loss")];
    expect(fold(one)).toBe(one);
    const work = fold([say("a"), at("c1", "Measure loss"), at("c2", "Read the report"), done("c3", "Look at the logs", 900), at("c4", "Compare loss")])[1] as ActivityTimelineItem;
    expect(work).toMatchObject({ id: "c1", title: "Compare loss", tone: "running", ledger: { running: 3 } });
    expect(work.steps?.map((step) => step.id)).toEqual(["c1", "c2", "c3", "c4"]);
    const last = fold([say("a"), at("c1", "Measure loss"), done("c2", "Read the report", 1), done("c3", "Look at the logs", 900), done("c4", "Compare loss", 2)])[1] as ActivityTimelineItem;
    // One left: its name says it, no count.
    expect(last).toMatchObject({ id: "c1", title: "Measure loss", tone: "running" });
    expect(last.ledger?.running).toBeUndefined();
    const ended = fold([say("a"), done("c1", "Measure loss", 30_000), done("c2", "Read the report", 1000), done("c3", "Look at the logs", 900), done("c4", "Compare loss", 100)])[1] as ActivityTimelineItem;
    expect(ended).toMatchObject({ id: "c1", title: "Ran 4 commands", tone: "neutral", ledger: { durationMs: 32_000 } });
  });

  test("a subagent row stays on its own and splits the run", () => {
    const out = createToolRunFolder()([
      row("a", "read_files"),
      row("b", "read_files"),
      row("agent", "delegate_agent"),
      row("c", "run_command"),
      row("d", "run_command"),
    ]);
    expect(out.map((item) => item.id)).toEqual([
      "a",
      "agent",
      "c",
    ]);
  });

  test("rows without a kind, the agent's words and the choice answer are not folded", () => {
    expect(isFoldableToolRow(row("x", undefined))).toBe(false);
    expect(
      isFoldableToolRow(row("x", "use_tool", { activityKind: "reasoning" })),
    ).toBe(false);
    expect(
      isFoldableToolRow(row("x", "use_tool", { statusKey: "choice:abc" })),
    ).toBe(false);
  });

  test("a run that grows keeps its row key; untouched runs keep their object", () => {
    const fold = createToolRunFolder();
    const first = row("r1", "read_files");
    const second = row("r2", "read_files");
    const earlier = [row("e1", "run_command"), row("e2", "run_command"), say("m")];
    const before = fold([...earlier, first, second]);
    const earlierGroup = before[0];
    const after = fold([...earlier, first, second, row("r3", "search_code")]);
    expect(after[0]).toBe(earlierGroup);
    expect(after.map((item) => item.id)).toEqual([
      "e1",
      "m",
      "r1",
    ]);
    expect((after[2] as ActivityTimelineItem).steps).toHaveLength(3);
    expect(timelineItemsSemanticEqual(before[2], after[2])).toBe(false);
    expect(timelineItemsSemanticEqual(after[2], after[2])).toBe(true);
  });
});

describe("summarising a run", () => {
  test("names the three most consequential kinds (tests count as commands)", () => {
    expect(
      summarizeToolRun([
        row("a", "update_files"),
        row("b", "run_command"),
        row("c", "test_app"),
        row("d", "read_files"),
        row("e", "search_code"),
        row("f", "use_tool"),
      ]),
    ).toBe("Edited 1 file, ran 2 commands, read 1 file");
  });

  test("an explore row counts every lookup it holds", () => {
    expect(
      summarizeToolRun([
        row("explore:1", "search_code", {
          children: [
            { id: "c1", title: "Search a" },
            { id: "c2", title: "Search b" },
          ],
        }),
        row("b", "search_code"),
      ]),
    ).toBe("Searched 3 times");
  });
});

describe("the activity demo fixture", () => {
  test("folds the finished exploration, edit, test and failed rows; the live row stays", () => {
    const items = buildTimelineFromSortedEvents(
      SCREENSHOT_CHAT_ACTIVITY_EVENTS as CodexConversationEvent[],
    );
    const out = createToolRunFolder()(items);
    const folded = out.filter(
      (item) => item.type === "activity" && item.steps?.length,
    ) as ActivityTimelineItem[];
    expect(folded).toHaveLength(1);
    expect(folded[0].steps?.map((step) => step.id)).toContain("activity-failed");
    expect(folded[0].detail).toBe("1 failed");
    expect(
      out.some((item) => item.type === "activity" && item.id === "activity-failed"),
    ).toBe(false);
    const failed = folded[0].steps?.find((step) => step.id === "activity-failed");
    expect(failed && shouldAutoExpandActivity(failed)).toBe(false);
    const running = out.find(
      (item) => item.type === "activity" && item.tone === "running",
    );
    expect(running).toBeDefined();
  });
});

describe("steps that read the same", () => {
  const step = (id: string, title: string, extra: Partial<ActivityTimelineItem> = {}) =>
    row(id, "use_tool", { title, providerToolId: "exec", ledger: { durationMs: 10 }, ...extra });

  test("next to each other they are one step with a count and their total time; the summary counts every call", () => {
    const fold = createToolRunFolder();
    const out = fold([say("a"), step("c1", "Run code"), step("c2", "Run code"), step("c3", "Run code"), say("b")]);
    const group = out[1] as ActivityTimelineItem;
    expect(group.title).toBe("Ran code 3 times");
    expect(group.icon).toBe("code");
    expect(group.steps?.length).toBe(1);
    const merged = group.steps![0];
    expect(merged.repeats?.map((s) => s.id)).toEqual(["c1", "c2", "c3"]);
    expect(merged.ledger?.durationMs).toBe(30);
    expect(merged.body).toBeUndefined();
  });

  test("a failure, a different target or a row with files stays apart", () => {
    const fold = createToolRunFolder();
    const out = fold([
      say("a"),
      row("r1", "run_command", { title: "Check run 4576", ledger: { target: "gh run view 4576" } }),
      row("r2", "run_command", { title: "Check run 4576", ledger: { target: "gh run view 4576" }, tone: "failed", statusKey: "failed" }),
      row("r3", "run_command", { title: "Check run 4576", ledger: { target: "gh run view 4577" } }),
      row("r4", "read_files", { title: "Read a.ts", ledger: {}, files: ["a.ts"] }),
      row("r5", "read_files", { title: "Read a.ts", ledger: {}, files: ["a.ts"] }),
      say("b"),
    ]);
    const group = out[1] as ActivityTimelineItem;
    expect(group.steps?.map((s) => s.id)).toEqual(["r1", "r2", "r3", "r4", "r5"]);
    expect(group.steps?.some((s) => s.repeats)).toBe(false);
  });

  test("two code cells read twice; one, once", () => {
    expect(summarizeToolRun([step("c1", "Run code"), step("c2", "Run code")])).toBe("Ran code twice");
    expect(summarizeToolRun([step("c1", "Run code"), row("r", "read_files", { files: ["a.ts"] })])).toBe("Read 1 file, ran code");
  });
});

describe("Mewla for Mac's Brain: a turn's tool rows at its end (gatherTurnTools)", () => {
  const ask = (id: string): TimelineItem => ({ type: "message", id, role: "user", body: id, attachments: [] });

  test("the calls between a turn's paragraphs move after its last words, so they fold into one row there", () => {
    const items = [ask("q1"), row("r1", "run_command"), say("a"), row("r2", "run_command"), say("b"), row("r3", "read_files"), ask("q2"), say("c")];
    const gathered = gatherTurnTools(items);
    expect(gathered.map((item) => item.id)).toEqual(["q1", "a", "b", "r1", "r2", "r3", "q2", "c"]);
    const folded = createToolRunFolder()(gathered);
    expect(folded.map((item) => item.id)).toEqual(["q1", "a", "b", "r1", "q2", "c"]);
    expect((folded[3] as ActivityTimelineItem).steps?.length).toBe(3);
  });

  test("a call at work joins them, and a turn without calls is left as it was", () => {
    const running = row("live", "run_command", { tone: "running", statusKey: "running" });
    const items = [ask("q"), row("r1", "run_command"), say("a"), running];
    expect(gatherTurnTools(items).map((item) => item.id)).toEqual(["q", "a", "r1", "live"]);
    const plain = [ask("q"), say("a"), say("b")];
    expect(gatherTurnTools(plain)).toBe(plain);
  });

  test("already at the end, nothing changes (the same array back)", () => {
    const items = [ask("q"), say("a"), row("r1", "run_command"), row("r2", "edit_files" as ActivityTimelineItem["semanticKind"])];
    expect(gatherTurnTools(items)).toBe(items);
  });
});
