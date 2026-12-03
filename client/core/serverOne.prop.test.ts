// SERVER-ONE (spec/INVARIANTS.md): exactly one computer is current, and a switch rebinds or clears the old one's
// state. The app's switch (client/ui/session.ts `switchTo`) closes the old computer's feature stores and Transport
// and makes new ones on the next computer's. This model drives the real core stores that follow it (CalendarModel
// with the phone's alert host, TriggersModel, WorkItems) through switches, connects, drops, frames, late frames on
// a closed Transport, replies and errors, and alert answers taken on the phone's notifications for either computer,
// on fake Transports that behave like core/transport.ts (a closed or dropped one fails what is pending and sends
// nothing). After every step:
//
//   - a request goes only to its own computer: nothing on a computer's Transport names another computer's item;
//   - a closed store is silent: its listeners never run again and it arms no alerts;
//   - the current stores show only what the current computer sent since they were made;
//   - armed alerts are the current computer's.
//
// At the end every computer is made current, connected and answered in turn: each Done or Snooze taken on a
// notification reaches its own computer (a switch, a drop or a timeout never loses one; only the computer saying
// the item is gone ends it).
import { expect, test } from "bun:test";
import fc from "fast-check";
import type { ArmedAlert, NativeAlertAction } from "./calendar/alerts";
import { CalendarModel, type AlertHost } from "./calendar/calendar";
import type { CalendarItem } from "./calendar/model";
import type { Frame, RequestOptions } from "./transport";
import { TriggersModel } from "./triggers/triggers";
import { WorkItems } from "./work/workItems";

const NOW = Date.parse("2026-07-14T09:00:00Z");
/** Lets every promise chain run out, then the alert timer (setTimeout 0), then its chains again. */
const flush = async () => {
  for (let round = 0; round < 2; round++) {
    for (let i = 0; i < 30; i++) await Promise.resolve();
    await new Promise((resolve) => setTimeout(resolve, 0));
  }
};

type Pending = { type: string; body: Record<string, unknown>; reply: string; resolve: (frame: Frame) => void; reject: (error: Error) => void };

/** A Transport as core/transport.ts behaves for its users: a closed or dropped one fails what is pending. */
class FakeTransport {
  state = "connecting";
  closed = false;
  sent: Frame[] = [];
  asked: { type: string; body: Record<string, unknown> }[] = [];
  pending: Pending[] = [];
  private listeners = new Map<string, Set<(frame: Frame) => void>>();
  constructor(readonly server: string) {}
  on(type: string, listener: (frame: Frame) => void) {
    const set = this.listeners.get(type) ?? new Set();
    this.listeners.set(type, set);
    set.add(listener);
    return () => set.delete(listener);
  }
  emit(frame: Frame) {
    this.listeners.get(frame.type)?.forEach((listener) => listener(frame));
  }
  send(frame: Frame) {
    if (this.state !== "connected") throw new Error("Daemon is not connected.");
    this.sent.push(frame);
  }
  request<T>(type: string, body: Record<string, unknown>, options: RequestOptions): Promise<T> {
    return new Promise<T>((resolve, reject) => {
      if (this.state !== "connected") return reject(new Error("Daemon is not connected."));
      this.asked.push({ type, body });
      this.pending.push({ type, body, reply: options.reply, resolve: resolve as (frame: Frame) => void, reject });
    });
  }
  connect() {
    this.state = "connected";
    this.emit({ type: "connected" });
  }
  drop() {
    this.state = "connecting";
    for (const p of this.pending.splice(0)) p.reject(new Error("Daemon is not connected."));
    this.emit({ type: "disconnected" });
  }
  close() {
    this.closed = true;
    this.state = "idle";
    for (const p of this.pending.splice(0)) p.reject(new Error("Daemon is not connected."));
    this.emit({ type: "disconnected", intentional: true });
  }
}

