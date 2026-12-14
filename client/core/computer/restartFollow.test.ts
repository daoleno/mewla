import { describe, expect, test } from "bun:test";
import { afterCheck, followRestart, openedOn, restartTryFor, restartTryWords, type RestartIO, type RestartReading, type RestartTry } from "./restartFollow";
import type { GrantState } from "../settings/macGrants";

type R = RestartReading<string>;
const reading = (state: GrantState, started = "p1"): R => ({ state, started, status: `${state}@${started}` });
const away = () => new Error("daemon restarting");

/** A daemon scripted read by read (a reading, or away), its answer to the request, and the person still here or not. */
function rig(options: { answer?: R | Error; reads?: Array<R | Error>; current?: () => boolean }) {
  const reads = [...(options.reads ?? [])];
  let clock = 0;
  const log = { requests: 0, reads: 0, most: 0, inFlight: 0, back: 0 };
  const io: RestartIO<string> = {
    async request() {
      log.requests++;
      if (options.answer instanceof Error) throw options.answer;
      return options.answer ?? reading("restart");
    },
    async read() {
      log.reads++;
      log.inFlight++;
      log.most = Math.max(log.most, log.inFlight);
      try {
        const next = reads.length ? reads.shift()! : (options.reads?.at(-1) ?? reading("restart"));
        if (next instanceof Error) throw next;
        return next;
      } finally {
        log.inFlight--;
      }
    },
    current: options.current ?? (() => true),
    sleep: async (ms) => {
      clock += ms;
    },
    now: () => clock,
  };
  return { io, log, onBack: () => log.back++ };
}

