import { describe, expect, test } from "bun:test";
import { PACKAGE_CHECK_EVERY_MS, PACKAGE_MEMORY_KEY, AWAY_BEFORE_RESTART_MS, EARLY_CHECK_EVERY_MS, newestOffer, NEWER_COMPUTER_CHECK_MS, PackageUpdates, mayRestartOnReturn, runningBuildLine, type PackageUpdater } from "./packageUpdate";

type Offer = { version: string; build: number };

/** A phone's storage, kept from one start to the next. */
function phone() {
  const kept = new Map<string, string>();
  return { getItem: async (key: string) => kept.get(key) ?? null, setItem: async (key: string, value: string) => void kept.set(key, value) };
}

function fake(offer: Offer | null | Error, run: Partial<PackageUpdater> = {}) {
  const calls = { check: 0, download: 0, restart: 0, logs: [] as string[] };
  let now = 1_000;
  const updater: PackageUpdater = {
    running: { version: "0.4.90", build: 49099 },
    trialFailed: false,
    storage: phone(),
    check: async () => {
      calls.check++;
      if (offer instanceof Error) throw offer;
      return offer;
    },
    download: async () => void calls.download++,
    restart: async () => void calls.restart++,
    sleep: async (ms) => void (now += ms),
    now: () => now,
    log: (message) => calls.logs.push(message),
    ...run,
  };
  return { calls, updater, advance: (ms: number) => (now += ms) };
}

describe("PackageUpdates", () => {
  test("downloads what the feed offers at start, once per build", async () => {
    const { calls, updater, advance } = fake({ version: "0.4.91", build: 49199 });
    const updates = new PackageUpdates(updater);
    await updates.start();
    expect(calls).toMatchObject({ check: 1, download: 1 });
    advance(PACKAGE_CHECK_EVERY_MS);
    await updates.foreground();
    expect(calls).toMatchObject({ check: 2, download: 1 });
  });

  test("the foreground looks again only after ten minutes", async () => {
    const { calls, updater, advance } = fake(null);
    const updates = new PackageUpdates(updater);
    await updates.start();
    advance(PACKAGE_CHECK_EVERY_MS - 1);
    await updates.foreground();
    expect(calls.check).toBe(1);
    advance(1);
    await updates.foreground();
    expect(calls.check).toBe(2);
    expect(calls.download).toBe(0);
  });

  test("a failed check is logged and does not throw", async () => {
    const { calls, updater } = fake(new Error("package refused: the signature does not verify"));
    await new PackageUpdates(updater).start();
    expect(calls.download).toBe(0);
    expect(calls.logs).toEqual(["[ota] check failed: package refused: the signature does not verify"]);
  });

  test("overlapping looks share one check", async () => {
    const { calls, updater } = fake(null);
    const updates = new PackageUpdates(updater);
    await Promise.all([updates.start(), updates.start()]);
    expect(calls.check).toBe(1);
  });
});