/** The phone's alert host, one for every computer. */
class FakeAlerts implements AlertHost {
  armed: ArmedAlert[][] = [];
  actions: NativeAlertAction[] = [];
  async schedule(alerts: ArmedAlert[]) {
    this.armed.push(alerts);
  }
  async cancelItem() {}
  async takeActions() {
    return this.actions.splice(0);
  }
}

const item = (id: string, revision = 1): CalendarItem => ({
  id, title: id, kind: "reminder", status: "scheduled", notify_at: "2026-07-14T15:30:00Z", timezone: "UTC", recurrence: "none",
  next_at: "2026-07-14T15:30:00Z", created_at: "", updated_at: "", revision,
});

type Step =
  | { kind: "switch"; to: number }
  | { kind: "connect" }
  | { kind: "drop" }
  | { kind: "frame"; what: "calendar" | "calendar-change" | "triggers" | "work"; n: number }
  | { kind: "late"; n: number }
  | { kind: "native"; server: number; n: number; type: "done" | "snooze" }
  | { kind: "answer"; index: number; how: "ok" | "gone" | "timeout" };

const step: fc.Arbitrary<Step> = fc.oneof(
  fc.record({ kind: fc.constant("switch" as const), to: fc.integer({ min: 0, max: 1 }) }),
  fc.constant({ kind: "connect" as const }),
  fc.constant({ kind: "drop" as const }),
  fc.record({ kind: fc.constant("frame" as const), what: fc.constantFrom("calendar" as const, "calendar-change" as const, "triggers" as const, "work" as const), n: fc.integer({ min: 0, max: 3 }) }),
  fc.record({ kind: fc.constant("late" as const), n: fc.integer({ min: 0, max: 3 }) }),
  fc.record({ kind: fc.constant("native" as const), server: fc.integer({ min: 0, max: 1 }), n: fc.integer({ min: 0, max: 3 }), type: fc.constantFrom("done" as const, "snooze" as const) }),
  fc.record({ kind: fc.constant("answer" as const), index: fc.nat(), how: fc.constantFrom("ok" as const, "gone" as const, "timeout" as const) }),
);

let run = 0;