describe("Restart Mewla, followed to what it did", () => {
  test("away, then a new process that reads granted: in effect, from that reading only", async () => {
    const r = rig({ reads: [reading("restart"), away(), away(), reading("granted", "p2")] });
    const end = await followRestart(r.io, { onBack: r.onBack });
    expect(end).toEqual({ end: "in_effect", status: "granted@p2", started: "p2", back: true });
    expect(r.log.requests).toBe(1);
    expect(r.log.back).toBe(1);
  });

  test("the daemon's own answer (before it restarts) and readings of the same process are not the restart", async () => {
    // The request answers restart; the same process reads restart until the bound: no sign it restarted.
    const r = rig({ reads: [reading("restart", "p1")] });
    const end = await followRestart(r.io, { limit: 10_000 });
    expect(end.end).toBe("unconfirmed");
    expect(r.log.requests).toBe(1);
    expect(r.log.most).toBe(1);
  });

  test("a new process that still waits: still_waiting, at once (no waiting out the bound, no second request)", async () => {
    for (const reads of [[away(), reading("restart", "p2")], [reading("restart", "p2")]]) {
      const r = rig({ reads });
      const end = await followRestart(r.io, { onBack: r.onBack });
      expect(end).toEqual({ end: "still_waiting", status: "restart@p2", started: "p2", back: true });
      expect(r.log.reads).toBe(reads.length);
      expect(r.log.requests).toBe(1);
      expect(r.log.back).toBe(1);
    }
  });

  // REVIEW-5b2c3b67d: a read that fails and the same process answering again is the network, not the restart.
  test("a failed read, then the same process still waiting: read on, and the restart that comes after is what it says", async () => {
    const r = rig({ reads: [away(), reading("restart", "p1"), reading("restart", "p1"), away(), reading("granted", "p2")] });
    const end = await followRestart(r.io, { onBack: r.onBack });
    expect(end).toEqual({ end: "in_effect", status: "granted@p2", started: "p2", back: true });
    expect(r.log.requests).toBe(1);
    expect(r.log.reads).toBe(5);
    // "Mewla is back" once, for the new process only (not for p1 answering after the failed read).
    expect(r.log.back).toBe(1);
    // And when the new process still waits: still_waiting from it, not from p1.
    const waits = rig({ reads: [away(), reading("restart", "p1"), away(), reading("restart", "p2")] });
    expect(await followRestart(waits.io)).toEqual({ end: "still_waiting", status: "restart@p2", started: "p2", back: true });
  });

  test("a failed read, then the same process to the bound: it didn't restart (unconfirmed, told by p1), never still_waiting", async () => {
    const r = rig({ reads: [away(), reading("restart", "p1")] });
    const end = await followRestart(r.io, { limit: 10_000, onBack: r.onBack });
    expect(end).toEqual({ end: "unconfirmed", status: "restart@p1", started: "p1" });
    expect(r.log.back).toBe(0);
  });

  test("a failed read, then the same process reads off: changed, and not after a restart", async () => {
    const r = rig({ reads: [away(), reading("off", "p1")] });
    expect(await followRestart(r.io)).toEqual({ end: "changed", status: "off@p1", started: "p1", back: false });
  });

  test("an older daemon (no process named): away and back still waiting is the same step, never said to be a restart; answering all along is no telling either", async () => {
    const old = (state: GrantState): R => ({ state, status: state });
    const back = rig({ answer: old("restart"), reads: [away(), old("restart")] });
    expect(await followRestart(back.io, { onBack: back.onBack })).toEqual({ end: "still_waiting", status: "restart", back: false, unsure: true });
    expect(back.log.back).toBe(1);
    const along = rig({ answer: old("restart"), reads: [old("restart")] });
    expect(await followRestart(along.io, { limit: 5_000 })).toEqual({ end: "unconfirmed", status: "restart", unsure: true });
    // Granted is in effect whoever answered it; off is changed, without a restart said.
    expect((await followRestart(rig({ answer: old("restart"), reads: [away(), old("granted")] }).io)).end).toBe("in_effect");
    expect(await followRestart(rig({ answer: old("restart"), reads: [away(), old("off")] }).io)).toMatchObject({ end: "changed", back: false, unsure: true });
  });

  test("after an update, not given: it reads off, the row's guide takes over", async () => {
    const r = rig({ reads: [away(), reading("off", "p2")] });
    expect(await followRestart(r.io)).toEqual({ end: "changed", status: "off@p2", started: "p2", back: true });
  });

  test("off before any sign of the restart (the same process, never away): changed, but not after a restart", async () => {
    const r = rig({ reads: [reading("off", "p1")] });
    expect(await followRestart(r.io)).toMatchObject({ end: "changed", back: false });
  });

  test("readings without the permission are no word on it: never changed; answering to the bound without it is unread, told by the process before", async () => {
    const none = (started: string): R => ({ state: undefined, started, status: `none@${started}` });
    // A new process that has not read it: unread (it restarted), told by p1 so Check again sees p2 as the restart.
    const back = rig({ reads: [away(), none("p2")] });
    expect(await followRestart(back.io, { limit: 10_000 })).toEqual({ end: "unread", started: "p1", back: true });
    const same = rig({ reads: [none("p1")] });
    expect(await followRestart(same.io, { limit: 10_000 })).toEqual({ end: "unread", started: "p1", back: false });
    // And once the permission is read again, it ends on that reading.
    const late = rig({ reads: [away(), none("p2"), reading("granted", "p2")] });
    expect((await followRestart(late.io)).end).toBe("in_effect");
  });

  test("away to the bound: no_answer, never a reading of not allowed", async () => {
    const r = rig({ reads: [away()] });
    const end = await followRestart(r.io, { limit: 10_000 });
    // The process it last heard from (the request's), for Check again to tell a new one.
    expect(end).toEqual({ end: "no_answer", started: "p1", back: false });
    // A new process heard, then away again at the bound: still no answer, told by the process before the restart.
    const later = rig({ reads: [reading("restart", "p1"), away(), { state: undefined, started: "p2", status: "none@p2" }, away()] });
    expect(await followRestart(later.io, { limit: 10_000 })).toEqual({ end: "no_answer", started: "p1", back: false });
  });

  test("the request fails: failed, with its reason, and nothing read", async () => {
    const r = rig({ answer: new Error("restart Mewla: exit status 1") });
    const end = await followRestart(r.io);
    expect(end.end).toBe("failed");
    expect(String(end.error)).toContain("exit status 1");
    expect(r.log.reads).toBe(0);
  });

  test("the person moved on (another computer, away and back, the page gone) while it waits: stale, whatever comes back", async () => {
    let here = true;
    const r = rig({ reads: [away(), reading("granted", "p2")], current: () => here });
    const following = followRestart({ ...r.io, read: async () => { here = false; return r.io.read(); } });
    expect((await following).end).toBe("stale");
    // Moved on before the request answered: stale too, even for a failure.
    let there = true;
    const f = rig({ answer: new Error("boom"), current: () => there });
    expect((await followRestart({ ...f.io, request: async () => { there = false; return f.io.request(); } })).end).toBe("stale");
  });
});