describe("a build that did not run here", () => {
  const offer: Offer = { version: "0.4.91", build: 49199 };
  /** One start of the app on `storage`; how many packages it fetched. */
  const start = async (storage: PackageUpdater["storage"], run: Partial<PackageUpdater> = {}, offered = offer) => {
    const { calls, updater, advance } = fake(offered, { storage, ...run });
    const updates = new PackageUpdates(updater);
    await updates.start();
    advance(PACKAGE_CHECK_EVERY_MS);
    await updates.foreground();
    return calls;
  };

  test("one that failed to load is not fetched again, at this start or a later one", async () => {
    const storage = phone();
    expect((await start(storage)).download).toBe(1);
    // The next start runs it, it throws, and the host starts the old code in the same run.
    const back = await start(storage, { trialFailed: true });
    expect(back).toMatchObject({ check: 2, download: 0, logs: ["[ota] build 49199 did not run here; it is not fetched again"] });
    expect((await start(storage)).download).toBe(0);
    expect((await start(storage)).download).toBe(0);
  });

  test("the release after it is fetched", async () => {
    const storage = phone();
    await start(storage);
    await start(storage, { trialFailed: true });
    expect((await start(storage, {}, { version: "0.4.92", build: 49299 })).download).toBe(1);
  });

  test("a trial cut short (the app closed, or it crashed) gets one more, then no more", async () => {
    const storage = phone();
    await start(storage);
    expect((await start(storage)).download).toBe(1);
    expect((await start(storage)).download).toBe(0);
    expect((await start(storage)).download).toBe(0);
  });

  test("a start that fetched nothing counts no trial", async () => {
    const storage = phone();
    await start(storage);
    const offline = { check: async () => { throw new Error("offline"); } };
    await start(storage, offline);
    await start(storage, offline);
    expect((await start(storage)).download).toBe(1);
  });

  test("a trial cut short after the package's own code ran is still counted at the next start", async () => {
    const storage = phone();
    await start(storage);
    // The package runs: the feed has nothing newer. Closed within the trial, twice.
    await start(storage, { running: { version: "0.4.91", build: 49199 }, check: async () => null });
    expect((await start(storage)).download).toBe(1);
    await start(storage, { running: { version: "0.4.91", build: 49199 }, check: async () => null });
    expect((await start(storage)).download).toBe(0);
  });

  test("storage that cannot be read or written does not stop updates", async () => {
    const refuse = async () => { throw new Error("no storage"); };
    const calls = await start({ getItem: refuse, setItem: refuse });
    expect(calls.download).toBe(1);
    const garbled = phone();
    await garbled.setItem(PACKAGE_MEMORY_KEY, "{not json");
    expect((await start(garbled)).download).toBe(1);
  });
});

describe("runningBuildLine", () => {
  test("the bundled code shows the app's build", () => {
    expect(runningBuildLine({ version: "0.4.90", build: 49099 }, null)).toBe("Build 49099");
  });
  test("a package shows its build and the installed app", () => {
    expect(runningBuildLine({ version: "0.4.90", build: 49099 }, { version: "0.4.91", build: 49199 })).toBe("Build 49199, over the air on app 0.4.90");
  });
  test("nothing where no shell reports a build (web, development)", () => {
    expect(runningBuildLine({ version: null, build: null }, null)).toBeUndefined();
  });
});