async function check(steps: Step[]): Promise<void> {
  // Server ids are new each run: the Calendar's waiting alert answers are shared by the whole app.
  run++;
  const names = [`a${run}`, `b${run}`];
  const alerts = new FakeAlerts();
  const transports: FakeTransport[] = [];
  type Stores = { server: string; transport: FakeTransport; calendar: CalendarModel; triggers: TriggersModel; work: WorkItems; heard: number; heardAtClose: number; sentItems: Set<string>; sentTriggers: Set<string>; sentWork: Set<string> };
  let current: Stores | null = null;
  const closedStores: Stores[] = [];
  const taken: NativeAlertAction[] = [];
  /** Each native answer's end: reached its computer (answered ok), or its computer said the item is gone. */
  const settled = new Set<NativeAlertAction>();

  const switchTo = (server: string) => {
    if (current) {
      // client/ui/session.ts switchTo: each feature's cleanup closes its store, then the Transport closes.
      current.calendar.close();
      current.triggers.close();
      current.work.close();
      current.heardAtClose = current.heard;
      closedStores.push(current);
      current.transport.close();
    }
    const transport = new FakeTransport(server);
    transports.push(transport);
    const stores: Stores = {
      server, transport,
      calendar: new CalendarModel(server, transport, alerts, () => NOW),
      triggers: new TriggersModel(server, transport),
      work: new WorkItems(transport),
      heard: 0, heardAtClose: -1, sentItems: new Set(), sentTriggers: new Set(), sentWork: new Set(),
    };
    const heard = () => stores.heard++;
    stores.calendar.onChange(heard);
    stores.triggers.onChange(heard);
    stores.work.onChange(heard);
    current = stores;
  };

  const invariants = (where: string) => {
    for (const transport of transports) {
      for (const asked of transport.asked) {
        const id = String(asked.body.id ?? "");
        expect({ where, server: transport.server, asked: asked.type, id }).toEqual({ where, server: transport.server, asked: asked.type, id: id.startsWith(`${transport.server}-`) ? id : `${transport.server}-…` });
      }
    }
    for (const stores of closedStores) {
      expect({ where, server: stores.server, closedStoreHeard: stores.heard }).toEqual({ where, server: stores.server, closedStoreHeard: stores.heardAtClose });
    }
    const now = current as Stores | null;
    if (now) {
      for (const i of now.calendar.items) expect(now.sentItems.has(i.id)).toBe(true);
      for (const t of now.triggers.triggers) expect(now.sentTriggers.has(t.id)).toBe(true);
      for (const id of now.work.items.keys()) expect(now.sentWork.has(id)).toBe(true);
      const last = alerts.armed.at(-1);
      if (last) for (const alert of last) expect({ where, armedFor: alert.serverId }).toEqual({ where, armedFor: alert.serverId === now.server ? now.server : `${now.server}?` });
    }
  };

  const answer = (transport: FakeTransport, index: number, how: "ok" | "gone" | "timeout") => {
    if (transport.pending.length === 0) return;
    const p = transport.pending.splice(index % transport.pending.length, 1)[0]!;
    const id = String(p.body.id ?? "");
    const action = taken.find((a) => !settled.has(a) && a.serverId === transport.server && a.itemId === id && (p.type === `${a.type}_calendar_item`));
    if (how === "ok") {
      if (action) settled.add(action);
      p.resolve({ type: p.reply, request_id: "r", calendar_item: item(id, 2), trigger: { id, updated_at: new Date(NOW).toISOString() } });
    } else if (how === "gone") {
      if (action) settled.add(action);
      p.reject(new Error("calendar item not found"));
    } else {
      p.reject(new Error("Calendar request timed out."));
    }
  };

  const apply = async (s: Step) => {
    const now = current as Stores | null;
    switch (s.kind) {
      case "switch":
        switchTo(names[s.to]!);
        break;
      case "connect":
        if (now && now.transport.state !== "connected") now.transport.connect();
        break;
      case "drop":
        if (now && now.transport.state === "connected") now.transport.drop();
        break;
      case "frame": {
        if (!now || now.transport.state !== "connected") break;
        const id = `${now.server}-${s.what === "work" ? "w" : s.what === "triggers" ? "t" : "i"}${s.n}`;
        if (s.what === "calendar") {
          now.sentItems.add(id);
          now.transport.emit({ type: "calendar_items_snapshot", calendar_items: [item(id)] });
        } else if (s.what === "calendar-change") {
          now.sentItems.add(id);
          now.transport.emit({ type: "calendar_item_changed", calendar_item: item(id) });
        } else if (s.what === "triggers") {
          now.sentTriggers.add(id);
          now.transport.emit({ type: "triggers_snapshot", triggers: [{ id, title: id, updated_at: new Date(NOW).toISOString() }] });
        } else {
          now.sentWork.add(id);
          now.transport.emit({ type: "work_items_snapshot", work_items: [{ id, path: `/w/${id}.md` }] });
        }
        break;
      }
      case "late": {
        // A frame on a Transport no longer current (core/transport.ts drops them; a store must not need that).
        const old = closedStores.at(-1);
        if (!old) break;
        const id = `${old.server}-i${s.n}`;
        old.transport.emit({ type: "calendar_items_snapshot", calendar_items: [item(id)] });
        old.transport.emit({ type: "triggers_snapshot", triggers: [{ id, title: id, updated_at: new Date(NOW).toISOString() }] });
        old.transport.emit({ type: "work_items_snapshot", work_items: [{ id, path: `/w/${id}.md` }] });
        break;
      }
      case "native": {
        const action: NativeAlertAction = { type: s.type, itemId: `${names[s.server]}-i${s.n}`, serverId: names[s.server]!, minutes: 30, atMs: NOW };
        // One answer per item at a time, as a notification is answered once.
        if (taken.some((a) => !settled.has(a) && a.serverId === action.serverId && a.itemId === action.itemId)) break;
        taken.push(action);
        alerts.actions.push(action);
        break;
      }
      case "answer":
        if (now) answer(now.transport, s.index, s.how);
        break;
    }
    await flush();
    invariants(JSON.stringify(s));
  };

  for (const s of steps) await apply(s);
  // Drain: each computer in turn, connected, every request answered.
  for (let round = 0; round < 3; round++) {
    for (const name of names) {
      switchTo(name);
      (current as unknown as Stores).transport.connect();
      for (let i = 0; i < 20; i++) {
        await flush();
        const t = (current as unknown as Stores).transport;
        if (t.pending.length === 0) break;
        answer(t, 0, "ok");
      }
      await flush();
      invariants(`drain ${name}`);
    }
  }
  const lost = taken.filter((a) => !settled.has(a));
  expect({ lost }).toEqual({ lost: [] });
  current = null;
}

