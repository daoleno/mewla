import { describe, expect, test } from "bun:test";
import { normalizePrompt, normalizeWorker } from "../sessions/workers";
import type { BrainAsk } from "../timeline/asks";
import type { BrainCurrentWork } from "../work/types";
import { requestsOf } from "./model";
import table from "./testdata/needs-you.json";

/**
 * The app's Needs you list and the computer's count (daemon/server openRequestsOf, the dot other computers and the
 * cat show) are held to one table: a dot always leads to a row (owner 12-06: the Mac's dot led nowhere).
 */
type Case = { name: string; sessions?: Record<string, unknown>[]; brain_host?: Record<string, unknown>; current_work?: BrainCurrentWork[]; asks?: BrainAsk[]; needs_you: number };

describe("Needs you follows the computer's table", () => {
  for (const c of table.cases as Case[]) {
    test(c.name, () => {
      const workers = (c.sessions ?? []).map((raw) => normalizeWorker(raw as never, "s1", "Desk", "ws://x"));
      const host = c.brain_host ? { id: String(c.brain_host.id), prompt: normalizePrompt(c.brain_host.prompt) } : null;
      const needs = requestsOf({ workers, brainHost: host, currentWork: c.current_work ?? [], asks: c.asks ?? [], alerts: [], now: Date.parse(table.now) });
      expect(needs.length).toBe(c.needs_you);
    });
  }
});