describe("a package that waits", () => {
  const next: Offer = { version: "0.4.91", build: 49199 };
  const newest: Offer = { version: "0.4.92", build: 49299 };
  const away = { awayMs: AWAY_BEFORE_RESTART_MS, held: false, openedFor: false };
  /** An app with `next` downloaded; `offer` changes what the feed says. */
  const waiting = async (run: Partial<PackageUpdater> = {}) => {
    let offered: Offer | null = next;
    const made = fake(null, { check: async () => offered, ...run });
    const updates = new PackageUpdates(made.updater);
    await updates.start();
    expect(updates.state).toEqual({ kind: "waiting", ...next });
    return { ...made, updates, offer: (value: Offer | null) => (offered = value) };
  };

  test("a newer one takes its place, at the next look", async () => {
    const { updates, calls, offer, advance } = await waiting();
    offer(newest);
    advance(PACKAGE_CHECK_EVERY_MS);
    await updates.foreground();
    expect(updates.state).toEqual({ kind: "waiting", ...newest });
    expect(calls.download).toBe(2);
  });

  test("a newer one that does not come leaves it waiting", async () => {
    let fail = false;
    const { updates, offer, advance } = await waiting({ download: async () => { if (fail) throw new Error("offline"); } });
    fail = true;
    offer(newest);
    advance(PACKAGE_CHECK_EVERY_MS);
    await updates.foreground();
    expect(updates.state).toEqual({ kind: "waiting", ...next });
  });

  test("runs when the app comes back after a while with nothing to lose", async () => {
    const { updates, calls } = await waiting();
    await updates.returned(away);
    expect(calls.restart).toBe(1);
  });

  test.each([
    ["a short look elsewhere", { ...away, awayMs: AWAY_BEFORE_RESTART_MS - 1 }],
    ["typed text, an upload, a terminal", { ...away, held: true }],
    ["opened by a notification or a link", { ...away, openedFor: true }],
  ])("stays as it is after %s", async (_, back) => {
    expect(mayRestartOnReturn(back)).toBe(false);
    const { updates, calls } = await waiting();
    await updates.returned(back);
    expect(calls.restart).toBe(0);
    expect(updates.state.kind).toBe("waiting");
  });

  test("with none waiting a return only looks", async () => {
    const { calls, updater, advance } = fake(null);
    const updates = new PackageUpdates(updater);
    await updates.start();
    advance(PACKAGE_CHECK_EVERY_MS);
    await updates.returned(away);
    expect(calls).toMatchObject({ check: 2, restart: 0 });
  });

  test("Restart waits out the running package's own trial; one that never can stays offered", async () => {
    let refusals = 3;
    const restart = async () => { if (refusals-- > 0) throw new Error("the running package is on trial"); };
    const { updates } = await waiting({ restart });
    await updates.restart();
    expect(refusals).toBe(-1);
    expect(updates.state.kind).toBe("restarting");
    refusals = Infinity;
    const stuck = await waiting({ restart });
    await stuck.updates.restart();
    expect(stuck.updates.state).toEqual({ kind: "waiting", ...next });
  });

  test("Restart asks before each try, and a no leaves the package waiting", async () => {
    const no = await waiting();
    await no.updates.restart(async () => false);
    expect(no.calls.restart).toBe(0);
    expect(no.updates.state).toEqual({ kind: "waiting", ...next });
    // Attached while the trial was waited out: asked again, before anything is lost.
    let tries = 0;
    let asked = 0;
    const later = await waiting({ restart: async () => { tries++; throw new Error("the running package is on trial"); } });
    await later.updates.restart(async () => ++asked < 3);
    expect([asked, tries]).toEqual([3, 1]);
    expect(later.updates.state).toEqual({ kind: "waiting", ...next });
  });

  test("a newer computer has it look sooner, spaced; one no newer than what waits does not", async () => {
    const { updates, offer, advance } = await waiting();
    offer(newest);
    advance(NEWER_COMPUTER_CHECK_MS - 1);
    await updates.computerIs(newest.version);
    expect(updates.state).toEqual({ kind: "waiting", ...next });
    advance(1);
    await updates.computerIs(next.version);
    expect(updates.state).toEqual({ kind: "waiting", ...next });
    await updates.computerIs(newest.version);
    expect(updates.state).toEqual({ kind: "waiting", ...newest });
  });

  test("Check for updates says what it does, and that it failed only to the person who asked", async () => {
    let share: (value: number) => void = () => {};
    let answer: Offer | Error | null = new Error("offline");
    const { updater, advance } = fake(null, {
      check: async () => { if (answer instanceof Error) throw answer; return answer; },
      download: async (progress) => { share = progress; share(0.4); },
    });
    const updates = new PackageUpdates(updater);
    const seen: string[] = [];
    updates.subscribe((state) => seen.push(state.kind === "downloading" ? `${state.kind} ${state.progress}` : state.kind));
    await updates.start();
    expect(updates.state.kind).toBe("none");
    await updates.checkNow();
    expect(updates.state.kind).toBe("failed");
    answer = next;
    seen.length = 0;
    await updates.checkNow();
    expect(seen).toEqual(["checking", "downloading 0", "downloading 0.4", "waiting"]);
    advance(PACKAGE_CHECK_EVERY_MS);
  });

  test("asked right after Check for updates, the newest code is what that look finds", async () => {
    let offer: Offer | null = null;
    let done = () => {};
    const { updater } = fake(null, { check: async () => offer, download: () => new Promise((resolve) => (done = resolve)) });
    const updates = new PackageUpdates(updater);
    await updates.start();
    offer = next;
    const look = updates.checkNow();
    expect(await updates.newestCode()).toMatchObject(next);
    done();
    await look;
    expect(updates.state.kind).toBe("waiting");
  });

  test("the newest code is what waits, known before its download ends", async () => {
    let done = () => {};
    const { updater } = fake(next, { download: () => new Promise((resolve) => (done = resolve)) });
    const updates = new PackageUpdates(updater);
    const start = updates.start();
    expect(await updates.newestCode()).toMatchObject(next);
    done();
    await start;
  });
});