test("prop: one current computer; a switch never sends to, shows or loses across computers", async () => {
  await fc.assert(fc.asyncProperty(fc.array(step, { maxLength: 40 }), check), { numRuns: 200 });
}, 120_000);

// Found by the model above (SERVER-ONE): a Done taken on computer B's notification, B made current and connected
// (the Calendar replays the Done), then a switch to A before B answered: the replay took it off the waiting list and
// its failure read as "gone", so B never heard it and kept alerting.
test("a Done taken on a notification survives a switch away before its computer answers", async () => {
  run++;
  const [a, b] = [`a${run}`, `b${run}`];
  const alerts = new FakeAlerts();
  alerts.actions.push({ type: "done", itemId: `${b}-i0`, serverId: b, minutes: 0, atMs: NOW });
  const onB = new FakeTransport(b);
  const calendarB = new CalendarModel(b, onB, alerts, () => NOW);
  onB.connect();
  await flush();
  expect(onB.asked.map((r) => r.body.id)).toEqual([`${b}-i0`]);
  calendarB.close();
  onB.close();
  const onA = new FakeTransport(a);
  const calendarA = new CalendarModel(a, onA, alerts, () => NOW);
  onA.connect();
  await flush();
  expect(onA.asked).toEqual([]);
  calendarA.close();
  onA.close();
  const again = new FakeTransport(b);
  new CalendarModel(b, again, alerts, () => NOW);
  again.connect();
  await flush();
  expect(again.asked.map((r) => `${r.type} ${r.body.id}`)).toEqual([`done_calendar_item ${b}-i0`]);
});

// Found by the model above (SERVER-ONE): after a switch from A to B the phone kept A's alerts armed until B's list
// came, which never comes while B is offline: A's reminders kept firing for a computer that is not current.
test("a switch takes the last computer's alerts off the phone at once; a start on the same computer keeps them", async () => {
  run++;
  const [a, b] = [`a${run}`, `b${run}`];
  const alerts = new FakeAlerts();
  const onA = new FakeTransport(a);
  const calendarA = new CalendarModel(a, onA, alerts, () => NOW);
  onA.connect();
  onA.emit({ type: "calendar_items_snapshot", calendar_items: [item(`${a}-i0`)] });
  await flush();
  expect(alerts.armed.at(-1)?.map((alert) => alert.serverId)).toEqual([a]);
  calendarA.close();
  onA.close();
  // The app starts again on A, offline: what it armed stays.
  const restart = new CalendarModel(a, new FakeTransport(a), alerts, () => NOW);
  await flush();
  expect(alerts.armed.at(-1)?.map((alert) => alert.serverId)).toEqual([a]);
  restart.close();
  // A switch to B, offline: A's alerts go.
  new CalendarModel(b, new FakeTransport(b), alerts, () => NOW);
  await flush();
  expect(alerts.armed.at(-1)).toEqual([]);
});