describe("what a try leaves on the row", () => {
  const tried = (end: RestartTry["end"], started = "p1"): RestartTry => ({ serverId: "s1", switches: 3, permission: "screen_recording", end, started });

  test("applies to the same computer, switch, permission, and only while the grant still waits", () => {
    const at = { serverId: "s1", switches: 3, permission: "screen_recording", state: "restart" as const };
    expect(restartTryFor(tried("unconfirmed"), at)?.end).toBe("unconfirmed");
    expect(restartTryFor(tried("unconfirmed"), { ...at, serverId: "s2" })).toBeNull();
    // A switch away and back: kept while the reading is from the same Mewla process; dropped for another process, or
    // where neither names one.
    expect(restartTryFor(tried("still_waiting"), { ...at, switches: 5, started: "p1" })?.end).toBe("still_waiting");
    expect(restartTryFor({ ...tried("unconfirmed"), started: undefined }, { ...at, switches: 4 })).toBeNull();
    expect(restartTryFor({ ...tried("unconfirmed"), started: undefined }, { ...at, started: "p2" })?.end).toBe("unconfirmed");
    expect(restartTryFor(tried("unconfirmed"), { ...at, permission: "accessibility" })).toBeNull();
    expect(restartTryFor(tried("unconfirmed"), { ...at, state: "granted" })).toBeNull();
    expect(restartTryFor(null, at)).toBeNull();
  });

  // REVIEW-5b2c3b67d: the row's own reading of a new process and Check again on that reading say the same.
  test("a reading of another process still waiting: the row and Check again both make it the restart done, on any switch", () => {
    const at = { serverId: "s1", switches: 3, permission: "screen_recording", state: "restart" as const, started: "p2" };
    for (const end of ["unconfirmed", "no_answer", "unread", "failed", "still_waiting"] as const) {
      const was = { ...tried(end), opened: true, reason: "x" };
      const shown = restartTryFor(was, at);
      expect(shown).toEqual(afterCheck(was, at));
      expect(shown).toEqual({ serverId: "s1", switches: 3, permission: "screen_recording", end: "still_waiting", started: "p2", opened: false });
      expect(restartTryFor(was, { ...at, switches: 9 })).toEqual(shown);
    }
    // The last step stays the last step (no round of restarts again).
    expect(restartTryFor({ ...tried("still_waiting"), again: true }, at)).toMatchObject({ end: "still_waiting", again: true });
    // The same process: the try as it is (its reading may be from before the restart was asked).
    expect(restartTryFor(tried("no_answer"), { ...at, started: "p1" })?.end).toBe("no_answer");
  });

  test("System Settings opened on a row: the try it shows is marked, a new process's too", () => {
    expect(openedOn(tried("still_waiting", "p2"), "p2")).toMatchObject({ end: "still_waiting", started: "p2", opened: true });
    expect(openedOn(tried("unconfirmed"), "p2")).toMatchObject({ end: "still_waiting", started: "p2", opened: true });
    expect(openedOn(tried("unconfirmed"), "p1")).toEqual(tried("unconfirmed"));
    expect(openedOn(null, "p1")).toBeNull();
  });

  test("an older daemon (no process named): Check again still waiting after quit (or away) is System Settings, unsaid restart", () => {
    const old = (end: RestartTry["end"]): RestartTry => ({ ...tried(end), started: undefined, unsure: true });
    for (const end of ["unconfirmed", "no_answer", "unread"] as const) {
      expect(afterCheck(old(end), { state: "restart" })).toMatchObject({ end: "still_waiting", unsure: true, opened: false });
    }
    expect(afterCheck({ ...old("still_waiting"), opened: true }, { state: "restart" })).toMatchObject({ end: "still_waiting", opened: true });
  });

  test("Check again: a new process still waiting is the restart done; off or granted ends the try", () => {
    expect(afterCheck(tried("unconfirmed"), { state: "restart", started: "p2" })?.end).toBe("still_waiting");
    expect(afterCheck(tried("unconfirmed"), { state: "restart", started: "p1" })?.end).toBe("unconfirmed");
    expect(afterCheck(tried("no_answer"), { state: "restart", started: "p1" })?.end).toBe("unconfirmed");
    expect(afterCheck(tried("unread"), { state: "restart", started: "p1" })?.end).toBe("unconfirmed");
    expect(afterCheck(tried("unread"), { state: "restart", started: "p2" })?.end).toBe("still_waiting");
    expect(afterCheck(tried("no_answer"), { state: "restart", started: "p2" })?.end).toBe("still_waiting");
    // A new process after System Settings was opened: the step starts over (open it again), not Restart.
    expect(afterCheck({ ...tried("still_waiting"), opened: true }, { state: "restart", started: "p2" })).toMatchObject({ end: "still_waiting", opened: false });
    expect(afterCheck(tried("still_waiting"), { state: "granted", started: "p2" })).toBeNull();
    expect(afterCheck(tried("failed"), { state: "off", started: "p1" })).toBeNull();
  });

  test("each end has a short line and a step that is not Restart Mewla again (but after a failed request)", () => {
    const here = { thisMac: true, name: "Desk", permission: "Screen recording" };
    const lab = { thisMac: false, name: "Lab", permission: "Screen recording" };
    // Still waiting: System Settings on the list (the daemon opens it, this Mac's too), then one restart more.
    expect(restartTryWords(tried("still_waiting"), here)).toMatchObject({ button: "Open System Settings", next: "settings",
      line: "Mewla restarted and macOS still doesn't let it use Screen recording. In System Settings, turn Mewla off and on again, or quit Mewla and open it again." });
    expect(restartTryWords(tried("still_waiting"), lab)).toMatchObject({ button: "Open System Settings", next: "settings" });
    expect(restartTryWords(tried("still_waiting"), lab).line).toContain("on Lab");
    expect(restartTryWords({ ...tried("still_waiting"), opened: true }, here)).toMatchObject({ button: "Restart Mewla", next: "restart",
      line: "Once Mewla is off and on again in System Settings, restart Mewla." });
    expect(restartTryWords({ ...tried("still_waiting"), opened: true }, lab).line).toBe("Once Mewla is off and on again in System Settings on Lab, restart Mewla.");
    // Still waiting after that restart too: no restart and no System Settings again; the whole app, then Check again.
    expect(restartTryWords({ ...tried("still_waiting"), opened: true, again: true }, here)).toEqual({ button: "Check again", next: "check",
      line: "Mewla still can't use Screen recording. Quit Mewla and open it again, then check again. If it still waits, remove Mewla from the list in System Settings and add it again." });
    expect(afterCheck({ ...tried("still_waiting"), again: true }, { state: "restart", started: "p2" })).toMatchObject({ end: "still_waiting", again: true });
    expect(restartTryWords(tried("unconfirmed"), here)).toMatchObject({ button: "Check again", next: "check" });
    expect(restartTryWords(tried("no_answer"), lab).line).toBe("Lab hasn't answered since Mewla was asked to restart. Check again once it's back.");
    expect(restartTryWords(tried("unread"), lab)).toEqual({ line: "Mewla on Lab hasn't read Screen recording yet. Check again in a moment.", button: "Check again", next: "check" });
    // An older daemon: the same steps, never a word that it restarted or that it did not.
    expect(restartTryWords({ ...tried("still_waiting"), unsure: true }, lab)).toEqual({ button: "Open System Settings", next: "settings",
      line: "macOS still doesn't let Mewla on Lab use Screen recording. In System Settings there, turn Mewla off and on again, or quit Mewla there and open it again." });
    expect(restartTryWords({ ...tried("unconfirmed"), unsure: true }, here).line).toBe("Mewla doesn't say whether it restarted. Quit Mewla and open it again, then check again.");
    expect(restartTryWords({ ...tried("failed"), reason: "exit status 1" }, here)).toMatchObject({ button: "Try again", next: "restart" });
    expect(restartTryWords({ ...tried("failed"), reason: "restart Mewla: exit status 1" }, here).line).toBe("Mewla couldn't restart (exit status 1). Try again, or quit Mewla and open it again.");
    for (const end of ["still_waiting", "unconfirmed", "no_answer", "unread", "failed"] as const) {
      for (const where of [here, lab]) {
        const { line } = restartTryWords({ ...tried(end), opened: end === "still_waiting" && where === lab }, where);
        // Never "allowed" while the grant waits; never not allowed for a computer away.
        expect(line).not.toMatch(/(?<!not )\ballowed\b|not allowed/i);
      }
    }
  });
});