describe("early updates", () => {
  const early: Offer = { version: "0.4.92-early.3", build: 49203 };
  const released: Offer = { version: "0.4.91", build: 49199 };
  const EARLY = "https://example.invalid/early/latest.json";
  /** The two feeds, and which was asked last: that one is downloaded. */
  const feeds = (stable: Offer | null | Error, ahead: Offer | null | Error) => {
    const asked: string[] = [];
    const answer = (value: Offer | null | Error) => { if (value instanceof Error) throw value; return value; };
    return { asked, check: async (url?: string) => { asked.push(url ? "early" : "released"); return answer(url ? ahead : stable); } };
  };
  const log = () => {};

  test("off, only the released feed is asked", async () => {
    const f = feeds(released, early);
    expect(await newestOffer(f.check, null, log)).toEqual(released);
    expect(f.asked).toEqual(["released"]);
  });

  test("on, the newer of both, asked last so that it is the one downloaded", async () => {
    const ahead = feeds(released, early);
    expect(await newestOffer(ahead.check, EARLY, log)).toEqual(early);
    expect(ahead.asked.at(-1)).toBe("early");
    const out = feeds({ version: "0.4.92", build: 49299 }, early);
    expect(await newestOffer(out.check, EARLY, log)).toMatchObject({ build: 49299 });
    expect(out.asked.at(-1)).toBe("released");
    expect(await newestOffer(feeds(null, null).check, EARLY, log)).toBeNull();
  });

  test("one feed that cannot be read leaves the other; neither is a failed check", async () => {
    const offline = new Error("offline");
    expect(await newestOffer(feeds(released, offline).check, EARLY, log)).toEqual(released);
    expect(await newestOffer(feeds(offline, early).check, EARLY, log)).toEqual(early);
    await expect(newestOffer(feeds(offline, offline).check, EARLY, log)).rejects.toThrow("offline");
  });

  test("looks as often as merges come", async () => {
    const { updater, calls, advance } = fake(null, { every: () => EARLY_CHECK_EVERY_MS });
    const updates = new PackageUpdates(updater);
    await updates.start();
    advance(EARLY_CHECK_EVERY_MS);
    await updates.foreground();
    expect(calls.check).toBe(2);
  });

  test("turned off, an early build that runs or waits goes, and does not count as one that failed", async () => {
    for (const run of [{ running: early }, {}] as Partial<PackageUpdater>[]) {
      let dropped = 0;
      const storage = phone();
      const { updater } = fake(run.running ? null : early, { storage, release: async () => void dropped++, ...run });
      const updates = new PackageUpdates(updater);
      await updates.start();
      expect(await updates.leaveEarly()).toBe("left");
      expect(dropped).toBe(1);
      // The app's own code, started again, takes the same early build when the person turns it on once more.
      const again = fake(early, { storage });
      await new PackageUpdates(again.updater).start();
      expect(again.calls.logs).toEqual([`[ota] ${early.version} (build ${early.build}) downloaded; it runs from the next start`]);
    }
  });

  test("turned off while an early build runs and a release waits, that release runs", async () => {
    let dropped = 0;
    const { updater, calls } = fake({ version: "0.4.92", build: 49299 }, { running: early, release: async () => void dropped++ });
    const updates = new PackageUpdates(updater);
    await updates.start();
    expect(await updates.leaveEarly()).toBe("left");
    expect([calls.restart, dropped]).toEqual([1, 0]);
  });

  test("turned off, it asks before it loses something: a no keeps the early build, also while a trial is waited out", async () => {
    for (const yeses of [0, 1, 2]) {
      let dropped = 0;
      let asked = 0;
      const { updater } = fake(early, { release: async () => { dropped++; throw new Error("the running package is on trial"); } });
      const updates = new PackageUpdates(updater);
      await updates.start();
      expect(await updates.leaveEarly(async () => ++asked <= yeses)).toBe("declined");
      expect([asked, dropped]).toEqual([yeses + 1, Math.max(0, yeses - 1)]);
      expect(updates.state).toEqual({ kind: "waiting", ...early });
    }
  });

  test("turned off with no early build there, or refused, nothing changes", async () => {
    let dropped = 0;
    const plain = fake(released, { release: async () => void dropped++ });
    const updates = new PackageUpdates(plain.updater);
    await updates.start();
    expect(await updates.leaveEarly()).toBe("left");
    expect(dropped).toBe(0);
    const stuck = new PackageUpdates(fake(early, { release: async () => { throw new Error("the running package is on trial"); } }).updater);
    await stuck.start();
    expect(await stuck.leaveEarly()).toBe("refused");
    expect(stuck.state).toEqual({ kind: "waiting", ...early });
  });
});
