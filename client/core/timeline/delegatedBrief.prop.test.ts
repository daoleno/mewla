// Bug 0b7d342fb: a delegated Worker's brief ("Execute: <task>\n\nMewla lifecycle protocol:\n…") showed in its Session's
// chat as the person's bubble, protocol and all. Property: for any brief of that shape, the timeline row carries the
// task alone (never the protocol), a brief with no task is no row, and the person's own messages around it are untouched.
import { expect, test } from "bun:test";
import fc from "fast-check";
import type { CodexConversationEvent } from "../conversation/conversation";
import { buildTimeline } from "./model";

const line = fc.array(fc.stringMatching(/^[a-z0-9.,]{1,8}$/), { minLength: 1, maxLength: 6 }).map((words) => words.join(" "));
const task = fc.oneof(fc.constant(""), fc.array(line, { minLength: 1, maxLength: 3 }).map((lines) => lines.join("\n")));
const protocol = fc.array(line, { maxLength: 4 }).map((lines) => ["Mewla lifecycle protocol:", ...lines].join("\n"));

const event = (id: string, seq: number, body: string) =>
  ({ id, seq, kind: "user_message", body, timestamp: `2026-11-12T17:29:0${seq}Z` }) as CodexConversationEvent;

test("prop: a delegated brief shows its task alone, never Mewla's protocol", () => {
  fc.assert(
    fc.property(task, protocol, fc.constantFrom(" ", "\n\n", "\n"), fc.constantFrom("\n\n", "\n"), line, (job, rules, afterIntent, beforeProtocol, mine) => {
      const brief = `Execute:${job ? afterIntent : "\n\n"}${job}${beforeProtocol}${rules}`;
      const items = buildTimeline([event("b", 1, brief), event("u", 2, mine)]);
      const own = items.find((item) => item.id === "u");
      expect(own).toMatchObject({ type: "message", role: "user", body: mine });
      expect(own).not.toHaveProperty("delegatedTask");
      const row = items.find((item) => item.id === "b") as { delegatedTask?: string } | undefined;
      if (!job.trim()) {
        expect(row).toBeUndefined();
      } else {
        expect(row?.delegatedTask).toBe(job.trim());
        expect(row?.delegatedTask).not.toContain("Mewla lifecycle protocol");
      }
    }),
  );
});
