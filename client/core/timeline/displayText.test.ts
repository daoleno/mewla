// @ts-nocheck
import { describe, expect, test } from "bun:test";
import type { CodexConversationEvent } from "../conversation/conversation";
import { buildTimeline } from "./model";

const SCREENSHOT_DIAGRAM = `用户 / 本地 Agent
        |
        v
CLI / Skill
        |
        v
Perpetuo API  ---------------------+
        |                          |
        v                          v
   PostgreSQL               Artifact Store
        |
        | queued Job
        v
   Trusted Worker
        |
        +------ Research Engine
        |          |
        |          ├── 数据切分
        |          ├── 因果回测
        |          ├── 参数选择
        |          ├── 审计
        |          └── Evidence
        |
        v
Strategy Runtime Container
        |
        ├── 读取一条 observation
        ├── 维护内存 state
        └── 返回 target position`;

function assistant(body: string): CodexConversationEvent {
  return {
    id: "assistant-display-text",
    seq: 1,
    kind: "assistant_message",
    role: "assistant",
    body,
  };
}

function renderedBody(body: string) {
  const [item] = buildTimeline([assistant(body)]);
  expect(item?.type).toBe("message");
  return item?.type === "message" ? item.body : undefined;
}

function renderedToolBody(output: string) {
  const [item] = buildTimeline([
    {
      id: "terminal-tool-output",
      seq: 1,
      kind: "tool",
      tool_name: "exec_command",
      command: "run-demo",
      output,
      status: "done",
      exit_code: 0,
    },
  ]);
  expect(item?.type).toBe("activity");
  return item?.type === "activity" ? item.body : undefined;
}

describe("timeline display-text preservation", () => {
  test("preserves the exact mixed CJK/English fenced diagram", () => {
    const expected = `整体关系是：

\`\`\`text
${SCREENSHOT_DIAGRAM}
\`\`\`

后续说明。`;
    const rolloutText = `\u001B[32m${expected.replaceAll(
      "\n",
      "\r\n",
    )}\u001B[0m`;

    expect(renderedBody(rolloutText)).toBe(expected);
  });

  // Owner 12-11 21:07: a reply's Work line `[0G Slack](mewla://brain/work/…)` read "Slack](mewla://…)": `[0G` was taken
  // for a terminal escape with its ESC lost. A message is Markdown: only a real escape (ESC-led) is the terminal's.
  test("a message keeps bracketed words that look like an escape without its ESC", () => {
    const reply = "[0G Slack](mewla://brain/work/c8d57b6e-2bd8-43a7-9dd5-07ba3a1479e1)\nAya 在 12 月 PRD 那条消息下面问了一句。";
    expect(renderedBody(reply)).toBe(reply);
    for (const words of ["[1m bold] stays", "[2K 视频](https://example.com/v)", "see [3H] and [?25l]", "[2K[1G] as written"]) {
      expect(renderedBody(words)).toBe(words);
    }
    const [item] = buildTimeline([{ ...assistant("[0G 手机端 C 线](mewla://brain/work/5f8a460c)"), kind: "user_message", role: "user" }]);
    expect(item?.type === "message" ? item.body : undefined).toBe("[0G 手机端 C 线](mewla://brain/work/5f8a460c)");
  });

  test("a message still loses a real terminal escape", () => {
    expect(renderedBody("\u001B[1m[0G Slack](mewla://brain/work/w1)\u001B[0m\u0007")).toBe("[0G Slack](mewla://brain/work/w1)");
  });

  test("cleans terminal spinners without touching indentation or diagrams", () => {
    const firstOutput = `⠋ Loading context
    indented prose
        |
        \\
        +------ branch
        ├── child`;
    const secondOutput = `  ⠙ Reading files
        └── leaf
| literal pipe
\\ literal backslash
+ literal plus
Done`;

    expect(renderedToolBody(firstOutput)).toBe(`Loading context
    indented prose
        |
        \\
        +------ branch
        ├── child`);
    expect(renderedToolBody(secondOutput)).toBe(`Reading files
        └── leaf
| literal pipe
\\ literal backslash
+ literal plus
Done`);
  });
});
