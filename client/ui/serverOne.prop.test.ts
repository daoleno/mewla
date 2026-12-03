// SERVER-ONE through the app's own switch (spec/INVARIANTS.md). client/core/serverOne.prop.test.ts checks the core
// stores alone; this drives client/ui/session.ts `switchTo` itself, with the real Transport and every feature that
// follows the current computer through `onTransport` (Sessions, Calendar, Triggers, Work files, Brain's snapshot),
// against two scripted computers, each on its own address (testing/fakeDaemon.ts). Steps: a switch (to either
// computer, the same one again, or none), each computer's own news while it is or is not current (frames already on
// their way to a socket the switch closed arrive after it), a dropped connection, time passing. Once the frames
// in flight are in, after every step:
//
//   - the Transport is the current computer's, and nothing is shown without a current computer;
//   - every Session, Calendar item, Trigger, Work file and Brain thread shown is the current computer's.
import { describe, expect, test } from "nsh/test";
import fc from "fast-check";
import { installPlatform } from "../core/platform";
import { nshPlatform } from "./platform";
import type { StoredServer } from "../core/servers";
import { brain, current, currentTransport, switchTo, workers } from "./session";
import { calendarItems } from "./calendar/state";
import { triggers } from "./calendar/triggerState";
import { workFiles } from "./work/state";
import { FakeDaemon, type FakeDaemonState } from "./testing/fakeDaemon";

const servers: StoredServer[] = [
  { id: "s1", name: "Desk", url: "ws://127.0.0.1:1/ws", daemonId: "a".repeat(64), daemonPublicKey: "b".repeat(64) } as StoredServer,
  { id: "s2", name: "Lab", url: "ws://127.0.0.1:2/ws", daemonId: "c".repeat(64), daemonPublicKey: "d".repeat(64) } as StoredServer,
];

const stateOf = (id: string): FakeDaemonState => ({
  calendar_items: [{ id: `${id}-cal`, title: "Standup", kind: "reminder", status: "scheduled", notify_at: "2030-01-01T09:00:00Z", next_at: "2030-01-01T09:00:00Z", timezone: "UTC", recurrence: "none", revision: 1, created_at: "", updated_at: "" }],
  triggers: [{ id: `${id}-trg`, title: "PRs", check: "true", interval_seconds: 600, work_id: `${id}-work`, updated_at: "2030-01-01T00:00:00Z", line: "Every 10 min" }],
  work_items: [{ id: `${id}-file`, path: `/w/${id}.md`, mtime: "2030-01-01T00:00:00Z", frontmatter: {} }],
  worker_sessions: [{ id: `${id}-w1`, name: `${id} worker`, status: "running", cwd: "/tmp", provider: "claude" }],
  brain: { chat_thread_id: `${id}-thread` },
});

const daemons = new Map(servers.map((server) => [server.url, new FakeDaemon(stateOf(server.id))]));
installPlatform({ ...nshPlatform(), openSocket: (url: string) => daemons.get(url)!.open() });

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
let news = 0;

type Step =
  | { kind: "switch"; to: number }
  | { kind: "news"; on: number; what: "calendar" | "trigger" | "work" | "session" | "brain" }
  | { kind: "drop"; on: number }
  | { kind: "wait"; ms: number };

const step: fc.Arbitrary<Step> = fc.oneof(
  { weight: 2, arbitrary: fc.record({ kind: fc.constant("switch" as const), to: fc.integer({ min: 0, max: 2 }) }) },
  { weight: 3, arbitrary: fc.record({ kind: fc.constant("news" as const), on: fc.integer({ min: 0, max: 1 }), what: fc.constantFrom("calendar" as const, "trigger" as const, "work" as const, "session" as const, "brain" as const) }) },
  { weight: 1, arbitrary: fc.record({ kind: fc.constant("drop" as const), on: fc.integer({ min: 0, max: 1 }) }) },
  { weight: 1, arbitrary: fc.record({ kind: fc.constant("wait" as const), ms: fc.constantFrom(0, 2, 8, 40) }) },
);

function push(server: StoredServer, what: Extract<Step, { kind: "news" }>["what"]): void {
  const daemon = daemons.get(server.url)!;
  const id = `${server.id}-${what}-${++news}`;
  switch (what) {
    case "calendar":
      return daemon.push({ type: "calendar_item_changed", calendar_item: { ...stateOf(server.id).calendar_items![0], id } });
    case "trigger":
      return daemon.push({ type: "trigger_changed", trigger: { ...stateOf(server.id).triggers![0], id } });
    case "work":
      return daemon.push({ type: "work_item_changed", id, work_item: { ...stateOf(server.id).work_items![0], id, path: `/w/${id}.md` } });
    case "session":
      return daemon.push({ type: "worker_session_upsert", worker_session: { ...stateOf(server.id).worker_sessions![0], id } });
    case "brain":
      return daemon.push({ type: "brain_snapshot", brain: { chat_thread_id: id } });
  }
}

function shownIds(): string[] {
  return [
    ...workers().map((worker) => worker.id),
    ...calendarItems().map((item) => item.id),
    ...triggers().map((trigger) => trigger.id),
    ...workFiles().map((file) => file.id),
    ...(brain()?.chat_thread_id ? [brain()!.chat_thread_id!] : []),
  ];
}

function invariants(where: string): void {
  const server = current();
  expect({ where, transport: currentTransport()?.server.id ?? null }).toEqual({ where, transport: server?.id ?? null });
  const foreign = shownIds().filter((id) => !server || !id.startsWith(`${server.id}-`));
  expect({ where, current: server?.id ?? null, foreign }).toEqual({ where, current: server?.id ?? null, foreign: [] });
}

describe("one current computer, through the app's switch", () => {
  test("prop: what is shown is the current computer's, after any switch, news, drop or late frame", async () => {
    await fc.assert(
      fc.asyncProperty(fc.array(step, { minLength: 4, maxLength: 24 }), async (steps) => {
        switchTo(servers[0]!);
        await sleep(20);
        for (const s of steps) {
          switch (s.kind) {
            case "switch":
              switchTo(servers[s.to] ?? null);
              break;
            case "news":
              push(servers[s.on]!, s.what);
              break;
            case "drop":
              daemons.get(servers[s.on]!.url)!.drop();
              break;
            case "wait":
              await sleep(s.ms);
              break;
          }
          // The frames in flight (the fake answers 1–5 ms later) are in; the next connection's are too.
          await sleep(15);
          invariants(JSON.stringify(s));
        }
      }),
      { numRuns: 40 },
    );
    switchTo(null);
  });
});
